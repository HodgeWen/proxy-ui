package singbox

import (
	"encoding/json"
	"strings"
	"testing"
)

// mustInboundEntry 构造一条可直接聚合的入站条目（默认配置 + 单用户）。
func mustInboundEntry(t *testing.T, tag, protocol string, port int, userName string) InboundEntry {
	t.Helper()
	cfg := templateWithCert(t, protocol)
	cred, err := NewCredential(protocol)
	if err != nil {
		t.Fatalf("生成 %s 凭据失败: %v", protocol, err)
	}
	if protocol == ProtoShadowsocks {
		key, err := NewSSKey("2022-blake3-aes-128-gcm")
		if err != nil {
			t.Fatalf("生成 SS 密钥失败: %v", err)
		}
		cred.Password = key
	}
	return InboundEntry{
		Tag: tag, Protocol: protocol, Listen: ListenLoopback, Port: port,
		Config: configJSON(t, cfg),
		Users:  []InboundUserEntry{{Name: userName, Credential: cred}},
		Cert:   stubResolver,
	}
}

// TestBuildConfigStatsWiring 统计服务范围必须与真正生效的入站/用户一致。
func TestBuildConfigStatsWiring(t *testing.T) {
	cfg, err := BuildConfig(
		[]InboundEntry{
			mustInboundEntry(t, "vless-a", ProtoVLESS, 10001, "alice"),
			func() InboundEntry {
				e := mustInboundEntry(t, "vless-b", ProtoVLESS, 10002, "bob")
				e.Users = append(e.Users, InboundUserEntry{Name: "carol", Credential: Credential{UUID: "0b3f6e8c-0000-4000-8000-000000000000"}})
				return e
			}(),
		},
		nil, nil, nil,
	)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if len(cfg.Inbounds) != 2 {
		t.Fatalf("应有 2 条入站, got %d", len(cfg.Inbounds))
	}
	if cfg.Experimental == nil || cfg.Experimental.V2RayAPI == nil || cfg.Experimental.V2RayAPI.Stats == nil {
		t.Fatalf("统计服务配置缺失: %+v", cfg.Experimental)
	}
	stats := cfg.Experimental.V2RayAPI.Stats
	if !stats.Enabled {
		t.Error("统计服务应启用")
	}
	if len(stats.Inbounds) != 2 || stats.Inbounds[0] != "vless-a" || stats.Inbounds[1] != "vless-b" {
		t.Errorf("统计入站列表不符: %v", stats.Inbounds)
	}
	wantUsers := []string{"alice", "bob", "carol"}
	if len(stats.Users) != len(wantUsers) {
		t.Fatalf("统计用户列表 = %v, want %v", stats.Users, wantUsers)
	}
	for i, want := range wantUsers {
		if stats.Users[i] != want {
			t.Errorf("统计用户第 %d 项 = %q, want %q", i, stats.Users[i], want)
		}
	}
	// 统计服务只监听回环
	if cfg.Experimental.V2RayAPI.Listen != StatsListen() {
		t.Errorf("统计服务监听地址 = %q, want %q", cfg.Experimental.V2RayAPI.Listen, StatsListen())
	}
}

// TestBuildConfigNoRouteWithoutRules 无规则且 DNS 关闭时不生成 route 段。
func TestBuildConfigNoRouteWithoutRules(t *testing.T) {
	cfg, err := BuildConfig(nil, nil, nil, &DNSConfig{Enabled: false})
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if cfg.Route != nil {
		t.Errorf("无规则且 DNS 关闭时不应生成 route 段: %+v", cfg.Route)
	}
	// direct 兜底出站仍在
	if len(cfg.Outbounds) != 1 || cfg.Outbounds[0]["tag"] != "direct" {
		t.Errorf("应仅剩 direct 兜底出站: %v", cfg.Outbounds)
	}

	// 空 Routing（无规则/无组/无 final）同样不生成 route
	cfg, err = BuildConfig(nil, nil, &Routing{}, nil)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if cfg.Route != nil {
		t.Errorf("空 Routing 不应生成 route 段: %+v", cfg.Route)
	}
}

// mustBuildBox 离线调用 sing-box 1.14.4 box.New 做完整构建期校验（不启动、不监听端口、不下载远程规则集），
// 可覆盖 missing domain resolver、route.rules 合法性与 default_domain_resolver 引用校验。
// 清空 Experimental（含 V2RayAPI）保证无 with_v2ray_api 标签的 `go test ./...` 也能跑通 DNS/路由/出站校验。
func mustBuildBox(t *testing.T, cfg Config) {
	t.Helper()
	cfg.Experimental = nil
	inst, err := New(t.TempDir()).build(cfg)
	if err != nil {
		t.Fatalf("sing-box 内核构建校验失败: %v", err)
	}
	_ = inst.Close()
}

// TestBuildConfigDefaultDomainResolver 启用 DNS 时 route.default_domain_resolver 始终选直连解析器，
// 域名型 DNS 补 domain_resolver，并按需对直连流量插入 action: resolve 使 dns.rules / dns.final 生效。
func TestBuildConfigDefaultDomainResolver(t *testing.T) {
	// 默认「国内外分流」：default_domain_resolver 选直连 ali（非 final cf-doh），无自定义出站时末尾补 resolve
	dns := DefaultDNSConfig()
	cfg, err := BuildConfig(nil, nil, nil, dns)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if cfg.DNS == nil {
		t.Fatal("启用 DNS 时应生成 dns 段")
	}
	if cfg.Route == nil {
		t.Fatal("启用 DNS 时应生成 route 段（承载 default_domain_resolver）")
	}
	if cfg.Route.DefaultDomainResolver != "ali" {
		t.Errorf("default_domain_resolver = %q, want ali", cfg.Route.DefaultDomainResolver)
	}
	if len(cfg.Route.Rules) != 1 || cfg.Route.Rules[0]["action"] != "resolve" {
		t.Errorf("兜底为 direct 且存在 DNS 分流规则时应追加 action: resolve, got %v", cfg.Route.Rules)
	}
	mustBuildBox(t, cfg)

	// 纯「本地 DNS」预设：无分流规则且 final == directResolver，无需多余 resolve 规则
	localPreset := DNSPresets[0].Config
	localPreset.Enabled = true
	cfgLocal, err := BuildConfig(nil, nil, nil, &localPreset)
	if err != nil {
		t.Fatalf("本地 DNS 聚合失败: %v", err)
	}
	if cfgLocal.Route == nil || cfgLocal.Route.DefaultDomainResolver != "local" {
		t.Errorf("本地 DNS default_domain_resolver 不符: %+v", cfgLocal.Route)
	}
	if len(cfgLocal.Route.Rules) != 0 {
		t.Errorf("无分流规则且 final 与直连解析器相同时不应插入 resolve: %v", cfgLocal.Route.Rules)
	}
	mustBuildBox(t, cfgLocal)

	// dns.Rules 仅含无条件空规则（被 rulesJSON 跳过）且 final == directResolver 时同样不应误插 resolve
	emptyRuleDNS := &DNSConfig{
		Enabled: true,
		Servers: []DNSServer{{Tag: "local", Type: DNSTypeLocal}},
		Rules:   []DNSRule{{Server: "local"}},
		Final:   "local",
	}
	cfgEmptyRule, err := BuildConfig(nil, nil, nil, emptyRuleDNS)
	if err != nil {
		t.Fatalf("空条件 DNS 规则聚合失败: %v", err)
	}
	if len(cfgEmptyRule.Route.Rules) != 0 {
		t.Errorf("无有效 DNS 规则且 final == directResolver 时不应插入 resolve: %v", cfgEmptyRule.Route.Rules)
	}
	mustBuildBox(t, cfgEmptyRule)

	// 「全部 DoH」预设：自动合成 dns-local 作为 default_domain_resolver，同时末尾补 resolve 让 direct 流量仍走 cf-doh
	remoteDoH := DNSPresets[2].Config
	remoteDoH.Enabled = true
	cfgDoH, err := BuildConfig(nil, nil, nil, &remoteDoH)
	if err != nil {
		t.Fatalf("全部 DoH 聚合失败: %v", err)
	}
	if cfgDoH.Route == nil || cfgDoH.Route.DefaultDomainResolver != "dns-local" {
		t.Errorf("全部 DoH 应合成 dns-local 作 default_domain_resolver: %+v", cfgDoH.Route)
	}
	if len(cfgDoH.Route.Rules) != 1 || cfgDoH.Route.Rules[0]["action"] != "resolve" {
		t.Errorf("全部 DoH 下 direct 兜底应补 action: resolve 让请求走 cf-doh: %v", cfgDoH.Route.Rules)
	}
	mustBuildBox(t, cfgDoH)

	// DNS 关闭时不写 default_domain_resolver 也不插 resolve
	cfg, err = BuildConfig(nil, nil, nil, &DNSConfig{Enabled: false, Servers: dns.Servers})
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if cfg.DNS != nil {
		t.Errorf("DNS 关闭时不应生成 dns 段: %v", cfg.DNS)
	}
	if cfg.Route != nil && cfg.Route.DefaultDomainResolver != "" {
		t.Errorf("DNS 关闭时不应设置 default_domain_resolver: %+v", cfg.Route)
	}
}

// TestBuildConfigServerDNSDomainResolverAndDetour 验证服务端域名型 DNS 与带代理 detour 的 final DNS：
// 无 detour 的域名型 DNS 自动补 domain_resolver；带 detour 的域名型 DNS 不写 domain_resolver；
// final 带代理 detour 时 default_domain_resolver 仍选直连解析器，避免解析代理出站域名死锁。
func TestBuildConfigServerDNSDomainResolverAndDetour(t *testing.T) {
	dns := &DNSConfig{
		Enabled:  true,
		Strategy: StrategyPreferIPv4,
		Servers: []DNSServer{
			{Tag: "google-doh", Type: DNSTypeHTTPS, Server: "dns.google", ServerPort: 443, Path: "/dns-query"},
			{Tag: "proxy-doh", Type: DNSTypeHTTPS, Server: "cloudflare-dns.com", ServerPort: 443, Path: "/dns-query", Detour: "hk"},
		},
		Rules: []DNSRule{{DomainSuffix: "cn", Server: "google-doh"}},
		Final: "proxy-doh",
	}
	outbounds := []OutboundEntry{
		{Tag: "hk", Type: "socks", Config: `{"server":"hk.example.com","server_port":1080}`},
	}
	routing := &Routing{
		Rules: []RuleEntry{
			{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "ad.com", Outbound: OutboundBlock},
			{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "cn", Outbound: "direct"},
			{MatchType: MatchIP, MatchMethod: MethodCIDR, Value: "10.0.0.0/8", Outbound: "direct"},
			{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "openai.com", Outbound: "hk"},
		},
		Final: "hk",
	}
	cfg, err := BuildConfig(nil, outbounds, routing, dns)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if cfg.Route == nil || cfg.Route.DefaultDomainResolver != "dns-local" {
		t.Fatalf("final 带 detour 且无本地直连 DNS 时应合成 dns-local, got %+v", cfg.Route)
	}
	servers, _ := cfg.DNS["servers"].([]map[string]any)
	if len(servers) != 3 {
		t.Fatalf("应包含 2 个配置服务器 + 1 个合成 dns-local, got %v", servers)
	}
	if servers[0]["domain_resolver"] != "dns-local" {
		t.Errorf("无 detour 域名型 DNS google-doh 应补 domain_resolver=dns-local, got %v", servers[0])
	}
	if _, hasDR := servers[1]["domain_resolver"]; hasDR {
		t.Errorf("带 detour 域名型 DNS proxy-doh 不应写本地 domain_resolver, got %v", servers[1])
	}
	if servers[2]["type"] != DNSTypeLocal || servers[2]["tag"] != "dns-local" {
		t.Errorf("末尾应追加合成 local 服务器: %v", servers[2])
	}

	// 路由规则顺序校验：仅在域名型 direct 规则前插入同条件 resolve，不碰 reject / IP / 上游代理规则，且兜底为 hk 时末尾不插 resolve
	if len(cfg.Route.Rules) != 5 {
		t.Fatalf("路由规则数 = %d, want 5: %v", len(cfg.Route.Rules), cfg.Route.Rules)
	}
	if cfg.Route.Rules[0]["action"] != "reject" {
		t.Errorf("第 0 条应保持 reject: %v", cfg.Route.Rules[0])
	}
	if cfg.Route.Rules[1]["action"] != "resolve" || len(cfg.Route.Rules[1]["domain_suffix"].([]string)) != 1 {
		t.Errorf("第 1 条应为 cn 的前置 resolve 规则: %v", cfg.Route.Rules[1])
	}
	if _, hasOut := cfg.Route.Rules[1]["outbound"]; hasOut {
		t.Errorf("resolve 规则不应带 outbound 字段: %v", cfg.Route.Rules[1])
	}
	if cfg.Route.Rules[2]["outbound"] != "direct" {
		t.Errorf("第 2 条应紧接 cn -> direct: %v", cfg.Route.Rules[2])
	}
	if cfg.Route.Rules[3]["outbound"] != "direct" || cfg.Route.Rules[3]["ip_cidr"] == nil {
		t.Errorf("第 3 条应保持 IP 规则不插前置 resolve: %v", cfg.Route.Rules[3])
	}
	if cfg.Route.Rules[4]["outbound"] != "hk" {
		t.Errorf("第 4 条应保持上游代理规则且末尾无全局 resolve: %v", cfg.Route.Rules[4])
	}

	// 经真实 sing-box 1.14.4 box.New 校验通过
	mustBuildBox(t, cfg)

	// 反向验证：若去掉 google-doh 的 domain_resolver，box.New 确实会报 missing domain resolver
	delete(servers[0], "domain_resolver")
	cfgNoExp := cfg
	cfgNoExp.Experimental = nil
	inst, buildErr := New(t.TempDir()).build(cfgNoExp)
	if inst != nil {
		_ = inst.Close()
	}
	if buildErr == nil || !strings.Contains(buildErr.Error(), "missing domain resolver") {
		t.Errorf("缺少 domain_resolver 时 box.New 应报 missing domain resolver, got %v", buildErr)
	}
}

// TestBuildConfigServerDNSResolveSkipsIPRuleSet 验证直连规则为 domain 规则集时前置 resolve，
// ipcidr 规则集（如 geoip-cn）不插前置 resolve；自定义非 "direct" tag 的 direct 出站同样生效。
func TestBuildConfigServerDNSResolveSkipsIPRuleSet(t *testing.T) {
	cnDomain := &RuleSetSource{Tag: GeoCNTag, URL: "https://example.com/cn.srs", MihomoBehavior: "domain"}
	cnIP := &RuleSetSource{Tag: GeoIPCNTag, URL: "https://example.com/ip.srs", MihomoBehavior: "ipcidr"}
	cfg, err := BuildConfig(
		nil,
		[]OutboundEntry{
			{Tag: "hk", Type: "socks", Config: `{"server":"1.2.3.4","server_port":1080}`},
			{Tag: "my-direct", Type: "direct", Config: `{}`},
		},
		&Routing{
			Rules: []RuleEntry{
				{MatchType: MatchRuleSet, RuleSet: cnDomain, Outbound: "direct"},
				{MatchType: MatchRuleSet, RuleSet: cnIP, Outbound: "direct"},
				{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "example.cn", Outbound: "my-direct"},
			},
			Final: "my-direct",
		},
		DefaultDNSConfig(),
	)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	// geosite-cn(resolve+direct) + geoip-cn(direct) + example.cn(resolve+my-direct) + 末尾兜底 resolve = 6 条
	if len(cfg.Route.Rules) != 6 {
		t.Fatalf("路由规则数 = %d, want 6: %v", len(cfg.Route.Rules), cfg.Route.Rules)
	}
	if cfg.Route.Rules[0]["action"] != "resolve" || cfg.Route.Rules[1]["outbound"] != "direct" {
		t.Errorf("geosite-cn 应生成 resolve + direct 对: %v", cfg.Route.Rules[:2])
	}
	if cfg.Route.Rules[2]["outbound"] != "direct" {
		t.Errorf("geoip-cn 应保持单条 direct 规则: %v", cfg.Route.Rules[2])
	}
	if cfg.Route.Rules[3]["action"] != "resolve" || cfg.Route.Rules[4]["outbound"] != "my-direct" {
		t.Errorf("自定义 direct 出站规则应生成 resolve + my-direct 对: %v", cfg.Route.Rules[3:5])
	}
	if cfg.Route.Rules[5]["action"] != "resolve" {
		t.Errorf("兜底为自定义 direct 出站时末尾应追加全局 resolve: %v", cfg.Route.Rules[5])
	}
	mustBuildBox(t, cfg)
}

// TestBuildConfigGroupValidation 策略组成员必须存在、不得循环引用、不得与出站同名。
func TestBuildConfigGroupValidation(t *testing.T) {
	// 成员不存在
	_, err := BuildConfig(nil, nil, &Routing{
		Groups: []GroupEntry{{Name: "proxy", Mode: GroupModeAuto, Members: []string{"missing"}}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Errorf("成员不存在应报错: %v", err)
	}

	// 循环引用
	_, err = BuildConfig(nil, nil, &Routing{
		Groups: []GroupEntry{
			{Name: "g1", Mode: GroupModeAuto, Members: []string{"g2"}},
			{Name: "g2", Mode: GroupModeAuto, Members: []string{"g1"}},
		},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "循环") {
		t.Errorf("策略组循环引用应报错: %v", err)
	}

	// 自引用
	_, err = BuildConfig(nil, nil, &Routing{
		Groups: []GroupEntry{{Name: "g1", Mode: GroupModeAuto, Members: []string{"g1"}}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "自身") {
		t.Errorf("策略组自引用应报错: %v", err)
	}

	// 与出站同名
	_, err = BuildConfig(nil, []OutboundEntry{
		{Tag: "hk", Type: "socks", Config: `{"server":"127.0.0.1","server_port":1080}`},
	}, &Routing{
		Groups: []GroupEntry{{Name: "hk", Mode: GroupModeAuto, Members: []string{"direct"}}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "同名") {
		t.Errorf("策略组与出站同名应报错: %v", err)
	}

	// 规则出站不存在
	_, err = BuildConfig(nil, nil, &Routing{
		Rules: []RuleEntry{{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "a.com", Outbound: "nope"}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "出站") {
		t.Errorf("规则出站不存在应报错: %v", err)
	}

	// 兜底出站不存在
	_, err = BuildConfig(nil, nil, &Routing{Final: "nope"}, nil)
	if err == nil || !strings.Contains(err.Error(), "兜底") {
		t.Errorf("兜底出站不存在应报错: %v", err)
	}

	// 合法：组成员引用策略组与 direct、规则引用 block
	cfg, err := BuildConfig(nil, []OutboundEntry{
		{Tag: "hk", Type: "socks", Config: `{"server":"127.0.0.1","server_port":1080}`},
	}, &Routing{
		Groups: []GroupEntry{
			{Name: "proxy", Mode: GroupModeAuto, Members: []string{"hk"}},
			{Name: "outer", Mode: GroupModeFixed, Members: []string{"proxy", "direct"}},
		},
		Rules: []RuleEntry{{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "ad.com", Outbound: OutboundBlock}},
		Final: "outer",
	}, nil)
	if err != nil {
		t.Fatalf("合法路由不应报错: %v", err)
	}
	if cfg.Route == nil || cfg.Route.Final != "outer" {
		t.Errorf("兜底出站应为 outer: %+v", cfg.Route)
	}
	tags := map[string]bool{}
	for _, ob := range cfg.Outbounds {
		tags[ob["tag"].(string)] = true
	}
	for _, want := range []string{"hk", "proxy", "outer", "direct"} {
		if !tags[want] {
			t.Errorf("出站缺少 %s: %v", want, tags)
		}
	}
}

// TestBuildConfigDirectNotDuplicated 已有 direct 出站时不再补兜底。
func TestBuildConfigDirectNotDuplicated(t *testing.T) {
	cfg, err := BuildConfig(nil, []OutboundEntry{{Tag: "direct", Type: "direct", Config: "{}"}}, nil, nil)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	if len(cfg.Outbounds) != 1 || cfg.Outbounds[0]["tag"] != "direct" {
		t.Errorf("已有 direct 时不应重复兜底: %v", cfg.Outbounds)
	}
}

// TestBuildConfigInboundError 入站生成失败时整体报错（不产生半成品配置）。
func TestBuildConfigInboundError(t *testing.T) {
	// 无启用用户
	_, err := BuildConfig([]InboundEntry{
		{Tag: "empty", Protocol: ProtoVLESS, Port: 10001, Config: "{}"},
	}, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "用户") {
		t.Errorf("无用户的入站应报错: %v", err)
	}

	// 非法连接层配置
	_, err = BuildConfig([]InboundEntry{
		{Tag: "bad", Protocol: ProtoVLESS, Port: 10002, Config: "{not-json"},
	}, nil, nil, nil)
	if err == nil {
		t.Error("非法入站配置应报错")
	}

	// 非法出站配置
	_, err = BuildConfig(nil, []OutboundEntry{{Tag: "bad", Type: "socks", Config: "{not-json"}}, nil, nil)
	if err == nil {
		t.Error("非法出站配置应报错")
	}
}

// TestBuildConfigJSONRoundTrip 聚合结果必须是可序列化的合法 JSON。
func TestBuildConfigJSONRoundTrip(t *testing.T) {
	cfg, err := BuildConfig(
		[]InboundEntry{mustInboundEntry(t, "hy2-in", ProtoHysteria2, 8443, "alice")},
		nil,
		&Routing{Final: "direct"},
		DefaultDNSConfig(),
	)
	if err != nil {
		t.Fatalf("聚合配置失败: %v", err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("聚合配置不是合法 JSON: %v", err)
	}
	for _, want := range []string{`"inbounds"`, `"hy2-in"`, `"experimental"`, `"v2ray_api"`, `"dns"`, `"route"`, `"default_domain_resolver"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("聚合配置缺少 %s: %s", want, raw)
		}
	}
}
