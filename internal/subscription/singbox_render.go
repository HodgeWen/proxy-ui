package subscription

import (
	"fmt"

	"proxy-ui/internal/singbox"
)

// RenderSingBox 渲染 sing-box 客户端配置：TUN 入站、节点出站、策略组、DNS、路由规则与远程规则集
// （优先走策略组下载），结尾补 direct 兜底出站。
func RenderSingBox(d Data) (singbox.Config, error) {
	hasIPv6DomainNode := false
	for _, n := range d.Nodes {
		// 只看 IPv6 附加节点的实际拨号地址。主节点覆盖成 IP 后，不因覆盖前的域名放开 ipv4_only。
		dial, _ := nodeDial(n, d.Server)
		if n.IPv6 && isDomain(dial) {
			hasIPv6DomainNode = true
			break
		}
	}
	proxyGroup := primaryProxyGroup(d)
	cfg := singbox.Config{
		Log:          &singbox.LogConfig{Level: "info", Timestamp: true},
		Experimental: &singbox.Experimental{CacheFile: &singbox.CacheFile{Enabled: true}},
		Inbounds: []any{
			map[string]any{
				"type":         "tun",
				"tag":          "tun-in",
				"address":      []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
				"auto_route":   true,
				"strict_route": true,
			},
		},
	}
	for _, n := range d.Nodes {
		ob, err := nodeOutboundJSON(n, d.Server)
		if err != nil {
			return singbox.Config{}, err
		}
		cfg.Outbounds = append(cfg.Outbounds, ob)
	}
	for _, g := range d.Groups {
		ob, err := singbox.GroupOutboundJSON(g)
		if err != nil {
			return singbox.Config{}, err
		}
		cfg.Outbounds = append(cfg.Outbounds, ob)
	}
	cfg.Outbounds = append(cfg.Outbounds, map[string]any{"type": "direct", "tag": "direct"})

	route := &singbox.RouteConfig{Final: d.Final, AutoDetectInterface: true}
	route.Rules = append(route.Rules, map[string]any{"action": "sniff"})
	if d.DNS != nil && d.DNS.Enabled && len(d.DNS.Servers) > 0 {
		route.Rules = append(route.Rules, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	route.Rules = append(route.Rules, map[string]any{"ip_is_private": true, "outbound": "direct"})
	seen := map[string]bool{}
	var dnsHints singboxDNSRouteHints
	for _, r := range d.Rules {
		rule, refSet, err := singbox.RoutingRuleJSON(r)
		if err != nil {
			return singbox.Config{}, err
		}
		route.Rules = append(route.Rules, rule)
		if r.MatchType == singbox.MatchDomain && r.Outbound == directTag {
			dnsHints.directDomainRules = append(dnsHints.directDomainRules, rule)
		}
		if refSet != nil {
			if !seen[refSet.Tag] {
				seen[refSet.Tag] = true
				// 客户端规则集优先走策略组下载，无策略组时回退 direct
				if proxyGroup != "" {
					refSet.DownloadDetour = proxyGroup
				} else {
					refSet.DownloadDetour = "direct"
				}
				route.RuleSet = append(route.RuleSet, *refSet)
			}
			switch refSet.Tag {
			case singbox.AntiADTag:
				if r.Outbound == singbox.OutboundBlock {
					dnsHints.hasAntiADBlock = true
				}
			case singbox.GeoCNTag:
				if r.Outbound == directTag && r.RuleSet.MihomoBehavior != "ipcidr" {
					dnsHints.hasGeoSiteCNDirect = true
				}
			}
		}
	}
	clientDNS, directResolver := singboxClientDNS(d.DNS, proxyGroup, clientOutboundTags(d), hasIPv6DomainNode, dnsHints)
	cfg.DNS = clientDNS
	if directResolver != "" {
		route.DefaultDomainResolver = directResolver
	}
	if len(route.Rules) > 0 || route.Final != "" || len(route.RuleSet) > 0 || route.DefaultDomainResolver != "" {
		cfg.Route = route
	}
	return cfg, nil
}

// singboxDNSRouteHints 客户端路由规则集与自定义直连域名对 DNS 分流的影响。
type singboxDNSRouteHints struct {
	hasAntiADBlock     bool             // route.rule_set 含 anti-ad 且动作拦截
	hasGeoSiteCNDirect bool             // route.rule_set 含 geosite-cn（域名集）且动作直连
	directDomainRules  []map[string]any // 自定义直连域名路由规则，自动接入国内 DNS 解析避免重复维护
}

// clientOutboundTags 客户端配置里实际存在的出站 tag 集合（节点、策略组与 direct）。
// DNS detour 只有在集合里时才原样保留。
func clientOutboundTags(d Data) map[string]bool {
	tags := map[string]bool{directTag: true}
	for _, n := range d.Nodes {
		tags[n.Tag] = true
	}
	for _, g := range d.Groups {
		tags[g.Name] = true
	}
	return tags
}

// singboxClientDNS 构造客户端专用 DNS 段，并返回应写入 route.default_domain_resolver 的直连解析器 tag：
// 为未显式指定 detour 的远程加密 DNS 补齐代理出口，并确保解析节点/DoH 域名的默认解析器始终直连不死锁；
// 在国内直连分流场景自动注入 anti-ad 拦截与 geosite-cn 直连 DNS 规则，避免国内 .com 域名绕海外 DoH；
// 存在域名型 IPv6 节点且原策略为 ipv4_only 时回落为 prefer_ipv4，保证 AAAA 可解析。
func singboxClientDNS(d *singbox.DNSConfig, proxyGroup string, clientTags map[string]bool, forceIPv6 bool, hints singboxDNSRouteHints) (map[string]any, string) {
	base := d.JSON()
	if base == nil {
		return nil, ""
	}
	if forceIPv6 && d.Strategy == singbox.StrategyIPv4Only {
		base["strategy"] = singbox.StrategyPreferIPv4
	}
	directResolver, needSyntheticLocal := d.DirectResolver()
	rawServers, _ := base["servers"].([]map[string]any)
	domesticDoH := ""
	for i, s := range d.Servers {
		if i >= len(rawServers) {
			break
		}
		entry := rawServers[i]
		isRemote := s.Type == singbox.DNSTypeHTTPS || s.Type == singbox.DNSTypeH3 || s.Type == singbox.DNSTypeTLS
		isDirectEnc := isDirectEncryptedDNS(s)
		if isDirectEnc && domesticDoH == "" {
			domesticDoH = s.Tag
		}
		// 显式 detour 若指向服务端专属出站（客户端没有这个 tag），下发后远程 DNS 无法工作、
		// 甚至被客户端拒绝加载：有代理组时回落到代理组，无代理组时删除悬空 detour（直连）。
		if s.Detour != "" && s.Detour != directTag && !clientTags[s.Detour] {
			if proxyGroup != "" {
				entry["detour"] = proxyGroup
			} else {
				delete(entry, "detour")
			}
		}
		if s.Detour == "" && proxyGroup != "" && isRemote && !isDirectEnc {
			entry["detour"] = proxyGroup
		}
		if s.Tag != directResolver && s.Type != singbox.DNSTypeLocal && s.Server != "" &&
			!singbox.IsIPAddr(s.Server) {
			entry["domain_resolver"] = directResolver
		}
	}
	if needSyntheticLocal {
		rawServers = append(rawServers, map[string]any{"type": singbox.DNSTypeLocal, "tag": directResolver})
	}
	base["servers"] = rawServers

	effectiveFinal := d.Final
	if effectiveFinal == "" && len(d.Servers) > 0 {
		effectiveFinal = d.Servers[0].Tag
	}
	domesticTarget := domesticDoH
	if domesticTarget == "" && !needSyntheticLocal {
		domesticTarget = directResolver
	}

	rawRules, _ := base["rules"].([]map[string]any)
	var finalRules []map[string]any
	if hints.hasAntiADBlock {
		finalRules = append(finalRules, map[string]any{
			"action":   "reject",
			"rule_set": []string{singbox.AntiADTag},
		})
	}
	finalRules = append(finalRules, rawRules...)
	if domesticTarget != "" && domesticTarget != effectiveFinal {
		// 对用户手工已配置的 DNS 规则去重，避免同一域名条件重复输出
		seenDirect := map[string]bool{}
		for _, r := range rawRules {
			for _, field := range []string{"domain", "domain_suffix", "domain_keyword", "domain_regex"} {
				if vals, ok := r[field].([]string); ok {
					for _, v := range vals {
						seenDirect[field+"\x00"+v] = true
					}
				}
			}
		}
		for _, r := range hints.directDomainRules {
			dnsRule := map[string]any{"action": "route", "server": domesticTarget}
			for _, field := range []string{"domain", "domain_suffix", "domain_keyword", "domain_regex"} {
				if vals, ok := r[field].([]string); ok {
					var uniq []string
					for _, v := range vals {
						if !seenDirect[field+"\x00"+v] {
							seenDirect[field+"\x00"+v] = true
							uniq = append(uniq, v)
						}
					}
					if len(uniq) > 0 {
						dnsRule[field] = uniq
					}
				}
			}
			if len(dnsRule) > 2 {
				finalRules = append(finalRules, dnsRule)
			}
		}
		if hints.hasGeoSiteCNDirect {
			finalRules = append(finalRules, map[string]any{
				"action":   "route",
				"rule_set": []string{singbox.GeoCNTag},
				"server":   domesticTarget,
			})
		}
	}
	if len(finalRules) > 0 {
		base["rules"] = finalRules
		base["independent_cache"] = true
	}
	return base, directResolver
}

// nodeOutboundJSON 把订阅节点映射为 sing-box 客户端出站 JSON 对象。
// 节点出站保持自包含、不绑定具体 domain_resolver tag，域名解析交由 route.default_domain_resolver 兜底，
// 避免提取出站时脱离 dns 段引发 domain resolver not found。
func nodeOutboundJSON(n Node, defaultServer string) (map[string]any, error) {
	// origin 只用于 SNI / Host 回落；中转覆盖后的 dial 才写入主节点 server。
	origin := nodeServer(n, defaultServer)
	server, port := nodeDial(n, defaultServer)
	ob := map[string]any{"tag": n.Tag, "server": server, "server_port": port}
	switch c := n.Config.(type) {
	case *singbox.VLESSConfig:
		ob["type"] = singbox.ProtoVLESS
		ob["uuid"] = n.Cred.UUID
		if flow := c.UserFlow(n.Cred); flow != "" {
			ob["flow"] = flow
		}
		hostFallback := ""
		if c.Reality.Enabled {
			sni := c.RealitySNI()
			// HTTP Host 跟服务端 writeTransport 一样用证书域名，不用 Reality 握手域名。
			hostFallback = singbox.ConcreteServerName(c.TLS.ServerName)
			ob["tls"] = map[string]any{
				"enabled":     true,
				"server_name": sni,
				"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
				"reality": map[string]any{
					"enabled":    true,
					"public_key": c.Reality.PublicKey,
					"short_id":   c.Reality.ShortID,
				},
			}
		} else {
			hostFallback = resolveClientSNI(c.TLS.ServerName, origin, defaultServer)
			if tls := clientTLS(c.TLS, origin, defaultServer, false, n.Insecure); tls != nil {
				ob["tls"] = tls
			}
		}
		if err := writeClientTransport(ob, singbox.TransportOf(c), hostFallback); err != nil {
			return nil, err
		}
	case *singbox.Hysteria2Config:
		ob["type"] = singbox.ProtoHysteria2
		ob["password"] = n.Cred.Password
		if c.ObfsEnabled && c.ObfsPassword != "" {
			ob["obfs"] = map[string]any{"type": "salamander", "password": c.ObfsPassword}
		}
		// 带宽声明让客户端改用 Brutal；入站开启「忽略客户端带宽」时服务端已强制 BBR，不再下发
		if !c.IgnoreClientBandwidth {
			if c.UpMbps > 0 {
				ob["up_mbps"] = c.UpMbps
			}
			if c.DownMbps > 0 {
				ob["down_mbps"] = c.DownMbps
			}
		}
		// 默认档位 standard 省略，兼容不支持 bbr_profile 的旧版 sing-box 客户端
		if c.BBRProfile != "" && c.BBRProfile != singbox.BBRProfileStandard {
			ob["bbr_profile"] = c.BBRProfile
		}
		ob["tls"] = clientTLS(c.TLS, origin, defaultServer, true, n.Insecure)
	case *singbox.TUICConfig:
		ob["type"] = singbox.ProtoTUIC
		ob["uuid"] = n.Cred.UUID
		ob["password"] = n.Cred.Password
		if c.CongestionControl != "" {
			ob["congestion_control"] = c.CongestionControl
		}
		tls := clientTLS(c.TLS, origin, defaultServer, true, n.Insecure)
		if _, ok := tls["alpn"]; !ok {
			tls["alpn"] = []string{"h3"}
		}
		ob["tls"] = tls
	case *singbox.AnyTLSConfig:
		ob["type"] = singbox.ProtoAnyTLS
		ob["password"] = n.Cred.Password
		ob["tls"] = clientTLS(c.TLS, origin, defaultServer, true, n.Insecure)
	case *singbox.TrojanConfig:
		ob["type"] = singbox.ProtoTrojan
		ob["password"] = n.Cred.Password
		if tls := clientTLS(c.TLS, origin, defaultServer, false, n.Insecure); tls != nil {
			ob["tls"] = tls
		}
		if err := writeClientTransport(ob, singbox.TransportOf(c), resolveClientSNI(c.TLS.ServerName, origin, defaultServer)); err != nil {
			return nil, err
		}
	case *singbox.VMessConfig:
		ob["type"] = singbox.ProtoVMess
		ob["uuid"] = n.Cred.UUID
		if tls := clientTLS(c.TLS, origin, defaultServer, false, n.Insecure); tls != nil {
			ob["tls"] = tls
		}
		if err := writeClientTransport(ob, singbox.TransportOf(c), resolveClientSNI(c.TLS.ServerName, origin, defaultServer)); err != nil {
			return nil, err
		}
	case *singbox.ShadowsocksConfig:
		ob["type"] = singbox.ProtoShadowsocks
		method := c.Method
		if method == "" {
			method = "2022-blake3-aes-128-gcm"
		}
		ob["method"] = method
		if _, is2022 := singbox.SSKeyLength(method); is2022 {
			// Shadowsocks-2022 多用户：客户端密码必须是「入站 PSK:用户密钥」，
			// 入站 PSK 持久化在入站配置里，缺一握手必然失败。
			ob["password"] = c.PSK + ":" + n.Cred.Password
			return ob, nil
		}
		ob["password"] = n.Cred.Password
	default:
		return nil, fmt.Errorf("节点 %s: 配置类型不符: %T", n.Tag, n.Config)
	}
	return ob, nil
}

// writeClientTransport 写入客户端 transport。Host 显式值优先，否则用调用方给的回落值（不用中转地址）。
func writeClientTransport(ob map[string]any, stream singbox.Stream, sni string) error {
	host := stream.Host
	if host == "" {
		host = sni
	}
	transport, err := singbox.ClientTransport(stream, host)
	if err != nil {
		return err
	}
	if transport != nil {
		ob["transport"] = transport
	}
	return nil
}

// clientTLS 渲染客户端 TLS 对象；SNI 未配置或为通配符时用具体主域名兜底。
// forceEnabled 用于必须 TLS 的协议，未启用且不强制时返回 nil；insecure 用于自签证书跳过校验。
func clientTLS(t singbox.TLSConfig, server, defaultServer string, forceEnabled, insecure bool) map[string]any {
	if !t.Enabled && !forceEnabled {
		return nil
	}
	tls := map[string]any{
		"enabled":     true,
		"server_name": resolveClientSNI(t.ServerName, server, defaultServer),
	}
	if len(t.ALPN) > 0 {
		tls["alpn"] = t.ALPN
	}
	if insecure {
		tls["insecure"] = true
	}
	return tls
}
