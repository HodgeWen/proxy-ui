package subscription

import (
	"encoding/json"
	"testing"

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
