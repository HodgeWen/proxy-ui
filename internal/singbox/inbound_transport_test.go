package singbox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestInboundTransportServerJSON(t *testing.T) {
	user := []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuid.NewString(), Flow: "xtls-rprx-vision"}}}
	tlsCfg := TLSConfig{
		Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"},
		CertMode: CertModePath, CertPath: "/tmp/c.pem", KeyPath: "/tmp/k.pem",
	}

	ws := &VLESSConfig{
		Flow:            "xtls-rprx-vision",
		TLS:             tlsCfg,
		TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"},
		RelayConfig:     RelayConfig{OverrideAddress: "104.16.0.1", OverridePort: 443},
	}
	in, err := inboundJSON(InboundEntry{Tag: "vless-in", Protocol: ProtoVLESS, Listen: ListenAll, Port: 8443, Users: user}, ws)
	if err != nil {
		t.Fatalf("生成 VLESS WS 入站失败: %v", err)
	}
	if in["listen"] != ListenAll || in["listen_port"] != 8443 {
		t.Errorf("中转覆盖不应改监听: %v", in)
	}
	transport, _ := in["transport"].(map[string]any)
	if transport["type"] != TransportWS || transport["path"] != "/ws" {
		t.Errorf("WS transport = %v", transport)
	}
	if _, ok := transport["headers"]; ok {
		t.Errorf("服务端 WebSocket 不写 Host 校验: %v", transport)
	}
	if usersOf(t, in)[0]["flow"] != nil {
		t.Errorf("WS 不应下发 VLESS flow: %v", usersOf(t, in)[0])
	}

	up := &TrojanConfig{
		TLS:             tlsCfg,
		TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "up"},
	}
	in, err = inboundJSON(InboundEntry{
		Tag: "trojan-in", Protocol: ProtoTrojan, Port: 8443,
		Users: []InboundUserEntry{{Name: "u1", Credential: Credential{Password: "pw"}}},
	}, up)
	if err != nil {
		t.Fatalf("生成 Trojan HTTPUpgrade 入站失败: %v", err)
	}
	transport, _ = in["transport"].(map[string]any)
	if transport["type"] != TransportHTTPUpgrade || transport["path"] != "/up" || transport["host"] != "cdn.example.com" {
		t.Errorf("空 Host 的 HTTPUpgrade 应跟随 TLS 域名: %v", transport)
	}
	if in["listen_port"] != 8443 {
		t.Errorf("监听端口被改写: %v", in["listen_port"])
	}

	explicit := &TrojanConfig{
		TLS:             tlsCfg,
		TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "/up", Host: "edge.example.com"},
	}
	in, err = inboundJSON(InboundEntry{
		Tag: "trojan-in", Protocol: ProtoTrojan, Port: 8443,
		Users: []InboundUserEntry{{Name: "u1", Credential: Credential{Password: "pw"}}},
	}, explicit)
	if err != nil {
		t.Fatalf("生成显式 Host 入站失败: %v", err)
	}
	transport, _ = in["transport"].(map[string]any)
	if transport["host"] != "edge.example.com" {
		t.Errorf("显式 Host 应原样写入: %v", transport)
	}

	wild := tlsCfg
	wild.ServerName = "*.example.com"
	in, err = inboundJSON(InboundEntry{
		Tag: "trojan-in", Protocol: ProtoTrojan, Port: 8443,
		Users: []InboundUserEntry{{Name: "u1", Credential: Credential{Password: "pw"}}},
	}, &TrojanConfig{TLS: wild, TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "/"}})
	if err != nil {
		t.Fatalf("生成通配符 HTTPUpgrade 入站失败: %v", err)
	}
	transport, _ = in["transport"].(map[string]any)
	if _, ok := transport["host"]; ok {
		t.Errorf("通配符域名不能做精确 Host 校验: %v", transport)
	}

	plain := &VLESSConfig{Flow: "xtls-rprx-vision", TLS: tlsCfg, RelayConfig: RelayConfig{OverrideAddress: "  ", OverridePort: 0}}
	in, err = inboundJSON(InboundEntry{Tag: "vless-in", Protocol: ProtoVLESS, Port: 8443, Users: user}, plain)
	if err != nil {
		t.Fatalf("生成 TCP 入站失败: %v", err)
	}
	if _, ok := in["transport"]; ok {
		t.Errorf("tcp 不应输出 transport: %v", in["transport"])
	}
	if usersOf(t, in)[0]["flow"] != "xtls-rprx-vision" {
		t.Errorf("tcp 应保留 flow: %v", usersOf(t, in)[0])
	}

	legacy, err := ParseInboundConfig(ProtoVMess, `{"wsPath":"/ray","tls":{"enabled":true,"serverName":"cdn.example.com","certMode":"path","certPath":"/tmp/c.pem","keyPath":"/tmp/k.pem"}}`)
	if err != nil {
		t.Fatalf("解析旧 VMess 失败: %v", err)
	}
	in, err = inboundJSON(InboundEntry{
		Tag: "vmess-in", Protocol: ProtoVMess, Port: 8080,
		Users: []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuid.NewString()}}},
	}, legacy)
	if err != nil {
		t.Fatalf("生成旧 VMess 入站失败: %v", err)
	}
	transport, _ = in["transport"].(map[string]any)
	if transport["type"] != TransportWS || transport["path"] != "/ray" {
		t.Errorf("旧 wsPath 应仍是 WebSocket: %v", transport)
	}

	for _, raw := range []string{
		`{"tls":{"enabled":true,"serverName":"cdn.example.com","certMode":"path","certPath":"/tmp/c.pem","keyPath":"/tmp/k.pem"}}`,
		`{"wsPath":"","tls":{"enabled":true,"serverName":"cdn.example.com","certMode":"path","certPath":"/tmp/c.pem","keyPath":"/tmp/k.pem"}}`,
		`{"wsPath":"  ","tls":{"enabled":true,"serverName":"cdn.example.com","certMode":"path","certPath":"/tmp/c.pem","keyPath":"/tmp/k.pem"}}`,
	} {
		fresh, err := ParseInboundConfig(ProtoVMess, raw)
		if err != nil {
			t.Fatalf("解析旧 VMess 失败: %v", err)
		}
		in, err = inboundJSON(InboundEntry{
			Tag: "vmess-in", Protocol: ProtoVMess, Port: 8080,
			Users: []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuid.NewString()}}},
		}, fresh)
		if err != nil {
			t.Fatalf("生成旧 VMess 入站失败: %v", err)
		}
		transport, _ = in["transport"].(map[string]any)
		if transport["type"] != TransportWS || transport["path"] != "/" {
			t.Errorf("无 transport 且 wsPath 为空的 VMess 应为 ws /: %v", transport)
		}
	}

	explicitTCP, err := ParseInboundConfig(ProtoVMess, `{"transport":"tcp","wsPath":"/ray","tls":{"enabled":true,"serverName":"cdn.example.com","certMode":"path","certPath":"/tmp/c.pem","keyPath":"/tmp/k.pem"}}`)
	if err != nil {
		t.Fatalf("解析显式 TCP VMess 失败: %v", err)
	}
	in, err = inboundJSON(InboundEntry{
		Tag: "vmess-in", Protocol: ProtoVMess, Port: 8080,
		Users: []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuid.NewString()}}},
	}, explicitTCP)
	if err != nil {
		t.Fatalf("生成显式 TCP VMess 入站失败: %v", err)
	}
	if _, ok := in["transport"]; ok {
		t.Errorf("显式 tcp 不应输出 transport: %v", in["transport"])
	}
}

func TestRealityHTTPUpgradeHost(t *testing.T) {
	user := []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuid.NewString()}}}
	base := VLESSConfig{
		Reality: RealityConfig{
			Enabled: true, PrivateKey: "pk", PublicKey: "pub", ShortID: "ab",
			HandshakeServer: "www.apple.com", HandshakePort: 443,
		},
		TLS:             TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
		TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "/up"},
	}
	in, err := inboundJSON(InboundEntry{Tag: "vless-in", Protocol: ProtoVLESS, Listen: ListenAll, Port: 443, Users: user}, &base)
	if err != nil {
		t.Fatalf("生成 Reality HTTPUpgrade 入站失败: %v", err)
	}
	if in["listen"] != ListenAll || in["listen_port"] != 443 {
		t.Errorf("监听不应被传输配置改写: %v", in)
	}
	tls, _ := in["tls"].(map[string]any)
	if tls["server_name"] != "www.apple.com" {
		t.Errorf("Reality tls.server_name 应是握手域名: %v", tls["server_name"])
	}
	transport, _ := in["transport"].(map[string]any)
	if transport["type"] != TransportHTTPUpgrade || transport["host"] != "www.microsoft.com" {
		t.Errorf("空 Host 的 HTTPUpgrade 应使用证书域名: %v", transport)
	}

	explicit := base
	explicit.TransportConfig.Host = "edge.example.com"
	in, err = inboundJSON(InboundEntry{Tag: "vless-in", Protocol: ProtoVLESS, Port: 443, Users: user}, &explicit)
	if err != nil {
		t.Fatalf("生成显式 Host 入站失败: %v", err)
	}
	tls, _ = in["tls"].(map[string]any)
	transport, _ = in["transport"].(map[string]any)
	if tls["server_name"] != "www.apple.com" || transport["host"] != "edge.example.com" {
		t.Errorf("显式 Host 应覆盖 transport.host，SNI 仍是握手域名: tls=%v transport=%v", tls["server_name"], transport)
	}
}

func TestInboundTransportCheckConfig(t *testing.T) {
	certPath, keyPath := writeTransportCert(t, "cdn.example.com")
	tlsCfg := TLSConfig{
		Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"},
		CertMode: CertModePath, CertPath: certPath, KeyPath: keyPath,
	}
	uuidStr := uuid.NewString()
	cases := []struct {
		name string
		cfg  any
		port int
	}{
		{"ws", &VLESSConfig{TLS: tlsCfg, TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"}}, 8443},
		{"httpupgrade", &TrojanConfig{TLS: tlsCfg, TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "/up"}}, 8444},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			protocol := ProtoVLESS
			users := []InboundUserEntry{{Name: "u1", Credential: Credential{UUID: uuidStr}}}
			if _, ok := tt.cfg.(*TrojanConfig); ok {
				protocol = ProtoTrojan
				users = []InboundUserEntry{{Name: "u1", Credential: Credential{Password: "pw"}}}
			}
			in, err := inboundJSON(InboundEntry{Tag: tt.name + "-in", Protocol: protocol, Listen: ListenLoopback, Port: tt.port, Users: users}, tt.cfg)
			if err != nil {
				t.Fatalf("生成入站失败: %v", err)
			}
			cfg := MinConfig()
			cfg.Inbounds = []any{in}
			if err := New(t.TempDir()).CheckConfig(cfg); err != nil {
				t.Fatalf("入站配置未通过内核校验: %v", err)
			}
		})
	}
}

func TestValidateInboundStream(t *testing.T) {
	if err := ValidateInboundStream(&VLESSConfig{TransportConfig: TransportConfig{Type: "grpc"}}); err == nil {
		t.Error("grpc 应被拒绝")
	}
	if err := ValidateInboundStream(&TrojanConfig{RelayConfig: RelayConfig{OverridePort: 70000}}); err == nil {
		t.Error("越界中转端口应被拒绝")
	}
	if got := TransportOf(&VMessConfig{}); got.Kind != TransportWS || got.Path != "/" {
		t.Fatalf("无 transport 的 VMess 应为 ws /: %+v", got)
	}
	if got := TransportOf(&VMessConfig{WSPath: "  "}); got.Kind != TransportWS || got.Path != "/" {
		t.Fatalf("空 wsPath 的 VMess 应为 ws /: %+v", got)
	}
	if got := TransportOf(&VMessConfig{TransportConfig: TransportConfig{Type: TransportTCP}, WSPath: "/ray"}); got.Kind != TransportTCP {
		t.Fatalf("显式 tcp 的 VMess 应为 tcp: %+v", got)
	}
	if got := TransportOf(&VLESSConfig{}); got.Kind != TransportTCP {
		t.Fatalf("缺省 VLESS 应为 tcp: %+v", got)
	}
	if got := TransportOf(&TrojanConfig{}); got.Kind != TransportTCP {
		t.Fatalf("缺省 Trojan 应为 tcp: %+v", got)
	}
	if err := ValidateInboundStream(&VMessConfig{}); err != nil {
		t.Fatalf("旧 VMess 应通过校验: %v", err)
	}
}

func TestInboundWarningsCloudflareCDN(t *testing.T) {
	baseTLS := TLSConfig{
		Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"},
		CertMode: CertModeManaged, CertID: 1,
	}
	cases := []struct {
		name       string
		protocol   string
		cfg        any
		listenPort int
		wantSub    string
	}{
		{
			name:     "合法 CF CDN 配置无警示",
			protocol: ProtoTrojan,
			cfg: &TrojanConfig{
				TLS:             baseTLS,
				TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1", OverridePort: 443},
			},
			listenPort: 443,
			wantSub:    "",
		},
		{
			name:     "开启 CDN 但传输协议为 TCP",
			protocol: ProtoTrojan,
			cfg: &TrojanConfig{
				TLS:             baseTLS,
				TransportConfig: TransportConfig{Type: TransportTCP},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1"},
			},
			listenPort: 443,
			wantSub:    "只能转发 WebSocket / HTTPUpgrade",
		},
		{
			name:     "CF 不代理的 HTTPS 端口",
			protocol: ProtoTrojan,
			cfg: &TrojanConfig{
				TLS:             baseTLS,
				TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1"},
			},
			listenPort: 10443,
			wantSub:    "Cloudflare 不代理该端口（10443）",
		},
		{
			name:     "CF 不代理的 HTTP 明文端口",
			protocol: ProtoVMess,
			cfg: &VMessConfig{
				TLS:             TLSConfig{Enabled: false},
				TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws", Host: "cdn.example.com"},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1"},
			},
			listenPort: 443,
			wantSub:    "HTTP 端口 80/8080/8880/2052/2082/2086/2095",
		},
		{
			name:     "中转端口与监听端口不一致提示 Origin Rule",
			protocol: ProtoTrojan,
			cfg: &TrojanConfig{
				TLS:             baseTLS,
				TransportConfig: TransportConfig{Type: TransportHTTPUpgrade, Path: "/up"},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1", OverridePort: 443},
			},
			listenPort: 20443,
			wantSub:    "Origin Rule 回源到监听端口 20443",
		},
		{
			name:     "未填具体域名（空 Host 且通配符 SNI）",
			protocol: ProtoVLESS,
			cfg: &VLESSConfig{
				TLS: TLSConfig{
					Enabled: true, ServerName: "*.example.com", ALPN: []string{"http/1.1"},
					CertMode: CertModeManaged, CertID: 1,
				},
				TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"},
				RelayConfig:     RelayConfig{CDN: true, OverrideAddress: "104.16.0.1", OverridePort: 8443},
			},
			listenPort: 8443,
			wantSub:    "经 CDN 中转需填写具体域名",
		},
		{
			name:     "未填写中转优选地址",
			protocol: ProtoTrojan,
			cfg: &TrojanConfig{
				TLS:             baseTLS,
				TransportConfig: TransportConfig{Type: TransportWS, Path: "/ws"},
				RelayConfig:     RelayConfig{CDN: true},
			},
			listenPort: 443,
			wantSub:    "未填写中转/优选地址",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			warnings := InboundWarnings(tt.protocol, tt.cfg, tt.listenPort)
			if tt.wantSub == "" {
				if len(warnings) != 0 {
					t.Errorf("不应有警示，got %v", warnings)
				}
				return
			}
			for _, w := range warnings {
				if strings.Contains(w, tt.wantSub) {
					return
				}
			}
			t.Errorf("警示应包含 %q，got %v", tt.wantSub, warnings)
		})
	}
}

func writeTransportCert(t *testing.T, domain string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成私钥失败: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: domain},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{domain},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("编码私钥失败: %v", err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}
