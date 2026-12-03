package subscription

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

func TestRelaySubscription(t *testing.T) {
	vlessCred, err := singbox.NewCredential(singbox.ProtoVLESS)
	if err != nil {
		t.Fatal(err)
	}
	trojanCred, err := singbox.NewCredential(singbox.ProtoTrojan)
	if err != nil {
		t.Fatal(err)
	}
	vmessCred, err := singbox.NewCredential(singbox.ProtoVMess)
	if err != nil {
		t.Fatal(err)
	}
	vlessRaw, _ := json.Marshal(vlessCred)
	trojanRaw, _ := json.Marshal(trojanCred)
	vmessRaw, _ := json.Marshal(vmessCred)

	wsCfg, _ := json.Marshal(&singbox.VLESSConfig{
		Flow:            "xtls-rprx-vision",
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
		RelayConfig:     singbox.RelayConfig{OverrideAddress: "104.16.0.1", OverridePort: 443},
	})
	upCfg, _ := json.Marshal(&singbox.TrojanConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportHTTPUpgrade, Path: "/up", Host: "edge.example.com"},
		RelayConfig:     singbox.RelayConfig{OverrideAddress: "104.16.0.1", OverridePort: 443},
	})
	tcpCfg, _ := json.Marshal(&singbox.VMessConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com"},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportTCP},
	})
	legacyCfg := `{"wsPath":"/ray","tls":{"enabled":true,"serverName":"cdn.example.com"}}`
	emptyWSCfg := `{"wsPath":"","tls":{"enabled":true,"serverName":"cdn.example.com"}}`

	specs := []NodeSpec{
		{Tag: "ws", Protocol: singbox.ProtoVLESS, Port: 8443, Config: string(wsCfg), CredJSON: string(vlessRaw)},
		{Tag: "up", Protocol: singbox.ProtoTrojan, Port: 8443, Config: string(upCfg), CredJSON: string(trojanRaw)},
		{Tag: "tcp", Protocol: singbox.ProtoVMess, Port: 8080, Config: string(tcpCfg), CredJSON: string(vmessRaw)},
		{Tag: "legacy", Protocol: singbox.ProtoVMess, Port: 8080, Config: legacyCfg, CredJSON: string(vmessRaw)},
		{Tag: "empty-ws", Protocol: singbox.ProtoVMess, Port: 8080, Config: emptyWSCfg, CredJSON: string(vmessRaw)},
	}
	data, err := Assemble("example.com", specs, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	box, err := RenderSingBox(data)
	if err != nil {
		t.Fatalf("渲染 sing-box 失败: %v", err)
	}
	if err := singbox.New(t.TempDir()).CheckConfig(box); err != nil {
		t.Fatalf("客户端 sing-box 配置未通过内核校验: %v", err)
	}
	rawClash, err := Render(data, FormatClash)
	if err != nil {
		t.Fatalf("渲染 mihomo 失败: %v", err)
	}
	clash := parseClash(t, rawClash)

	ws := findOutbound(t, box, "ws")
	assertDial(t, ws, "104.16.0.1", 443)
	wsTLS, _ := ws["tls"].(map[string]any)
	if wsTLS["server_name"] != "cdn.example.com" {
		t.Errorf("WS SNI = %v", wsTLS["server_name"])
	}
	if ws["flow"] != nil {
		t.Errorf("WS 不应下发 flow: %v", ws["flow"])
	}
	assertSingTransport(t, ws, singbox.TransportWS, "/ws", "cdn.example.com")

	up := findOutbound(t, box, "up")
	assertDial(t, up, "104.16.0.1", 443)
	upTLS, _ := up["tls"].(map[string]any)
	if upTLS["server_name"] != "cdn.example.com" {
		t.Errorf("HTTPUpgrade SNI 应保持证书域名: %v", upTLS["server_name"])
	}
	assertSingTransport(t, up, singbox.TransportHTTPUpgrade, "/up", "edge.example.com")

	tcp := findOutbound(t, box, "tcp")
	assertDial(t, tcp, "example.com", 8080)
	if _, ok := tcp["transport"]; ok {
		t.Errorf("tcp 不应输出 transport: %v", tcp["transport"])
	}

	legacy := findOutbound(t, box, "legacy")
	assertDial(t, legacy, "example.com", 8080)
	assertSingTransport(t, legacy, singbox.TransportWS, "/ray", "cdn.example.com")

	emptyWS := findOutbound(t, box, "empty-ws")
	assertDial(t, emptyWS, "example.com", 8080)
	assertSingTransport(t, emptyWS, singbox.TransportWS, "/", "cdn.example.com")

	wsClash := findProxy(t, clash, "ws")
	if wsClash["server"] != "104.16.0.1" || intOf(wsClash["port"]) != 443 || wsClash["servername"] != "cdn.example.com" {
		t.Errorf("mihomo WS 地址或 SNI 不符: %v", wsClash)
	}
	if wsClash["network"] != "ws" || wsClash["flow"] != nil {
		t.Errorf("mihomo WS network/flow 不符: %v", wsClash)
	}
	assertClashTransport(t, wsClash, false, "/ws", "cdn.example.com")

	upClash := findProxy(t, clash, "up")
	if upClash["server"] != "104.16.0.1" || intOf(upClash["port"]) != 443 || upClash["sni"] != "cdn.example.com" {
		t.Errorf("mihomo HTTPUpgrade 地址或 SNI 不符: %v", upClash)
	}
	assertClashTransport(t, upClash, true, "/up", "edge.example.com")

	tcpClash := findProxy(t, clash, "tcp")
	if tcpClash["server"] != "example.com" || intOf(tcpClash["port"]) != 8080 {
		t.Errorf("mihomo tcp 不应改地址: %v", tcpClash)
	}
	if tcpClash["network"] != nil || tcpClash["ws-opts"] != nil {
		t.Errorf("mihomo tcp 不应输出传输字段: %v", tcpClash)
	}
	assertClashTransport(t, findProxy(t, clash, "empty-ws"), false, "/", "cdn.example.com")
}

func assertDial(t *testing.T, ob map[string]any, server string, port int) {
	t.Helper()
	if ob["server"] != server || ob["server_port"] != port {
		t.Errorf("dial = %v:%v, want %s:%d", ob["server"], ob["server_port"], server, port)
	}
}

func assertSingTransport(t *testing.T, ob map[string]any, kind, path, host string) {
	t.Helper()
	transport, _ := ob["transport"].(map[string]any)
	if transport["type"] != kind || transport["path"] != path {
		t.Fatalf("transport = %v, want %s %s", transport, kind, path)
	}
	if kind == singbox.TransportWS {
		headers, _ := transport["headers"].(map[string]any)
		if headers["Host"] != host {
			t.Errorf("WS Host = %v, want %s", headers["Host"], host)
		}
		return
	}
	if transport["host"] != host {
		t.Errorf("HTTPUpgrade host = %v, want %s", transport["host"], host)
	}
}

func assertClashTransport(t *testing.T, proxy map[string]any, httpUpgrade bool, path, host string) {
	t.Helper()
	opts, _ := proxy["ws-opts"].(map[string]any)
	if opts["path"] != path {
		t.Fatalf("ws-opts = %v", opts)
	}
	gotUpgrade, _ := opts["v2ray-http-upgrade"].(bool)
	if httpUpgrade != gotUpgrade {
		t.Errorf("v2ray-http-upgrade = %v, want %v (%v)", opts["v2ray-http-upgrade"], httpUpgrade, opts)
	}
	if !httpUpgrade && opts["v2ray-http-upgrade"] != nil {
		t.Errorf("普通 WS 不应带 v2ray-http-upgrade: %v", opts)
	}
	headers, _ := opts["headers"].(map[string]any)
	if headers["Host"] != host {
		t.Errorf("Host = %v, want %s", headers["Host"], host)
	}
}

func TestRelaySkipsIPv6Node(t *testing.T) {
	cred, err := singbox.NewCredential(singbox.ProtoVLESS)
	if err != nil {
		t.Fatal(err)
	}
	credRaw, _ := json.Marshal(cred)
	dns := &singbox.DNSConfig{
		Enabled:  true,
		Strategy: singbox.StrategyIPv4Only,
		Servers:  []singbox.DNSServer{{Tag: "ali", Type: singbox.DNSTypeUDP, Server: "223.5.5.5"}},
	}
	groups := []singbox.GroupEntry{{Name: "proxy", Mode: singbox.GroupModeAuto, Members: []string{"main"}}}

	render := func(t *testing.T, cfg string) (singbox.Config, clashConfigDoc) {
		t.Helper()
		specs := []NodeSpec{
			{Tag: "main", Protocol: singbox.ProtoVLESS, Port: 8443, Config: cfg, CredJSON: string(credRaw)},
			{Tag: "main-ipv6", Server: "2001:db8::1", IPv6: true, VariantOf: "main", Protocol: singbox.ProtoVLESS, Port: 8443, Config: cfg, CredJSON: string(credRaw)},
		}
		data, err := Assemble("example.com", specs, groups, nil, "proxy", dns)
		if err != nil {
			t.Fatalf("组装失败: %v", err)
		}
		box, err := RenderSingBox(data)
		if err != nil {
			t.Fatalf("渲染 sing-box 失败: %v", err)
		}
		if err := singbox.New(t.TempDir()).CheckConfig(box); err != nil {
			t.Fatalf("客户端配置未通过内核校验: %v", err)
		}
		raw, err := Render(data, FormatClash)
		if err != nil {
			t.Fatalf("渲染 mihomo 失败: %v", err)
		}
		return box, parseClash(t, raw)
	}

	both, _ := json.Marshal(&singbox.VLESSConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
		RelayConfig:     singbox.RelayConfig{OverrideAddress: "104.16.0.1", OverridePort: 443},
	})
	box, clash := render(t, string(both))
	assertDial(t, findOutbound(t, box, "main"), "104.16.0.1", 443)
	assertDial(t, findOutbound(t, box, "main-ipv6"), "2001:db8::1", 8443)
	if box.DNS["strategy"] != singbox.StrategyIPv4Only {
		t.Errorf("主节点已拨 IPv4 时 dns.strategy = %v, want %s", box.DNS["strategy"], singbox.StrategyIPv4Only)
	}
	mainClash := findProxy(t, clash, "main")
	v6Clash := findProxy(t, clash, "main-ipv6")
	if mainClash["server"] != "104.16.0.1" || intOf(mainClash["port"]) != 443 {
		t.Errorf("mihomo 主节点应使用中转地址: %v", mainClash)
	}
	if v6Clash["server"] != "2001:db8::1" || intOf(v6Clash["port"]) != 8443 {
		t.Errorf("mihomo -ipv6 节点不应使用中转地址: %v", v6Clash)
	}
	if clash.DNS.IPv6 {
		t.Errorf("主节点覆盖成 IPv4 后 dns.ipv6 不应放开: %+v", clash.DNS)
	}

	portOnly, _ := json.Marshal(&singbox.VLESSConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
		RelayConfig:     singbox.RelayConfig{OverridePort: 2053},
	})
	box, clash = render(t, string(portOnly))
	assertDial(t, findOutbound(t, box, "main"), "example.com", 2053)
	assertDial(t, findOutbound(t, box, "main-ipv6"), "2001:db8::1", 8443)
	if box.DNS["strategy"] != singbox.StrategyIPv4Only {
		t.Errorf("只覆盖端口时 dns.strategy = %v, want %s", box.DNS["strategy"], singbox.StrategyIPv4Only)
	}
	v6Clash = findProxy(t, clash, "main-ipv6")
	if findProxy(t, clash, "main")["server"] != "example.com" || intOf(findProxy(t, clash, "main")["port"]) != 2053 {
		t.Errorf("mihomo 主节点应只改端口: %v", findProxy(t, clash, "main"))
	}
	if v6Clash["server"] != "2001:db8::1" || intOf(v6Clash["port"]) != 8443 {
		t.Errorf("mihomo -ipv6 端口应保持监听端口: %v", v6Clash)
	}
}

func TestRealityHTTPUpgradeHost(t *testing.T) {
	cred, err := singbox.NewCredential(singbox.ProtoVLESS)
	if err != nil {
		t.Fatal(err)
	}
	credRaw, _ := json.Marshal(cred)
	reality := singbox.RealityConfig{
		Enabled: true, PrivateKey: "pk", PublicKey: "pub", ShortID: "ab",
		HandshakeServer: "www.apple.com", HandshakePort: 443,
	}
	emptyHost, _ := json.Marshal(&singbox.VLESSConfig{
		Reality:         reality,
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportHTTPUpgrade, Path: "/up"},
	})
	explicitHost, _ := json.Marshal(&singbox.VLESSConfig{
		Reality:         reality,
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportHTTPUpgrade, Path: "/up", Host: "edge.example.com"},
	})
	wsHost, _ := json.Marshal(&singbox.VLESSConfig{
		Reality:         reality,
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
	})
	data, err := Assemble("example.com", []NodeSpec{
		{Tag: "up", Protocol: singbox.ProtoVLESS, Port: 443, Config: string(emptyHost), CredJSON: string(credRaw)},
		{Tag: "explicit", Protocol: singbox.ProtoVLESS, Port: 443, Config: string(explicitHost), CredJSON: string(credRaw)},
		{Tag: "ws", Protocol: singbox.ProtoVLESS, Port: 443, Config: string(wsHost), CredJSON: string(credRaw)},
	}, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	box, err := RenderSingBox(data)
	if err != nil {
		t.Fatalf("渲染 sing-box 失败: %v", err)
	}
	raw, err := Render(data, FormatClash)
	if err != nil {
		t.Fatalf("渲染 mihomo 失败: %v", err)
	}
	clash := parseClash(t, raw)

	up := findOutbound(t, box, "up")
	upTLS, _ := up["tls"].(map[string]any)
	if upTLS["server_name"] != "www.apple.com" {
		t.Errorf("sing-box SNI = %v, want 握手域名", upTLS["server_name"])
	}
	assertSingTransport(t, up, singbox.TransportHTTPUpgrade, "/up", "www.microsoft.com")
	assertClashTransport(t, findProxy(t, clash, "up"), true, "/up", "www.microsoft.com")
	if findProxy(t, clash, "up")["servername"] != "www.apple.com" {
		t.Errorf("mihomo SNI = %v, want 握手域名", findProxy(t, clash, "up")["servername"])
	}

	explicit := findOutbound(t, box, "explicit")
	explicitTLS, _ := explicit["tls"].(map[string]any)
	if explicitTLS["server_name"] != "www.apple.com" {
		t.Errorf("显式 Host 不应改 SNI: %v", explicitTLS["server_name"])
	}
	assertSingTransport(t, explicit, singbox.TransportHTTPUpgrade, "/up", "edge.example.com")
	assertClashTransport(t, findProxy(t, clash, "explicit"), true, "/up", "edge.example.com")

	ws := findOutbound(t, box, "ws")
	wsTLS, _ := ws["tls"].(map[string]any)
	if wsTLS["server_name"] != "www.apple.com" {
		t.Errorf("WS SNI = %v, want 握手域名", wsTLS["server_name"])
	}
	assertSingTransport(t, ws, singbox.TransportWS, "/ws", "www.microsoft.com")
	assertClashTransport(t, findProxy(t, clash, "ws"), false, "/ws", "www.microsoft.com")
}

// TestNormalizeServerHost 节点直连地址规范化：支持空串、域名、IPv4、纯 IPv6（含方括号），拒绝协议头/路径/端口/映射地址。
func TestNormalizeServerHost(t *testing.T) {
	valid := map[string]string{
		"":                    "",
		"  ":                  "",
		"Direct.Example.COM":  "direct.example.com",
		"203.0.113.10":        "203.0.113.10",
		"2001:0db8::1":        "2001:db8::1",
		"[2001:0db8::1]":      "2001:db8::1",
		"origin-1.node.local": "origin-1.node.local",
	}
	for in, want := range valid {
		got, err := NormalizeServerHost(in)
		if err != nil {
			t.Errorf("NormalizeServerHost(%q) unexpected err: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeServerHost(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{
		"::ffff:192.0.2.1",
		"[2001:db8::1]:443",
		"[2001:db8::1",
		"direct.example.com:8443",
		"203.0.113.10:443",
		"https://direct.example.com",
		"direct.example.com/path",
		"fe80::1%eth0",
		"bad host",
		"-bad.example.com",
		"bad..example.com",
	}
	for _, in := range invalid {
		if got, err := NormalizeServerHost(in); err == nil {
			t.Errorf("NormalizeServerHost(%q) 应报错, got %q", in, got)
		}
	}
}

// TestServerHostOverrideAndFallback 验证 server_host 在 sing-box / mihomo 双格式下的生效与回落逻辑：
// - server_host 非空时，直连节点与仅覆盖端口的主节点拨向 server_host；
// - 主节点配了 overrideAddress 时仍拨向 overrideAddress；
// - server_ipv6 附加节点仍连 ipv6Host（若与 server_host 相同则不重复生成）；
// - 清空 server_host 后回落为请求 Host。
func TestServerHostOverrideAndFallback(t *testing.T) {
	s, database := newTestService(t)
	vlessCred, err := singbox.NewCredential(singbox.ProtoVLESS)
	if err != nil {
		t.Fatal(err)
	}
	vlessRaw, _ := json.Marshal(vlessCred)
	trojanCred, err := singbox.NewCredential(singbox.ProtoTrojan)
	if err != nil {
		t.Fatal(err)
	}
	trojanRaw, _ := json.Marshal(trojanCred)

	directCfg, _ := json.Marshal(&singbox.VLESSConfig{
		Flow:    "xtls-rprx-vision",
		Reality: singbox.RealityConfig{Enabled: true, PrivateKey: "pk", PublicKey: "pub", ShortID: "ab", HandshakeServer: "www.microsoft.com", HandshakePort: 443},
		TLS:     singbox.TLSConfig{Enabled: true, ServerName: "www.microsoft.com"},
	})
	portOnlyCfg, _ := json.Marshal(&singbox.TrojanConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "ws.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
		RelayConfig:     singbox.RelayConfig{CDN: true, OverridePort: 2053},
	})
	overrideAddrCfg, _ := json.Marshal(&singbox.VLESSConfig{
		TLS:             singbox.TLSConfig{Enabled: true, ServerName: "cdn.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/ws"},
		RelayConfig:     singbox.RelayConfig{CDN: true, OverrideAddress: "104.16.0.1", OverridePort: 443},
	})

	inDirect := db.Inbound{Name: "direct-vless", Protocol: singbox.ProtoVLESS, Listen: singbox.ListenAll, ListenPort: 13001, Enabled: true, Config: string(directCfg)}
	inPortOnly := db.Inbound{Name: "port-trojan", Protocol: singbox.ProtoTrojan, Listen: singbox.ListenIPv4, ListenPort: 13002, Enabled: true, Config: string(portOnlyCfg)}
	inOverride := db.Inbound{Name: "override-vless", Protocol: singbox.ProtoVLESS, Listen: singbox.ListenIPv4, ListenPort: 13003, Enabled: true, Config: string(overrideAddrCfg)}
	for _, in := range []*db.Inbound{&inDirect, &inPortOnly, &inOverride} {
		if err := database.Create(in).Error; err != nil {
			t.Fatal(err)
		}
	}

	tok := db.SubscriptionToken{Token: "host-tok", Name: "alice"}
	if err := database.Create(&tok).Error; err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		inID uint
		name string
		cred string
	}{
		{inDirect.ID, "u-direct", string(vlessRaw)},
		{inPortOnly.ID, "u-port", string(trojanRaw)},
		{inOverride.ID, "u-over", string(vlessRaw)},
	} {
		u := db.InboundUser{InboundID: item.inID, Name: item.name, Credential: item.cred, Enabled: true}
		if err := database.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&db.SubscriptionNode{TokenID: tok.ID, InboundID: item.inID, InboundUserID: u.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := database.Save(&db.Setting{Key: db.SettingServerHost, Value: "direct.example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Save(&db.Setting{Key: db.SettingServerIPv6, Value: "2001:db8::1"}).Error; err != nil {
		t.Fatal(err)
	}

	data, err := s.Fetch("host-tok", "panel.cdn.example.com:8443")
	if err != nil {
		t.Fatalf("Fetch 失败: %v", err)
	}
	if data.Server != "direct.example.com" {
		t.Fatalf("Data.Server = %q, want direct.example.com", data.Server)
	}
	box, err := RenderSingBox(data)
	if err != nil {
		t.Fatalf("RenderSingBox 失败: %v", err)
	}
	rawClash, err := Render(data, FormatClash)
	if err != nil {
		t.Fatalf("Render clash 失败: %v", err)
	}
	clash := parseClash(t, rawClash)

	assertDial(t, findOutbound(t, box, "direct-vless"), "direct.example.com", 13001)
	assertDial(t, findOutbound(t, box, "direct-vless-ipv6"), "2001:db8::1", 13001)
	assertDial(t, findOutbound(t, box, "port-trojan"), "direct.example.com", 2053)
	assertDial(t, findOutbound(t, box, "override-vless"), "104.16.0.1", 443)

	if p := findProxy(t, clash, "direct-vless"); p["server"] != "direct.example.com" || intOf(p["port"]) != 13001 {
		t.Errorf("mihomo direct-vless = %v", p)
	}
	if p := findProxy(t, clash, "direct-vless-ipv6"); p["server"] != "2001:db8::1" || intOf(p["port"]) != 13001 {
		t.Errorf("mihomo direct-vless-ipv6 = %v", p)
	}
	if p := findProxy(t, clash, "port-trojan"); p["server"] != "direct.example.com" || intOf(p["port"]) != 2053 {
		t.Errorf("mihomo port-trojan = %v", p)
	}
	if p := findProxy(t, clash, "override-vless"); p["server"] != "104.16.0.1" || intOf(p["port"]) != 443 {
		t.Errorf("mihomo override-vless = %v", p)
	}

	// 当 server_host 与 server_ipv6 指向同一地址时，不应重复追加 -ipv6 节点
	if err := database.Save(&db.Setting{Key: db.SettingServerHost, Value: "2001:db8::1"}).Error; err != nil {
		t.Fatal(err)
	}
	sameData, err := s.Fetch("host-tok", "panel.cdn.example.com:8443")
	if err != nil {
		t.Fatalf("同地址 Fetch 失败: %v", err)
	}
	if len(sameData.Nodes) != 3 {
		t.Errorf("server_host 与 server_ipv6 相同时不应重复生成 -ipv6 节点, got %d", len(sameData.Nodes))
	}

	// 清空 server_host → 回落到请求 Host
	if err := database.Save(&db.Setting{Key: db.SettingServerHost, Value: ""}).Error; err != nil {
		t.Fatal(err)
	}
	fallbackData, err := s.Fetch("host-tok", "panel.cdn.example.com:8443")
	if err != nil {
		t.Fatalf("回落 Fetch 失败: %v", err)
	}
	fallbackBox, err := RenderSingBox(fallbackData)
	if err != nil {
		t.Fatalf("回落 RenderSingBox 失败: %v", err)
	}
	fallbackClashRaw, err := Render(fallbackData, FormatClash)
	if err != nil {
		t.Fatalf("回落 Render clash 失败: %v", err)
	}
	fallbackClash := parseClash(t, fallbackClashRaw)
	assertDial(t, findOutbound(t, fallbackBox, "direct-vless"), "panel.cdn.example.com", 13001)
	assertDial(t, findOutbound(t, fallbackBox, "port-trojan"), "panel.cdn.example.com", 2053)
	assertDial(t, findOutbound(t, fallbackBox, "override-vless"), "104.16.0.1", 443)
	if p := findProxy(t, fallbackClash, "direct-vless"); p["server"] != "panel.cdn.example.com" {
		t.Errorf("mihomo 清空 server_host 后应回落请求 Host, got %v", p)
	}
}

// TestCDNForceSecure 验证 cdn=true 与 cdn=false 在自签证书下的校验字段下发（sing-box 与 mihomo 双格式）：
// - cdn=true 主节点不输出 tls.insecure / skip-cert-verify；
// - 同一入站的 -ipv6 附加节点保持原有自签判断（仍输出 insecure / skip-cert-verify）；
// - cdn=false 即便填了 overrideAddress 也保持原有自签判断。
func TestCDNForceSecure(t *testing.T) {
	s, database := newTestService(t)
	selfFile := "cdn-self.pem"
	writeTestCertFile(t, filepath.Join(s.dataDir, "certs", selfFile), true)
	selfCert := db.Certificate{Name: "cdn-self", Mode: singbox.CertModeManaged, CertPath: selfFile, KeyPath: "k.pem"}
	if err := database.Create(&selfCert).Error; err != nil {
		t.Fatal(err)
	}

	vlessCred, _ := json.Marshal(singbox.Credential{UUID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"})
	trojanCred, _ := json.Marshal(singbox.Credential{Password: "tr-secret"})
	vmessCred, _ := json.Marshal(singbox.Credential{UUID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"})

	vlessCDN, _ := json.Marshal(&singbox.VLESSConfig{
		TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "vless.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/vl"},
		RelayConfig:     singbox.RelayConfig{CDN: true, OverrideAddress: "104.16.0.1", OverridePort: 443},
	})
	trojanCDN, _ := json.Marshal(&singbox.TrojanConfig{
		TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "trojan.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportHTTPUpgrade, Path: "/tr"},
		RelayConfig:     singbox.RelayConfig{CDN: true, OverrideAddress: "104.16.0.2", OverridePort: 443},
	})
	vmessCDN, _ := json.Marshal(&singbox.VMessConfig{
		TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "vmess.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/vm"},
		RelayConfig:     singbox.RelayConfig{CDN: true, OverrideAddress: "104.16.0.3", OverridePort: 443},
	})
	vlessRelayNoCDN, _ := json.Marshal(&singbox.VLESSConfig{
		TLS:             singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: selfCert.ID, ServerName: "relay.example.com", ALPN: []string{"http/1.1"}},
		TransportConfig: singbox.TransportConfig{Type: singbox.TransportWS, Path: "/no-cdn"},
		RelayConfig:     singbox.RelayConfig{CDN: false, OverrideAddress: "203.0.113.50", OverridePort: 8443},
	})

	inVL := db.Inbound{Name: "vl-cdn", Protocol: singbox.ProtoVLESS, Listen: singbox.ListenAll, ListenPort: 14001, Enabled: true, Config: string(vlessCDN)}
	inTR := db.Inbound{Name: "tr-cdn", Protocol: singbox.ProtoTrojan, Listen: singbox.ListenAll, ListenPort: 14002, Enabled: true, Config: string(trojanCDN)}
	inVM := db.Inbound{Name: "vm-cdn", Protocol: singbox.ProtoVMess, Listen: singbox.ListenIPv4, ListenPort: 14003, Enabled: true, Config: string(vmessCDN)}
	inNoCDN := db.Inbound{Name: "vl-relay-nocdn", Protocol: singbox.ProtoVLESS, Listen: singbox.ListenIPv4, ListenPort: 14004, Enabled: true, Config: string(vlessRelayNoCDN)}
	for _, in := range []*db.Inbound{&inVL, &inTR, &inVM, &inNoCDN} {
		if err := database.Create(in).Error; err != nil {
			t.Fatal(err)
		}
	}

	tok := db.SubscriptionToken{Token: "cdn-tok", Name: "bob"}
	if err := database.Create(&tok).Error; err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		inID uint
		name string
		cred string
	}{
		{inVL.ID, "u-vl", string(vlessCred)},
		{inTR.ID, "u-tr", string(trojanCred)},
		{inVM.ID, "u-vm", string(vmessCred)},
		{inNoCDN.ID, "u-nocdn", string(vlessCred)},
	} {
		u := db.InboundUser{InboundID: item.inID, Name: item.name, Credential: item.cred, Enabled: true}
		if err := database.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&db.SubscriptionNode{TokenID: tok.ID, InboundID: item.inID, InboundUserID: u.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := database.Save(&db.Setting{Key: db.SettingServerIPv6, Value: "2001:db8::2"}).Error; err != nil {
		t.Fatal(err)
	}

	data, err := s.Fetch("cdn-tok", "example.com:8443")
	if err != nil {
		t.Fatalf("Fetch 失败: %v", err)
	}
	box, err := RenderSingBox(data)
	if err != nil {
		t.Fatalf("RenderSingBox 失败: %v", err)
	}
	if err := singbox.New(t.TempDir()).CheckConfig(box); err != nil {
		t.Fatalf("客户端 sing-box 配置未通过内核校验: %v", err)
	}
	rawClash, err := Render(data, FormatClash)
	if err != nil {
		t.Fatalf("Render clash 失败: %v", err)
	}
	clash := parseClash(t, rawClash)

	// cdn=true 主节点不写 insecure / skip-cert-verify
	for _, tag := range []string{"vl-cdn", "tr-cdn", "vm-cdn"} {
		ob := findOutbound(t, box, tag)
		tlsMap, _ := ob["tls"].(map[string]any)
		if tlsMap["insecure"] != nil {
			t.Errorf("sing-box %s (cdn=true) 不应输出 tls.insecure: %v", tag, tlsMap)
		}
		proxy := findProxy(t, clash, tag)
		if proxy["skip-cert-verify"] != nil {
			t.Errorf("mihomo %s (cdn=true) 不应输出 skip-cert-verify: %v", tag, proxy)
		}
	}

	// cdn=true 入站的 -ipv6 附加节点仍保持自签判断
	for _, tag := range []string{"vl-cdn-ipv6", "tr-cdn-ipv6"} {
		ob := findOutbound(t, box, tag)
		tlsMap, _ := ob["tls"].(map[string]any)
		if tlsMap["insecure"] != true {
			t.Errorf("sing-box %s 附加 IPv6 节点应保留 tls.insecure=true: %v", tag, tlsMap)
		}
		proxy := findProxy(t, clash, tag)
		if proxy["skip-cert-verify"] != true {
			t.Errorf("mihomo %s 附加 IPv6 节点应保留 skip-cert-verify=true: %v", tag, proxy)
		}
	}

	// cdn=false 且有 overrideAddress 时仍保持自签判断
	noCDNBox := findOutbound(t, box, "vl-relay-nocdn")
	if tlsMap, _ := noCDNBox["tls"].(map[string]any); tlsMap["insecure"] != true {
		t.Errorf("sing-box vl-relay-nocdn (cdn=false) 应保留 tls.insecure=true: %v", tlsMap)
	}
	if proxy := findProxy(t, clash, "vl-relay-nocdn"); proxy["skip-cert-verify"] != true {
		t.Errorf("mihomo vl-relay-nocdn (cdn=false) 应保留 skip-cert-verify=true: %v", proxy)
	}
}
