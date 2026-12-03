package subscription

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// TestSubscriptionBaselineRegression 锁住未开启 cdn、未设置 server_host 时的全部协议订阅输出，
// 确保改动前后 sing-box 与 mihomo 两种格式的渲染结果逐字节一致。
func TestSubscriptionBaselineRegression(t *testing.T) {
	s, database := newTestService(t)

	const (
		selfFile = "baseline-self.pem"
		caFile   = "baseline-ca.pem"
	)
	writeTestCertFile(t, filepath.Join(s.dataDir, "certs", selfFile), true)
	writeTestCertFile(t, filepath.Join(s.dataDir, "certs", caFile), false)

	selfCert := db.Certificate{Name: "baseline-self", Mode: singbox.CertModeManaged, CertPath: selfFile, KeyPath: "self.key"}
	caCert := db.Certificate{Name: "baseline-ca", Mode: singbox.CertModeManaged, CertPath: caFile, KeyPath: "ca.key"}
	for _, c := range []*db.Certificate{&selfCert, &caCert} {
		if err := database.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}

	mustJSON := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	type inboundSpec struct {
		name     string
		protocol string
		listen   string
		port     int
		cfg      any
		cred     singbox.Credential
	}

	specs := []inboundSpec{
		{
			name:     "vless-reality",
			protocol: singbox.ProtoVLESS,
			listen:   singbox.ListenAll,
			port:     14401,
			cfg: &singbox.VLESSConfig{
				Flow: "xtls-rprx-vision",
				Reality: singbox.RealityConfig{
					Enabled:         true,
					PrivateKey:      "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
					PublicKey:       "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
					ShortID:         "1a2b3c4d",
					HandshakeServer: "www.microsoft.com",
					HandshakePort:   443,
				},
				TLS: singbox.TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
			},
			cred: singbox.Credential{UUID: "11111111-1111-1111-1111-111111111111"},
		},
		{
			name:     "vless-ws-relay",
			protocol: singbox.ProtoVLESS,
			listen:   singbox.ListenAll,
			port:     18443,
			cfg: &singbox.VLESSConfig{
				Flow:            "xtls-rprx-vision",
				TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "ws.example.com", ALPN: []string{"http/1.1"}},
				TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
				RelayConfig:     singbox.RelayConfig{OverrideAddress: "104.16.0.1", OverridePort: 443},
			},
			cred: singbox.Credential{UUID: "22222222-2222-2222-2222-222222222222"},
		},
		{
			name:     "vless-hu",
			protocol: singbox.ProtoVLESS,
			listen:   singbox.ListenIPv4,
			port:     18444,
			cfg: &singbox.VLESSConfig{
				TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "hu.example.com"},
				TransportConfig: singbox.TransportConfig{Type: singbox.TransportHTTPUpgrade, Path: "/up", Host: "edge.example.com"},
			},
			cred: singbox.Credential{UUID: "33333333-3333-3333-3333-333333333333"},
		},
		{
			name:     "hy2-main",
			protocol: singbox.ProtoHysteria2,
			listen:   singbox.ListenAll,
			port:     18445,
			cfg: &singbox.Hysteria2Config{
				ObfsEnabled:  true,
				ObfsPassword: "obfs-fixed-password",
				UpMbps:       50,
				DownMbps:     200,
				BBRProfile:   singbox.BBRProfileAggressive,
				TLS:          singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "hy2.example.com", ALPN: []string{"h3"}},
			},
			cred: singbox.Credential{Password: "hy2-fixed-password"},
		},
		{
			name:     "tuic-main",
			protocol: singbox.ProtoTUIC,
			listen:   singbox.ListenIPv4,
			port:     18446,
			cfg: &singbox.TUICConfig{
				CongestionControl: singbox.CongestionBBR,
				TLS:               singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "tuic.example.com", ALPN: []string{"h3"}},
			},
			cred: singbox.Credential{UUID: "44444444-4444-4444-4444-444444444444", Password: "tuic-fixed-password"},
		},
		{
			name:     "anytls-main",
			protocol: singbox.ProtoAnyTLS,
			listen:   singbox.ListenAll,
			port:     18447,
			cfg: &singbox.AnyTLSConfig{
				TLS: singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: caCert.ID, ServerName: "anytls.example.com"},
			},
			cred: singbox.Credential{Password: "anytls-fixed-password"},
		},
		{
			name:     "trojan-ws",
			protocol: singbox.ProtoTrojan,
			listen:   singbox.ListenAll,
			port:     18448,
			cfg: &singbox.TrojanConfig{
				TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "trojan.example.com", ALPN: []string{"http/1.1"}},
				TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/tr"},
				RelayConfig:     singbox.RelayConfig{OverrideAddress: "relay.example.com"},
			},
			cred: singbox.Credential{Password: "trojan-fixed-password"},
		},
		{
			name:     "vmess-ws",
			protocol: singbox.ProtoVMess,
			listen:   singbox.ListenIPv4,
			port:     18449,
			cfg: &singbox.VMessConfig{
				TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: caCert.ID, ServerName: "vmess.example.com", ALPN: []string{"http/1.1"}},
				TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/vm"},
			},
			cred: singbox.Credential{UUID: "55555555-5555-5555-5555-555555555555"},
		},
		{
			name:     "ss-2022",
			protocol: singbox.ProtoShadowsocks,
			listen:   singbox.ListenAll,
			port:     18450,
			cfg: &singbox.ShadowsocksConfig{
				Method: "2022-blake3-aes-128-gcm",
				PSK:    "MDEyMzQ1Njc4OWFiY2RlZg==",
			},
			cred: singbox.Credential{Password: "ZmVkY2JhOTg3NjU0MzIxMA=="},
		},
	}

	tok := db.SubscriptionToken{Token: "baseline-tok", Name: "baseline-user"}
	if err := database.Create(&tok).Error; err != nil {
		t.Fatal(err)
	}

	for _, sp := range specs {
		in := db.Inbound{
			Name:       sp.name,
			Protocol:   sp.protocol,
			Listen:     sp.listen,
			ListenPort: sp.port,
			Enabled:    true,
			Config:     mustJSON(sp.cfg),
		}
		if err := database.Create(&in).Error; err != nil {
			t.Fatal(err)
		}
		u := db.InboundUser{
			InboundID:  in.ID,
			Name:       "u-" + sp.name,
			Credential: mustJSON(sp.cred),
			Enabled:    true,
		}
		if err := database.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&db.SubscriptionNode{TokenID: tok.ID, InboundID: in.ID, InboundUserID: u.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := database.Save(&db.Setting{Key: db.SettingServerIPv6, Value: "2001:db8::1"}).Error; err != nil {
		t.Fatal(err)
	}

	groups := []db.PolicyGroup{
		{Name: "auto-select", Mode: singbox.GroupModeAuto, Members: mustJSON([]string{"vless-reality", "hy2-main"}), Enabled: true},
		{Name: "proxy", Mode: singbox.GroupModeFixed, Members: mustJSON([]string{"auto-select", "vless-ws-relay", "trojan-ws", "direct"}), Enabled: true},
	}
	for i := range groups {
		if err := database.Create(&groups[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	rs := db.RuleSet{Name: "geosite-cn", Description: "cn"}
	if err := database.Create(&rs).Error; err != nil {
		t.Fatal(err)
	}
	rsItem := db.RuleSetItem{
		RuleSetID:      rs.ID,
		Remark:         "test",
		SingBoxURL:     "https://example.com/geosite-cn.srs",
		MihomoURL:      "https://example.com/geosite-cn.mrs",
		MihomoBehavior: "domain",
		Enabled:        true,
	}
	if err := database.Create(&rsItem).Error; err != nil {
		t.Fatal(err)
	}

	rules := []db.Rule{
		{MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodSuffix, Value: "example.org", Outbound: "proxy", Order: 1, Enabled: true},
		{MatchType: db.RuleMatchIP, MatchMethod: db.RuleMethodCIDR, Value: "1.1.1.0/24", Outbound: singbox.OutboundBlock, Order: 2, Enabled: true},
		{MatchType: db.RuleMatchRuleSet, RuleSetID: rs.ID, Outbound: "direct", Order: 3, Enabled: true},
	}
	for i := range rules {
		if err := database.Create(&rules[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	data, err := s.Fetch("baseline-tok", "panel.example.com:8443")
	if err != nil {
		t.Fatalf("Fetch 失败: %v", err)
	}

	sbOut, err := Render(data, FormatSingBox)
	if err != nil {
		t.Fatalf("Render sing-box 失败: %v", err)
	}
	clashOut, err := Render(data, FormatClash)
	if err != nil {
		t.Fatalf("Render clash 失败: %v", err)
	}

	sbPath := filepath.Join("testdata", "baseline_singbox.json")
	clashPath := filepath.Join("testdata", "baseline_clash.yaml")

	wantSB, err := os.ReadFile(sbPath)
	if err != nil {
		t.Fatalf("读取基线 sing-box 失败: %v", err)
	}
	if !bytes.Equal(sbOut, wantSB) {
		t.Fatalf("sing-box 订阅输出与基线不一致\n--- got ---\n%s\n--- want ---\n%s", sbOut, wantSB)
	}

	wantClash, err := os.ReadFile(clashPath)
	if err != nil {
		t.Fatalf("读取基线 mihomo 失败: %v", err)
	}
	if !bytes.Equal(clashOut, wantClash) {
		t.Fatalf("mihomo 订阅输出与基线不一致\n--- got ---\n%s\n--- want ---\n%s", clashOut, wantClash)
	}
}
