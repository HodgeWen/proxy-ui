package subscription

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"proxy-ui/internal/singbox"
)

// clashConfigDoc 反序列化后的 clash 配置（断言用）。
type clashConfigDoc struct {
	IPv6          bool `yaml:"ipv6"`
	UnifiedDelay  bool `yaml:"unified-delay"`
	TCPConcurrent bool `yaml:"tcp-concurrent"`
	Profile       *struct {
		StoreSelected bool `yaml:"store-selected"`
		StoreFakeIP   bool `yaml:"store-fake-ip"`
	} `yaml:"profile"`
	Sniffer *struct {
		Enable              bool `yaml:"enable"`
		ForceDNSMapping     bool `yaml:"force-dns-mapping"`
		ParsePureIP         bool `yaml:"parse-pure-ip"`
		OverrideDestination bool `yaml:"override-destination"`
		Sniff               map[string]struct {
			Ports               []any `yaml:"ports"`
			OverrideDestination bool  `yaml:"override-destination"`
		} `yaml:"sniff"`
		SkipDomain []string `yaml:"skip-domain"`
	} `yaml:"sniffer"`
	Proxies       []map[string]any `yaml:"proxies"`
	ProxyGroups   []map[string]any `yaml:"proxy-groups"`
	RuleProviders map[string]struct {
		Type     string `yaml:"type"`
		Behavior string `yaml:"behavior"`
		Format   string `yaml:"format"`
		URL      string `yaml:"url"`
		Path     string `yaml:"path"`
		Interval int    `yaml:"interval"`
		Proxy    string `yaml:"proxy"`
	} `yaml:"rule-providers"`
	Rules []string `yaml:"rules"`
	DNS   struct {
		Enable         bool     `yaml:"enable"`
		IPv6           bool     `yaml:"ipv6"`
		IPv6Timeout    int      `yaml:"ipv6-timeout"`
		UseSystemHosts *bool    `yaml:"use-system-hosts"`
		CacheAlgorithm string   `yaml:"cache-algorithm"`
		EnhancedMode   string   `yaml:"enhanced-mode"`
		FakeIPRange    string   `yaml:"fake-ip-range"`
		FakeIPRange6   string   `yaml:"fake-ip-range6"`
		FakeIPFilter   []string `yaml:"fake-ip-filter"`
		Nameserver     []string `yaml:"nameserver"`
		Fallback       []string `yaml:"fallback"`
		FallbackFilter *struct {
			GeoIP     bool     `yaml:"geoip"`
			GeoIPCode string   `yaml:"geoip-code"`
			IPCIDR    []string `yaml:"ipcidr"`
			Domain    []string `yaml:"domain"`
		} `yaml:"fallback-filter"`
		DefaultNS     []string            `yaml:"default-nameserver"`
		ProxyServerNS []string            `yaml:"proxy-server-nameserver"`
		DirectNS      []string            `yaml:"direct-nameserver"`
		NameserverPol map[string][]string `yaml:"nameserver-policy"`
	} `yaml:"dns"`
}

// parseClash 把渲染结果解析为断言用结构。
func parseClash(t *testing.T, raw []byte) clashConfigDoc {
	t.Helper()
	var doc clashConfigDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("clash 配置应为合法 YAML: %v\n%s", err, raw)
	}
	return doc
}

// findProxy 按 name 取 proxy。
func findProxy(t *testing.T, doc clashConfigDoc, name string) map[string]any {
	t.Helper()
	for _, p := range doc.Proxies {
		if p["name"] == name {
			return p
		}
	}
	t.Fatalf("proxy %s 不存在: %v", name, doc.Proxies)
	return nil
}

// intOf 把 YAML 解析出的数值（int/uint64/float64）统一转 int，便于断言。
func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case uint64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}

// TestRenderClashStructure clash 配置整体结构：proxies/proxy-groups/rules/rule-providers/dns。
func TestRenderClashStructure(t *testing.T) {
	specs := []NodeSpec{
		nodeSpec(t, "n-vless", singbox.ProtoVLESS, 20001),
		nodeSpec(t, "n-hy2", singbox.ProtoHysteria2, 20002),
	}
	adSrc := &singbox.RuleSetSource{
		Tag: singbox.AntiADTag, URL: singbox.AntiADBuiltinURL,
		MihomoURL: singbox.AntiADMihomoURL, MihomoBehavior: "domain",
	}
	cnSrc := &singbox.RuleSetSource{
		Tag: singbox.GeoIPCNTag, URL: "https://example.com/cn.srs",
		MihomoURL: singbox.GeoIPCNMihomoURL, MihomoBehavior: "ipcidr",
	}
	groups := []singbox.GroupEntry{
		{Name: "proxy", Mode: singbox.GroupModeAuto, Members: []string{"n-vless", "n-hy2"}},
		{Name: "manual", Mode: singbox.GroupModeFixed, Members: []string{"n-vless", "direct"}},
	}
	rules := []singbox.RuleEntry{
		{MatchType: singbox.MatchRuleSet, RuleSet: adSrc, Outbound: singbox.OutboundBlock},
		{MatchType: singbox.MatchRuleSet, RuleSet: cnSrc, Outbound: "direct"},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodSuffix, Value: "a.com,b.com", Outbound: "proxy"},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodExact, Value: "exact.com", Outbound: "proxy"},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodKeyword, Value: "ads", Outbound: singbox.OutboundBlock},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodRegex, Value: `.*\.foo\.com`, Outbound: "direct"},
		{MatchType: singbox.MatchIP, MatchMethod: singbox.MethodCIDR, Value: "10.0.0.0/8", Outbound: "direct"},
	}
	d, err := Assemble("example.com", specs, groups, rules, "proxy", singbox.DefaultDNSConfig())
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 配置失败: %v", err)
	}
	doc := parseClash(t, raw)

	// proxies：每个节点一条，服务器/端口就位
	if len(doc.Proxies) != 2 {
		t.Fatalf("应有 2 个 proxy, got %d", len(doc.Proxies))
	}
	vless := findProxy(t, doc, "n-vless")
	if vless["type"] != "vless" || vless["server"] != "example.com" || intOf(vless["port"]) != 20001 {
		t.Errorf("VLESS proxy 基础字段不符: %v", vless)
	}
	if vless["uuid"] == "" || vless["flow"] != "xtls-rprx-vision" {
		t.Errorf("VLESS proxy 凭据/流控不符: %v", vless)
	}
	if vless["tls"] != true || vless["servername"] != "www.microsoft.com" || vless["client-fingerprint"] != "chrome" {
		t.Errorf("VLESS Reality proxy TLS 字段不符: %v", vless)
	}
	reality, _ := vless["reality-opts"].(map[string]any)
	if reality == nil || reality["public-key"] == "" {
		t.Errorf("VLESS Reality proxy 缺少 reality-opts: %v", vless)
	}
	hy2 := findProxy(t, doc, "n-hy2")
	if hy2["type"] != "hysteria2" || hy2["password"] == "" {
		t.Errorf("Hysteria2 proxy 字段不符: %v", hy2)
	}
	if hy2["obfs"] != "salamander" || hy2["obfs-password"] == "" {
		t.Errorf("Hysteria2 proxy 混淆字段不符: %v", hy2)
	}
	if alpn, _ := hy2["alpn"].([]any); len(alpn) != 1 || alpn[0] != "h3" {
		t.Errorf("Hysteria2 proxy ALPN 应含 h3: %v", hy2)
	}

	// unified-delay / tcp-concurrent / profile / sniffer 段
	if !doc.UnifiedDelay || !doc.TCPConcurrent {
		t.Errorf("应输出 unified-delay 与 tcp-concurrent: %v / %v", doc.UnifiedDelay, doc.TCPConcurrent)
	}
	if doc.Profile == nil || !doc.Profile.StoreSelected || !doc.Profile.StoreFakeIP {
		t.Errorf("profile 应启用 store-selected 与 store-fake-ip: %+v", doc.Profile)
	}
	if doc.Sniffer == nil || !doc.Sniffer.Enable || !doc.Sniffer.ForceDNSMapping ||
		!doc.Sniffer.ParsePureIP || doc.Sniffer.OverrideDestination {
		t.Errorf("sniffer 开关字段不符（应关闭 override-destination 避免国内真 IP 二次解析）: %+v", doc.Sniffer)
	}
	if httpSniff, ok := doc.Sniffer.Sniff["HTTP"]; !ok || httpSniff.OverrideDestination || len(httpSniff.Ports) != 2 {
		t.Errorf("sniffer.sniff.HTTP 不符: %+v", doc.Sniffer.Sniff)
	}
	if tlsSniff, ok := doc.Sniffer.Sniff["TLS"]; !ok || len(tlsSniff.Ports) != 2 {
		t.Errorf("sniffer.sniff.TLS 不符: %+v", doc.Sniffer.Sniff)
	}
	if _, hasQUIC := doc.Sniffer.Sniff["QUIC"]; hasQUIC {
		t.Errorf("sniffer 不应嗅探 QUIC 以免干扰国内 HTTP/3 站: %+v", doc.Sniffer.Sniff)
	}
	if !slices.Equal(doc.Sniffer.SkipDomain, []string{"Mijia Cloud", "dlg.io.mi.com", "+.push.apple.com"}) {
		t.Errorf("sniffer.skip-domain = %v", doc.Sniffer.SkipDomain)
	}

	// proxy-groups：auto → url-test（interval=60, lazy=true）、fixed → select
	if len(doc.ProxyGroups) != 2 {
		t.Fatalf("应有 2 个 proxy-group, got %d", len(doc.ProxyGroups))
	}
	if doc.ProxyGroups[0]["name"] != "proxy" || doc.ProxyGroups[0]["type"] != "url-test" {
		t.Errorf("auto 组应映射为 url-test: %v", doc.ProxyGroups[0])
	}
	if intOf(doc.ProxyGroups[0]["interval"]) != 60 || doc.ProxyGroups[0]["lazy"] != true {
		t.Errorf("url-test 组应设置 interval=60 与 lazy=true: %v", doc.ProxyGroups[0])
	}
	if doc.ProxyGroups[1]["type"] != "select" {
		t.Errorf("fixed 组应映射为 select: %v", doc.ProxyGroups[1])
	}
	if _, hasLazy := doc.ProxyGroups[1]["lazy"]; hasLazy {
		t.Errorf("select 组不应写入 lazy: %v", doc.ProxyGroups[1])
	}
	// direct 成员转大写 DIRECT
	members, _ := doc.ProxyGroups[1]["proxies"].([]any)
	if len(members) != 2 || members[1] != "DIRECT" {
		t.Errorf("direct 成员应映射为 DIRECT: %v", doc.ProxyGroups[1]["proxies"])
	}

	// rule-providers：mrs 源 → format mrs，behavior 透传
	if len(doc.RuleProviders) != 2 {
		t.Fatalf("应有 2 个 rule-provider, got %d: %v", len(doc.RuleProviders), doc.RuleProviders)
	}
	antiAD, ok := doc.RuleProviders[singbox.AntiADTag]
	if !ok {
		t.Fatalf("缺少 %s rule-provider: %v", singbox.AntiADTag, doc.RuleProviders)
	}
	if antiAD.Type != "http" || antiAD.Behavior != "domain" || antiAD.Format != "mrs" {
		t.Errorf("anti-ad rule-provider 字段不符: %+v", antiAD)
	}
	if antiAD.Path != "./ruleset/anti-ad.mrs" {
		t.Errorf("anti-ad 缓存路径不符: %q", antiAD.Path)
	}
	geoip, ok := doc.RuleProviders[singbox.GeoIPCNTag]
	if !ok {
		t.Fatalf("缺少 %s rule-provider: %v", singbox.GeoIPCNTag, doc.RuleProviders)
	}
	if geoip.Format != "mrs" || geoip.Behavior != "ipcidr" {
		t.Errorf(".mrs 源应映射为 format mrs + behavior ipcidr: %+v", geoip)
	}
	if geoip.Path != "./ruleset/geoip-cn.mrs" {
		t.Errorf("geoip 缓存路径不符: %q", geoip.Path)
	}
	if antiAD.Interval != 86400 {
		t.Errorf("rule-provider 更新间隔不符: %d", antiAD.Interval)
	}
	if antiAD.Proxy != "proxy" || geoip.Proxy != "proxy" {
		t.Errorf("rule-provider 应经由代理组下载: antiAD=%q geoip=%q", antiAD.Proxy, geoip.Proxy)
	}

	// rules：各匹配方式映射正确（ipcidr 规则集不带 no-resolve，fake-ip 下需解析域名命中），最后补 MATCH
	joined := strings.Join(doc.Rules, "\n")
	if strings.Contains(joined, "RULE-SET,geoip-cn,DIRECT,no-resolve") {
		t.Errorf("ipcidr 规则集不应带 no-resolve:\n%s", joined)
	}
	for _, want := range []string{
		"RULE-SET,anti-ad,REJECT",
		"RULE-SET,geoip-cn,DIRECT",
		"DOMAIN-SUFFIX,a.com,proxy",
		"DOMAIN-SUFFIX,b.com,proxy",
		"DOMAIN,exact.com,proxy",
		"DOMAIN-KEYWORD,ads,REJECT",
		"DOMAIN-REGEX,.*\\.foo\\.com,DIRECT",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("clash 规则缺少 %q:\n%s", want, joined)
		}
	}
	if last := doc.Rules[len(doc.Rules)-1]; last != "MATCH,proxy" {
		t.Errorf("最后一条规则应为 MATCH,proxy, got %q", last)
	}

	// 白名单模式下，默认国内分流预设使用国内 DoH/DoH3 并发池，直连复用默认缓存。
	if !doc.DNS.Enable || doc.DNS.CacheAlgorithm != "arc" || doc.DNS.IPv6Timeout != 100 || doc.DNS.UseSystemHosts == nil || *doc.DNS.UseSystemHosts {
		t.Errorf("dns 基础/缓存/IPv6 超时/use-system-hosts 字段不符: %+v", doc.DNS)
	}
	if doc.DNS.EnhancedMode != "fake-ip" || doc.DNS.FakeIPRange == "" || len(doc.DNS.FakeIPFilter) != len(clashDefaultFakeIPFilter) {
		t.Errorf("应渲染 fake-ip 配置与完整过滤列表: %+v", doc.DNS)
	}
	wantCNNameserver := []string{
		"https://223.5.5.5/dns-query",
		"https://1.12.12.12/dns-query",
		"https://223.6.6.6/dns-query#h3=true",
	}
	if !slices.Equal(doc.DNS.Nameserver, wantCNNameserver) {
		t.Errorf("国内分流时 nameserver 应优先纯 IP 加密 DoH/DoH3 并发池: got %v, want %v", doc.DNS.Nameserver, wantCNNameserver)
	}
	if len(doc.DNS.Fallback) != 0 || doc.DNS.FallbackFilter != nil {
		t.Errorf("白名单模式下不应输出 fallback / fallback-filter: fallback=%v filter=%+v", doc.DNS.Fallback, doc.DNS.FallbackFilter)
	}
	if len(doc.DNS.DefaultNS) != 2 || !slices.Equal(doc.DNS.ProxyServerNS, wantCNNameserver) {
		t.Errorf("引导解析与节点解析不符: %+v", doc.DNS)
	}
	if len(doc.DNS.NameserverPol) == 0 {
		t.Error("dns.nameserver-policy 不应为空（按域名分流）")
	}
	if !slices.Equal(doc.DNS.NameserverPol["+.cn"], wantCNNameserver) {
		t.Errorf("dns.nameserver-policy +.cn 应展开纯 IP 国内加密并发池: %v", doc.DNS.NameserverPol["+.cn"])
	}
	if _, exists := doc.DNS.NameserverPol["rule-set:geosite-cn"]; exists {
		t.Errorf("rule-providers 未包含 geosite-cn 时不应注入 rule-set:geosite-cn: %v", doc.DNS.NameserverPol)
	}
	// 用 YAML AST 校验 dns.nameserver-policy 确实为 MappingNode（非 SequenceNode），防止 mihomo 报 pipeline must contain YAML mapping
	file, err := parser.ParseBytes(raw, 0)
	if err != nil {
		t.Fatalf("AST 解析失败: %v\n%s", err, raw)
	}
	var rawMap map[string]any
	if err := yaml.Unmarshal(raw, &rawMap); err != nil {
		t.Fatalf("Unmarshal map 失败: %v", err)
	}
	dnsMap, _ := rawMap["dns"].(map[string]any)
	if _, ok := dnsMap["direct-nameserver"]; ok {
		t.Error("直连与默认解析策略相同时，YAML 应省略 direct-nameserver 以复用缓存")
	}
	if _, ok := dnsMap["nameserver-policy"].(map[string]any); !ok {
		t.Fatalf("dns.nameserver-policy 应反序列化为 map[string]any，实际 %T:\n%s", dnsMap["nameserver-policy"], raw)
	}
	policyNode, err := yaml.PathString("$.dns.nameserver-policy")
	if err != nil {
		t.Fatal(err)
	}
	node, err := policyNode.FilterFile(file)
	if err != nil {
		t.Fatalf("查找 $.dns.nameserver-policy 节点失败: %v", err)
	}
	if node.Type() != ast.MappingType {
		t.Fatalf("$.dns.nameserver-policy AST 类型应为 MappingType, got %v:\n%s", node.Type(), raw)
	}
}

// TestRenderClashHysteria2Bandwidth mihomo 节点的 up / down 即带宽声明。
func TestRenderClashHysteria2Bandwidth(t *testing.T) {
	for _, tt := range hysteria2BandwidthCases {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := RenderClash(hysteria2BandwidthData(t, tt.ignore))
			if err != nil {
				t.Fatalf("渲染 clash 配置失败: %v", err)
			}
			proxy := findProxy(t, parseClash(t, raw), "hy2")
			for field, want := range map[string]int{"up": tt.wantUp, "down": tt.wantDown} {
				wantText := fmt.Sprintf("%d Mbps", want)
				if got, written := proxy[field]; written != (want > 0) || (written && got != wantText) {
					t.Errorf("%s = %v, want %d（0 表示不写入）", field, got, want)
				}
			}
		})
	}
}

// TestRenderClashShadowsocks2022 SS-2022 的 clash 密码同样是「入站PSK:用户密钥」。
func TestRenderClashShadowsocks2022(t *testing.T) {
	spec, psk, key := ssSpec(t, "n-ss", 20007)
	d, err := Assemble("example.com", []NodeSpec{spec}, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 配置失败: %v", err)
	}
	doc := parseClash(t, raw)
	p := findProxy(t, doc, "n-ss")
	if p["type"] != "ss" {
		t.Errorf("SS proxy 类型 = %v, want ss", p["type"])
	}
	if p["cipher"] != "2022-blake3-aes-128-gcm" {
		t.Errorf("SS proxy cipher = %v", p["cipher"])
	}
	want := psk + ":" + key
	if p["password"] != want {
		t.Fatalf("SS-2022 clash 密码应为「入站PSK:用户密钥」\n got = %v\nwant = %q", p["password"], want)
	}
}

// TestRenderClashNoDNS DNS 关闭时不渲染 dns 段。
func TestRenderClashNoDNS(t *testing.T) {
	specs := []NodeSpec{nodeSpec(t, "n1", singbox.ProtoTrojan, 20001)}
	d, err := Assemble("example.com", specs, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 配置失败: %v", err)
	}
	if strings.Contains(string(raw), "\ndns:") {
		t.Errorf("DNS 关闭时不应渲染 dns 段:\n%s", raw)
	}
	doc := parseClash(t, raw)
	if doc.DNS.Enable {
		t.Error("DNS 关闭时 dns.enable 应为 false")
	}
}

// clashTestTags 测试用客户端出站 tag 集合：节点、策略组与 DIRECT 都算可用。
func clashTestTags(names ...string) map[string]bool {
	tags := map[string]bool{directTag: true}
	for _, n := range names {
		tags[n] = true
	}
	tags["proxy"] = true
	return tags
}

// TestClashDNSOf DNS 服务器映射到 mihomo 地址串。
func TestClashDNSOf(t *testing.T) {
	cfg := &singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{
			{Tag: "local", Type: singbox.DNSTypeLocal},
			{Tag: "udp", Type: singbox.DNSTypeUDP, Server: "223.5.5.5", ServerPort: 53},
			{Tag: "udp-custom", Type: singbox.DNSTypeUDP, Server: "8.8.8.8", ServerPort: 5353},
			{Tag: "doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1", ServerPort: 443, Path: "/dns-query"},
			{Tag: "dot", Type: singbox.DNSTypeTLS, Server: "1.0.0.1"},
		},
		Rules: []singbox.DNSRule{{DomainSuffix: "cn", Server: "udp"}},
		Final: "doh",
	}
	out := clashDNSOf(cfg, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if out == nil {
		t.Fatal("启用时不应返回 nil")
	}
	if !out.Enable {
		t.Error("dns.enable 应为 true")
	}
	// final 指定时 nameserver 只保留该服务器，远程 DoH 自动走代理组
	if len(out.Nameserver) != 1 || out.Nameserver[0] != "https://1.1.1.1/dns-query#proxy" {
		t.Errorf("final 指定时远程 DoH nameserver 应附带 #proxy: %v", out.Nameserver)
	}
	if len(out.Fallback) != 0 || out.FallbackFilter != nil {
		t.Errorf("非国内分流模式不应输出 fallback / fallback-filter: %+v", out)
	}
	// 无 proxyGroup 时不追加 #proxy；显式指定 Detour 时优先保留
	if noGroup := clashDNSOf(cfg, "", clashTestTags(), false, clashDNSRouteHints{}); len(noGroup.Nameserver) != 1 || noGroup.Nameserver[0] != "https://1.1.1.1/dns-query" {
		t.Errorf("无 proxyGroup 时不应追加 #: %v", noGroup.Nameserver)
	}
	explicitDetour := clashDNSOf(&singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{{Tag: "doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1", Detour: "direct"}},
		Final:   "doh",
	}, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if len(explicitDetour.Nameserver) != 1 || explicitDetour.Nameserver[0] != "https://1.1.1.1/dns-query" {
		t.Errorf("显式 Detour=direct 不应追加 #proxy 或 #DIRECT（mihomo 默认直连）: %v", explicitDetour.Nameserver)
	}
	if len(explicitDetour.DirectNameser) != 0 || !slices.Equal(explicitDetour.ProxyServerNameser, explicitDetour.Nameserver) {
		t.Errorf("只有直连 DoH 时应复用默认解析并保留独立节点解析: %+v", explicitDetour)
	}
	if len(explicitDetour.DefaultNameser) == 0 || explicitDetour.DefaultNameser[0] != "223.5.5.5" {
		t.Errorf("无纯 IP UDP/TCP 时 default-nameserver 应回落公共 IP DNS: %v", explicitDetour.DefaultNameser)
	}
	// default-nameserver / proxy-server-nameserver / direct-nameserver 用明文 UDP 服务器
	if len(out.DefaultNameser) != 2 || out.DefaultNameser[0] != "223.5.5.5" || out.DefaultNameser[1] != "8.8.8.8:5353" {
		t.Errorf("default-nameserver 应取明文 UDP 服务器: %v", out.DefaultNameser)
	}
	if len(out.ProxyServerNameser) != 2 || len(out.DirectNameser) != 2 {
		t.Errorf("proxy-server-nameserver 与 direct-nameserver 应与 default-nameserver 一致: %+v", out)
	}
	// 规则展开为 mihomo 域名匹配串（后缀用 +. 匹配根域与子域）且保持顺序与去重
	if len(out.NameserverPol) != 1 || out.NameserverPol[0].Key != "+.cn" {
		t.Errorf("nameserver-policy 域名映射不符: %+v", out.NameserverPol)
	}
	if servers, _ := out.NameserverPol[0].Value.([]string); len(servers) == 0 || servers[0] != "223.5.5.5" {
		t.Errorf("nameserver-policy 服务器不符: %+v", out.NameserverPol[0])
	}

	// 重复域名规则先到优先且去重
	dupPolicy := clashDNSOf(&singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{
			{Tag: "a", Type: singbox.DNSTypeUDP, Server: "223.5.5.5"},
			{Tag: "b", Type: singbox.DNSTypeUDP, Server: "8.8.8.8"},
		},
		Rules: []singbox.DNSRule{
			{DomainSuffix: "cn,qq.com", Server: "a"},
			{DomainSuffix: "cn", Server: "b"},
		},
	}, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if len(dupPolicy.NameserverPol) != 2 {
		t.Errorf("重复域名应去重为 2 项, got %+v", dupPolicy.NameserverPol)
	}
	if s, _ := dupPolicy.NameserverPol[0].Value.([]string); len(s) == 0 || s[0] != "223.5.5.5" {
		t.Errorf("重复域名应保留先出现的规则: %+v", dupPolicy.NameserverPol[0])
	}

	// 非 IP 型 UDP 服务器不进入 default-nameserver，回落公共 DNS
	domainUDP := clashDNSOf(&singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{{Tag: "u", Type: singbox.DNSTypeUDP, Server: "dns.alidns.com"}},
	}, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if len(domainUDP.DefaultNameser) == 0 || domainUDP.DefaultNameser[0] != "223.5.5.5" {
		t.Errorf("非 IP UDP 服务器不应放入 default-nameserver, got %v", domainUDP.DefaultNameser)
	}

	// 无明文 UDP 服务器时 default-nameserver 回落到公共 DNS
	onlyDoH := &singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{{Tag: "doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1"}},
	}
	fallback := clashDNSOf(onlyDoH, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if len(fallback.DefaultNameser) == 0 {
		t.Error("无明文服务器时 default-nameserver 应给出兜底值")
	}

	// 未启用返回 nil
	if clashDNSOf(nil, "proxy", clashTestTags(), false, clashDNSRouteHints{}) != nil || clashDNSOf(&singbox.DNSConfig{Enabled: false}, "proxy", clashTestTags(), false, clashDNSRouteHints{}) != nil {
		t.Error("未启用时应返回 nil")
	}
}

// TestClashProviderFormat 规则集源格式判定。
func TestClashProviderFormat(t *testing.T) {
	tests := []struct {
		url        string
		wantFormat string
		wantExt    string
	}{
		{"https://example.com/a.mrs", "mrs", ".mrs"},
		{"https://example.com/a.MRS", "mrs", ".mrs"},
		{"https://example.com/a.yaml", "yaml", ".yaml"},
		{"https://example.com/clash.yaml", "yaml", ".yaml"},
		{"", "yaml", ".yaml"},
	}
	for _, tt := range tests {
		if got := clashProviderFormat(tt.url); got != tt.wantFormat {
			t.Errorf("clashProviderFormat(%q) = %q, want %q", tt.url, got, tt.wantFormat)
		}
		if got := clashProviderExt(tt.url); got != tt.wantExt {
			t.Errorf("clashProviderExt(%q) = %q, want %q", tt.url, got, tt.wantExt)
		}
	}
}

// TestClashOutbound 出站 tag 到 clash 动作的映射。
func TestClashOutbound(t *testing.T) {
	tests := map[string]string{
		singbox.OutboundBlock: "REJECT",
		"direct":              "DIRECT",
		"proxy":               "proxy",
	}
	for in, want := range tests {
		if got := clashOutbound(in); got != want {
			t.Errorf("clashOutbound(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRenderClashFallbackMatch 无用户规则时仍渲染前置私网直连规则与末尾 MATCH 兜底行。
func TestRenderClashFallbackMatch(t *testing.T) {
	specs := []NodeSpec{nodeSpec(t, "n1", singbox.ProtoVLESS, 20001)}
	d, err := Assemble("example.com", specs, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 配置失败: %v", err)
	}
	doc := parseClash(t, raw)
	wantLen := len(clashPrivateRules) + 1
	if len(doc.Rules) != wantLen {
		t.Fatalf("无用户规则时应为 %d 条私网规则 + 1 条 MATCH, got %d: %v", len(clashPrivateRules), len(doc.Rules), doc.Rules)
	}
	for i, want := range clashPrivateRules {
		if doc.Rules[i] != want {
			t.Errorf("rules[%d] = %q, want %q", i, doc.Rules[i], want)
		}
	}
	if last := doc.Rules[len(doc.Rules)-1]; last != "MATCH,"+FallbackGroup {
		t.Errorf("最后一条规则应为 MATCH,%s, got %q", FallbackGroup, last)
	}
}

// TestRenderClashMoreProtocols 覆盖 TUIC / AnyTLS / VMess 与非 Reality TLS VLESS 的 Clash 渲染。
func TestRenderClashMoreProtocols(t *testing.T) {
	vlessTLS, _ := json.Marshal(&singbox.VLESSConfig{
		Flow: "xtls-rprx-vision",
		TLS:  singbox.TLSConfig{Enabled: true, ServerName: "vless.example.com", ALPN: []string{"h2", "http/1.1"}},
	})
	vlessCred, _ := json.Marshal(singbox.Credential{UUID: "11111111-1111-1111-1111-111111111111"})

	vmessCfg, _ := json.Marshal(&singbox.VMessConfig{
		WSPath: "/ws",
		TLS:    singbox.TLSConfig{Enabled: true, ServerName: "vmess.example.com", ALPN: []string{"http/1.1"}},
	})
	vmessCred, _ := json.Marshal(singbox.Credential{UUID: "22222222-2222-2222-2222-222222222222"})

	specs := []NodeSpec{
		nodeSpec(t, "n-tuic", singbox.ProtoTUIC, 20003),
		nodeSpec(t, "n-anytls", singbox.ProtoAnyTLS, 20004),
		{Tag: "n-vmess", Protocol: singbox.ProtoVMess, Port: 20005, Config: string(vmessCfg), CredJSON: string(vmessCred)},
		{Tag: "n-vless-tls", Protocol: singbox.ProtoVLESS, Port: 20006, Config: string(vlessTLS), CredJSON: string(vlessCred)},
	}
	d, err := Assemble("example.com", specs, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 失败: %v", err)
	}
	doc := parseClash(t, raw)

	tuic := findProxy(t, doc, "n-tuic")
	if tuic["type"] != "tuic" || tuic["uuid"] == "" || tuic["password"] == "" ||
		tuic["congestion-controller"] != singbox.CongestionBBR || tuic["sni"] != "example.com" {
		t.Errorf("TUIC proxy 字段不符: %v", tuic)
	}
	if alpn, _ := tuic["alpn"].([]any); len(alpn) != 1 || alpn[0] != "h3" {
		t.Errorf("TUIC proxy ALPN 应含 h3: %v", tuic)
	}

	anytls := findProxy(t, doc, "n-anytls")
	if anytls["type"] != "anytls" || anytls["password"] == "" || anytls["sni"] != "example.com" ||
		anytls["client-fingerprint"] != "chrome" ||
		intOf(anytls["idle-session-check-interval"]) != 30 ||
		intOf(anytls["idle-session-timeout"]) != 30 {
		t.Errorf("AnyTLS proxy 字段不符: %v", anytls)
	}
	if minIdle, ok := anytls["min-idle-session"]; !ok || intOf(minIdle) != 0 {
		t.Errorf("AnyTLS proxy 应显式输出 min-idle-session: 0: %v", anytls)
	}

	vmess := findProxy(t, doc, "n-vmess")
	if vmess["type"] != "vmess" || vmess["uuid"] == "" || vmess["network"] != "ws" ||
		vmess["tls"] != true || vmess["servername"] != "vmess.example.com" {
		t.Errorf("VMess proxy 字段不符: %v", vmess)
	}
	if alterID, ok := vmess["alterId"]; !ok || intOf(alterID) != 0 {
		t.Errorf("VMess 必须含 alterId: 0: %v", vmess)
	}
	if vmess["cipher"] != "auto" || vmess["udp"] != true {
		t.Errorf("VMess 应含 cipher=auto 与 udp=true: %v", vmess)
	}
	wsOpts, _ := vmess["ws-opts"].(map[string]any)
	if wsOpts == nil || wsOpts["path"] != "/ws" {
		t.Errorf("VMess ws-opts 不符: %v", vmess)
	}

	vless := findProxy(t, doc, "n-vless-tls")
	if vless["tls"] != true || vless["servername"] != "vless.example.com" || vless["udp"] != true {
		t.Errorf("非 Reality TLS VLESS 字段不符: %v", vless)
	}
	if _, ok := vless["reality-opts"]; ok {
		t.Errorf("非 Reality VLESS 不应带 reality-opts: %v", vless)
	}
	if _, ok := vless["client-fingerprint"]; ok {
		t.Errorf("非 Reality VLESS 不应带 client-fingerprint: %v", vless)
	}
}

// TestRenderClashSkipCertVerifyAndUDP 自签证书写入 skip-cert-verify（Reality 不写），仅 TCP SS 省略 udp。
func TestRenderClashSkipCertVerifyAndUDP(t *testing.T) {
	vlessTLS, _ := json.Marshal(&singbox.VLESSConfig{
		Flow: "xtls-rprx-vision",
		TLS:  singbox.TLSConfig{Enabled: true, ServerName: "vless.example.com"},
	})
	vlessCred, _ := json.Marshal(singbox.Credential{UUID: "11111111-1111-1111-1111-111111111111"})
	ssTCPCfg, _ := json.Marshal(&singbox.ShadowsocksConfig{Method: "2022-blake3-aes-128-gcm", PSK: "AAAAAAAAAAAAAAAAAAAAAA==", Network: "tcp"})
	ssCred, _ := json.Marshal(singbox.Credential{Password: "BBBBBBBBBBBBBBBBBBBBBB=="})

	realitySpec := nodeSpec(t, "n-reality", singbox.ProtoVLESS, 20001)
	realitySpec.Insecure = true // Reality 即使标了也不应输出 skip-cert-verify
	hy2Spec := nodeSpec(t, "n-hy2", singbox.ProtoHysteria2, 20002)
	hy2Spec.Insecure = true
	tuicSpec := nodeSpec(t, "n-tuic", singbox.ProtoTUIC, 20003)
	tuicSpec.Insecure = true
	anytlsSpec := nodeSpec(t, "n-anytls", singbox.ProtoAnyTLS, 20004)
	anytlsSpec.Insecure = true
	trojanSpec := nodeSpec(t, "n-trojan", singbox.ProtoTrojan, 20005)
	trojanSpec.Insecure = true
	vlessTLSSpec := NodeSpec{Tag: "n-vless-tls", Protocol: singbox.ProtoVLESS, Port: 20006, Config: string(vlessTLS), CredJSON: string(vlessCred), Insecure: true}
	ssTCPSpec := NodeSpec{Tag: "n-ss-tcp", Protocol: singbox.ProtoShadowsocks, Port: 20007, Config: string(ssTCPCfg), CredJSON: string(ssCred)}

	d, err := Assemble("example.com", []NodeSpec{realitySpec, hy2Spec, tuicSpec, anytlsSpec, trojanSpec, vlessTLSSpec, ssTCPSpec}, nil, nil, "", nil)
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 失败: %v", err)
	}
	doc := parseClash(t, raw)

	reality := findProxy(t, doc, "n-reality")
	if _, ok := reality["skip-cert-verify"]; ok {
		t.Errorf("Reality 节点不应写入 skip-cert-verify: %v", reality)
	}
	for _, tag := range []string{"n-hy2", "n-tuic", "n-anytls", "n-trojan", "n-vless-tls"} {
		p := findProxy(t, doc, tag)
		if p["skip-cert-verify"] != true {
			t.Errorf("%s 自签节点应写入 skip-cert-verify: true: %v", tag, p)
		}
		if p["udp"] != true {
			t.Errorf("%s 节点应写入 udp: true: %v", tag, p)
		}
	}
	ss := findProxy(t, doc, "n-ss-tcp")
	if _, ok := ss["udp"]; ok {
		t.Errorf("仅 TCP 的 SS 节点不应写入 udp: true: %v", ss)
	}
}

// TestClashDNSServerIPv6 IPv6 DNS 服务器地址在带端口与默认端口下均格式合法。
func TestClashDNSServerIPv6(t *testing.T) {
	tests := []struct {
		name string
		srv  singbox.DNSServer
		want string
	}{
		{"UDP IPv6 默认端口", singbox.DNSServer{Type: singbox.DNSTypeUDP, Server: "2606:4700:4700::1111"}, "2606:4700:4700::1111"},
		{"UDP IPv6 自定义端口", singbox.DNSServer{Type: singbox.DNSTypeUDP, Server: "2606:4700:4700::1111", ServerPort: 5353}, "[2606:4700:4700::1111]:5353"},
		{"TCP IPv6 默认端口", singbox.DNSServer{Type: singbox.DNSTypeTCP, Server: "2606:4700:4700::1111"}, "tcp://[2606:4700:4700::1111]:53"},
		{"TLS IPv6 默认端口", singbox.DNSServer{Type: singbox.DNSTypeTLS, Server: "2606:4700:4700::1111"}, "tls://[2606:4700:4700::1111]:853"},
		{"HTTPS IPv6 默认端口", singbox.DNSServer{Type: singbox.DNSTypeHTTPS, Server: "2606:4700:4700::1111"}, "https://[2606:4700:4700::1111]/dns-query"},
		{"HTTPS IPv6 自定义端口", singbox.DNSServer{Type: singbox.DNSTypeHTTPS, Server: "2606:4700:4700::1111", ServerPort: 8443, Path: "/q"}, "https://[2606:4700:4700::1111]:8443/q"},
		{"H3 IPv6 默认端口", singbox.DNSServer{Type: singbox.DNSTypeH3, Server: "2606:4700:4700::1111"}, "https://[2606:4700:4700::1111]/dns-query#h3=true"},
		{"H3 IPv6 已带方括号", singbox.DNSServer{Type: singbox.DNSTypeH3, Server: "[::1]"}, "https://[::1]/dns-query#h3=true"},
		{"H3 IPv6 自定义端口", singbox.DNSServer{Type: singbox.DNSTypeH3, Server: "2606:4700:4700::1111", ServerPort: 8443}, "https://[2606:4700:4700::1111]:8443/dns-query#h3=true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clashDNSServer(tt.srv); got != tt.want {
				t.Errorf("clashDNSServer(%+v) = %q, want %q", tt.srv, got, tt.want)
			}
		})
	}
}

// TestClashDNSServerAddrH3Detour DoH3 走代理时，出站名与 h3=true 同在一个 # 片段内，用 & 连接。
func TestClashDNSServerAddrH3Detour(t *testing.T) {
	srv := singbox.DNSServer{Type: singbox.DNSTypeH3, Server: "1.1.1.1"}
	got := clashDNSServerAddr(srv, "proxy", true, map[string]bool{"proxy": true})
	if want := "https://1.1.1.1/dns-query#h3=true&proxy"; got != want {
		t.Errorf("clashDNSServerAddr = %q, want %q", got, want)
	}
}

// TestRenderClashIPv6Support 校验 mihomo 顶层 ipv6、dns.ipv6、fake-ip-range6 与 IP-CIDR6，
// 且节点不输出 ip-version（避免客户端解析拒绝）。
func TestRenderClashIPv6Support(t *testing.T) {
	baseSpec := nodeSpec(t, "n1", singbox.ProtoTrojan, 20001)
	v6Spec := baseSpec
	v6Spec.Tag = "n1-ipv6"
	v6Spec.Server = "v6.example.com"
	v6Spec.IPv6 = true
	v6Spec.VariantOf = "n1"
	v6LiteralSpec := baseSpec
	v6LiteralSpec.Tag = "n1-ipv6-literal"
	v6LiteralSpec.Server = "2001:db8::1"
	v6LiteralSpec.IPv6 = true
	v6LiteralSpec.VariantOf = "n1"

	rules := []singbox.RuleEntry{
		{MatchType: singbox.MatchIP, MatchMethod: singbox.MethodCIDR, Value: "10.0.0.0/8,2001:db8::/32", Outbound: "direct"},
	}

	// 1. 双栈 IPv6 优先策略 + 附加 IPv6 域名/裸地址节点
	dnsPreferV6 := singbox.DNSPresets[3].Config
	dnsPreferV6.Enabled = true
	d, err := Assemble("example.com", []NodeSpec{baseSpec, v6Spec, v6LiteralSpec}, nil, rules, "", &dnsPreferV6)
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 失败: %v", err)
	}
	doc := parseClash(t, raw)
	if !doc.IPv6 {
		t.Error("顶层应输出 ipv6: true")
	}
	if !doc.DNS.IPv6 || doc.DNS.FakeIPRange6 != "fc00::/18" {
		t.Errorf("dns 应输出 ipv6: true 与 fake-ip-range6: %+v", doc.DNS)
	}
	pMain := findProxy(t, doc, "n1")
	if _, exists := pMain["ip-version"]; exists {
		t.Errorf("主节点不应输出 ip-version: %v", pMain)
	}
	pV6 := findProxy(t, doc, "n1-ipv6")
	if pV6["server"] != "v6.example.com" {
		t.Errorf("IPv6 域名节点 server = %v, want v6.example.com", pV6["server"])
	}
	if _, exists := pV6["ip-version"]; exists {
		t.Errorf("IPv6 域名节点不应输出 ip-version: %v", pV6)
	}
	pV6Literal := findProxy(t, doc, "n1-ipv6-literal")
	if pV6Literal["server"] != "2001:db8::1" {
		t.Errorf("裸 IPv6 节点 server = %v, want 2001:db8::1", pV6Literal["server"])
	}
	if _, exists := pV6Literal["ip-version"]; exists {
		t.Errorf("裸 IPv6 地址节点不应输出 ip-version: %v", pV6Literal)
	}
	joined := strings.Join(doc.Rules, "\n")
	if !strings.Contains(joined, "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve") {
		t.Errorf("IPv4 CIDR 应为 IP-CIDR:\n%s", joined)
	}
	if !strings.Contains(joined, "IP-CIDR6,2001:db8::/32,DIRECT,no-resolve") {
		t.Errorf("IPv6 CIDR 应为 IP-CIDR6:\n%s", joined)
	}

	// 2. ipv4_only 且无 IPv6 节点时：顶层与 dns.ipv6 为 false，且不输出 ip-version
	dnsV4Only := singbox.DNSConfig{
		Enabled:  true,
		Strategy: singbox.StrategyIPv4Only,
		Servers:  []singbox.DNSServer{{Tag: "ali", Type: singbox.DNSTypeUDP, Server: "223.5.5.5"}},
	}
	dV4, err := Assemble("example.com", []NodeSpec{baseSpec}, nil, nil, "", &dnsV4Only)
	if err != nil {
		t.Fatalf("ipv4_only 组装失败: %v", err)
	}
	rawV4, err := RenderClash(dV4)
	if err != nil {
		t.Fatalf("ipv4_only 渲染失败: %v", err)
	}
	docV4 := parseClash(t, rawV4)
	if docV4.IPv6 || docV4.DNS.IPv6 {
		t.Errorf("ipv4_only 无 IPv6 节点时 ipv6 应为 false: top=%v dns=%v", docV4.IPv6, docV4.DNS.IPv6)
	}
	if p := findProxy(t, docV4, "n1"); p["ip-version"] != nil {
		t.Errorf("ipv4_only 域名节点不应输出 ip-version, got %v", p["ip-version"])
	}

	// 3. 即使策略是 ipv4_only，存在 IPv6 域名节点时仍须开启顶层 ipv6 与 dns.ipv6 以支持 AAAA 解析
	dMixed, err := Assemble("example.com", []NodeSpec{baseSpec, v6Spec}, nil, nil, "", &dnsV4Only)
	if err != nil {
		t.Fatalf("混合节点组装失败: %v", err)
	}
	rawMixed, err := RenderClash(dMixed)
	if err != nil {
		t.Fatalf("混合节点渲染失败: %v", err)
	}
	docMixed := parseClash(t, rawMixed)
	if !docMixed.IPv6 || !docMixed.DNS.IPv6 {
		t.Errorf("存在 IPv6 域名节点时应强制开启 ipv6 与 dns.ipv6: top=%v dns=%v", docMixed.IPv6, docMixed.DNS.IPv6)
	}

	// 4. ipv4_only + 裸 IPv6 节点：顶层 ipv6: true 允许直连裸 IPv6 入口，同时 dns.ipv6 保持 false（目标流量纯 IPv4）
	dLiteralV4, err := Assemble("proxy.example.com", []NodeSpec{baseSpec, v6LiteralSpec}, nil, nil, "", &dnsV4Only)
	if err != nil {
		t.Fatalf("ipv4_only + 裸 IPv6 组装失败: %v", err)
	}
	rawLiteralV4, err := RenderClash(dLiteralV4)
	if err != nil {
		t.Fatalf("ipv4_only + 裸 IPv6 渲染失败: %v", err)
	}
	docLiteralV4 := parseClash(t, rawLiteralV4)
	if !docLiteralV4.IPv6 {
		t.Error("存在裸 IPv6 节点时顶层 ipv6 应为 true")
	}
	if docLiteralV4.DNS.IPv6 || docLiteralV4.DNS.FakeIPRange6 != "" {
		t.Errorf("ipv4_only + 裸 IPv6 节点时 dns.ipv6 应保持 false 且不写 fake-ip-range6: %+v", docLiteralV4.DNS)
	}
	pLit := findProxy(t, docLiteralV4, "n1-ipv6-literal")
	if pLit["server"] != "2001:db8::1" || pLit["sni"] != "proxy.example.com" {
		t.Errorf("裸 IPv6 节点参数不符: %v", pLit)
	}

	// 5. 泛域名证书（ServerName = "*.example.com"）：主节点与裸 IPv6 节点的 sni/servername 均回落具体主域名
	wildcardTrojanCfg, _ := json.Marshal(&singbox.TrojanConfig{
		TLS: singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: 1, ServerName: "*.example.com"},
	})
	wildcardVLESSCfg, _ := json.Marshal(&singbox.VLESSConfig{
		TLS: singbox.TLSConfig{Enabled: true, CertMode: singbox.CertModeManaged, CertID: 1, ServerName: "*.example.com"},
	})
	tSpec := baseSpec
	tSpec.Tag = "t-wild"
	tSpec.Config = string(wildcardTrojanCfg)
	tSpecV6 := v6LiteralSpec
	tSpecV6.Tag = "t-wild-ipv6"
	tSpecV6.Config = string(wildcardTrojanCfg)
	tSpecV6.VariantOf = "t-wild"
	vSpec := nodeSpec(t, "v-wild", singbox.ProtoVLESS, 20002)
	vSpec.Config = string(wildcardVLESSCfg)
	dWild, err := Assemble("proxy.example.com", []NodeSpec{tSpec, tSpecV6, vSpec}, nil, nil, "", &dnsV4Only)
	if err != nil {
		t.Fatalf("泛域名 Clash 组装失败: %v", err)
	}
	rawWild, err := RenderClash(dWild)
	if err != nil {
		t.Fatalf("泛域名 Clash 渲染失败: %v", err)
	}
	docWild := parseClash(t, rawWild)
	for _, name := range []string{"t-wild", "t-wild-ipv6"} {
		if got := findProxy(t, docWild, name)["sni"]; got != "proxy.example.com" {
			t.Errorf("%s sni = %v, want proxy.example.com", name, got)
		}
	}
	if got := findProxy(t, docWild, "v-wild")["servername"]; got != "proxy.example.com" {
		t.Errorf("v-wild servername = %v, want proxy.example.com", got)
	}
}

// TestRenderClashFormatAndOrder 校验 clash/mihomo YAML 顶层顺序（dns 在顶部）与标准 2 空格序列缩进。
func TestRenderClashFormatAndOrder(t *testing.T) {
	vmessCfg, _ := json.Marshal(&singbox.VMessConfig{
		WSPath: "/ws",
		TLS:    singbox.TLSConfig{Enabled: true, ServerName: "vmess.example.com", ALPN: []string{"h2", "http/1.1"}},
	})
	vmessCred, _ := json.Marshal(singbox.Credential{UUID: "22222222-2222-2222-2222-222222222222"})
	specs := []NodeSpec{
		nodeSpec(t, "n-vless", singbox.ProtoVLESS, 20001),
		nodeSpec(t, "n-hy2", singbox.ProtoHysteria2, 20002),
		{Tag: "n-vmess", Protocol: singbox.ProtoVMess, Port: 20003, Config: string(vmessCfg), CredJSON: string(vmessCred)},
	}
	adSrc := &singbox.RuleSetSource{
		Tag: singbox.AntiADTag, URL: singbox.AntiADBuiltinURL,
		MihomoURL: singbox.AntiADMihomoURL, MihomoBehavior: "domain",
	}
	groups := []singbox.GroupEntry{
		{Name: "proxy", Mode: singbox.GroupModeAuto, Members: []string{"n-vless", "n-hy2", "n-vmess"}},
	}
	rules := []singbox.RuleEntry{
		{MatchType: singbox.MatchRuleSet, RuleSet: adSrc, Outbound: singbox.OutboundBlock},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodSuffix, Value: "cn", Outbound: "direct"},
	}
	d, err := Assemble("example.com", specs, groups, rules, "proxy", singbox.DefaultDNSConfig())
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染 clash 失败: %v", err)
	}
	text := string(raw)

	// 顶层键顺序：ipv6 < unified-delay < tcp-concurrent < profile < dns < sniffer < proxies < proxy-groups < rule-providers < rules
	keys := []string{"\nipv6:", "\nunified-delay:", "\ntcp-concurrent:", "\nprofile:", "\ndns:", "\nsniffer:", "\nproxies:", "\nproxy-groups:", "\nrule-providers:", "\nrules:"}
	padded := "\n" + text
	prev := -1
	for _, k := range keys {
		idx := strings.Index(padded, k)
		if idx < 0 {
			t.Fatalf("缺少顶层键 %q:\n%s", strings.TrimSpace(k), text)
		}
		if idx <= prev {
			t.Errorf("顶层键顺序错误，%q(%d) 应在上一键(%d) 之后:\n%s", strings.TrimSpace(k), idx, prev, text)
		}
		prev = idx
	}

	// 标准 2 空格序列缩进：无顶格 "- "，且关键序列均以 "  - " 缩进
	if strings.Contains(padded, "\n- ") {
		t.Errorf("不应出现未缩进的顶格序列项:\n%s", text)
	}
	for _, want := range []string{
		"dns:\n  enable: true",
		"  fake-ip-filter:\n    - \"*.lan\"",
		"  nameserver-policy:\n    +.cn:\n      - https://223.5.5.5/dns-query",
		"proxies:\n  - name: n-vless",
		"    alpn:\n      - h3",
		"proxy-groups:\n  - name: proxy",
		"    proxies:\n      - n-vless",
		"rules:\n  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"  - RULE-SET,anti-ad,REJECT",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少标准缩进片段 %q:\n%s", want, text)
		}
	}

	// 仍可被 YAML 与 AST 解析
	_ = parseClash(t, raw)
	if _, err := parser.ParseBytes(raw, 0); err != nil {
		t.Fatalf("AST 解析失败: %v\n%s", err, text)
	}
}

// TestRenderClashCNDirectSplitDNS 覆盖国内分流 DNS、显式 direct 加密 DNS、rule-set 注入与非分流回退。
func TestRenderClashCNDirectSplitDNS(t *testing.T) {
	specs := []NodeSpec{nodeSpec(t, "n1", singbox.ProtoVLESS, 20001)}
	groups := []singbox.GroupEntry{{Name: "proxy", Mode: singbox.GroupModeAuto, Members: []string{"n1"}}}
	adSrc := &singbox.RuleSetSource{
		Tag: singbox.AntiADTag, URL: singbox.AntiADBuiltinURL,
		MihomoURL: singbox.AntiADMihomoURL, MihomoBehavior: "domain",
	}
	geositeCNSrc := &singbox.RuleSetSource{
		Tag: singbox.GeoCNTag, URL: "https://example.com/geosite-cn.srs",
		MihomoURL: singbox.GeoCNMihomoURL, MihomoBehavior: "domain",
	}
	geoipCNSrc := &singbox.RuleSetSource{
		Tag: singbox.GeoIPCNTag, URL: "https://example.com/geoip-cn.srs",
		MihomoURL: singbox.GeoIPCNMihomoURL, MihomoBehavior: "ipcidr",
	}
	geositeNotCNSrc := &singbox.RuleSetSource{
		Tag: singbox.GeoNotCNTag, URL: "https://example.com/geosite-not-cn.srs",
		MihomoURL: singbox.GeoNotCNMihomoURL, MihomoBehavior: "domain",
	}

	cnRules := []singbox.RuleEntry{
		{MatchType: singbox.MatchRuleSet, RuleSet: adSrc, Outbound: singbox.OutboundBlock},
		{MatchType: singbox.MatchRuleSet, RuleSet: geositeCNSrc, Outbound: "direct"},
		{MatchType: singbox.MatchRuleSet, RuleSet: geoipCNSrc, Outbound: "direct"},
	}

	t.Run("白名单模式国内分流+默认预设仅用国内并发DNS不输出fallback且国内直连集直通RealIP", func(t *testing.T) {
		rules := append(append([]singbox.RuleEntry(nil), cnRules...),
			singbox.RuleEntry{MatchType: singbox.MatchRuleSet, RuleSet: geositeNotCNSrc, Outbound: "proxy"},
		)
		d, err := Assemble("example.com", specs, groups, rules, "proxy", singbox.DefaultDNSConfig())
		if err != nil {
			t.Fatalf("组装失败: %v", err)
		}
		raw, err := RenderClash(d)
		if err != nil {
			t.Fatalf("渲染失败: %v", err)
		}
		doc := parseClash(t, raw)
		wantDefault := []string{"223.5.5.5", "119.29.29.29"}
		wantCN := []string{
			"https://223.5.5.5/dns-query",
			"https://1.12.12.12/dns-query",
			"https://223.6.6.6/dns-query#h3=true",
		}
		if doc.DNS.UseSystemHosts == nil || *doc.DNS.UseSystemHosts {
			t.Errorf("use-system-hosts 应显式输出为 false: got %v", doc.DNS.UseSystemHosts)
		}
		if !slices.Equal(doc.DNS.DefaultNS, wantDefault) {
			t.Errorf("default-nameserver = %v, want %v", doc.DNS.DefaultNS, wantDefault)
		}
		if len(doc.DNS.DirectNS) != 0 || !slices.Equal(doc.DNS.ProxyServerNS, wantCN) {
			t.Errorf("国内直连应复用默认解析，节点独立使用国内加密池: %+v", doc.DNS)
		}
		if !slices.Equal(doc.DNS.Nameserver, wantCN) {
			t.Errorf("nameserver = %v, want %v", doc.DNS.Nameserver, wantCN)
		}
		for _, wantFilter := range []string{
			"rule-set:" + singbox.GeoCNTag,
			"time1.aliyun.com",
			"ntp1.aliyun.com",
			"time1.cloud.tencent.com",
			"*.*.*.srv.nintendo.net",
			"*.*.stun.playstation.net",
			"xbox.*.*.microsoft.com",
			"speedtest.cros.wr.pvp.net",
			"songsearch.kugou.com",
		} {
			if !slices.Contains(doc.DNS.FakeIPFilter, wantFilter) {
				t.Errorf("fake-ip-filter 缺少 %q: %v", wantFilter, doc.DNS.FakeIPFilter)
			}
		}
		if len(doc.DNS.Fallback) != 0 || doc.DNS.FallbackFilter != nil {
			t.Errorf("白名单模式下不应输出 fallback / fallback-filter: fallback=%v filter=%+v", doc.DNS.Fallback, doc.DNS.FallbackFilter)
		}
		if !slices.Equal(doc.DNS.NameserverPol["rule-set:geosite-cn"], wantCN) {
			t.Errorf("nameserver-policy[rule-set:geosite-cn] = %v, want %v", doc.DNS.NameserverPol["rule-set:geosite-cn"], wantCN)
		}
		if !slices.Equal(doc.DNS.NameserverPol["+.qq.com"], wantCN) {
			t.Errorf("nameserver-policy[+.qq.com] = %v, want %v", doc.DNS.NameserverPol["+.qq.com"], wantCN)
		}
		if _, exists := doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag]; exists {
			t.Errorf("白名单模式下不应向 nameserver-policy 注入 rule-set:%s: %v", singbox.GeoNotCNTag, doc.DNS.NameserverPol)
		}
		// AST 验证 nameserver-policy 仍为合法 MappingNode
		file, err := parser.ParseBytes(raw, 0)
		if err != nil {
			t.Fatalf("AST 解析失败: %v\n%s", err, raw)
		}
		p, _ := yaml.PathString("$.dns.nameserver-policy")
		node, err := p.FilterFile(file)
		if err != nil || node.Type() != ast.MappingType {
			t.Fatalf("nameserver-policy AST 应为 MappingType, err=%v node=%v", err, node)
		}
	})

	t.Run("黑名单模式国内分流保留双源fallback与geosite-geolocation-!cn", func(t *testing.T) {
		rules := append(append([]singbox.RuleEntry(nil), cnRules...),
			singbox.RuleEntry{MatchType: singbox.MatchRuleSet, RuleSet: geositeNotCNSrc, Outbound: "proxy"},
		)
		d, err := Assemble("example.com", specs, groups, rules, "direct", singbox.DefaultDNSConfig())
		if err != nil {
			t.Fatalf("组装失败: %v", err)
		}
		raw, err := RenderClash(d)
		if err != nil {
			t.Fatalf("渲染失败: %v", err)
		}
		doc := parseClash(t, raw)
		wantCN := []string{
			"https://223.5.5.5/dns-query",
			"https://1.12.12.12/dns-query",
			"https://223.6.6.6/dns-query#h3=true",
		}
		wantRemote := []string{
			"https://1.1.1.1/dns-query#proxy",
			"https://8.8.8.8/dns-query#proxy",
		}
		if !slices.Equal(doc.DNS.Nameserver, wantCN) {
			t.Errorf("nameserver = %v, want %v", doc.DNS.Nameserver, wantCN)
		}
		if !slices.Equal(doc.DNS.Fallback, wantRemote) {
			t.Errorf("黑名单模式 fallback 应含双源远程 DoH#proxy: got %v, want %v", doc.DNS.Fallback, wantRemote)
		}
		if !slices.Equal(doc.DNS.DirectNS, wantCN) {
			t.Errorf("启用海外 fallback 时应保留独立直连解析: %v", doc.DNS.DirectNS)
		}
		if doc.DNS.FallbackFilter == nil ||
			!doc.DNS.FallbackFilter.GeoIP ||
			doc.DNS.FallbackFilter.GeoIPCode != "CN" ||
			!slices.Equal(doc.DNS.FallbackFilter.IPCIDR, clashDefaultFallbackIPCIDR) ||
			!slices.Equal(doc.DNS.FallbackFilter.Domain, clashDefaultFallbackDomains) {
			t.Errorf("黑名单模式 fallback-filter = %+v, want geoip=true geoip-code=CN ipcidr=%v domain=%v",
				doc.DNS.FallbackFilter, clashDefaultFallbackIPCIDR, clashDefaultFallbackDomains)
		}
		if !slices.Equal(doc.DNS.NameserverPol["rule-set:geosite-cn"], wantCN) {
			t.Errorf("rule-set:geosite-cn = %v, want %v", doc.DNS.NameserverPol["rule-set:geosite-cn"], wantCN)
		}
		if !slices.Equal(doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag], wantRemote) {
			t.Errorf("黑名单模式 rule-set:%s = %v, want %v", singbox.GeoNotCNTag, doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag], wantRemote)
		}
	})

	t.Run("黑名单模式含geosite-geolocation-!cn与显式direct国内DoH/DoT/DoH3", func(t *testing.T) {
		rules := append(append([]singbox.RuleEntry(nil), cnRules...),
			singbox.RuleEntry{MatchType: singbox.MatchRuleSet, RuleSet: geositeNotCNSrc, Outbound: "proxy"},
		)
		dnsCfg := &singbox.DNSConfig{
			Enabled: true,
			Servers: []singbox.DNSServer{
				{Tag: "ali-udp", Type: singbox.DNSTypeUDP, Server: "223.5.5.5"},
				{Tag: "ali-doh", Type: singbox.DNSTypeHTTPS, Server: "dns.alidns.com"}, // detour 留空也应识别为国内直连加密 DNS
				{Tag: "dnspod-dot", Type: singbox.DNSTypeTLS, Server: "dot.pub", Detour: "direct"},
				{Tag: "ali-h3", Type: singbox.DNSTypeH3, Server: "dns.alidns.com", Detour: "direct"},
				{Tag: "cf-doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1"},
			},
			Rules: []singbox.DNSRule{
				{DomainSuffix: "example.cn", Server: "ali-udp"},
			},
			Final: "cf-doh",
		}
		d, err := Assemble("example.com", specs, groups, rules, "direct", dnsCfg)
		if err != nil {
			t.Fatalf("组装失败: %v", err)
		}
		raw, err := RenderClash(d)
		if err != nil {
			t.Fatalf("渲染失败: %v", err)
		}
		doc := parseClash(t, raw)

		wantDefault := []string{"223.5.5.5"}
		wantDirectPool := []string{
			"https://dns.alidns.com/dns-query",
			"tls://dot.pub:853",
			"https://dns.alidns.com/dns-query#h3=true",
		}
		wantNameserver := []string{
			"https://dns.alidns.com/dns-query",
			"tls://dot.pub:853",
			"https://dns.alidns.com/dns-query#h3=true",
		}
		wantRemote := []string{"https://1.1.1.1/dns-query#proxy"}

		if !slices.Equal(doc.DNS.DefaultNS, wantDefault) {
			t.Errorf("default-nameserver 应仅含纯 IP UDP/TCP: got %v, want %v", doc.DNS.DefaultNS, wantDefault)
		}
		if !slices.Equal(doc.DNS.DirectNS, wantDirectPool) || !slices.Equal(doc.DNS.ProxyServerNS, wantDirectPool) {
			t.Errorf("direct/proxy-server-nameserver 应接纳显式 direct 加密 DNS: got %v / %v, want %v",
				doc.DNS.DirectNS, doc.DNS.ProxyServerNS, wantDirectPool)
		}
		if !slices.Equal(doc.DNS.Nameserver, wantNameserver) {
			t.Errorf("nameserver = %v, want %v", doc.DNS.Nameserver, wantNameserver)
		}
		if !slices.Equal(doc.DNS.NameserverPol["+.example.cn"], wantNameserver) {
			t.Errorf("存在国内直连加密 DNS 时，旧 UDP 规则 +.example.cn 也应自动升级走加密池: got %v, want %v",
				doc.DNS.NameserverPol["+.example.cn"], wantNameserver)
		}
		if !slices.Equal(doc.DNS.Fallback, wantRemote) {
			t.Errorf("fallback 不应包含 direct 加密 DNS: got %v, want %v", doc.DNS.Fallback, wantRemote)
		}
		if !slices.Equal(doc.DNS.NameserverPol["rule-set:geosite-cn"], wantNameserver) {
			t.Errorf("rule-set:geosite-cn = %v, want %v", doc.DNS.NameserverPol["rule-set:geosite-cn"], wantNameserver)
		}
		if !slices.Equal(doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag], wantRemote) {
			t.Errorf("rule-set:%s = %v, want %v", singbox.GeoNotCNTag, doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag], wantRemote)
		}
	})

	t.Run("非国内分流场景按预设解析并隔离节点DNS", func(t *testing.T) {
		remoteDoH := singbox.DNSPresets[2].Config
		remoteDoH.Enabled = true
		localDNS := singbox.DNSPresets[0].Config
		localDNS.Enabled = true
		remoteNS := []string{"https://1.1.1.1/dns-query#proxy", "https://8.8.8.8/dns-query#proxy"}

		cases := []struct {
			name         string
			rules        []singbox.RuleEntry
			dnsCfg       *singbox.DNSConfig
			wantNS       []string
			wantProxyNS  []string
			wantDirectNS []string
		}{
			{
				name:         "全部DoH预设+国内规则集",
				rules:        cnRules,
				dnsCfg:       &remoteDoH,
				wantNS:       remoteNS,
				wantProxyNS:  []string{"223.5.5.5", "119.29.29.29"},
				wantDirectNS: []string{"223.5.5.5", "119.29.29.29"},
			},
			{
				name:         "默认预设+全局代理无国内分流规则",
				rules:        []singbox.RuleEntry{{MatchType: singbox.MatchRuleSet, RuleSet: adSrc, Outbound: singbox.OutboundBlock}},
				dnsCfg:       singbox.DefaultDNSConfig(),
				wantNS:       remoteNS,
				wantProxyNS:  []string{"https://223.5.5.5/dns-query", "https://1.12.12.12/dns-query", "https://223.6.6.6/dns-query#h3=true"},
				wantDirectNS: []string{"https://223.5.5.5/dns-query", "https://1.12.12.12/dns-query", "https://223.6.6.6/dns-query#h3=true"},
			},
			{
				name:        "纯本地DNS预设+国内规则集",
				rules:       cnRules,
				dnsCfg:      &localDNS,
				wantNS:      []string{"system"},
				wantProxyNS: []string{"system"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d, err := Assemble("example.com", specs, groups, tc.rules, "proxy", tc.dnsCfg)
				if err != nil {
					t.Fatalf("组装失败: %v", err)
				}
				raw, err := RenderClash(d)
				if err != nil {
					t.Fatalf("渲染失败: %v", err)
				}
				doc := parseClash(t, raw)
				if !slices.Equal(doc.DNS.Nameserver, tc.wantNS) {
					t.Errorf("nameserver = %v, want %v", doc.DNS.Nameserver, tc.wantNS)
				}
				if !slices.Equal(doc.DNS.ProxyServerNS, tc.wantProxyNS) || !slices.Equal(doc.DNS.DirectNS, tc.wantDirectNS) {
					t.Errorf("节点解析 = %v，直连解析 = %v，期望 %v / %v", doc.DNS.ProxyServerNS, doc.DNS.DirectNS, tc.wantProxyNS, tc.wantDirectNS)
				}
				if len(doc.DNS.Fallback) != 0 || doc.DNS.FallbackFilter != nil {
					t.Errorf("非分流场景不应输出 fallback / fallback-filter: %+v", doc.DNS)
				}
				if _, exists := doc.DNS.NameserverPol["rule-set:geosite-cn"]; exists {
					t.Errorf("非分流场景不应注入 rule-set:geosite-cn: %v", doc.DNS.NameserverPol)
				}
			})
		}
	})

	t.Run("rule-set出站方向或behavior不符时不错误注入nameserver-policy", func(t *testing.T) {
		geositeCNIPCIDR := &singbox.RuleSetSource{
			Tag: singbox.GeoCNTag, URL: "https://example.com/geosite-cn.srs",
			MihomoURL: singbox.GeoCNMihomoURL, MihomoBehavior: "ipcidr",
		}
		notCNIPCIDR := &singbox.RuleSetSource{
			Tag: singbox.GeoNotCNTag, URL: "https://example.com/not-cn.srs",
			MihomoURL: singbox.GeoNotCNMihomoURL, MihomoBehavior: "ipcidr",
		}
		cases := []struct {
			name  string
			rules []singbox.RuleEntry
		}{
			{
				name: "geosite-cn走proxy且not-cn走direct",
				rules: []singbox.RuleEntry{
					{MatchType: singbox.MatchRuleSet, RuleSet: geositeCNSrc, Outbound: "proxy"},
					{MatchType: singbox.MatchRuleSet, RuleSet: geositeNotCNSrc, Outbound: "direct"},
					{MatchType: singbox.MatchRuleSet, RuleSet: geoipCNSrc, Outbound: "direct"},
				},
			},
			{
				name: "behavior为ipcidr时不可写入nameserver-policy",
				rules: []singbox.RuleEntry{
					{MatchType: singbox.MatchRuleSet, RuleSet: geositeCNIPCIDR, Outbound: "direct"},
					{MatchType: singbox.MatchRuleSet, RuleSet: notCNIPCIDR, Outbound: "proxy"},
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d, err := Assemble("example.com", specs, groups, tc.rules, "proxy", singbox.DefaultDNSConfig())
				if err != nil {
					t.Fatalf("组装失败: %v", err)
				}
				raw, err := RenderClash(d)
				if err != nil {
					t.Fatalf("渲染失败: %v", err)
				}
				doc := parseClash(t, raw)
				if _, exists := doc.DNS.NameserverPol["rule-set:geosite-cn"]; exists {
					t.Errorf("不应注入 rule-set:geosite-cn: %v", doc.DNS.NameserverPol)
				}
				if _, exists := doc.DNS.NameserverPol["rule-set:"+singbox.GeoNotCNTag]; exists {
					t.Errorf("不应注入 rule-set:%s: %v", singbox.GeoNotCNTag, doc.DNS.NameserverPol)
				}
			})
		}
	})

	t.Run("自定义内网DNS与local不混入公网并发池且纯私网旁路由可正常分流", func(t *testing.T) {
		mixedDNS := &singbox.DNSConfig{
			Enabled: true,
			Servers: []singbox.DNSServer{
				{Tag: "local", Type: singbox.DNSTypeLocal},
				{Tag: "ali", Type: singbox.DNSTypeUDP, Server: "223.5.5.5"},
				{Tag: "dnspod", Type: singbox.DNSTypeUDP, Server: "119.29.29.29"},
				{Tag: "corp", Type: singbox.DNSTypeUDP, Server: "10.0.0.53"},
				{Tag: "cf-doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1"},
			},
			Rules: []singbox.DNSRule{
				{DomainSuffix: "corp.internal", Server: "corp"},
				{DomainSuffix: "cn", Server: "ali"},
			},
			Final: "cf-doh",
		}
		d, err := Assemble("example.com", specs, groups, cnRules, "proxy", mixedDNS)
		if err != nil {
			t.Fatalf("组装失败: %v", err)
		}
		raw, err := RenderClash(d)
		if err != nil {
			t.Fatalf("渲染失败: %v", err)
		}
		doc := parseClash(t, raw)
		wantPublic := []string{"223.5.5.5", "119.29.29.29"}
		if !slices.Equal(doc.DNS.DefaultNS, wantPublic) ||
			!slices.Equal(doc.DNS.ProxyServerNS, wantPublic) ||
			!slices.Equal(doc.DNS.DirectNS, wantPublic) {
			t.Errorf("存在公网 DNS 时 default/proxy-server/direct 不应混入内网 DNS: default=%v proxy=%v direct=%v",
				doc.DNS.DefaultNS, doc.DNS.ProxyServerNS, doc.DNS.DirectNS)
		}
		if !slices.Equal(doc.DNS.NameserverPol["+.corp.internal"], []string{"10.0.0.53"}) {
			t.Errorf("内网 DNS 规则不应混入公网 DNS: %v", doc.DNS.NameserverPol["+.corp.internal"])
		}
		if !slices.Equal(doc.DNS.NameserverPol["+.cn"], wantPublic) {
			t.Errorf("+.cn 规则不应混入 system 或内网 DNS: %v", doc.DNS.NameserverPol["+.cn"])
		}
		if !slices.Equal(doc.DNS.Nameserver, wantPublic) {
			t.Errorf("存在公网直连 DNS 时 nameserver 不应混入 system 或内网 DNS: %v", doc.DNS.Nameserver)
		}

		// 仅有私网旁路由 DNS + 远程 DoH 时，黑名单模式下 default/direct/proxy-server/nameserver 回退私网 DNS 且保留 fallback
		lanDNS := &singbox.DNSConfig{
			Enabled: true,
			Servers: []singbox.DNSServer{
				{Tag: "router", Type: singbox.DNSTypeUDP, Server: "192.168.1.1"},
				{Tag: "cf-doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1"},
			},
			Final: "cf-doh",
		}
		d2, err := Assemble("example.com", specs, groups, cnRules, "direct", lanDNS)
		if err != nil {
			t.Fatalf("旁路由组装失败: %v", err)
		}
		raw2, err := RenderClash(d2)
		if err != nil {
			t.Fatalf("旁路由渲染失败: %v", err)
		}
		doc2 := parseClash(t, raw2)
		wantLAN := []string{"192.168.1.1"}
		if !slices.Equal(doc2.DNS.DefaultNS, wantLAN) ||
			!slices.Equal(doc2.DNS.ProxyServerNS, wantLAN) ||
			!slices.Equal(doc2.DNS.DirectNS, wantLAN) ||
			!slices.Equal(doc2.DNS.Nameserver, wantLAN) ||
			!slices.Equal(doc2.DNS.Fallback, []string{"https://1.1.1.1/dns-query#proxy"}) {
			t.Errorf("旁路由黑名单分流结果不符: %+v", doc2.DNS)
		}
	})
}

// TestClashDomainPatterns 校验 DNS 规则域名模式映射：跳过纯关键词（不生成无效 +.keyword），保留含点域名片段。
func TestClashDomainPatterns(t *testing.T) {
	got := clashDomainPatterns(singbox.DNSRule{
		Domain:        "a.example.com, b.example.com",
		DomainSuffix:  ".cn,qq.com",
		DomainKeyword: "alicdn, .bdstatic., cdn.example.com, .sub.foo.org.",
	})
	want := []string{
		"a.example.com",
		"b.example.com",
		"+.cn",
		"+.qq.com",
		"+.cdn.example.com",
		"+.sub.foo.org",
	}
	if !slices.Equal(got, want) {
		t.Errorf("clashDomainPatterns = %v, want %v", got, want)
	}
}

// TestRenderClashPrivateRules 私网/局域网直连规则自动前置、覆盖常见 IPv4/IPv6 CIDR、
// 不与 fake-ip 网段重叠且不与用户规则重复。
func TestRenderClashPrivateRules(t *testing.T) {
	specs := []NodeSpec{nodeSpec(t, "n1", singbox.ProtoVLESS, 20001)}
	rules := []singbox.RuleEntry{
		{MatchType: singbox.MatchIP, MatchMethod: singbox.MethodCIDR, Value: "10.0.0.0/8,192.168.0.0/16", Outbound: "direct"},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodSuffix, Value: "example.org", Outbound: "proxy"},
	}
	d, err := Assemble("example.com", specs, nil, rules, "", singbox.DefaultDNSConfig())
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	doc := parseClash(t, raw)

	// 前置全部私网规则，用户规则紧随其后且相同私网行去重
	wantLen := len(clashPrivateRules) + 2 // DOMAIN-SUFFIX + MATCH
	if len(doc.Rules) != wantLen {
		t.Fatalf("规则条数 = %d, want %d:\n%s", len(doc.Rules), wantLen, strings.Join(doc.Rules, "\n"))
	}
	fakeV4 := netip.MustParsePrefix(doc.DNS.FakeIPRange).Masked()
	fakeV6 := netip.MustParsePrefix(doc.DNS.FakeIPRange6).Masked()
	for i, want := range clashPrivateRules {
		if doc.Rules[i] != want {
			t.Errorf("私网前置规则[%d] = %q, want %q", i, doc.Rules[i], want)
		}
		if !strings.HasSuffix(doc.Rules[i], ",DIRECT,no-resolve") {
			t.Errorf("私网规则应直连且带 no-resolve: %q", doc.Rules[i])
		}
		parts := strings.Split(want, ",")
		prefix := netip.MustParsePrefix(parts[1])
		if prefix.Overlaps(fakeV4) || prefix.Overlaps(fakeV6) {
			t.Errorf("私网 CIDR %s 不得与 fake-ip 网段（%s / %s）重叠", prefix, fakeV4, fakeV6)
		}
	}
	if doc.Rules[len(clashPrivateRules)] != "DOMAIN-SUFFIX,example.org,proxy" {
		t.Errorf("用户规则应紧接在私网规则之后, got %q", doc.Rules[len(clashPrivateRules)])
	}
}

// TestRenderClashDNSRuleRemoteAndDirectDomain 回归验证：
// 1. 规则指向远程 DoH 时必须带 #proxy，且该 DoH 仍纳入黑名单模式 fallback；
// 2. 非分流模式下知名国内 DoH（detour 留空）不误加 #proxy；
// 3. 缺 mihomoUrl 的规则集在 Clash 中跳过，不生成空 URL rule-provider；
// 4. 自定义直连域名路由规则自动进入 fake-ip-filter 与国内 DNS 分流。
func TestRenderClashDNSRuleRemoteAndDirectDomain(t *testing.T) {
	specs := []NodeSpec{nodeSpec(t, "n1", singbox.ProtoVLESS, 20001)}
	groups := []singbox.GroupEntry{{Name: "proxy", Mode: singbox.GroupModeAuto, Members: []string{"n1"}}}
	geositeCNSrc := &singbox.RuleSetSource{
		Tag: singbox.GeoCNTag, URL: "https://example.com/geosite-cn.srs",
		MihomoURL: singbox.GeoCNMihomoURL, MihomoBehavior: "domain",
	}
	singOnlySrc := &singbox.RuleSetSource{
		Tag: "sing-only", URL: "https://example.com/sing-only.srs",
		MihomoURL: "", MihomoBehavior: "domain",
	}
	dnsCfg := &singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{
			{Tag: "ali-doh", Type: singbox.DNSTypeHTTPS, Server: "223.5.5.5", Path: "/dns-query", Detour: "direct"},
			{Tag: "cf-doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1", Path: "/dns-query"},
			{Tag: "google-doh", Type: singbox.DNSTypeHTTPS, Server: "8.8.8.8", Path: "/dns-query"},
		},
		Rules: []singbox.DNSRule{
			{DomainSuffix: "openai.com", Server: "google-doh"},
		},
		Final: "cf-doh",
	}
	rules := []singbox.RuleEntry{
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodSuffix, Value: "szyzh.cc", Outbound: "direct"},
		{MatchType: singbox.MatchDomain, MatchMethod: singbox.MethodExact, Value: "my.corp.net", Outbound: "direct"},
		{MatchType: singbox.MatchRuleSet, RuleSet: singOnlySrc, Outbound: "proxy"},
		{MatchType: singbox.MatchRuleSet, RuleSet: geositeCNSrc, Outbound: "direct"},
	}
	d, err := Assemble("example.com", specs, groups, rules, "direct", dnsCfg)
	if err != nil {
		t.Fatalf("组装失败: %v", err)
	}
	raw, err := RenderClash(d)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	doc := parseClash(t, raw)

	// 1. 规则指向远程 DoH 必须附带 #proxy，且 google-doh 不被移出 fallback
	if got := doc.DNS.NameserverPol["+.openai.com"]; !slices.Equal(got, []string{"https://8.8.8.8/dns-query#proxy"}) {
		t.Errorf("远程 DoH 规则应附带 #proxy: got %v", got)
	}
	if !slices.Contains(doc.DNS.Fallback, "https://8.8.8.8/dns-query#proxy") {
		t.Errorf("被规则引用的远程 DoH 仍应留在 fallback: got %v", doc.DNS.Fallback)
	}
	// 2. 缺 mihomoUrl 的规则集应被跳过
	if _, exists := doc.RuleProviders["sing-only"]; exists {
		t.Errorf("空 mihomoUrl 规则集不应生成 rule-provider: %v", doc.RuleProviders)
	}
	for _, r := range doc.Rules {
		if strings.Contains(r, "sing-only") {
			t.Errorf("空 mihomoUrl 规则集不应输出 RULE-SET 行: %q", r)
		}
	}
	// 3. 自定义直连域名自动进入 fake-ip-filter 与 nameserver-policy
	for _, want := range []string{"+.szyzh.cc", "my.corp.net"} {
		if !slices.Contains(doc.DNS.FakeIPFilter, want) {
			t.Errorf("自定义直连域名 %q 应自动加入 fake-ip-filter: %v", want, doc.DNS.FakeIPFilter)
		}
		if got := doc.DNS.NameserverPol[want]; !slices.Equal(got, []string{"https://223.5.5.5/dns-query"}) {
			t.Errorf("自定义直连域名 %q 应自动走国内 DNS: got %v", want, got)
		}
	}

	// 4. 非分流模式下，知名国内 DoH（detour 留空）作为 final 不应误加 #proxy
	domesticOnly := &singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{{Tag: "ali-doh", Type: singbox.DNSTypeHTTPS, Server: "223.5.5.5", Path: "/dns-query"}},
		Final:   "ali-doh",
	}
	out := clashDNSOf(domesticOnly, "proxy", clashTestTags(), false, clashDNSRouteHints{})
	if !slices.Equal(out.Nameserver, []string{"https://223.5.5.5/dns-query"}) {
		t.Errorf("知名国内 DoH 留空 detour 不应追加 #proxy: got %v", out.Nameserver)
	}
}
