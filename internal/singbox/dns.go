package singbox

import (
	"net/netip"
	"slices"
	"strings"
)

// DNS 配置：面板侧（服务端 route/dns 段）与客户端订阅共用同一份结构。
//
// 设计口径：只暴露真正影响分流效果的项——默认域名策略、几组 DNS 服务器与一组
// 按域名的分流规则；不堆砌内核全部 DNS 开关（缓存开关等内核默认已合理）。
type DNSConfig struct {
	Enabled  bool        `json:"enabled"`            // 是否启用自定义 DNS（关闭则不生成 dns/route.default_domain_resolver 段）
	Strategy string      `json:"strategy,omitempty"` // 默认域名解析策略：prefer_ipv4 / prefer_ipv6 / ipv4_only / ipv6_only
	Servers  []DNSServer `json:"servers"`            // DNS 服务器列表（首个为默认，除非 Final 指定）
	Rules    []DNSRule   `json:"rules"`              // 按域名分流的规则（自上而下匹配）
	Final    string      `json:"final,omitempty"`    // 默认 DNS 服务器 tag，空则取首个
}

// DNS 服务器类型。
const (
	DNSTypeUDP   = "udp"   // 明文 UDP
	DNSTypeTCP   = "tcp"   // 明文 TCP
	DNSTypeTLS   = "tls"   // DoT
	DNSTypeHTTPS = "https" // DoH
	DNSTypeH3    = "h3"    // DoH3
	DNSTypeLocal = "local" // 系统本地 DNS
)

// SupportedDNSTypes 支持的 DNS 服务器类型列表。
var SupportedDNSTypes = []string{DNSTypeUDP, DNSTypeTCP, DNSTypeTLS, DNSTypeHTTPS, DNSTypeH3, DNSTypeLocal}

// DNS 域名解析策略。
const (
	StrategyPreferIPv4 = "prefer_ipv4"
	StrategyPreferIPv6 = "prefer_ipv6"
	StrategyIPv4Only   = "ipv4_only"
	StrategyIPv6Only   = "ipv6_only"
)

// SupportedDNSStrategies 支持的域名解析策略列表。
var SupportedDNSStrategies = []string{StrategyPreferIPv4, StrategyPreferIPv6, StrategyIPv4Only, StrategyIPv6Only}

// DNSServer 单个 DNS 服务器定义。
type DNSServer struct {
	Tag             string `json:"tag"`                  // 服务器 tag（规则与 final 引用）
	Type            string `json:"type"`                 // 类型：udp/tcp/tls/https/h3/local
	Server          string `json:"server,omitempty"`     // 服务器地址（local 类型留空）
	ServerPort      int    `json:"serverPort,omitempty"` // 端口，空则按类型默认（53/853/443）
	Path            string `json:"path,omitempty"`       // DoH 路径，默认 /dns-query
	Detour          string `json:"detour,omitempty"`     // 经由此出站发起查询（如走代理防污染），空为直连
	FromPolicyGroup bool   `json:"-"`                    // 服务端将策略组映射为直连，不改变该上游的 DNS 分流用途
}

// DNSRule 按域名把查询分流到指定 DNS 服务器。
type DNSRule struct {
	Domain        string `json:"domain,omitempty"`        // 精确域名（逗号分隔多值）
	DomainSuffix  string `json:"domainSuffix,omitempty"`  // 域名后缀（逗号分隔多值）
	DomainKeyword string `json:"domainKeyword,omitempty"` // 域名关键字（逗号分隔多值）
	Server        string `json:"server"`                  // 目标 DNS 服务器 tag
}

// DNS 预设 ID。
const (
	DNSPresetDirect        = "direct"      // 全部走本地/运营商 DNS（最简单，易被污染）
	DNSPresetAntiPoll      = "anti_poll"   // 国内域名走国内 DNS、其余走 DoH（防污染）
	DNSPresetRemoteDoH     = "remote_doh"  // 全部走 DoH（隐私优先）
	DNSPresetDualStackIPv6 = "prefer_ipv6" // 国内外分流且优先 IPv6 解析
)

// DNSPreset DNS 预设定义：一键填充 Servers/Rules/Final。
type DNSPreset struct {
	ID          string    `json:"id"`          // 预设 ID
	Name        string    `json:"name"`        // 名称
	Description string    `json:"description"` // 说明
	Config      DNSConfig `json:"config"`      // 预设配置（Enabled 由调用方置位）
}

// 仅完整保留预设端点和出站的组合才参与并发。用户自定义的服务器和规则保持原有指向。
var (
	aliDoH        = DNSServer{Tag: "ali-doh", Type: DNSTypeHTTPS, Server: "223.5.5.5", ServerPort: 443, Path: "/dns-query", Detour: "direct"}
	dnsPodDoH     = DNSServer{Tag: "dnspod-doh", Type: DNSTypeHTTPS, Server: "1.12.12.12", ServerPort: 443, Path: "/dns-query", Detour: "direct"}
	aliH3         = DNSServer{Tag: "ali-h3", Type: DNSTypeH3, Server: "223.6.6.6", ServerPort: 443, Path: "/dns-query", Detour: "direct"}
	cfDoH         = DNSServer{Tag: "cf-doh", Type: DNSTypeHTTPS, Server: "1.1.1.1", ServerPort: 443, Path: "/dns-query"}
	googleDoH     = DNSServer{Tag: "google-doh", Type: DNSTypeHTTPS, Server: "8.8.8.8", ServerPort: 443, Path: "/dns-query"}
	domesticRules = []DNSRule{
		{DomainSuffix: "cn", Server: aliDoH.Tag},
		{DomainSuffix: "qq.com,baidu.com,taobao.com,jd.com,bilibili.com", Server: aliDoH.Tag},
	}
)

func splitDNSConfig(strategy string) DNSConfig {
	return DNSConfig{
		Strategy: strategy,
		Servers: []DNSServer{
			{Tag: "ali", Type: DNSTypeUDP, Server: "223.5.5.5", ServerPort: 53},
			{Tag: "dnspod", Type: DNSTypeUDP, Server: "119.29.29.29", ServerPort: 53},
			aliDoH, dnsPodDoH, aliH3, cfDoH, googleDoH,
		},
		Rules: slices.Clone(domesticRules),
		Final: cfDoH.Tag,
	}
}

// DNSPresets 内置 DNS 预设列表。
var DNSPresets = []DNSPreset{
	{
		ID: DNSPresetDirect, Name: "本地 DNS（最简单）",
		Description: "由系统本地 DNS 解析，结果取决于当前网络和系统设置",
		Config: DNSConfig{
			Strategy: StrategyPreferIPv4,
			Servers:  []DNSServer{{Tag: "local", Type: DNSTypeLocal}},
			Final:    "local",
		},
	},
	{
		ID: DNSPresetAntiPoll, Name: "国内外分流（推荐）",
		Description: "国内直连域名并发查询阿里/腾讯 DoH 与阿里 DoH3，UDP 用于引导解析。海外域名按客户端分流策略解析",
		Config:      splitDNSConfig(StrategyPreferIPv4),
	},
	{
		ID: DNSPresetRemoteDoH, Name: "全部 DoH（隐私优先）",
		Description: "默认并发查询 Cloudflare 与 Google DoH，节点地址单独解析",
		Config: DNSConfig{
			Strategy: StrategyPreferIPv4,
			Servers:  []DNSServer{cfDoH, googleDoH},
			Final:    cfDoH.Tag,
		},
	},
	{
		ID: DNSPresetDualStackIPv6, Name: "双栈 IPv6 优先",
		Description: "沿用国内外分流，sing-box 优先使用 IPv6，Mihomo 开启双栈",
		Config:      splitDNSConfig(StrategyPreferIPv6),
	},
}

// IsEncrypted 判断服务器是否使用加密 DNS 协议。
func (s DNSServer) IsEncrypted() bool {
	return s.Type == DNSTypeHTTPS || s.Type == DNSTypeH3 || s.Type == DNSTypeTLS
}

// IsDirectEncrypted 识别显式直连或未指定出站的国内公共加密 DNS。
func (s DNSServer) IsDirectEncrypted() bool {
	if !s.IsEncrypted() || s.FromPolicyGroup {
		return false
	}
	if s.Detour != "" {
		return s.Detour == "direct"
	}
	switch strings.ToLower(strings.Trim(strings.TrimSpace(s.Server), "[]")) {
	case "223.5.5.5", "223.6.6.6", "1.12.12.12", "120.53.53.53", "dns.alidns.com", "doh.pub", "dot.pub":
		return true
	}
	return false
}

// DomesticDoHBackups 只为未改动的国内预设规则返回参与并发查询的备用加密 DNS 服务器。
func (d *DNSConfig) DomesticDoHBackups(rule DNSRule) []DNSServer {
	if !slices.Contains(domesticRules, rule) {
		return nil
	}
	return d.domesticDoHBackups()
}

func (d *DNSConfig) domesticDoHBackups() []DNSServer {
	if !slices.Contains(d.Servers, aliDoH) || !slices.Contains(d.Servers, dnsPodDoH) {
		return nil
	}
	backups := []DNSServer{dnsPodDoH}
	if slices.Contains(d.Servers, aliH3) {
		backups = append(backups, aliH3)
	}
	return backups
}

// RemoteDoHBackup 只为预设的默认海外 DoH 返回第二台并发查询的服务器。
func (d *DNSConfig) RemoteDoHBackup() (DNSServer, bool) {
	return googleDoH, d.Final == cfDoH.Tag && slices.Contains(d.Servers, cfDoH) && slices.Contains(d.Servers, googleDoH)
}

// DefaultDNSConfig 默认 DNS 配置（国内外分流预设，返回独立切片副本避免污染全局预设）。
func DefaultDNSConfig() *DNSConfig {
	cfg := DNSPresets[1].Config
	cfg.Enabled = true
	cfg.Servers = slices.Clone(cfg.Servers)
	cfg.Rules = slices.Clone(cfg.Rules)
	return &cfg
}

// Normalize 规范化 DNS 配置：去除各字段首尾空白，并清理不适用字段。
func (d *DNSConfig) Normalize() {
	if d == nil {
		return
	}
	d.Strategy = strings.TrimSpace(d.Strategy)
	d.Final = strings.TrimSpace(d.Final)
	for i := range d.Servers {
		s := &d.Servers[i]
		s.Tag = strings.TrimSpace(s.Tag)
		s.Type = strings.TrimSpace(s.Type)
		s.Server = strings.TrimSpace(s.Server)
		s.Path = strings.TrimSpace(s.Path)
		s.Detour = strings.TrimSpace(s.Detour)
		if s.Type == DNSTypeLocal {
			s.Server = ""
			s.ServerPort = 0
			s.Path = ""
		} else if s.Type != DNSTypeHTTPS && s.Type != DNSTypeH3 {
			s.Path = ""
		}
	}
	for i := range d.Rules {
		r := &d.Rules[i]
		r.Domain = strings.TrimSpace(r.Domain)
		r.DomainSuffix = strings.TrimSpace(r.DomainSuffix)
		r.DomainKeyword = strings.TrimSpace(r.DomainKeyword)
		r.Server = strings.TrimSpace(r.Server)
	}
}

// Validate 校验 DNS 配置：服务器 tag 唯一且非空、类型/端口/路径合法、规则条件与引用有效。
func (d *DNSConfig) Validate() error {
	if d == nil || !d.Enabled {
		return nil
	}
	if d.Strategy != "" && !contains(SupportedDNSStrategies, d.Strategy) {
		return &FieldError{Field: "dns.strategy", Msg: "不支持的域名解析策略: " + d.Strategy}
	}
	if len(d.Servers) == 0 {
		return &FieldError{Field: "dns.servers", Msg: "启用 DNS 时至少需要一个 DNS 服务器"}
	}
	tags := make(map[string]bool, len(d.Servers))
	for _, s := range d.Servers {
		tag := strings.TrimSpace(s.Tag)
		if tag == "" {
			return &FieldError{Field: "dns.servers", Msg: "DNS 服务器 tag 不能为空"}
		}
		if tags[tag] {
			return &FieldError{Field: "dns.servers", Msg: "DNS 服务器 tag 重复: " + tag}
		}
		tags[tag] = true
		if !contains(SupportedDNSTypes, s.Type) {
			return &FieldError{Field: "dns.servers", Msg: "不支持的 DNS 服务器类型: " + s.Type}
		}
		if s.Type != DNSTypeLocal && strings.TrimSpace(s.Server) == "" {
			return &FieldError{Field: "dns.servers", Msg: "DNS 服务器 " + tag + " 缺少服务器地址"}
		}
		if s.ServerPort < 0 || s.ServerPort > 65535 {
			return &FieldError{Field: "dns.servers", Msg: "DNS 服务器 " + tag + " 端口须在 1~65535 之间"}
		}
		if (s.Type == DNSTypeHTTPS || s.Type == DNSTypeH3) && s.Path != "" && !strings.HasPrefix(s.Path, "/") {
			return &FieldError{Field: "dns.servers", Msg: "DNS 服务器 " + tag + " 的 DoH 路径须以 / 开头"}
		}
	}
	if d.Final != "" && !tags[d.Final] {
		return &FieldError{Field: "dns.final", Msg: "默认 DNS 服务器不存在: " + d.Final}
	}
	for _, r := range d.Rules {
		if !tags[r.Server] {
			return &FieldError{Field: "dns.rules", Msg: "DNS 规则引用的服务器不存在: " + r.Server}
		}
		if len(SplitRuleValue(r.Domain)) == 0 && len(SplitRuleValue(r.DomainSuffix)) == 0 && len(SplitRuleValue(r.DomainKeyword)) == 0 {
			return &FieldError{Field: "dns.rules", Msg: "DNS 分流规则至少需要填写精确域名、域名后缀或域名关键字中的一项"}
		}
	}
	return nil
}

// DirectResolver 返回可用于 route.default_domain_resolver 与域名型 DNS 解析的直连服务器 tag：
// 优先选取无 detour 的 local 或纯 IP 明文 UDP/TCP 服务器；均不满足时返回不与现有服务器冲突的
// 合成 local tag（synthetic=true，调用方需在 dns.servers 末尾追加该 local 服务器）。
// 未启用 DNS 或无服务器时返回空串。
func (d *DNSConfig) DirectResolver() (tag string, synthetic bool) {
	if d == nil || !d.Enabled || len(d.Servers) == 0 {
		return "", false
	}
	usedTags := make(map[string]bool, len(d.Servers))
	for _, s := range d.Servers {
		usedTags[s.Tag] = true
		if tag != "" || s.Detour != "" {
			continue
		}
		// 直连默认解析器必须能无需自身再做域名解析：local 或纯 IP 地址的 udp/tcp
		if s.Type == DNSTypeLocal ||
			((s.Type == DNSTypeUDP || s.Type == DNSTypeTCP) && IsIPAddr(s.Server)) {
			tag = s.Tag
		}
	}
	if tag != "" {
		return tag, false
	}
	tag = "dns-local"
	for usedTags[tag] {
		tag += "-fallback"
	}
	return tag, true
}

// serverJSON 渲染服务端内核使用的 dns 段，同时返回直连默认解析器 tag 与是否需要借助
// 路由 action: resolve 让直连出站目标走 dns.rules / dns.final。
//
// sing-box 1.14 的远程 DNS transport 强制 DirectResolver，无 detour 的域名型 DNS 服务器必须显式
// 补齐 domain_resolver，否则内核启动会报 missing domain resolver；带 detour 的域名型 DNS 则交由
// detour 指向的上游代理远端解析。
func (d *DNSConfig) serverJSON(directRules []RuleEntry) (dns map[string]any, directTag string, needRouteResolve bool) {
	base := d.JSON(directRules)
	if base == nil {
		return nil, "", false
	}
	directTag, synthetic := d.DirectResolver()
	rawServers, _ := base["servers"].([]map[string]any)
	for i, s := range d.Servers {
		if i >= len(rawServers) {
			break
		}
		if s.Tag != directTag && s.Type != DNSTypeLocal && s.Server != "" &&
			(s.Detour == "" || s.Detour == "direct") && !IsIPAddr(s.Server) {
			rawServers[i]["domain_resolver"] = directTag
		}
	}
	if synthetic {
		rawServers = append(rawServers, map[string]any{"type": DNSTypeLocal, "tag": directTag})
	}
	base["servers"] = rawServers

	effectiveFinal := d.Final
	if effectiveFinal == "" {
		effectiveFinal = d.Servers[0].Tag
	}
	rawRules, _ := base["rules"].([]map[string]any)
	needRouteResolve = len(rawRules) > 0 || effectiveFinal != directTag
	return base, directTag, needRouteResolve
}

// IsIPAddr 判断地址串（允许单层 IPv6 方括号包裹）是否为纯 IP 字面量。
func IsIPAddr(server string) bool {
	if strings.HasPrefix(server, "[") && strings.HasSuffix(server, "]") {
		server = server[1 : len(server)-1]
	}
	_, err := netip.ParseAddr(server)
	return err == nil
}

// JSON 将手工分流和直连路由一起渲染为 sing-box 的 dns 段（未启用返回 nil）。
func (d *DNSConfig) JSON(directRules []RuleEntry) map[string]any {
	if d == nil || !d.Enabled || len(d.Servers) == 0 {
		return nil
	}
	servers := make([]map[string]any, 0, len(d.Servers))
	for _, s := range d.Servers {
		servers = append(servers, s.json())
	}
	dns := map[string]any{"servers": servers}
	if d.Strategy != "" {
		dns["strategy"] = d.Strategy
	}
	if rules := d.rulesJSON(directRules); len(rules) > 0 {
		dns["rules"] = rules
	}
	if d.Final != "" {
		dns["final"] = d.Final
	}
	return dns
}

// json 渲染单个 DNS 服务器（内核按 type 区分字段）。
func (s DNSServer) json() map[string]any {
	server := map[string]any{"type": s.Type, "tag": s.Tag}
	if s.Type == DNSTypeLocal {
		return server
	}
	server["server"] = s.Server
	if s.ServerPort > 0 {
		server["server_port"] = s.ServerPort
	}
	if s.Type == DNSTypeHTTPS || s.Type == DNSTypeH3 {
		if s.Path != "" {
			server["path"] = s.Path
		}
	}
	// sing-box 1.11+ 禁止显式 detour 指向空 direct 出站（省略即直连）
	if s.Detour != "" && s.Detour != "direct" {
		server["detour"] = s.Detour
	}
	return server
}

// FieldError 带字段定位的配置错误（前端可精确提示到表单项）。
type FieldError struct {
	Field string // 字段路径，如 dns.strategy
	Msg   string // 错误说明
}

// Error 实现 error。
func (e *FieldError) Error() string { return e.Msg }

// contains 判断字符串是否在列表中。
func contains(list []string, v string) bool {
	return slices.Contains(list, v)
}
