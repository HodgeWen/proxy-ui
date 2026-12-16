package singbox

import (
	"fmt"
	"slices"
	"strings"
)

// CertMaterial 证书解析结果：本机给路径，远程节点给内联 PEM（二选一）。
type CertMaterial struct {
	CertPath string
	KeyPath  string
	CertPEM  string
	KeyPEM   string
}

// CertResolver 把面板存储证书 ID 解析为证书材料（路径或内联 PEM，由 api 按目标服务器给出）。
type CertResolver func(certID uint) (CertMaterial, error)

// InboundUserEntry 入站内的一个用户（凭据 + 用户名）。
type InboundUserEntry struct {
	Name       string     // 用户名（内核统计 user 名、客户端节点名）
	Credential Credential // 该用户凭据
}

// InboundEntry 聚合生成的入站条目（Config 为连接层配置 JSON 原文）。
type InboundEntry struct {
	Tag      string             // sing-box inbound tag（入站名称）
	Protocol string             // 入站协议
	Listen   string             // 监听地址
	Port     int                // 监听端口
	Config   string             // 连接层配置 JSON
	Users    []InboundUserEntry // 该入站下的启用用户
	Cert     CertResolver       // 面板存储证书解析（managed 模式证书使用）
}

// OutboundEntry 聚合生成的出站条目（Config 为 type/tag 之外字段的 JSON 对象）。
type OutboundEntry struct {
	Tag    string // sing-box outbound tag（取出站名称）
	Type   string // 出站类型：direct 或自定义出站协议
	Config string // 出站配置 JSON 对象
}

// BuildConfig 聚合启用中的入站/出站/路由生成完整内核配置（日志、统计服务、缓存文件、
// DNS 与 direct 兜底出站自动包含）；routing 为 nil 或全空时不生成 route 段。
func BuildConfig(inbounds []InboundEntry, outbounds []OutboundEntry, routing *Routing, dns *DNSConfig) (Config, error) {
	cfg := MinConfig()
	cfg.Outbounds = nil // 出站全部由条目聚合，无 direct 出站时末尾补兜底
	// 统计服务只统计真正生效的入站与用户（与配置一致，避免读到残留计数器）
	var statsInbounds, statsUsers []string
	for _, e := range inbounds {
		parsed, err := ParseInboundConfig(e.Protocol, e.Config)
		if err != nil {
			return Config{}, fmt.Errorf("入站 %s: %w", e.Tag, err)
		}
		in, err := inboundJSON(e, parsed)
		if err != nil {
			return Config{}, fmt.Errorf("入站 %s: %w", e.Tag, err)
		}
		cfg.Inbounds = append(cfg.Inbounds, in)
		statsInbounds = append(statsInbounds, e.Tag)
		for _, u := range e.Users {
			statsUsers = append(statsUsers, u.Name)
		}
	}
	cfg.Experimental.V2RayAPI.Stats.Inbounds = statsInbounds
	cfg.Experimental.V2RayAPI.Stats.Users = statsUsers

	hasDirect := false
	directOutbounds := map[string]bool{}
	for _, e := range outbounds {
		ob, err := outboundJSON(e)
		if err != nil {
			return Config{}, err
		}
		if e.Tag == "direct" {
			hasDirect = true
		}
		if e.Type == "direct" {
			directOutbounds[e.Tag] = true
		}
		cfg.Outbounds = append(cfg.Outbounds, ob)
	}
	if !hasDirect {
		directOutbounds["direct"] = true
	}
	var directRules []RuleEntry
	if routing != nil {
		for _, rule := range routing.Rules {
			if directOutbounds[rule.Outbound] && !rule.FromPolicyGroup {
				directRules = append(directRules, rule)
			}
		}
	}
	serverDNS, directResolver, needRouteResolve := dns.serverJSON(directRules)
	cfg.DNS = serverDNS
	if routing != nil {
		if err := applyRouting(&cfg, routing, directOutbounds, needRouteResolve); err != nil {
			return Config{}, err
		}
	}
	if !hasDirect {
		// direct 兜底出站：无任何 direct 出站时补齐，供路由规则引用
		cfg.Outbounds = append(cfg.Outbounds, map[string]any{"type": "direct", "tag": "direct"})
	}
	// 启用 DNS 时将 route.default_domain_resolver 指向直连解析器（防止解析上游出站域名死锁），
	// 若存在 DNS 分流规则或 dns.final 不同于默认直连解析器，再对走 direct 兜底的流量补 action: resolve，
	// 避免 direct 出站跳过 dns.rules / dns.final 直接落回固定 transport。
	if directResolver != "" {
		if cfg.Route == nil {
			cfg.Route = &RouteConfig{}
		}
		cfg.Route.DefaultDomainResolver = directResolver
		if needRouteResolve && finalIsDirect(&cfg, directOutbounds) {
			cfg.Route.Rules = append(cfg.Route.Rules, map[string]any{"action": "resolve"})
		}
	}
	return cfg, nil
}

// applyRouting 把策略组出站与路由规则写入配置，校验出站引用与策略组循环引用。
func applyRouting(cfg *Config, routing *Routing, directOutbounds map[string]bool, needRouteResolve bool) error {
	tags := map[string]bool{"direct": true} // direct 兜底视为始终可用
	for _, ob := range cfg.Outbounds {
		if tag, _ := ob["tag"].(string); tag != "" {
			tags[tag] = true
		}
	}
	groupTags := map[string]bool{}
	for _, g := range routing.Groups {
		if tags[g.Name] {
			return fmt.Errorf("策略组 %s 与出站同名", g.Name)
		}
		groupTags[g.Name] = true
	}
	for _, g := range routing.Groups {
		for _, m := range g.Members {
			if m == g.Name {
				return fmt.Errorf("策略组 %s 不能引用自身", g.Name)
			}
			if !tags[m] && !groupTags[m] {
				return fmt.Errorf("策略组 %s 的成员 %s 不存在", g.Name, m)
			}
		}
	}
	if err := detectGroupCycle(routing.Groups); err != nil {
		return err
	}
	for _, g := range routing.Groups {
		ob, err := GroupOutboundJSON(g)
		if err != nil {
			return err
		}
		cfg.Outbounds = append(cfg.Outbounds, ob)
	}
	route := &RouteConfig{}
	seen := map[string]bool{}
	var ruleSets []RuleSetConfig
	for _, r := range routing.Rules {
		if r.Outbound != OutboundBlock && !tags[r.Outbound] && !groupTags[r.Outbound] {
			return fmt.Errorf("规则 %s 的出站 %s 不存在", r.Value, r.Outbound)
		}
		rule, refSet, err := RoutingRuleJSON(r)
		if err != nil {
			return err
		}
		if needRouteResolve && directOutbounds[r.Outbound] && shouldPreResolve(r) {
			route.Rules = append(route.Rules, resolveRuleFor(rule))
		}
		route.Rules = append(route.Rules, rule)
		if refSet != nil && !seen[refSet.Tag] {
			seen[refSet.Tag] = true
			ruleSets = append(ruleSets, *refSet)
		}
	}
	route.RuleSet = ruleSets
	if routing.Final != "" {
		if !tags[routing.Final] && !groupTags[routing.Final] {
			return fmt.Errorf("兜底出站 %s 不存在", routing.Final)
		}
		route.Final = routing.Final
	}
	if len(route.Rules) > 0 || route.Final != "" || len(route.RuleSet) > 0 {
		cfg.Route = route
	}
	return nil
}

// shouldPreResolve 判断直连路由规则是否需要在进入 direct 出站前触发 action: resolve：
// IP 规则与纯 ipcidr 规则集在域名未解析前不会命中，无需重复前置 resolve。
func shouldPreResolve(r RuleEntry) bool {
	if r.MatchType == MatchIP {
		return false
	}
	if r.MatchType == MatchRuleSet && r.RuleSet != nil && r.RuleSet.MihomoBehavior == "ipcidr" {
		return false
	}
	return true
}

// resolveRuleFor 复制一条路由规则的匹配条件并改写动作为 resolve（走 dns.rules 与 dns.final）。
func resolveRuleFor(rule map[string]any) map[string]any {
	resolved := make(map[string]any, len(rule))
	for k, v := range rule {
		if k != "outbound" && k != "action" {
			resolved[k] = v
		}
	}
	resolved["action"] = "resolve"
	return resolved
}

// finalIsDirect 判断未命中任何路由规则的兜底出站是否为 direct 类型出站。
func finalIsDirect(cfg *Config, directOutbounds map[string]bool) bool {
	if cfg.Route != nil && cfg.Route.Final != "" {
		return directOutbounds[cfg.Route.Final]
	}
	if len(cfg.Outbounds) == 0 {
		return false
	}
	firstTag, _ := cfg.Outbounds[0]["tag"].(string)
	return directOutbounds[firstTag]
}

// FindGroupCycle 返回第一条策略组循环引用链（组名按引用顺序排列，末尾重复环上起点以闭合）；
// 无循环返回 nil。内核与客户端都会拒绝加载循环引用的组，配置生成与订阅下发均需据此清理。
func FindGroupCycle(groups []GroupEntry) []string {
	members := make(map[string][]string, len(groups))
	for _, g := range groups {
		members[g.Name] = g.Members
	}
	const visiting, done = 1, 2
	state := make(map[string]int, len(groups))
	var path []string
	var cycle []string
	var visit func(name string) bool
	visit = func(name string) bool {
		state[name] = visiting
		path = append(path, name)
		for _, m := range members[name] {
			if _, isGroup := members[m]; !isGroup {
				continue
			}
			switch state[m] {
			case visiting:
				cycle = append(append([]string(nil), path[slices.Index(path, m):]...), m)
				return true
			case done:
				continue
			}
			if visit(m) {
				return true
			}
		}
		path = path[:len(path)-1]
		state[name] = done
		return false
	}
	for _, g := range groups {
		if state[g.Name] != 0 {
			continue
		}
		if visit(g.Name) {
			return cycle
		}
	}
	return nil
}

// BreakGroupCycles 剔除策略组之间闭合循环的成员引用（保留其余成员与声明顺序），
// 返回可被内核与客户端加载的组列表；无循环时原样返回。订阅渲染用它兜住历史脏数据：
// 写入侧已拦截循环，但旧库里可能已经存在。
func BreakGroupCycles(groups []GroupEntry) []GroupEntry {
	out := make([]GroupEntry, len(groups))
	copy(out, groups)
	for {
		cycle := FindGroupCycle(out)
		if cycle == nil {
			return out
		}
		// 剔除环上最后一条边（cycle[len-2] → cycle[len-1]），即闭合环的那条引用
		from, to := cycle[len(cycle)-2], cycle[len(cycle)-1]
		if from == to { // 自引用：剔除自身成员
			for i := range out {
				if out[i].Name != from {
					continue
				}
				out[i].Members = removeMember(out[i].Members, to)
				break
			}
			continue
		}
		for i := range out {
			if out[i].Name == from {
				out[i].Members = removeMember(out[i].Members, to)
				break
			}
		}
	}
}

// removeMember 从成员列表剔除指定 tag（返回新切片）。
func removeMember(members []string, tag string) []string {
	out := make([]string, 0, len(members))
	for _, m := range members {
		if m != tag {
			out = append(out, m)
		}
	}
	return out
}

// detectGroupCycle 以 DFS 检测策略组间循环引用。
func detectGroupCycle(groups []GroupEntry) error {
	if cycle := FindGroupCycle(groups); cycle != nil {
		return fmt.Errorf("策略组 %s 存在循环引用", strings.Join(cycle, " → "))
	}
	return nil
}
