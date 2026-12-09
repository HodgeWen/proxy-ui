package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"proxy-ui/internal/singbox"
	"proxy-ui/internal/update"
)

// NodeOptions 节点运行时参数。
type NodeOptions struct {
	Addr    string // agent 监听地址
	DataDir string // 节点数据目录（node.key、内核配置与缓存）
	Version string // 节点面板版本
}

const (
	nodeKeyFile    = "node.key"
	nodeConfigFile = "config.json"
	maxConfigBody  = 16 << 20 // 配置上限 16 MiB
	shutdownGrace  = 5 * time.Second
)

// batch 待主控确认的增量批次。
type batch struct {
	Seq   uint64
	Delta singbox.Delta
}

// node 节点 agent 运行时。
type node struct {
	mgr       *singbox.Manager
	collector *singbox.Collector
	keys      Keys
	version   string
	dataDir   string
	bootID    string

	mu         sync.Mutex
	pending    singbox.Delta // 已采集未打包的增量
	inflight   *batch        // 已发出未确认的批次
	seq        uint64        // 批次序号（节点进程内递增）
	configHash string        // 当前运行配置哈希
}

// RunNode 以节点模式运行：只有内置内核与 HTTPS agent，没有 UI 与数据库。
func RunNode(ctx context.Context, opt NodeOptions) error {
	dataDir, err := filepath.Abs(opt.DataDir)
	if err != nil {
		return fmt.Errorf("解析节点数据目录失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "core"), 0o755); err != nil {
		return fmt.Errorf("创建节点数据目录失败: %w", err)
	}
	rawKey, err := os.ReadFile(filepath.Join(dataDir, nodeKeyFile))
	if err != nil {
		return fmt.Errorf("读取节点密钥失败（请先在主控获取接入命令）：%w", err)
	}
	keys, err := Derive(string(rawKey))
	if err != nil {
		return err
	}
	tlsConfig, err := keys.ServerTLS()
	if err != nil {
		return err
	}

	mgr := singbox.New(filepath.Join(dataDir, "core"))
	cfg, hash := loadNodeConfig(dataDir)
	if err := mgr.Apply(cfg); err != nil {
		slog.Warn("节点启动时应用本地配置失败，回退最小配置，等待主控补推", "err", err)
		cfg, hash = singbox.MinConfig(), singbox.ConfigHash(singbox.MinConfig())
		if err := mgr.Apply(cfg); err != nil {
			return fmt.Errorf("节点内核启动失败: %w", err)
		}
	}
	collector := singbox.NewCollector(mgr)
	go collector.Run(ctx)

	n := &node{
		mgr: mgr, collector: collector, keys: keys, version: opt.Version,
		dataDir: dataDir, bootID: randBootID(), configHash: hash,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Prefix+"/stats", n.auth(n.handleStats))
	mux.HandleFunc("PUT "+Prefix+"/config", n.auth(n.handleConfig))
	mux.HandleFunc("GET "+Prefix+"/logs", n.auth(n.handleLogs))
	mux.HandleFunc("GET "+Prefix+"/ping", n.auth(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST "+Prefix+"/update", n.auth(n.handleUpdate))

	server := &http.Server{
		Addr:              opt.Addr,
		Handler:           mux,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
	}
	done := make(chan error, 1)
	go func() {
		slog.Info("节点 agent 已启动", "addr", opt.Addr, "data", dataDir, "version", opt.Version)
		done <- server.ListenAndServeTLS("", "")
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		_ = mgr.Stop()
		return nil
	case err := <-done:
		_ = mgr.Stop()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// loadNodeConfig 读取节点落盘配置；没有或损坏时回退最小配置。
func loadNodeConfig(dataDir string) (singbox.Config, string) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "core", nodeConfigFile))
	if err != nil {
		cfg := singbox.MinConfig()
		return cfg, singbox.ConfigHash(cfg)
	}
	var cfg singbox.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		slog.Warn("节点本地配置解析失败，回退最小配置", "err", err)
		min := singbox.MinConfig()
		return min, singbox.ConfigHash(min)
	}
	return cfg, singbox.ConfigHash(cfg)
}

// auth Bearer 鉴权：每个请求都必须携带从接入密钥派生的令牌。
func (n *node) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(n.keys.Token)) != 1 {
			http.Error(w, "鉴权失败", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// handleStats 心跳 + 回收增量（ack 协议）。
func (n *node) handleStats(w http.ResponseWriter, r *http.Request) {
	var req StatsRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "请求参数不合法: "+err.Error(), http.StatusBadRequest)
		return
	}
	// 把采集器已测得、尚未取走的增量并入待打包批次
	if delta := n.collector.Drain(); !delta.Empty() {
		n.mu.Lock()
		n.pending.Merge(delta)
		n.mu.Unlock()
	}
	n.mu.Lock()
	// 主控刚重启（不带 bootId）或记住的是旧进程：丢弃待确认批次，它可能已被落库。
	// pending 本身保留，主控宕机期间的流量仍能完整补回。
	if req.BootID == "" || req.BootID != n.bootID {
		n.inflight = nil
	}
	if n.inflight != nil && req.Ack == n.inflight.Seq {
		n.inflight = nil
	}
	if n.inflight == nil {
		if !n.pending.Empty() {
			n.seq++
			n.inflight = &batch{Seq: n.seq, Delta: n.pending}
			n.pending = singbox.Delta{}
		}
	} else if !n.pending.Empty() {
		n.inflight.Delta.Merge(n.pending)
		n.pending = singbox.Delta{}
	}
	resp := StatsResponse{
		BootID:     n.bootID,
		ConfigHash: n.configHash,
		Version:    n.version,
	}
	if n.inflight != nil {
		resp.Seq = n.inflight.Seq
		resp.Delta = n.inflight.Delta.Clone()
	}
	n.mu.Unlock()

	resp.Status = n.mgr.Status()
	resp.Rate, _ = n.collector.Rates()
	writeJSON(w, http.StatusOK, resp)
}

// handleConfig 收配置 → 校验 → 应用（失败自动回滚）→ 成功后落盘。
func (n *node) handleConfig(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxConfigBody))
	if err != nil {
		http.Error(w, "读取配置失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	var cfg singbox.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		http.Error(w, "配置 JSON 不合法: "+err.Error(), http.StatusBadRequest)
		return
	}
	hash := singbox.ConfigHash(cfg)
	if err := n.mgr.CheckConfig(cfg); err != nil {
		http.Error(w, "配置校验失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := n.mgr.Apply(cfg); err != nil {
		http.Error(w, "应用配置失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	normalized, err := json.Marshal(cfg)
	if err != nil {
		http.Error(w, "序列化配置失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := writeFileAtomic(filepath.Join(n.dataDir, "core", nodeConfigFile), normalized); err != nil {
		http.Error(w, "配置已应用但落盘失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	n.mu.Lock()
	n.configHash = hash
	n.mu.Unlock()
	writeJSON(w, http.StatusOK, ConfigResponse{Hash: hash})
}

// handleLogs 返回最近日志。
func (n *node) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, http.StatusOK, n.mgr.Logs(limit))
}

// handleUpdate 更新节点二进制并重启（响应发出后再重启，避免主控收到 EOF）。
func (n *node) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var req UpdateRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "请求参数不合法: "+err.Error(), http.StatusBadRequest)
		return
	}
	updater := update.NewSelfUpdate(n.version)
	tag, err := updater.Apply(r.Context(), req.Version)
	if err != nil {
		http.Error(w, "更新失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": tag})
	go func() {
		time.Sleep(500 * time.Millisecond)
		if err := updater.Restart(); err != nil {
			slog.Error("节点更新后重启失败，请手动重启服务", "err", err)
		}
	}()
}

// writeJSON 写出 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// randBootID 生成本进程启动随机 ID。
func randBootID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // 系统随机源不可用属致命错误
	}
	return hex.EncodeToString(buf)
}

// writeFileAtomic 原子写入文件（0600），避免节点重启时读到半份配置。
func writeFileAtomic(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
