package singbox

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

// 让首选上游一直不应答，另一台用 hosts 返回不同的测试地址。实际执行内核查询，
// 验证第二台无需等待第一台超时，且直接出站、策略组和手工 DNS 规则各自走正确的上游。
func TestServerDNSRouting(t *testing.T) {
	dns := DefaultDNSConfig()
	dns.Strategy = StrategyIPv4Only
	dns.Rules = append(dns.Rules, DNSRule{Domain: "manual.test", Server: "ali"})
	routing := &Routing{Rules: []RuleEntry{
		{MatchType: MatchRuleSet, RuleSet: &RuleSetSource{Tag: GeoCNTag, URL: "https://example.com/cn.srs", MihomoBehavior: "domain"}, Outbound: "direct"},
		{MatchType: MatchDomain, MatchMethod: MethodSuffix, Value: "local.test,manual.test", Outbound: "lan"},
		{MatchType: MatchDomain, MatchMethod: MethodExact, Value: "group.test", Outbound: "direct", FromPolicyGroup: true},
	}}
	cfg, err := BuildConfig(nil, []OutboundEntry{{Tag: "lan", Type: "direct", Config: "{}"}}, routing, dns)
	if err != nil {
		t.Fatal(err)
	}
	mustBuildBox(t, cfg)
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	tests := []struct{ name, want string }{
		{"preset.cn", "192.0.2.1"},
		{"geosite.test", "192.0.2.1"},
		{"www.local.test", "192.0.2.1"},
		{"group.test", "192.0.2.2"},
		{"remote.test", "192.0.2.2"},
		{"manual.test", "192.0.2.3"},
	}
	// 仅替换上游与规则集数据源，保留 BuildConfig 生成的 DNS 规则、顺序和引用。
	// 让首选 ali-doh 与 dnspod-doh 都不应答，验证第三台 ali-h3 无需等待前两台超时即可返回。
	answers := map[string]string{"ali-h3": "192.0.2.1", "google-doh": "192.0.2.2", "ali": "192.0.2.3", "dnspod": "192.0.2.4"}
	servers := cfg.DNS["servers"].([]map[string]any)
	for i, s := range dns.Servers {
		if s.Tag == "ali-doh" || s.Tag == "dnspod-doh" || s.Tag == "cf-doh" {
			servers[i] = map[string]any{"type": "udp", "tag": s.Tag, "server": "127.0.0.1", "server_port": silent.LocalAddr().(*net.UDPAddr).Port}
			continue
		}
		hosts := map[string]string{}
		for _, tt := range tests {
			hosts[tt.name] = answers[s.Tag]
		}
		servers[i] = map[string]any{"type": "hosts", "tag": s.Tag, "predefined": hosts}
	}
	raw, err := json.Marshal(map[string]any{
		"log": map[string]any{"disabled": true},
		"dns": cfg.DNS,
		"route": map[string]any{"rule_set": []any{map[string]any{
			"type": "inline", "tag": GeoCNTag, "rules": []any{map[string]any{"domain": "geosite.test"}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := New(t.TempDir()).boxContext()
	var opts option.Options
	if err := opts.UnmarshalJSONContext(ctx, raw); err != nil {
		t.Fatal(err)
	}
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	resolver := service.FromContext[adapter.DNSRouter](ctx)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queryCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			ips, err := resolver.Lookup(queryCtx, tt.name, adapter.DNSQueryOptions{})
			if err != nil || len(ips) != 1 || ips[0].String() != tt.want {
				t.Fatalf("解析结果 %v, err=%v，预期 %s", ips, err, tt.want)
			}
		})
	}
}

func TestCustomDNSUpstreamsStaySeparate(t *testing.T) {
	dns := DefaultDNSConfig()
	for i, s := range dns.Servers {
		switch s.Tag {
		case "dnspod-doh":
			dns.Servers[i].Path = "/custom"
		case "google-doh":
			dns.Servers[i].Detour = "direct"
		}
	}
	rules := dns.JSON([]RuleEntry{{MatchType: MatchDomain, MatchMethod: MethodExact, Value: "local.test", Outbound: "direct"}})["rules"].([]map[string]any)
	for _, r := range rules {
		if r["action"] != "route" || r["server"] != "ali-doh" {
			t.Fatalf("修改预设服务器后不应将查询同时发给另一台服务器: %v", r)
		}
	}

	// 旧预设（不含 ali-h3）仍保留 ali-doh + dnspod-doh 并发。
	legacy := DefaultDNSConfig()
	legacy.Servers = legacy.Servers[:0]
	for _, s := range DefaultDNSConfig().Servers {
		if s.Tag != aliH3.Tag {
			legacy.Servers = append(legacy.Servers, s)
		}
	}
	legacyRules := legacy.JSON(nil)["rules"].([]map[string]any)
	var evaluated []string
	for _, r := range legacyRules {
		if suffixes, _ := r["domain_suffix"].([]string); r["action"] == "evaluate" && len(suffixes) == 1 && suffixes[0] == "cn" {
			evaluated = append(evaluated, r["server"].(string))
		}
	}
	if len(evaluated) != 2 || evaluated[0] != aliDoH.Tag || evaluated[1] != dnsPodDoH.Tag {
		t.Fatalf("不含 ali-h3 的旧预设应仅并发 ali-doh 与 dnspod-doh，得到 %v", evaluated)
	}
}
