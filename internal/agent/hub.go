package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// Hub 主控侧：维护各节点连接、轮询状态与增量、同步推送配置。
type Hub struct {
	rec *singbox.Recorder

	mu      sync.RWMutex
	remotes map[uint]*remote
}

// ErrOffline 节点离线。
var ErrOffline = errors.New("节点离线")

// ErrNotFound 服务器不存在。
var ErrNotFound = errors.New("服务器不存在")

// RemoteState 节点运行状态（供服务器列表与仪表盘）。
type RemoteState struct {
	ID           uint                  `json:"id"`           // 服务器 ID
	Online       bool                  `json:"online"`       // agent 是否可达
	LastSeen     time.Time             `json:"lastSeen"`     // 最近一次成功心跳
	KernelStatus singbox.Status        `json:"kernelStatus"` // 节点内核状态
	Rate         singbox.TrafficSample `json:"rate"`         // 节点实时速率
	Version      string                `json:"version"`      // 节点面板版本
	Pending      bool                  `json:"pending"`      // 是否有配置尚未应用
	LastError    string                `json:"lastError,omitempty"`
}

// remote 单个节点的连接与状态。
type remote struct {
	id     uint
	name   string
	host   string
	port   int
	secret string
	keys   Keys
	client *http.Client

	pushMu      sync.Mutex
	mu          sync.Mutex
	online      bool
	lastSeen    time.Time
	lastSeq     uint64
	bootID      string
	desired     singbox.Config
	desiredSet  bool
	desiredHash string
	appliedHash string
	pending     bool
	status      singbox.Status
	rate        singbox.TrafficSample
	version     string
	lastErr     string
}

// NewHub 构造主控侧 Hub；rec 为统计落库器（节点增量直接并入）。
func NewHub(rec *singbox.Recorder) *Hub {
	return &Hub{rec: rec, remotes: map[uint]*remote{}}
}

// Sync 服务器增删改后重建/更新连接（密钥或地址变化时重建 TLS 客户端）。
func (h *Hub) Sync(servers []db.Server) {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := make(map[uint]*remote, len(servers))
	for _, s := range servers {
		if old, ok := h.remotes[s.ID]; ok &&
			old.secret == s.Secret && old.host == s.Host && old.port == s.AgentPort {
			old.mu.Lock()
			old.name = s.Name
			old.mu.Unlock()
			next[s.ID] = old
			continue
		}
		if old, ok := h.remotes[s.ID]; ok {
			old.close()
		}
		r, err := newRemote(s)
		if err != nil {
			// 密钥损坏属于库内异常：保留一条不可用状态，避免服务器从列表消失
			slog.Warn("初始化节点连接失败", "server", s.Name, "err", err)
			next[s.ID] = &remote{id: s.ID, name: s.Name, host: s.Host, port: s.AgentPort, lastErr: err.Error()}
			continue
		}
		next[s.ID] = r
	}
	for id, old := range h.remotes {
		if next[id] != old {
			old.close()
		}
	}
	h.remotes = next
}

// newRemote 按服务器记录构造带公钥钉死的 HTTPS 客户端。
func newRemote(s db.Server) (*remote, error) {
	keys, err := Derive(s.Secret)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		TLSClientConfig:     keys.ClientTLS(),
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     60 * time.Second,
		MaxIdleConnsPerHost: 2,
	}
	return &remote{
		id: s.ID, name: s.Name, host: s.Host, port: s.AgentPort, secret: s.Secret, keys: keys,
		client: &http.Client{Transport: transport, Timeout: 15 * time.Second},
	}, nil
}

// close 关闭连接池。
func (r *remote) close() {
	if r.client != nil {
		if tr, ok := r.client.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}

// baseURL 节点 agent 基址。
func (r *remote) baseURL() string {
	return "https://" + net.JoinHostPort(r.host, strconv.Itoa(r.port))
}

// Apply 记录目标配置并同步推送；哈希与已应用一致时跳过。离线返回 ErrOffline。
func (h *Hub) Apply(ctx context.Context, id uint, cfg singbox.Config) error {
	r := h.remote(id)
	if r == nil {
		return ErrNotFound
	}
	hash := singbox.ConfigHash(cfg)
	r.mu.Lock()
	if r.desiredSet && r.desiredHash == hash && r.appliedHash == hash && !r.pending {
		r.mu.Unlock()
		return nil
	}
	r.desired = cfg
	r.desiredHash = hash
	r.desiredSet = true
	r.mu.Unlock()
	return r.push(ctx, cfg, hash)
}

// MarkPending 记录某节点存在未应用配置（如主控侧聚合失败），供服务器列表提示。
func (h *Hub) MarkPending(id uint, err error) {
	r := h.remote(id)
	if r == nil || err == nil {
		return
	}
	r.mu.Lock()
	r.pending = true
	// 聚合失败说明目标配置不可用：清除 desired，避免下一次心跳按旧 desired 把 pending 清掉。
	r.desiredSet = false
	r.lastErr = err.Error()
	r.mu.Unlock()
}

// Run 每 2 秒并发轮询全部节点（心跳、回收增量、按 configHash 补推）。
func (h *Hub) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.pollAll(ctx)
		}
	}
}

// pollAll 并发轮询全部节点。
func (h *Hub) pollAll(ctx context.Context) {
	h.mu.RLock()
	remotes := make([]*remote, 0, len(h.remotes))
	for _, r := range h.remotes {
		remotes = append(remotes, r)
	}
	h.mu.RUnlock()
	var wg sync.WaitGroup
	for _, r := range remotes {
		wg.Go(func() { h.poll(ctx, r) })
	}
	wg.Wait()
}

// poll 单节点心跳：回收增量、更新状态，并在配置哈希不一致时补推。
func (h *Hub) poll(ctx context.Context, r *remote) {
	if r.client == nil {
		return
	}
	r.mu.Lock()
	req := StatsRequest{Ack: r.lastSeq, BootID: r.bootID}
	r.mu.Unlock()
	raw, err := json.Marshal(req)
	if err != nil {
		return
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL()+Prefix+"/stats", bytes.NewReader(raw))
	if err != nil {
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+r.keys.Token)
	resp, err := r.client.Do(httpReq)
	if err != nil {
		if ctx.Err() == nil {
			r.markOffline(err)
		}
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode != http.StatusOK {
		r.markOnline()
		r.setLastError(fmt.Errorf("节点心跳失败（HTTP %d）: %s", resp.StatusCode, trimBody(body)))
		return
	}
	var out StatsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		r.markOnline()
		r.setLastError(fmt.Errorf("解析节点心跳失败: %w", err))
		return
	}

	r.mu.Lock()
	if out.BootID != "" && out.BootID != r.bootID {
		// 节点重启：序号归零，新批次可安全计入
		r.bootID = out.BootID
		r.lastSeq = 0
	}
	if out.Seq > r.lastSeq {
		if h.rec != nil {
			h.rec.Add(out.Delta)
		}
		r.lastSeq = out.Seq
	}
	r.online = true
	r.lastSeen = time.Now()
	r.status = out.Status
	r.rate = out.Rate
	r.version = out.Version
	if desiredSet := r.desiredSet; desiredSet && out.ConfigHash == r.desiredHash {
		r.pending = false
		r.appliedHash = r.desiredHash
	}
	if !r.pending {
		r.lastErr = ""
	}
	desiredHash, desiredSet := r.desiredHash, r.desiredSet
	needPush := desiredSet && out.ConfigHash != desiredHash
	cfg := r.desired
	name := r.name
	r.mu.Unlock()

	if !needPush {
		return
	}
	if err := r.push(ctx, cfg, desiredHash); err != nil {
		slog.Warn("节点配置自动补推失败", "server", name, "err", err)
	}
}

// markOffline 标记节点不可达。
func (r *remote) markOffline(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.online = false
	r.lastErr = err.Error()
}

// markOnline 标记节点可达（不更新最后心跳，仅用于心跳已响应但内容异常的场景）。
func (r *remote) markOnline() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.online = true
	r.lastSeen = time.Now()
}

// setLastError 记录最近错误。
func (r *remote) setLastError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastErr = err.Error()
}

// push 同步推送配置；失败时保留 desired，由轮询循环自动补推。
func (r *remote) push(ctx context.Context, cfg singbox.Config, hash string) error {
	if r.client == nil {
		return fmt.Errorf("%w：节点连接未初始化", ErrOffline)
	}
	r.pushMu.Lock()
	defer r.pushMu.Unlock()
	// 目标配置在等待期间可能已被新的保存更新：旧批次不再推送，交给持有最新 desired 的调用方。
	r.mu.Lock()
	currentDesired, desiredSet := r.desiredHash, r.desiredSet
	r.mu.Unlock()
	if desiredSet && currentDesired != hash {
		return nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, r.baseURL()+Prefix+"/config", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.keys.Token)
	resp, err := r.client.Do(req)
	if err != nil {
		r.mu.Lock()
		r.online = false
		r.pending = true
		r.lastErr = err.Error()
		r.mu.Unlock()
		return fmt.Errorf("%w，恢复连接后自动应用（%v）", ErrOffline, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Errorf("节点应用配置失败（HTTP %d）: %s", resp.StatusCode, trimBody(body))
		r.mu.Lock()
		r.online = true
		r.lastSeen = time.Now()
		r.pending = true
		r.lastErr = msg.Error()
		r.mu.Unlock()
		return msg
	}
	r.mu.Lock()
	r.online = true
	r.lastSeen = time.Now()
	r.appliedHash = hash
	// 只有当前 desired 仍是本次推送的配置时才清除 pending：
	// 聚合失败（MarkPending 已清除 desired）或目标已被新保存替换时，保留待应用标记。
	if r.desiredSet && r.desiredHash == hash {
		r.pending = false
		r.lastErr = ""
	}
	r.mu.Unlock()
	return nil
}

// States 返回全部节点状态（按 ID 排序）。
func (h *Hub) States() []RemoteState {
	h.mu.RLock()
	remotes := make([]*remote, 0, len(h.remotes))
	for _, r := range h.remotes {
		remotes = append(remotes, r)
	}
	h.mu.RUnlock()
	states := make([]RemoteState, 0, len(remotes))
	for _, r := range remotes {
		r.mu.Lock()
		states = append(states, RemoteState{
			ID: r.id, Online: r.online, LastSeen: r.lastSeen, KernelStatus: r.status,
			Rate: r.rate, Version: r.version, Pending: r.pending, LastError: r.lastErr,
		})
		r.mu.Unlock()
	}
	sort.Slice(states, func(i, j int) bool { return states[i].ID < states[j].ID })
	return states
}

// Logs 拉取节点内核日志。
func (h *Hub) Logs(ctx context.Context, id uint, limit int) ([]singbox.LogLine, error) {
	r := h.remote(id)
	if r == nil {
		return nil, ErrNotFound
	}
	if r.client == nil {
		return nil, fmt.Errorf("%w：节点连接未初始化", ErrOffline)
	}
	url := r.baseURL() + Prefix + "/logs?limit=" + strconv.Itoa(limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.keys.Token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrOffline, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取节点日志失败（HTTP %d）: %s", resp.StatusCode, trimBody(body))
	}
	var logs []singbox.LogLine
	if err := json.Unmarshal(body, &logs); err != nil {
		return nil, fmt.Errorf("解析节点日志失败: %w", err)
	}
	return logs, nil
}

// Ping 测量主控到节点 agent 的往返延迟（含 TLS/HTTP 开销）。
func (h *Hub) Ping(ctx context.Context, id uint) (time.Duration, error) {
	r := h.remote(id)
	if r == nil {
		return 0, ErrNotFound
	}
	if r.client == nil {
		return 0, fmt.Errorf("%w：节点连接未初始化", ErrOffline)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.baseURL()+Prefix+"/ping", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+r.keys.Token)
	start := time.Now()
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w：%v", ErrOffline, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	latency := time.Since(start)
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return 0, fmt.Errorf("节点测速失败（HTTP %d）: %s", resp.StatusCode, trimBody(body))
	}
	return latency, nil
}

// Update 更新节点到指定版本；版本为空表示最新稳定版。
func (h *Hub) Update(ctx context.Context, id uint, version string) error {
	r := h.remote(id)
	if r == nil {
		return ErrNotFound
	}
	if r.client == nil {
		return fmt.Errorf("%w：节点连接未初始化", ErrOffline)
	}
	raw, _ := json.Marshal(UpdateRequest{Version: version})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL()+Prefix+"/update", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.keys.Token)
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w：%v", ErrOffline, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("更新节点失败（HTTP %d）: %s", resp.StatusCode, trimBody(body))
	}
	return nil
}

// remote 返回指定节点。
func (h *Hub) remote(id uint) *remote {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.remotes[id]
}

// trimBody 截断响应体用于错误信息。
func trimBody(body []byte) string {
	s := string(bytes.TrimSpace(body))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	if s == "" {
		return "无响应内容"
	}
	return s
}
