package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// fakeNode 用派生密钥起一个 HTTPS 节点桩，记录配置推送次数与当前配置哈希。
type fakeNode struct {
	mu         sync.Mutex
	configHash string
	pushes     int
	seq        uint64
	delta      singbox.Delta
}

func (f *fakeNode) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Prefix+"/stats", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		resp := StatsResponse{
			BootID: "fake-boot", Seq: f.seq, Delta: f.delta, ConfigHash: f.configHash,
			Version: "test", Status: singbox.Status{Installed: true, Running: true, Embedded: true},
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("PUT "+Prefix+"/config", func(w http.ResponseWriter, r *http.Request) {
		var cfg singbox.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.configHash = singbox.ConfigHash(cfg)
		f.pushes++
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, ConfigResponse{Hash: f.configHash})
	})
	mux.HandleFunc("GET "+Prefix+"/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (f *fakeNode) state() (hash string, pushes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configHash, f.pushes
}

// startFakeNode 以真实密钥派生证书启动 HTTPS 节点桩，返回服务器、host 与 port。
func startFakeNode(t *testing.T, key string, fake *fakeNode) (host string, port int) {
	t.Helper()
	keys, err := Derive(key)
	if err != nil {
		t.Fatal(err)
	}
	serverTLS, err := keys.ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(fake.handler())
	srv.TLS = serverTLS
	srv.StartTLS()
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

// TestHubPollAndApply 节点心跳进入 Recorder；配置哈希一致跳过推送，不一致补推。
func TestHubPollAndApply(t *testing.T) {
	key := NewKey()
	fake := &fakeNode{seq: 1, delta: singbox.Delta{Users: map[string]singbox.CounterSet{"alice": {Up: 10, Down: 20}}}}
	host, port := startFakeNode(t, key, fake)

	database, err := db.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&db.InboundUser{InboundID: 1, Name: "alice", Credential: "{}", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	rec := singbox.NewRecorder(database)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		rec.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	hub := NewHub(rec)
	hub.Sync([]db.Server{{ID: 1, Name: "node-1", Host: host, AgentPort: port, Secret: key}})

	hub.pollAll(ctx)
	state := hub.States()
	if len(state) != 1 || !state[0].Online {
		t.Fatalf("节点应在线: %+v", state)
	}
	cancel()
	<-done
	var traffic db.UserTraffic
	if err := database.First(&traffic, "tag = ?", "alice").Error; err != nil {
		t.Fatalf("节点增量应进入 Recorder 并落库: %v", err)
	}
	if traffic.UploadBytes != 10 || traffic.DownloadBytes != 20 {
		t.Errorf("落库增量不符: %+v", traffic)
	}

	// 重新建立一个未取消的 Recorder 供后续配置测试（旧记录器已退出）
	rec2 := singbox.NewRecorder(database)
	hub2 := NewHub(rec2)
	hub2.Sync([]db.Server{{ID: 1, Name: "node-1", Host: host, AgentPort: port, Secret: key}})
	cfg := singbox.MinConfig()
	if err := hub2.Apply(t.Context(), 1, cfg); err != nil {
		t.Fatalf("首次推送失败: %v", err)
	}
	wantHash := singbox.ConfigHash(cfg)
	gotHash, pushes := fake.state()
	if gotHash != wantHash || pushes != 1 {
		t.Fatalf("首次推送后状态不符: hash=%s pushes=%d", gotHash, pushes)
	}
	// 哈希与已应用一致：跳过
	if err := hub2.Apply(t.Context(), 1, cfg); err != nil {
		t.Fatalf("重复推送失败: %v", err)
	}
	if _, pushes = fake.state(); pushes != 1 {
		t.Errorf("哈希一致应跳过推送, pushes=%d", pushes)
	}

	// 节点重启 / 离线期间配置变化：心跳上报旧哈希，轮询自动补推
	fake.mu.Lock()
	fake.configHash = "stale-hash"
	fake.mu.Unlock()
	hub2.pollAll(t.Context())
	if _, pushes = fake.state(); pushes != 2 {
		t.Errorf("配置哈希不一致应自动补推, pushes=%d", pushes)
	}
}

// TestHubApplyOffline 节点不可达时 Apply 返回 ErrOffline。
func TestHubApplyOffline(t *testing.T) {
	key := NewKey()
	hub := NewHub(nil)
	hub.Sync([]db.Server{{ID: 1, Name: "offline", Host: "127.0.0.1", AgentPort: 1, Secret: key}})
	err := hub.Apply(t.Context(), 1, singbox.MinConfig())
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("离线节点应返回 ErrOffline, got %v", err)
	}
	if state := hub.States(); len(state) != 1 || state[0].Online {
		t.Errorf("离线节点状态不符: %+v", state)
	}
}

// TestHubPing 节点可达时返回往返延迟，不可达时返回 ErrOffline。
func TestHubPing(t *testing.T) {
	key := NewKey()
	host, port := startFakeNode(t, key, &fakeNode{})
	hub := NewHub(nil)
	hub.Sync([]db.Server{{ID: 1, Name: "n", Host: host, AgentPort: port, Secret: key}})

	latency, err := hub.Ping(t.Context(), 1)
	if err != nil {
		t.Fatalf("测速失败: %v", err)
	}
	if latency <= 0 {
		t.Errorf("延迟应大于 0, got %v", latency)
	}
	if _, err := hub.Ping(t.Context(), 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在的服务器应返回 ErrNotFound, got %v", err)
	}

	hub.Sync([]db.Server{{ID: 2, Name: "offline", Host: "127.0.0.1", AgentPort: 1, Secret: key}})
	if _, err := hub.Ping(t.Context(), 2); !errors.Is(err, ErrOffline) {
		t.Errorf("离线节点应返回 ErrOffline, got %v", err)
	}
}

// TestHubSyncReplacesChangedSecret 服务器密钥/地址变化后重建连接。
func TestHubSyncReplacesChangedSecret(t *testing.T) {
	key := NewKey()
	fake := &fakeNode{}
	host, port := startFakeNode(t, key, fake)
	hub := NewHub(nil)
	hub.Sync([]db.Server{{ID: 1, Name: "n", Host: host, AgentPort: port, Secret: key}})
	first := hub.remote(1)
	if first == nil {
		t.Fatal("服务器连接未建立")
	}
	hub.Sync([]db.Server{{ID: 1, Name: "n", Host: host, AgentPort: port, Secret: NewKey()}})
	if hub.remote(1) == first {
		t.Fatal("密钥变化后应重建节点连接")
	}
}
