package subscription

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"

	"proxy-ui/internal/singbox"
)

const (
	// mihomoRuleSetDir mihomo 规则集缓存目录（客户端本地相对路径）。
	mihomoRuleSetDir = "./ruleset/"
)

// clashPrivateRules 局域网与私网直连规则（与 RenderSingBox 的 ip_is_private 对齐），
// 全部带 no-resolve 避免在 fake-ip 模式下触发无意义的域名解析。
// IPv6 ULA 使用 fd00::/8 而非 fc00::/7，刻意避开 fake-ip-range6（fc00::/18）避免 CIDR 重叠。
var clashPrivateRules = []string{
	"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
	"IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
	"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
	"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
	"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
	"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
	"IP-CIDR,224.0.0.0/4,DIRECT,no-resolve",
	"IP-CIDR6,::1/128,DIRECT,no-resolve",
	"IP-CIDR6,fd00::/8,DIRECT,no-resolve",
	"IP-CIDR6,fe80::/10,DIRECT,no-resolve",
	"IP-CIDR6,ff00::/8,DIRECT,no-resolve",
}

// RenderClash 渲染 mihomo(clash.meta) 客户端配置（YAML）：ipv6、dns、proxies、proxy-groups、
// rule-providers 与 rules（标准 2 空格序列缩进）。
func RenderClash(d Data) ([]byte, error) {
	hasIPv6Node := false
	hasIPv6DomainNode := false
	for _, n := range d.Nodes {
		if !n.IPv6 {
			continue
		}
		hasIPv6Node = true
		// 附加节点按自己的拨号地址判断，不套用主节点的中转覆盖。
		dial, _ := nodeDial(n, d.Server)
		if isDomain(dial) {
			hasIPv6DomainNode = true
		}
	}
	dnsStrategy := ""
	if d.DNS != nil && d.DNS.Enabled {
		dnsStrategy = d.DNS.Strategy
	}
	cfg := clashConfig{
		IPv6:          hasIPv6Node || dnsStrategy != singbox.StrategyIPv4Only,
		UnifiedDelay:  true,
		TCPConcurrent: true,
		Profile:       &clashProfile{StoreSelected: true, StoreFakeIP: true},
		Sniffer:       clashDefaultSniffer(),
	}
	proxyGroup := primaryProxyGroup(d)
	for _, n := range d.Nodes {
		p, err := clashProxyOf(n, d.Server)
		if err != nil {
			return nil, err
		}
		cfg.Proxies = append(cfg.Proxies, p)
	}
	for _, g := range d.Groups {
		cfg.ProxyGroups = append(cfg.ProxyGroups, clashGroupOf(g))
	}
	providers := map[string]singbox.RuleSetSource{}
	var providerOrder []string
	dnsHints := clashDNSRouteHints{
		finalIsProxy: d.Final != "" && d.Final != directTag && d.Final != singbox.OutboundBlock,
	}
	clientTags := clientOutboundTags(d)
	// 先插入私网/局域网直连规则（与 RenderSingBox 的 ip_is_private 对齐），再接用户规则并跳过完全重复行
	cfg.Rules = append(cfg.Rules, clashPrivateRules...)
	privateSet := make(map[string]bool, len(clashPrivateRules))
	for _, line := range clashPrivateRules {
		privateSet[line] = true
	}
	for _, r := range d.Rules {
		if r.MatchType == singbox.MatchDomain && r.Outbound == directTag {
			for _, v := range singbox.SplitRuleValue(r.Value) {
				switch r.MatchMethod {
				case singbox.MethodExact:
					dnsHints.directDomains = appendUnique(dnsHints.directDomains, v)
				case singbox.MethodSuffix:
					if trimmed := strings.TrimPrefix(v, "."); trimmed != "" {
						dnsHints.directDomains = appendUnique(dnsHints.directDomains, "+."+trimmed)
					}
				}
			}
		}
		lines, provider := clashRulesOf(r)
		if provider != nil {
			if _, seen := providers[provider.Tag]; !seen {
				providerOrder = append(providerOrder, provider.Tag)
			}
			providers[provider.Tag] = *provider
			switch provider.Tag {
			case singbox.GeoCNTag:
				if r.Outbound == directTag {
					dnsHints.cnDirect = true
					if provider.MihomoBehavior != "ipcidr" {
						dnsHints.hasGeoSiteCN = true
					}
				}
			case singbox.GeoIPCNTag:
				if r.Outbound == directTag {
					dnsHints.cnDirect = true
				}
			case singbox.GeoNotCNTag:
				if r.Outbound != directTag && r.Outbound != singbox.OutboundBlock && provider.MihomoBehavior != "ipcidr" {
					dnsHints.hasGeoSiteNotCN = true
				}
			}
		}
		for _, line := range lines {
			if privateSet[line] {
				continue
			}
			cfg.Rules = append(cfg.Rules, line)
		}
	}
	cfg.Rules = append(cfg.Rules, "MATCH,"+clashOutbound(d.Final))
	// rule-providers 必须是映射（tag -> 定义）；用 MapSlice 并保持规则出现顺序
	for _, tag := range providerOrder {
		src := providers[tag]
		entry := clashRuleProvider{
			Type: "http", Behavior: src.MihomoBehavior, Format: clashProviderFormat(src.MihomoURL),
			URL: src.MihomoURL, Path: mihomoRuleSetDir + tag + clashProviderExt(src.MihomoURL), Interval: 86400,
			Proxy: proxyGroup,
		}
		if entry.Behavior == "" {
			entry.Behavior = "domain"
		}
		cfg.RuleProviders = append(cfg.RuleProviders, yaml.MapItem{Key: tag, Value: entry})
	}
	if dns := clashDNSOf(d.DNS, proxyGroup, clientTags, hasIPv6DomainNode, dnsHints); dns != nil {
		cfg.DNS = dns
	}
	out, err := yaml.MarshalWithOptions(cfg, yaml.Indent(2), yaml.IndentSequence(true))
	if err != nil {
		return nil, fmt.Errorf("序列化 clash 配置失败: %w", err)
	}
	return out, nil
}

// clashProviderFormat 判断规则集源的格式（.mrs 为 mrs，其余按 yaml）。
func clashProviderFormat(url string) string {
	if strings.HasSuffix(strings.ToLower(url), ".mrs") {
		return "mrs"
	}
	return "yaml"
}

// clashProviderExt 规则集源缓存文件扩展名。
func clashProviderExt(url string) string {
	if strings.HasSuffix(strings.ToLower(url), ".mrs") {
		return ".mrs"
	}
	return ".yaml"
}

// clashConfig mihomo 配置结构（字段顺序即输出顺序）。
type clashConfig struct {
	IPv6          bool              `yaml:"ipv6"`
	UnifiedDelay  bool              `yaml:"unified-delay"`
	TCPConcurrent bool              `yaml:"tcp-concurrent"`
	Profile       *clashProfile     `yaml:"profile,omitempty"`
	DNS           *clashDNS         `yaml:"dns,omitempty"`
	Sniffer       *clashSniffer     `yaml:"sniffer,omitempty"`
	Proxies       []clashProxy      `yaml:"proxies"`
	ProxyGroups   []clashProxyGroup `yaml:"proxy-groups"`
	RuleProviders yaml.MapSlice     `yaml:"rule-providers,omitempty"`
	Rules         []string          `yaml:"rules"`
}

// clashProfile mihomo 运行态持久化配置（记住手动选组并落盘 Fake-IP 映射，避免重启冷启动卡顿）。
type clashProfile struct {
	StoreSelected bool `yaml:"store-selected"`
	StoreFakeIP   bool `yaml:"store-fake-ip"`
}

// clashSniffer mihomo 流量嗅探配置（与 RenderSingBox 的 action: sniff 对齐，
// 避免浏览器 DoH 或直连 IP 绕过域名分流规则；不嗅探 QUIC 以免干扰国内 HTTP/3 站点）。
type clashSniffer struct {
	Enable              bool               `yaml:"enable"`
	ForceDNSMapping     bool               `yaml:"force-dns-mapping"`
	ParsePureIP         bool               `yaml:"parse-pure-ip"`
	OverrideDestination bool               `yaml:"override-destination"`
	Sniff               clashSniffProtocol `yaml:"sniff"`
	SkipDomain          []string           `yaml:"skip-domain,omitempty"`
}

// clashSniffProtocol 按协议声明嗅探端口（结构体固定输出顺序）。
type clashSniffProtocol struct {
	HTTP clashSniffPorts `yaml:"HTTP"`
	TLS  clashSniffPorts `yaml:"TLS"`
}

// clashSniffPorts 单协议嗅探端口与目标覆盖开关。
type clashSniffPorts struct {
	Ports               []any `yaml:"ports"`
	OverrideDestination bool  `yaml:"override-destination,omitempty"`
}

// clashDefaultSniffer 返回默认 mihomo 流量嗅探配置。
// 不开启 override-destination：仍能提取 SNI/Host 命中域名分流规则，
// 但不再抹掉 fake-ip-filter 已解析出的国内真实 IP 强行触发二次 DNS 解析。
func clashDefaultSniffer() *clashSniffer {
	return &clashSniffer{
		Enable:              true,
		ForceDNSMapping:     true,
		ParsePureIP:         true,
		OverrideDestination: false,
		Sniff: clashSniffProtocol{
			HTTP: clashSniffPorts{
				Ports: []any{80, "8080-8880"},
			},
			TLS: clashSniffPorts{
				Ports: []any{443, 8443},
			},
		},
		SkipDomain: []string{
			"Mijia Cloud",
			"dlg.io.mi.com",
			"+.push.apple.com",
		},
	}
}

// clashRuleProvider 远程规则源定义。
type clashRuleProvider struct {
	Type     string `yaml:"type"`            // http 远程规则源
	Behavior string `yaml:"behavior"`        // 匹配行为：domain / ipcidr / classical
	Format   string `yaml:"format"`          // 源格式：yaml / mrs
	URL      string `yaml:"url"`             // 规则源地址
	Path     string `yaml:"path"`            // 本地缓存路径
	Interval int    `yaml:"interval"`        // 更新间隔（秒）
	Proxy    string `yaml:"proxy,omitempty"` // 经由代理组下载（避免直连 GitHub 失败）
}

// clashDefaultFakeIPFilter fake-ip 模式下必须回落真实 IP 的本地、校时、STUN、系统探测、主机联机与常见音乐域名。
// 已由通配符覆盖的条目（如 time.*.com、ntp.*.com、+.pool.ntp.org）不重复列举。
var clashDefaultFakeIPFilter = []string{
	"*.lan",
	"*.local",
	"*.localhost",
	"*.localdomain",
	"*.arpa",
	"*.home.arpa",
	"time.*.com",
	"time.*.gov",
	"time.*.edu.cn",
	"time.*.apple.com",
	"*.time.edu.cn",
	"time1.cloud.tencent.com",
	"time1.aliyun.com",
	"time2.aliyun.com",
	"time3.aliyun.com",
	"time4.aliyun.com",
	"time5.aliyun.com",
	"time6.aliyun.com",
	"time7.aliyun.com",
	"time1.apple.com",
	"time2.apple.com",
	"time3.apple.com",
	"time4.apple.com",
	"time5.apple.com",
	"time6.apple.com",
	"time7.apple.com",
	"time1.google.com",
	"time2.google.com",
	"time3.google.com",
	"time4.google.com",
	"ntp.*.com",
	"ntp1.aliyun.com",
	"ntp2.aliyun.com",
	"ntp3.aliyun.com",
	"ntp4.aliyun.com",
	"ntp5.aliyun.com",
	"ntp6.aliyun.com",
	"ntp7.aliyun.com",
	"+.pool.ntp.org",
	"*.ntp.org.cn",
	"stun.*.*",
	"stun.*.*.*",
	"localhost.ptlogin2.qq.com",
	"*.msftconnecttest.com",
	"*.msftncsi.com",
	"swscan.apple.com",
	"mesu.apple.com",
	"music.163.com",
	"*.music.163.com",
	"*.126.net",
	"musicapi.taihe.com",
	"music.taihe.com",
	"songsearch.kugou.com",
	"trackercdn.kugou.com",
	"*.kuwo.cn",
	"api-jooxtt.sanook.com",
	"api.joox.com",
	"joox.com",
	"y.qq.com",
	"*.y.qq.com",
	"streamoc.music.tc.qq.com",
	"mobileoc.music.tc.qq.com",
	"isure.stream.qqmusic.qq.com",
	"dl.stream.qqmusic.qq.com",
	"aqqmusic.tc.qq.com",
	"amobile.music.tc.qq.com",
	"*.xiami.com",
	"music.migu.cn",
	"*.music.migu.cn",
	"*.*.*.srv.nintendo.net",
	"*.*.stun.playstation.net",
	"xbox.*.*.microsoft.com",
	"*.ipv6.microsoft.com",
	"*.*.xboxlive.com",
	"speedtest.cros.wr.pvp.net",
}

// clashFallbackFilter mihomo fallback-filter 配置：按 GeoIP、保留/虚假 IP 段与常见境外域名决定是否采用 fallback 响应。
type clashFallbackFilter struct {
	GeoIP     bool     `yaml:"geoip"`
	GeoIPCode string   `yaml:"geoip-code"`
	IPCIDR    []string `yaml:"ipcidr,omitempty"`
	Domain    []string `yaml:"domain,omitempty"`
}

var clashDefaultFallbackIPCIDR = []string{
	"240.0.0.0/4",
	"0.0.0.0/32",
	"127.0.0.1/32",
}

var clashDefaultFallbackDomains = []string{
	"+.google.com",
	"+.facebook.com",
	"+.twitter.com",
	"+.youtube.com",
	"+.xn--ngstr-lra8j.com",
	"+.google.cn",
	"+.googleapis.cn",
	"+.googleapis.com",
	"+.gvt1.com",
}

// clashDNSRouteHints 路由规则对 DNS 分流渲染的影响（由规则集引用、自定义直连域名与兜底出站推导出）。
type clashDNSRouteHints struct {
	cnDirect        bool     // 存在 geosite-cn 或 geoip-cn 直连分流规则
	hasGeoSiteCN    bool     // rule-providers 含 geosite-cn
	hasGeoSiteNotCN bool     // rule-providers 含 geosite-geolocation-!cn
	finalIsProxy    bool     // 兜底出站为代理组（白名单模式：非 CN 域名交由远端节点解析）
	directDomains   []string // 自定义直连域名（exact / suffix），自动加入 fake-ip-filter 与国内 DNS 分流
}

// clashDNS mihomo dns 配置。
type clashDNS struct {
	Enable             bool                 `yaml:"enable"`
	IPv6               bool                 `yaml:"ipv6"`
	IPv6Timeout        int                  `yaml:"ipv6-timeout,omitempty"`
	UseSystemHosts     bool                 `yaml:"use-system-hosts"`
	CacheAlgorithm     string               `yaml:"cache-algorithm,omitempty"`
	EnhancedMode       string               `yaml:"enhanced-mode"`
	FakeIPRange        string               `yaml:"fake-ip-range"`
	FakeIPRange6       string               `yaml:"fake-ip-range6,omitempty"`
	FakeIPFilter       []string             `yaml:"fake-ip-filter"`
	DefaultNameser     []string             `yaml:"default-nameserver"`
	ProxyServerNameser []string             `yaml:"proxy-server-nameserver"`
	DirectNameser      []string             `yaml:"direct-nameserver,omitempty"`
	Nameserver         []string             `yaml:"nameserver"`
	Fallback           []string             `yaml:"fallback,omitempty"`
	FallbackFilter     *clashFallbackFilter `yaml:"fallback-filter,omitempty"`
	NameserverPol      yaml.MapSlice        `yaml:"nameserver-policy,omitempty"`
}

// clashDNSOf 把面板 DNS 配置映射为 mihomo dns 段；未启用返回 nil。
// clientTags 为客户端配置里实际存在的出站 tag（节点、策略组与 DIRECT），用于判定 detour 是否可用；
// hints 为路由规则集分流信号：国内直连分流下，白名单模式（兜底为代理）仅用国内并发 DNS 做 GeoIP 判定、
// 不输出 fallback 避免代理 DoH 回环卡顿；黑名单模式（兜底为 direct）则保留 fallback 防污染。
func clashDNSOf(d *singbox.DNSConfig, proxyGroup string, clientTags map[string]bool, forceIPv6 bool, hints clashDNSRouteHints) *clashDNS {
	if d == nil || !d.Enabled || len(d.Servers) == 0 {
		return nil
	}
	byTag := make(map[string]singbox.DNSServer, len(d.Servers))
	ruleTargets := make(map[string]bool, len(d.Rules))
	for _, r := range d.Rules {
		if r.Server != "" {
			ruleTargets[r.Server] = true
		}
	}
	enableIPv6 := forceIPv6 || d.Strategy != singbox.StrategyIPv4Only
	out := &clashDNS{
		Enable:         true,
		IPv6:           enableIPv6,
		CacheAlgorithm: "arc",
		EnhancedMode:   "fake-ip",
		FakeIPRange:    "198.18.0.1/16",
		FakeIPFilter:   append([]string(nil), clashDefaultFakeIPFilter...),
	}
	if enableIPv6 {
		out.IPv6Timeout = 100
		out.FakeIPRange6 = "fc00::/18"
	}
	// 国内域名直连集与自定义直连域名返回真实 IP。直连拨号能否复用查询缓存取决于下方解析器选择。
	if hints.hasGeoSiteCN {
		out.FakeIPFilter = appendUnique(out.FakeIPFilter, "rule-set:"+singbox.GeoCNTag)
	}
	for _, pat := range hints.directDomains {
		out.FakeIPFilter = appendUnique(out.FakeIPFilter, pat)
	}
	// default-nameserver 仅收纯 IP 的明文 UDP/TCP（解析域名型 DoH 用）；
	// direct-nameserver / proxy-server-nameserver / nameserver 存在公网直连加密 DNS（DoH/DoT/DoH3）时
	// 优先仅用加密直连池，避免运营商拦截/丢弃明文 UDP 53 拖垮解析；未配直连加密 DNS 时回退公网明文 UDP。
	var defaultNS, publicDefaultNS []string
	var directPool, publicDirectPool, publicDirectEncPool []string
	var domesticNS, publicDomesticNS, publicDomesticEncNS, remoteNS []string
	addDomestic := func(s singbox.DNSServer, addr string, allowPublic bool) {
		domesticNS = appendUnique(domesticNS, addr)
		if allowPublic && !isPrivateDNSAddr(s.Server) {
			publicDomesticNS = appendUnique(publicDomesticNS, addr)
		}
	}
	for _, s := range d.Servers {
		byTag[s.Tag] = s
		switch {
		case isPlainIPDNS(s):
			plain := clashDNSServer(s)
			defaultNS = appendUnique(defaultNS, plain)
			directPool = appendUnique(directPool, plain)
			if !isPrivateDNSAddr(s.Server) {
				publicDefaultNS = appendUnique(publicDefaultNS, plain)
				publicDirectPool = appendUnique(publicDirectPool, plain)
			}
			addDomestic(s, clashDNSServerAddr(s, proxyGroup, false, clientTags), true)
		case s.IsDirectEncrypted():
			plain := clashDNSServer(s)
			directPool = appendUnique(directPool, plain)
			addr := clashDNSServerAddr(s, proxyGroup, false, clientTags)
			if !isPrivateDNSAddr(s.Server) {
				publicDirectPool = appendUnique(publicDirectPool, plain)
				publicDirectEncPool = appendUnique(publicDirectEncPool, plain)
				publicDomesticEncNS = appendUnique(publicDomesticEncNS, addr)
			}
			addDomestic(s, addr, true)
		case s.IsEncrypted():
			remoteNS = appendUnique(remoteNS, clashDNSServerAddr(s, proxyGroup, true, clientTags))
		case s.Type == singbox.DNSTypeLocal:
			// system 仅作无公网直连 DNS 时的回退，不混入公网并发列表
			addDomestic(s, clashDNSServerAddr(s, proxyGroup, false, clientTags), false)
		case (s.Type == singbox.DNSTypeUDP || s.Type == singbox.DNSTypeTCP) && isDirectDetour(s.Detour):
			addDomestic(s, clashDNSServerAddr(s, proxyGroup, false, clientTags), true)
		}
	}
	pickedDefault := pickPreferred(publicDefaultNS, defaultNS)
	if len(pickedDefault) == 0 {
		pickedDefault = []string{"223.5.5.5", "119.29.29.29"}
	}
	pickedDirect := pickPreferred(publicDirectEncPool, pickPreferred(publicDirectPool, directPool))
	if len(pickedDirect) == 0 {
		pickedDirect = pickPreferred(domesticNS, pickedDefault)
	}
	out.DefaultNameser = pickedDefault
	// 节点域名始终独立解析，避免引导代理时依赖代理自身。
	out.ProxyServerNameser = pickedDirect

	preferredPublicDomestic := pickPreferred(publicDomesticEncNS, publicDomesticNS)
	splitDomestic := pickPreferred(preferredPublicDomestic, domesticNS)
	useSplitDNS := hints.cnDirect && len(splitDomestic) > 0 && len(remoteNS) > 0
	if useSplitDNS {
		out.Nameserver = append([]string(nil), splitDomestic...)
		// 仅黑名单模式（兜底直连）启用 fallback 防污染；白名单模式（兜底代理）下非 CN 域名直接交远端节点解析
		if !hints.finalIsProxy {
			out.Fallback = append([]string(nil), remoteNS...)
			out.FallbackFilter = &clashFallbackFilter{
				GeoIP:     true,
				GeoIPCode: "CN",
				IPCIDR:    slices.Clone(clashDefaultFallbackIPCIDR),
				Domain:    slices.Clone(clashDefaultFallbackDomains),
			}
		}
	} else {
		if d.Final != "" {
			if srv, ok := byTag[d.Final]; ok {
				out.Nameserver = []string{clashDNSServerAddr(srv, proxyGroup, true, clientTags)}
				if backup, ok := d.RemoteDoHBackup(); ok {
					out.Nameserver = append(out.Nameserver, clashDNSServerAddr(backup, proxyGroup, true, clientTags))
				}
			}
		}
		if len(out.Nameserver) == 0 {
			for _, s := range d.Servers {
				out.Nameserver = append(out.Nameserver, clashDNSServerAddr(s, proxyGroup, !ruleTargets[s.Tag], clientTags))
			}
		}
	}

	// nameserver-policy 必须是 YAML mapping（域名模式 -> 服务器列表），保持先到优先并去重
	seenPolicy := make(map[string]bool)
	for _, r := range d.Rules {
		srv, ok := byTag[r.Server]
		if !ok {
			continue
		}
		// 指向远程加密 DNS（非直连国内加密 DNS）的规则同样需附带 #proxyGroup，避免在墙内直连 1.1.1.1/8.8.8.8 被阻断
		serverAddr := clashDNSServerAddr(srv, proxyGroup, !srv.IsDirectEncrypted(), clientTags)
		targets := []string{serverAddr}
		// 预设规则使用国内多上游并发。手工指定的加密 DNS 保持单独查询，公网明文规则仍优先使用加密池。
		if backups := d.DomesticDoHBackups(r); len(backups) > 0 {
			for _, backup := range backups {
				targets = append(targets, clashDNSServer(backup))
			}
		} else if useSplitDNS && !srv.IsEncrypted() && slices.Contains(publicDomesticNS, serverAddr) {
			targets = preferredPublicDomestic
		}
		for _, domain := range clashDomainPatterns(r) {
			if seenPolicy[domain] {
				continue
			}
			seenPolicy[domain] = true
			out.NameserverPol = append(out.NameserverPol, yaml.MapItem{Key: domain, Value: append([]string(nil), targets...)})
		}
	}
	if useSplitDNS {
		for _, pat := range hints.directDomains {
			if seenPolicy[pat] {
				continue
			}
			seenPolicy[pat] = true
			out.NameserverPol = append(out.NameserverPol, yaml.MapItem{Key: pat, Value: append([]string(nil), splitDomestic...)})
		}
		if hints.hasGeoSiteCN {
			key := "rule-set:" + singbox.GeoCNTag
			if !seenPolicy[key] {
				seenPolicy[key] = true
				out.NameserverPol = append(out.NameserverPol, yaml.MapItem{Key: key, Value: append([]string(nil), splitDomestic...)})
			}
		}
		if !hints.finalIsProxy && hints.hasGeoSiteNotCN {
			key := "rule-set:" + singbox.GeoNotCNTag
			if !seenPolicy[key] {
				seenPolicy[key] = true
				out.NameserverPol = append(out.NameserverPol, yaml.MapItem{Key: key, Value: append([]string(nil), remoteNS...)})
			}
		}
	}
	// mihomo 为 direct-nameserver 单建缓存。只有默认解析、所有策略与直连完全等价时才能省略它。
	if len(out.Fallback) > 0 || !slices.Equal(out.Nameserver, pickedDirect) || slices.ContainsFunc(out.NameserverPol, func(policy yaml.MapItem) bool {
		return !slices.Equal(policy.Value.([]string), pickedDirect)
	}) {
		out.DirectNameser = pickedDirect
	}
	return out
}

func isDirectDetour(detour string) bool {
	return detour == "" || detour == directTag
}

func isPlainIPDNS(s singbox.DNSServer) bool {
	return (s.Type == singbox.DNSTypeUDP || s.Type == singbox.DNSTypeTCP) &&
		isDirectDetour(s.Detour) &&
		net.ParseIP(strings.Trim(s.Server, "[]")) != nil
}

func isPrivateDNSAddr(server string) bool {
	ip := net.ParseIP(strings.Trim(server, "[]"))
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

func appendUnique(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

func pickPreferred(preferred, fallback []string) []string {
	if len(preferred) > 0 {
		return preferred
	}
	return fallback
}

// clashDNSServerAddr 生成带出站路由标记的 mihomo DNS 服务器地址串；
// 显式指定 Detour=direct 时不追加 #DIRECT（mihomo 默认直连，避免 TUN 模式下 #DIRECT 走适配器引发超时）；
// 显式指定其它 Detour 时附带 #detour（该 tag 在客户端不存在时回落到代理组），
// 否则远程加密 DNS（DoH/DoH3/DoT）按需经代理组转发。
func clashDNSServerAddr(s singbox.DNSServer, proxyGroup string, routeRemoteViaProxy bool, clientTags map[string]bool) string {
	base := clashDNSServer(s)
	if s.Type == singbox.DNSTypeLocal {
		return base
	}
	if s.Detour != "" {
		if s.Detour == directTag {
			return base
		}
		detour := clashOutbound(s.Detour)
		// 服务端专属出站在客户端并不存在，只有真实存在的 tag 才照原样输出
		if !clientTags[s.Detour] {
			if proxyGroup == "" || strings.ContainsAny(proxyGroup, "#&") {
				return base
			}
			detour = proxyGroup
		}
		if !strings.ContainsAny(detour, "#&") {
			return withDNSDetour(base, detour)
		}
		return base
	}
	if routeRemoteViaProxy && proxyGroup != "" && !strings.ContainsAny(proxyGroup, "#&") && s.IsEncrypted() && !s.IsDirectEncrypted() {
		return withDNSDetour(base, proxyGroup)
	}
	return base
}

// withDNSDetour 把出站名并入 DNS 地址的 # 片段；已有参数（如 h3=true）时用 & 连接。
func withDNSDetour(base, detour string) string {
	if strings.Contains(base, "#") {
		return base + "&" + detour
	}
	return base + "#" + detour
}

// clashDNSServer 把单个 DNS 服务器映射为 mihomo 的服务器地址串。
// mihomo / Concord 没有 h3:// 协议头，DoH3 写作 https://...#h3=true。
func clashDNSServer(s singbox.DNSServer) string {
	port := s.ServerPort
	host := strings.Trim(s.Server, "[]")
	switch s.Type {
	case singbox.DNSTypeLocal:
		return "system"
	case singbox.DNSTypeUDP:
		if port == 0 || port == 53 {
			return s.Server
		}
		return net.JoinHostPort(host, strconv.Itoa(port))
	case singbox.DNSTypeTCP:
		if port == 0 {
			port = 53
		}
		return "tcp://" + net.JoinHostPort(host, strconv.Itoa(port))
	case singbox.DNSTypeTLS:
		if port == 0 {
			port = 853
		}
		return "tls://" + net.JoinHostPort(host, strconv.Itoa(port))
	case singbox.DNSTypeHTTPS, singbox.DNSTypeH3:
		path := s.Path
		if path == "" {
			path = "/dns-query"
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if port == 0 || port == 443 {
			addr = s.Server
			if strings.Contains(s.Server, ":") {
				addr = "[" + host + "]"
			}
		}
		if s.Type == singbox.DNSTypeH3 {
			return "https://" + addr + path + "#h3=true"
		}
		return "https://" + addr + path
	}
	return s.Server
}

// clashDomainPatterns 把单条 DNS 规则展开为 mihomo 域名匹配串。
func clashDomainPatterns(r singbox.DNSRule) []string {
	var out []string
	for v := range strings.SplitSeq(r.Domain, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	for v := range strings.SplitSeq(r.DomainSuffix, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, "+."+strings.TrimPrefix(v, "."))
		}
	}
	// mihomo nameserver-policy 不支持纯关键词匹配；仅当含点号（域名片段）时映射为后缀，纯关键词直接跳过
	for v := range strings.SplitSeq(r.DomainKeyword, ",") {
		v = strings.Trim(strings.TrimSpace(v), ".")
		if strings.Contains(v, ".") {
			out = append(out, "+."+v)
		}
	}
	return out
}

// clashProxyGroup 策略组：fixed→select、auto→url-test、failover→fallback。
type clashProxyGroup struct {
	Name     string   `yaml:"name"`
	Type     string   `yaml:"type"`
	Proxies  []string `yaml:"proxies"`
	URL      string   `yaml:"url,omitempty"`
	Interval int      `yaml:"interval,omitempty"`
	Lazy     bool     `yaml:"lazy,omitempty"`
}

// clashProxy 节点代理（协议特定字段 omitempty，按协议取用）。
type clashProxy struct {
	Name                     string            `yaml:"name"`
	Type                     string            `yaml:"type"`
	Server                   string            `yaml:"server"`
	Port                     int               `yaml:"port"`
	UUID                     string            `yaml:"uuid,omitempty"`
	AlterID                  *int              `yaml:"alterId,omitempty"`
	Password                 string            `yaml:"password,omitempty"`
	Flow                     string            `yaml:"flow,omitempty"`
	UDP                      bool              `yaml:"udp,omitempty"`
	TLS                      bool              `yaml:"tls,omitempty"`
	SkipCertVerify           bool              `yaml:"skip-cert-verify,omitempty"`
	ServerName               string            `yaml:"servername,omitempty"`
	SNI                      string            `yaml:"sni,omitempty"`
	ALPN                     []string          `yaml:"alpn,omitempty"`
	Obfs                     string            `yaml:"obfs,omitempty"`
	ObfsPassword             string            `yaml:"obfs-password,omitempty"`
	Up                       string            `yaml:"up,omitempty"`
	Down                     string            `yaml:"down,omitempty"`
	CongestionControl        string            `yaml:"congestion-controller,omitempty"`
	Cipher                   string            `yaml:"cipher,omitempty"`
	Network                  string            `yaml:"network,omitempty"`
	WSOpts                   *clashWSOpts      `yaml:"ws-opts,omitempty"`
	RealityOpts              *clashRealityOpts `yaml:"reality-opts,omitempty"`
	Fingerprint              string            `yaml:"client-fingerprint,omitempty"`
	IdleSessionCheckInterval int               `yaml:"idle-session-check-interval,omitempty"`
	IdleSessionTimeout       int               `yaml:"idle-session-timeout,omitempty"`
	MinIdleSession           *int              `yaml:"min-idle-session,omitempty"`
}

// clashWSOpts WebSocket / HTTPUpgrade 传输参数。
// mihomo 的 HTTPUpgrade 不是独立 network，而是 ws-opts.v2ray-http-upgrade。
type clashWSOpts struct {
	Path             string            `yaml:"path,omitempty"`
	Headers          map[string]string `yaml:"headers,omitempty"`
	V2rayHTTPUpgrade bool              `yaml:"v2ray-http-upgrade,omitempty"`
}

// clashRealityOpts Reality 参数。
type clashRealityOpts struct {
	PublicKey string `yaml:"public-key"`
	ShortID   string `yaml:"short-id,omitempty"`
}

// clashGroupOf 把策略组映射为 clash proxy-group；direct 成员转 DIRECT。
func clashGroupOf(g singbox.GroupEntry) clashProxyGroup {
	group := clashProxyGroup{Name: g.Name, Proxies: make([]string, 0, len(g.Members))}
	for _, m := range g.Members {
		if m == "direct" {
			group.Proxies = append(group.Proxies, "DIRECT")
		} else {
			group.Proxies = append(group.Proxies, m)
		}
	}
	switch g.Mode {
	case singbox.GroupModeAuto:
		group.Type = "url-test"
	case singbox.GroupModeFailover:
		group.Type = "fallback"
	default:
		group.Type = "select"
	}
	if group.Type != "select" {
		group.URL = "https://www.gstatic.com/generate_204"
		group.Interval = 60
		group.Lazy = true
	}
	return group
}

// clashProxyOf 把订阅节点映射为 clash proxy。
func clashProxyOf(n Node, defaultServer string) (clashProxy, error) {
	origin := nodeServer(n, defaultServer)
	server, port := nodeDial(n, defaultServer)
	p := clashProxy{Name: n.Tag, Server: server, Port: port, UDP: true}
	sni := func(t singbox.TLSConfig) string {
		return resolveClientSNI(t.ServerName, origin, defaultServer)
	}
	switch c := n.Config.(type) {
	case *singbox.VLESSConfig:
		p.Type = "vless"
		p.UUID = n.Cred.UUID
		p.Flow = c.UserFlow(n.Cred)
		hostFallback := ""
		if c.Reality.Enabled {
			p.TLS = true
			p.ServerName = c.RealitySNI()
			p.RealityOpts = &clashRealityOpts{PublicKey: c.Reality.PublicKey, ShortID: c.Reality.ShortID}
			p.Fingerprint = "chrome" // mihomo Reality 必须指定客户端指纹
			hostFallback = singbox.ConcreteServerName(c.TLS.ServerName)
		} else if c.TLS.Enabled {
			hostFallback = sni(c.TLS)
			p.TLS = true
			p.ServerName = hostFallback
			p.ALPN = c.TLS.ALPN
			p.SkipCertVerify = n.Insecure
		} else {
			hostFallback = sni(c.TLS)
		}
		if err := applyClashTransport(&p, singbox.TransportOf(c), hostFallback); err != nil {
			return clashProxy{}, err
		}
	case *singbox.Hysteria2Config:
		p.Type = "hysteria2"
		p.Password = n.Cred.Password
		if c.ObfsEnabled && c.ObfsPassword != "" {
			p.Obfs = "salamander"
			p.ObfsPassword = c.ObfsPassword
		}
		// 带宽声明让客户端改用 Brutal；入站开启「忽略客户端带宽」时服务端已强制 BBR，不再下发
		if !c.IgnoreClientBandwidth {
			if c.UpMbps > 0 {
				p.Up = fmt.Sprintf("%d Mbps", c.UpMbps)
			}
			if c.DownMbps > 0 {
				p.Down = fmt.Sprintf("%d Mbps", c.DownMbps)
			}
		}
		p.SNI = sni(c.TLS)
		if len(c.TLS.ALPN) > 0 {
			p.ALPN = c.TLS.ALPN
		} else {
			p.ALPN = []string{"h3"}
		}
		p.SkipCertVerify = n.Insecure
	case *singbox.TUICConfig:
		p.Type = "tuic"
		p.UUID = n.Cred.UUID
		p.Password = n.Cred.Password
		p.CongestionControl = c.CongestionControl
		p.SNI = sni(c.TLS)
		if len(c.TLS.ALPN) > 0 {
			p.ALPN = c.TLS.ALPN
		} else {
			p.ALPN = []string{"h3"}
		}
		p.SkipCertVerify = n.Insecure
	case *singbox.AnyTLSConfig:
		p.Type = "anytls"
		p.Password = n.Cred.Password
		p.SNI = sni(c.TLS)
		p.ALPN = c.TLS.ALPN
		p.SkipCertVerify = n.Insecure
		p.Fingerprint = "chrome"
		p.IdleSessionCheckInterval = 30
		p.IdleSessionTimeout = 30
		p.MinIdleSession = new(0)
	case *singbox.TrojanConfig:
		p.Type = "trojan"
		p.Password = n.Cred.Password
		p.SNI = sni(c.TLS)
		p.ALPN = c.TLS.ALPN
		p.SkipCertVerify = n.Insecure
		if err := applyClashTransport(&p, singbox.TransportOf(c), sni(c.TLS)); err != nil {
			return clashProxy{}, err
		}
	case *singbox.VMessConfig:
		p.Type = "vmess"
		p.UUID = n.Cred.UUID
		p.AlterID = new(0)
		p.Cipher = "auto"
		if c.TLS.Enabled {
			p.TLS = true
			p.ServerName = sni(c.TLS)
			p.ALPN = c.TLS.ALPN
			p.SkipCertVerify = n.Insecure
		}
		if err := applyClashTransport(&p, singbox.TransportOf(c), sni(c.TLS)); err != nil {
			return clashProxy{}, err
		}
	case *singbox.ShadowsocksConfig:
		p.Type = "ss"
		if c.Network == "tcp" {
			p.UDP = false
		}
		p.Cipher = c.Method
		if p.Cipher == "" {
			p.Cipher = "2022-blake3-aes-128-gcm"
		}
		// Shadowsocks-2022 多用户：mihomo 同样要求「入站PSK:用户密钥」
		if _, is2022 := singbox.SSKeyLength(p.Cipher); is2022 {
			p.Password = c.PSK + ":" + n.Cred.Password
			break
		}
		p.Password = n.Cred.Password
	default:
		return clashProxy{}, fmt.Errorf("节点 %s: 配置类型不符: %T", n.Tag, n.Config)
	}
	return p, nil
}

// applyClashTransport 写入 mihomo 的 ws / httpupgrade。tcp 不写 network。
// HTTPUpgrade 沿用 network: ws，并置 ws-opts.v2ray-http-upgrade。
func applyClashTransport(p *clashProxy, stream singbox.Stream, sni string) error {
	switch stream.Kind {
	case singbox.TransportTCP:
		return nil
	case singbox.TransportWS, singbox.TransportHTTPUpgrade:
	default:
		return fmt.Errorf("不支持的传输类型: %s", stream.Kind)
	}
	host := stream.Host
	if host == "" {
		host = sni
	}
	opts := &clashWSOpts{Path: stream.Path, V2rayHTTPUpgrade: stream.Kind == singbox.TransportHTTPUpgrade}
	if host != "" {
		opts.Headers = map[string]string{"Host": host}
	}
	p.Network = "ws"
	p.WSOpts = opts
	return nil
}

// clashRulesOf 把路由规则映射为 clash 规则行；引用规则集时返回其下载源。
func clashRulesOf(r singbox.RuleEntry) ([]string, *singbox.RuleSetSource) {
	outbound := clashOutbound(r.Outbound)
	if r.MatchType == singbox.MatchRuleSet {
		// 规则集缺失 mihomo 源地址时跳过，避免输出空 URL 的无效 rule-provider 导致客户端加载失败
		if r.RuleSet == nil || strings.TrimSpace(r.RuleSet.MihomoURL) == "" {
			return nil, nil
		}
		// ipcidr 规则集不加 no-resolve：fake-ip 下只有域名，需解析出真实 IP 才能命中（如国内 IP 直连）
		return []string{"RULE-SET," + r.RuleSet.Tag + "," + outbound}, r.RuleSet
	}
	var lines []string
	for _, v := range singbox.SplitRuleValue(r.Value) {
		line := ""
		switch r.MatchType {
		case singbox.MatchDomain:
			switch r.MatchMethod {
			case singbox.MethodExact:
				line = "DOMAIN," + v + "," + outbound
			case singbox.MethodSuffix:
				line = "DOMAIN-SUFFIX," + v + "," + outbound
			case singbox.MethodKeyword:
				line = "DOMAIN-KEYWORD," + v + "," + outbound
			case singbox.MethodRegex:
				line = "DOMAIN-REGEX," + v + "," + outbound
			}
		case singbox.MatchIP:
			ruleType := "IP-CIDR"
			if strings.Contains(v, ":") {
				ruleType = "IP-CIDR6"
			}
			line = ruleType + "," + v + "," + outbound + ",no-resolve"
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// clashOutbound 出站 tag 映射：block→REJECT、direct→DIRECT、组名原样。
func clashOutbound(tag string) string {
	switch tag {
	case singbox.OutboundBlock:
		return "REJECT"
	case "direct":
		return "DIRECT"
	default:
		return tag
	}
}
