package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"proxy-ui/internal/singbox"
)

// newTestNode 构造不启动内核的节点运行时（状态与增量协议测试用）。
func newTestNode(t *testing.T) *node {
	t.Helper()
	keys, err := Derive(NewKey())
	if err != nil {
		t.Fatal(err)
	}
	mgr := singbox.New(t.TempDir())
	t.Cleanup(func() { _ = mgr.Stop() })
	return &node{
		mgr: mgr, collector: singbox.NewCollector(mgr), keys: keys,
		dataDir: t.TempDir(), bootID: "boot-a", version: "test",
	}
}

// callStats 调用节点 stats handler 并解析响应。
func callStats(t *testing.T, n *node, req StatsRequest, token string) (int, StatsResponse) {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, Prefix+"/stats", bytes.NewReader(raw))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	n.auth(n.handleStats)(w, r)
	var resp StatsResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("解析 stats 响应失败: %v", err)
		}
	}
	return w.Code, resp
}

// TestNodeStatsAuth 缺少/错误令牌返回 401。
func TestNodeStatsAuth(t *testing.T) {
	n := newTestNode(t)
	if code, _ := callStats(t, n, StatsRequest{BootID: n.bootID}, ""); code != http.StatusUnauthorized {
		t.Fatalf("缺少令牌状态码 = %d, want 401", code)
	}
	if code, _ := callStats(t, n, StatsRequest{BootID: n.bootID}, "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("错误令牌状态码 = %d, want 401", code)
	}
	if code, _ := callStats(t, n, StatsRequest{BootID: n.bootID}, n.keys.Token); code != http.StatusOK {
		t.Fatalf("正确令牌状态码 = %d, want 200", code)
	}
}

// TestNodeStatsAckProtocol ack 协议：正常确认、响应丢失重发不重复、主控重启丢弃待确认批次。
func TestNodeStatsAckProtocol(t *testing.T) {
	n := newTestNode(t)
	n.collector.Add(singbox.Delta{Users: map[string]singbox.CounterSet{"alice": {Up: 10}}})

	// 首次请求：采集器增量并入 pending，再打包为批次 1
	_, resp := callStats(t, n, StatsRequest{Ack: 0, BootID: n.bootID}, n.keys.Token)
	if resp.Seq != 1 || resp.Delta.Users["alice"].Up != 10 {
		t.Fatalf("首次批次不符: %+v", resp)
	}
	// 响应丢失：主控仍 ack 0，节点重发同一批次与同一增量
	_, resp = callStats(t, n, StatsRequest{Ack: 0, BootID: n.bootID}, n.keys.Token)
	if resp.Seq != 1 || resp.Delta.Users["alice"].Up != 10 {
		t.Fatalf("响应丢失后应重发同一批次: %+v", resp)
	}
	// 批次 1 重发期间新采集的增量并入同一批次
	n.pending.Merge(singbox.Delta{Users: map[string]singbox.CounterSet{"bob": {Down: 5}}})
	_, resp = callStats(t, n, StatsRequest{Ack: 0, BootID: n.bootID}, n.keys.Token)
	if resp.Seq != 1 || resp.Delta.Users["bob"].Down != 5 {
		t.Fatalf("新增量应并入未确认批次: %+v", resp)
	}
	// 确认批次 1 后无新增量：不再返回批次
	_, resp = callStats(t, n, StatsRequest{Ack: 1, BootID: n.bootID}, n.keys.Token)
	if resp.Seq != 0 {
		t.Fatalf("确认后不应再有批次: %+v", resp)
	}
	// 新增量：序号递增
	n.pending.Merge(singbox.Delta{Users: map[string]singbox.CounterSet{"carol": {Up: 1}}})
	_, resp = callStats(t, n, StatsRequest{Ack: 1, BootID: n.bootID}, n.keys.Token)
	if resp.Seq != 2 || resp.Delta.Users["carol"].Up != 1 {
		t.Fatalf("新批次序号应为 2: %+v", resp)
	}

	// 主控重启（bootId 为空）：丢弃待确认批次，pending 保留并打包为新批次
	n.pending.Merge(singbox.Delta{Users: map[string]singbox.CounterSet{"dave": {Up: 2}}})
	_, resp = callStats(t, n, StatsRequest{Ack: 0, BootID: ""}, n.keys.Token)
	if resp.Seq != 3 || resp.Delta.Users["dave"].Up != 2 {
		t.Fatalf("主控重启后应丢弃旧批次并打包 pending: %+v", resp)
	}
}

// TestNodeConfigRejectsInvalid 非法配置返回 400，不改变当前配置哈希。
func TestNodeConfigRejectsInvalid(t *testing.T) {
	n := newTestNode(t)
	n.configHash = "old-hash"
	r := httptest.NewRequest(http.MethodPut, Prefix+"/config", bytes.NewReader([]byte("{")))
	r.Header.Set("Authorization", "Bearer "+n.keys.Token)
	w := httptest.NewRecorder()
	n.auth(n.handleConfig)(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法配置状态码 = %d, want 400", w.Code)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.configHash != "old-hash" {
		t.Errorf("非法配置不应改变配置哈希: %q", n.configHash)
	}
}

// TestNodeConfigPersistence 落盘配置在节点重启后可按同一哈希恢复。
func TestNodeConfigPersistence(t *testing.T) {
	n := newTestNode(t)
	cfg := singbox.MinConfig()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(n.dataDir, "core", nodeConfigFile), raw); err != nil {
		t.Fatal(err)
	}
	loaded, hash := loadNodeConfig(n.dataDir)
	if hash != singbox.ConfigHash(cfg) {
		t.Errorf("恢复配置哈希不符: got %s want %s", hash, singbox.ConfigHash(cfg))
	}
	if loaded.Outbounds == nil {
		t.Errorf("恢复配置不完整: %+v", loaded)
	}
}
