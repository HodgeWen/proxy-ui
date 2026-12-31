package singbox

import (
	"encoding/json"
	"errors"
	"testing"
)

// TestDNSValidate DNS 配置校验：启用时各类非法配置必须被拒绝。
func TestDNSValidate(t *testing.T) {
	valid := func() *DNSConfig {
		return &DNSConfig{
			Enabled:  true,
			Strategy: StrategyPreferIPv4,
			Servers: []DNSServer{
				{Tag: "ali", Type: DNSTypeUDP, Server: "223.5.5.5", ServerPort: 53},
				{Tag: "cf-doh", Type: DNSTypeHTTPS, Server: "1.1.1.1", ServerPort: 443, Path: "/dns-query"},
			},
			Rules: []DNSRule{{DomainSuffix: "cn", Server: "ali"}},
			Final: "cf-doh",
		}
	}
	if err := valid().Validate(); err != nil {
		t.Fatalf("合法配置不应报错: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*DNSConfig)
	}{
		{"启用但无服务器", func(d *DNSConfig) { d.Servers = nil }},
		{"服务器 tag 重复", func(d *DNSConfig) { d.Servers[1].Tag = d.Servers[0].Tag }},
		{"服务器 tag 为空", func(d *DNSConfig) { d.Servers[0].Tag = "" }},
		{"服务器类型不支持", func(d *DNSConfig) { d.Servers[0].Type = "quic" }},
		{"服务器缺地址", func(d *DNSConfig) { d.Servers[0].Server = "" }},
		{"默认服务器不存在", func(d *DNSConfig) { d.Final = "nope" }},
		{"规则引用服务器不存在", func(d *DNSConfig) { d.Rules[0].Server = "nope" }},
		{"解析策略不支持", func(d *DNSConfig) { d.Strategy = "prefer_ipv7" }},
		{"服务器端口超范围", func(d *DNSConfig) { d.Servers[0].ServerPort = 70000 }},
		{"服务器端口为负", func(d *DNSConfig) { d.Servers[0].ServerPort = -1 }},
		{"DoH 路径不以斜杠开头", func(d *DNSConfig) { d.Servers[1].Path = "dns-query" }},
		{"规则缺少匹配条件", func(d *DNSConfig) { d.Rules[0].DomainSuffix = " , " }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid()
			tt.mutate(cfg)
			if err := cfg.Validate(); err == nil {
				t.Errorf("应校验失败: %+v", cfg)
			}
		})
	}

	// local 类型允许不填地址
	localOnly := &DNSConfig{Enabled: true, Servers: []DNSServer{{Tag: "local", Type: DNSTypeLocal}}, Final: "local"}
	if err := localOnly.Validate(); err != nil {
		t.Errorf("local 类型不应要求地址: %v", err)
	}

	// 未启用 / nil 时不做校验
	if err := (&DNSConfig{Enabled: false}).Validate(); err != nil {
		t.Errorf("未启用时不应校验: %v", err)
	}
	var nilCfg *DNSConfig
	if err := nilCfg.Validate(); err != nil {
		t.Errorf("nil 配置不应报错: %v", err)
	}

	// 校验错误应带字段定位
	d := valid()
	d.Final = "nope"
	err := d.Validate()
	if err == nil {
		t.Fatal("应校验失败")
	}
	fieldErr, ok := errors.AsType[*FieldError](err)
	if !ok || fieldErr.Field == "" {
		t.Errorf("校验错误应带字段定位: %v", err)
	}
}

// TestDNSJSON 渲染后的内核 dns 段形状。
func TestDNSJSON(t *testing.T) {
	cfg := &DNSConfig{
		Enabled:  true,
		Strategy: StrategyPreferIPv6,
		Servers: []DNSServer{
			{Tag: "local", Type: DNSTypeLocal},
			{Tag: "ali", Type: DNSTypeUDP, Server: "223.5.5.5", ServerPort: 53},
			{Tag: "cf-doh", Type: DNSTypeHTTPS, Server: "1.1.1.1", ServerPort: 443, Path: "/dns-query", Detour: "proxy"},
		},
		Rules: []DNSRule{
			{Domain: "a.com,b.com", DomainSuffix: "cn", DomainKeyword: "ads", Server: "ali"},
			{Server: "local"}, // 无任何匹配条件，应被跳过
		},
		Final: "cf-doh",
	}
	dns := cfg.JSON(nil)
	if dns == nil {
		t.Fatal("启用时 JSON 不应为 nil")
	}
	if dns["strategy"] != StrategyPreferIPv6 {
		t.Errorf("strategy = %v, want %s", dns["strategy"], StrategyPreferIPv6)
	}
	if dns["final"] != "cf-doh" {
		t.Errorf("final = %v, want cf-doh", dns["final"])
	}
	servers, ok := dns["servers"].([]map[string]any)
	if !ok || len(servers) != 3 {
		t.Fatalf("servers 应有 3 项: %v", dns["servers"])
	}
	// local 类型只输出 type/tag
	if servers[0]["type"] != DNSTypeLocal || servers[0]["tag"] != "local" {
		t.Errorf("local 服务器字段不符: %v", servers[0])
	}
	if _, ok := servers[0]["server"]; ok {
		t.Errorf("local 服务器不应带 server 字段: %v", servers[0])
	}
	// UDP 带地址与端口
	if servers[1]["server"] != "223.5.5.5" || servers[1]["server_port"] != 53 {
		t.Errorf("UDP 服务器字段不符: %v", servers[1])
	}
	if _, ok := servers[1]["path"]; ok {
		t.Errorf("非 DoH 服务器不应带 path: %v", servers[1])
	}
	// DoH 带 path 与 detour
	if servers[2]["path"] != "/dns-query" || servers[2]["detour"] != "proxy" {
		t.Errorf("DoH 服务器字段不符: %v", servers[2])
	}

	rules, ok := dns["rules"].([]map[string]any)
	if !ok || len(rules) != 1 {
		t.Fatalf("rules 应有 1 条（空条件跳过）: %v", dns["rules"])
	}
	rule := rules[0]
	if rule["action"] != "route" || rule["server"] != "ali" {
		t.Errorf("DNS 规则动作不符: %v", rule)
	}
	if a, _ := rule["domain"].([]string); len(a) != 2 || a[0] != "a.com" {
		t.Errorf("DNS 规则 domain 不符: %v", rule["domain"])
	}
	if a, _ := rule["domain_suffix"].([]string); len(a) != 1 || a[0] != "cn" {
		t.Errorf("DNS 规则 domain_suffix 不符: %v", rule["domain_suffix"])
	}
	if a, _ := rule["domain_keyword"].([]string); len(a) != 1 || a[0] != "ads" {
		t.Errorf("DNS 规则 domain_keyword 不符: %v", rule["domain_keyword"])
	}

	// 显式 detour=direct 时渲染 JSON 省略 detour（sing-box 1.11+ 禁止指向空 direct 出站）
	directDoH := DNSServer{Tag: "ali-doh", Type: DNSTypeHTTPS, Server: "dns.alidns.com", ServerPort: 443, Path: "/dns-query", Detour: "direct"}.json()
	if _, hasDetour := directDoH["detour"]; hasDetour {
		t.Errorf("detour=direct 不应输出到 sing-box JSON: %v", directDoH)
	}

	// 未启用 / nil / 无服务器 → nil
	for _, tc := range []*DNSConfig{
		nil,
		{Enabled: false, Servers: cfg.Servers},
		{Enabled: true},
	} {
		if got := tc.JSON(nil); got != nil {
			t.Errorf("未启用或无服务器时 JSON 应为 nil: %+v → %v", tc, got)
		}
	}
}

// TestDNSDirectResolver 直连默认解析器选取规则：优先无 detour 的 local 或纯 IP UDP/TCP，
// 否则合成不冲突的 dns-local。
func TestDNSDirectResolver(t *testing.T) {
	tests := []struct {
		name          string
		cfg           *DNSConfig
		wantTag       string
		wantSynthetic bool
	}{
		{name: "nil 配置", cfg: nil},
		{name: "未启用", cfg: &DNSConfig{Enabled: false, Servers: []DNSServer{{Tag: "ali", Type: DNSTypeUDP, Server: "223.5.5.5"}}}},
		{name: "无服务器", cfg: &DNSConfig{Enabled: true}},
		{
			name:    "国内外分流选纯 IP UDP 而非 final DoH",
			cfg:     DefaultDNSConfig(),
			wantTag: "ali",
		},
		{
			name: "跳过带 detour 的服务器",
			cfg: &DNSConfig{
				Enabled: true,
				Servers: []DNSServer{
					{Tag: "proxy-udp", Type: DNSTypeUDP, Server: "8.8.8.8", Detour: "hk"},
					{Tag: "local-dns", Type: DNSTypeLocal},
				},
				Final: "proxy-udp",
			},
			wantTag: "local-dns",
		},
		{
			name: "纯 DoH 合成 dns-local",
			cfg: &DNSConfig{
				Enabled: true,
				Servers: []DNSServer{{Tag: "cf-doh", Type: DNSTypeHTTPS, Server: "1.1.1.1"}},
				Final:   "cf-doh",
			},
			wantTag:       "dns-local",
			wantSynthetic: true,
		},
		{
			name: "域名型 UDP 不自选为直连解析器",
			cfg: &DNSConfig{
				Enabled: true,
				Servers: []DNSServer{{Tag: "dns-local", Type: DNSTypeUDP, Server: "dns.alidns.com"}},
				Final:   "dns-local",
			},
			wantTag:       "dns-local-fallback",
			wantSynthetic: true,
		},
		{
			name: "纯 IPv6 字面量 TCP 可作为直连解析器",
			cfg: &DNSConfig{
				Enabled: true,
				Servers: []DNSServer{{Tag: "v6-tcp", Type: DNSTypeTCP, Server: "[2400:3200::1]"}},
			},
			wantTag: "v6-tcp",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotTag, gotSynth := tt.cfg.DirectResolver()
			if gotTag != tt.wantTag || gotSynth != tt.wantSynthetic {
				t.Errorf("DirectResolver() = (%q, %v), want (%q, %v)", gotTag, gotSynth, tt.wantTag, tt.wantSynthetic)
			}
		})
	}
}

// TestDefaultDNSConfig 默认 DNS 配置可用且与预设一致。
func TestDefaultDNSConfig(t *testing.T) {
	cfg := DefaultDNSConfig()
	if cfg == nil || !cfg.Enabled {
		t.Fatal("默认 DNS 配置应启用")
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("默认 DNS 配置应通过校验: %v", err)
	}
	if tag, synth := cfg.DirectResolver(); tag != "ali" || synth {
		t.Errorf("默认 DNS 配置直连解析器 = (%q, %v), want (ali, false)", tag, synth)
	}
	if cfg.JSON(nil) == nil {
		t.Error("默认 DNS 配置应能渲染 dns 段")
	}
	// 修改返回配置的切片元素不应污染全局预设
	origDetour := DNSPresets[1].Config.Servers[0].Detour
	cfg.Servers[0].Detour = "mutated"
	if DNSPresets[1].Config.Servers[0].Detour != origDetour {
		t.Errorf("DefaultDNSConfig 返回值不应与全局预设共享底层切片")
	}
}

// TestDNSNormalize 规范化去除首尾空白并清理不适用字段。
func TestDNSNormalize(t *testing.T) {
	cfg := DNSConfig{
		Enabled:  true,
		Strategy: " prefer_ipv4 ",
		Final:    " doh ",
		Servers: []DNSServer{
			{Tag: " local ", Type: DNSTypeLocal, Server: "1.1.1.1", ServerPort: 53, Path: "/x"},
			{Tag: " udp ", Type: DNSTypeUDP, Server: " 223.5.5.5 ", Path: "/ignored", Detour: " direct "},
			{Tag: " doh ", Type: DNSTypeHTTPS, Server: " 1.1.1.1 ", Path: " /dns-query ", Detour: " proxy "},
		},
		Rules: []DNSRule{{DomainSuffix: " cn ", Server: " udp "}},
	}
	cfg.Normalize()
	if cfg.Strategy != StrategyPreferIPv4 || cfg.Final != "doh" {
		t.Errorf("Strategy/Final 未规范化: %+v", cfg)
	}
	if cfg.Servers[0].Tag != "local" || cfg.Servers[0].Server != "" || cfg.Servers[0].ServerPort != 0 || cfg.Servers[0].Path != "" {
		t.Errorf("local 不适用字段应清空: %+v", cfg.Servers[0])
	}
	if cfg.Servers[1].Path != "" || cfg.Servers[1].Server != "223.5.5.5" || cfg.Servers[1].Detour != "direct" {
		t.Errorf("UDP 字段未规范化: %+v", cfg.Servers[1])
	}
	if cfg.Servers[2].Path != "/dns-query" || cfg.Servers[2].Detour != "proxy" {
		t.Errorf("DoH 字段未规范化: %+v", cfg.Servers[2])
	}
	if cfg.Rules[0].DomainSuffix != "cn" || cfg.Rules[0].Server != "udp" {
		t.Errorf("规则字段未规范化: %+v", cfg.Rules[0])
	}
}

// TestDNSPresets 全部预设都应通过校验，ID 不重复。
func TestDNSPresets(t *testing.T) {
	if len(DNSPresets) == 0 {
		t.Fatal("DNS 预设列表不应为空")
	}
	ids := map[string]bool{}
	for _, p := range DNSPresets {
		if p.ID == "" || p.Name == "" || p.Description == "" {
			t.Errorf("预设定义不完整: %+v", p)
		}
		if ids[p.ID] {
			t.Errorf("预设 ID 重复: %s", p.ID)
		}
		ids[p.ID] = true
		cfg := p.Config
		cfg.Enabled = true
		if err := cfg.Validate(); err != nil {
			t.Errorf("预设 %s 校验失败: %v", p.ID, err)
		}
		if len(cfg.Servers) == 0 {
			t.Errorf("预设 %s 缺少 DNS 服务器", p.ID)
		}
	}
	for _, want := range []string{DNSPresetDirect, DNSPresetAntiPoll, DNSPresetRemoteDoH, DNSPresetDualStackIPv6} {
		if !ids[want] {
			t.Errorf("缺少内置预设 %s", want)
		}
	}
	v6Preset := DNSPresets[len(DNSPresets)-1]
	if v6Preset.ID != DNSPresetDualStackIPv6 || v6Preset.Config.Strategy != StrategyPreferIPv6 {
		t.Errorf("双栈 IPv6 优先预设应位于末尾且策略为 prefer_ipv6: %+v", v6Preset)
	}
	v6Cfg := v6Preset.Config
	v6Cfg.Enabled = true
	if rendered := v6Cfg.JSON(nil); rendered == nil || rendered["strategy"] != StrategyPreferIPv6 {
		t.Errorf("双栈 IPv6 优先预设 JSON 渲染不符: %v", rendered)
	}
	// 国内外分流与双栈 IPv6 优先预设须同时包含阿里与腾讯的纯 IP UDP 与国内 DoH
	for _, pid := range []string{DNSPresetAntiPoll, DNSPresetDualStackIPv6} {
		var servers []string
		for _, p := range DNSPresets {
			if p.ID == pid {
				for _, s := range p.Config.Servers {
					servers = append(servers, s.Server)
				}
			}
		}
		for _, wantHost := range []string{"223.5.5.5", "223.6.6.6", "119.29.29.29", "1.12.12.12"} {
			if !contains(servers, wantHost) {
				t.Errorf("预设 %s 缺少国内 DNS %s: %v", pid, wantHost, servers)
			}
		}
	}
	// 含远程 DoH 的预设须同时包含 Cloudflare 与 Google 双源，避免单点故障
	for _, pid := range []string{DNSPresetAntiPoll, DNSPresetRemoteDoH, DNSPresetDualStackIPv6} {
		var servers []string
		for _, p := range DNSPresets {
			if p.ID == pid {
				for _, s := range p.Config.Servers {
					servers = append(servers, s.Server)
				}
			}
		}
		for _, wantIP := range []string{"1.1.1.1", "8.8.8.8"} {
			if !contains(servers, wantIP) {
				t.Errorf("预设 %s 缺少远程 DoH %s: %v", pid, wantIP, servers)
			}
		}
	}
}

// TestDNSJSONMarshal 渲染结果可序列化（含中文值不破坏 JSON）。
func TestDNSJSONMarshal(t *testing.T) {
	raw, err := json.Marshal(DefaultDNSConfig())
	if err != nil {
		t.Fatalf("序列化 DNS 配置失败: %v", err)
	}
	var back DNSConfig
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("反序列化 DNS 配置失败: %v", err)
	}
	if len(back.Servers) != len(DefaultDNSConfig().Servers) {
		t.Errorf("DNS 服务器数量往返不一致: %d", len(back.Servers))
	}
}
