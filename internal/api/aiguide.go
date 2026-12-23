package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// guideTopic 指南主题定义。
type guideTopic struct {
	ID      string `json:"id"`      // 主题标识
	Title   string `json:"title"`   // 标题
	Summary string `json:"summary"` // 一句话核心摘要
	Guide   string `json:"guide"`   // 详细配置指南与避坑清单
}

var guideTopics = []guideTopic{
	{
		ID:      "cloudflare_cdn",
		Title:   "Cloudflare CDN 中转与优选 IP 配置及避坑",
		Summary: "仅 VLESS/Trojan/VMess 支持 ws/httpupgrade 回源；VLESS 须关 Reality；必查合法端口、具体域名 SNI/Host、Origin CA/受信任证书与面板 serverHost。",
		Guide: `1. 支持范围与传输层：
   - 只有 VLESS、Trojan、VMess 支持经 Cloudflare CDN 中转（Hysteria2/TUIC 走 QUIC/UDP、AnyTLS/Shadowsocks 不支持）。
   - 传输协议（config.transport）必须选 ws（WebSocket）或 httpupgrade（HTTPUpgrade），不能用 tcp；Cloudflare 控制台「网络（Network）」需开启 WebSockets（HTTPUpgrade 同样依赖它）。
   - 路径（config.path）建议设为专用路径如 /ws 或 /up（必须与 CDN 规则一致）；若用 VLESS，必须关闭 Reality（reality.enabled=false）且不写 flow（ws/httpupgrade 不支持 xtls-rprx-vision）。
2. TLS 与证书要求（极易踩坑）：
   - 启用 cdn=true 时，订阅会对主节点关闭 insecure（强制校验证书），因此客户端校验的是 Cloudflare 边缘证书（通常自动可信）。
   - 源站与 Cloudflare 之间建议在 CF 设为 SSL/TLS = Full (Strict)：此时源站入站需开启 TLS 并配置被 Cloudflare 信任的证书——可直接在 CF 申请 15 年 Cloudflare Origin CA 证书，通过 create_cert(mode="managed") 粘贴保存，并在入站 tls.certMode="managed" + tls.certId 引用。
   - 若仅做端口转发类中转（非 CF CDN 代理），不要开启 cdn=true，否则若入站用自签证书客户端会因证书校验失败无法连接。
   - ALPN 若显式填写，必须包含 http/1.1，否则握手易失败（不填或包含 http/1.1 均可）。
3. 端口与 Origin Rule 坑点：
   - Cloudflare 代理只支持固定端口：
     * HTTPS（启用 TLS 时）：443、2053、2083、2087、2096、8443
     * HTTP（未开 TLS 时）：80、8080、8880、2052、2082、2086、2095
   - 注意面板新建入站默认随机分配 10000-60000 端口！如果 listenPort 不在 CF 允许端口内，必须要么把 listenPort 设为上述 CF 支持端口（推荐 443/2053/8443 等），要么把 overridePort 设为 443 并去 Cloudflare 后台配置 Origin Rules 将回源目标端口重写为入站的实际 listenPort。
4. 域名（SNI / Host）与优选 IP 坑点：
   - config.host 或 config.tls.serverName 必须至少填一个**具体域名**（不能留空，也不能用 *.example.com 通配符，否则 SNI/Host 会回落为订阅入口地址，而优选 IP 下往往无法通过路由/证书校验）。
   - config.overrideAddress 填入优选 IP（如 104.16.x.x）或接入 CF 的域名后，主节点订阅拨号地址会替换为它；若留空则连接订阅入口地址（此时必须保证该域名已在 CF 开启橙云代理）。
   - 若用 HTTPUpgrade 且 Host 留空，服务端会自动用具体的 tls.serverName 作为 Host 校验值。
5. 面板同服与 IPv6 共存坑点：
   - 如果面板自身也套了 Cloudflare 橙云，且面板内同时有未走 CDN 的直连入站（如 VLESS Reality / Hysteria2），必须在「服务器」页编辑本机（id=0）的节点直连地址（update_server），填一个未开橙云（灰云）的直连域名或服务器公网 IP，否则直连节点也会被解析到 CF 边缘导致连不上！
   - 中转/CDN 覆盖（overrideAddress / overridePort / cdn）**只作用于主节点**，不会作用于 -ipv6 附加节点；-ipv6 节点仍直连 serverIpv6 与入站 listenPort。`,
	},
	{
		ID:      "inbound_protocols",
		Title:   "七大入站协议选型、字段要点与更新坑点",
		Summary: "新建推荐先查 get_inbound_template；无启用用户的入站不进内核；update_inbound 修改 config 时为整块替换，必先 list_inbounds 保留原密钥。",
		Guide: `1. 通用关键规则：
   - 协议：vless、hysteria2、tuic、anytls、trojan、vmess、shadowsocks（前四个为推荐）。
   - **无启用用户的入站不会写入内核配置**（内核要求每个入站至少 1 个认证用户）：新建入站后务必通过 create_subscription_token 或 update_subscription_token 勾选该入站，节点才会真正监听并统计流量。
   - **update_inbound 坑点**：若传入 config，会**整块替换**原 config 而不是局部合并！修改前必须先调 list_inbounds 取出完整 config，原样保留 reality.privateKey/publicKey/shortId、obfsPassword、psk 等字段后再修改提交。
   - 入站名称不能与任何已有用户名（InboundUser.name）重名（两者共用流量表键）。
   - listen 地址只接受 "::"（双栈，默认）、"0.0.0.0"（仅 IPv4）、"127.0.0.1"（仅本机反代）。
   - tcpFastOpen 对 QUIC 类（hysteria2/tuic）无效；multiplex 仅对 vless/trojan/vmess/shadowsocks 生效，对 QUIC/anytls 会被内核忽略。
2. 各协议要点：
   - **VLESS**：默认推荐 Reality（reality.enabled=true，无需证书；privateKey/publicKey/shortId 留空由面板自动生成，切勿编造；可配 handshakeServer 如 www.microsoft.com）。注意 Reality 与 ECH 互斥（Reality 启用时内核拒绝 ECH）；只有传输层为 tcp 时才下发 xtls-rprx-vision。
   - **Hysteria2**：强制 TLS 且 ALPN 须含 h3；upMbps/downMbps 为**客户端视角**带宽（与内核服务端视角相反，面板已自动反转）。坑点：仅填 upMbps 而 downMbps=0 时 Brutal 不会启用（两侧仍走 BBR）；开启 ignoreClientBandwidth 后带宽设置不生效；masquerade.type="file" 时目录必须真实存在否则内核启动失败；"proxy" 时 URL 必须 http:// 或 https:// 开头。
   - **TUIC v5**：强制 TLS 且 ALPN 须含 h3；congestionControl 默认 bbr；zeroRttHandshake 省 RTT 但牺牲前向安全；heartbeat 须为合法 Go duration（如 10s、30s）。
   - **AnyTLS**：强制 TLS，原生多路复用，开 multiplex 无效。
   - **Trojan / VMess**：支持 tcp/ws/httpupgrade 与 CDN 中转字段；VMess 可关 TLS（明文会有警示）。
   - **Shadowsocks-2022**：多用户仅支持 2022-blake3-aes-128-gcm 与 2022-blake3-aes-256-gcm；入站级 psk 留空自动生成，修改加密方法会自动重置入站 PSK 与所有该入站用户的密钥。`,
	},
	{
		ID:      "subscription_ipv6",
		Title:   "订阅分发、节点直连地址与 IPv6 双栈防风控配置",
		Summary: "serverHost 防止面板套 CDN 连累直连节点；serverIpv6 仅对 :: 双栈入站派生 -ipv6 节点；裸 IPv6 + ipv4_only 可实现 IPv6 连入、纯 IPv4 出站。",
		Guide: `1. 订阅结构：
   - 每位订阅用户拥有独立匿名链接 /sub/:token，客户端根据 User-Agent 或 ?format=sing-box|mihomo 自动输出对应格式；可用 preview_subscription 在面板侧预览真实导出结果（预览忽略停用/配额/到期，只要有启用节点即可预览）。
   - 勾选入站（nodeInbounds）即在该入站下为该用户创建独立凭据；停用（set_subscription_token_revoked）、超配额或到期后，该用户在各入站的身份会被暂停并从内核移除。
   - 配额用尽后可用 reset_user_traffic 清零流量恢复；怀疑链接泄露可用 reset_subscription_token 重置随机 token。
2. 本机服务器入口（list_servers / update_server，id=0）：
   - **host（节点直连地址）**：未填时本机主节点默认连接访问面板的 Host。面板套 CDN 时必须填写服务器直连域名（灰云）或公网 IP；已填 overrideAddress 的中转节点不受影响。远程节点使用各自服务器记录里的 host。
   - **ipv6（IPv6 节点入口）**：填公网 IPv6 地址或纯 AAAA 域名后，自动为该服务器上所有监听 "::" 的双栈入站额外派生「<入站名>-ipv6」节点并纳入策略组。调用 list_servers 可直接查看本机网卡探测到的公网 IPv6（detectedIpv6s）。
   - 远程服务器的 host / ipv6 在「服务器」页同一处编辑；入站表单里的「服务器」决定该入站归属哪台机器。
3. 推荐「IPv6 连入 + 纯 IPv4 出站防风控」组合：
   - 主域名只保留 A 记录（不配 AAAA），避免主节点或客户端误走 IPv6；
   - serverIpv6 直接填服务器**裸 IPv6 地址**（不走域名，TLS SNI 会自动回落为主域名，泛域名证书校验仍正常）；
   - 设置页 DNS 解析策略选 ipv4_only：客户端仍可用裸 IPv6 连入 -ipv6 节点，而服务端出站严格仅解析 IPv4，防止目标站风控 IPv6 段。（若 serverIpv6 填了域名且 DNS 为 ipv4_only，客户端渲染时会被自动放开为 prefer_ipv4 以保证 AAAA 可解析。）`,
	},
	{
		ID:      "routing_rules_groups",
		Title:   "路由规则顺序、内置规则集与策略组防坑",
		Summary: "海外域名规则须排在 geoip-cn 之前；启用规则集项必须含 singBoxUrl；auto/failover 策略组勿混入 direct；兜底出站不能是 block。",
		Guide: `1. 规则匹配与顺序坑点：
   - 面板内置默认分流（国内直连 + 海外代理 + 广告拦截）：anti-ad(block) -> geosite-cn(direct) -> geosite-geolocation-!cn(proxy) -> geoip-cn(direct) -> final(proxy)。
   - 默认规则可编辑/停用/调整顺序但不可删除；可用 reset_default_rules 将内置默认规则、内置规则集默认源、默认 proxy 策略组与兜底出站恢复默认（自行新增的规则与规则集保留）。
   - 规则按 order 自上而下依次匹配（可用 reorder_rules 重排）。
   - **常见顺序坑**：geosite-geolocation-!cn（海外域名）必须排在 geoip-cn（国内 IP）之前！若 geoip-cn 在前，域名流量未匹配前就需要先做本地 DNS 解析以判断目标 IP 是否归属 CN，既拖慢速度又可能被本地 DNS 污染误判。
2. 规则集（list_rule_sets / create_rule_set / create_rule_set_item）：
   - 面板内置 4 个规则集（anti-ad、geosite-cn、geosite-geolocation-!cn、geoip-cn），不可删除、不可改名、不可占用其名称，但可新增或切换其内容项源地址（如切换镜像源）。
   - 仍被任何路由规则（含已停用规则）引用的自定义规则集不可删除，需先修改或删除引用它的规则。
   - 每个规则集同时只能启用 1 条内容项；**启用中的内容项必须填写 singBoxUrl（.srs）**，否则服务端内置内核无法加载。
   - 若规则引用了规则集，而该规则集没有启用中的内容项，配置聚合将报错。
3. 策略组与兜底出站：
   - 策略组模式：fixed（固定代理 selector，默认选首个成员）、auto（自动选择 urltest）、failover（故障转移 urltest，高容差倾向靠前成员）。
   - 策略组只服务客户端订阅：成员可选 direct、启用中的入站名（客户端节点）或其它策略组，自定义出站是服务端出口、不能作为成员。**成员留空时自动包含该订阅用户的全部节点**；显式指定成员时严格按所选成员下发。
   - 服务端内核不使用策略组成员：规则/兜底/DNS 指向策略组时按 direct 处理，避免把客户端节点带进服务端配置。
   - **auto / failover 禁止混入 direct**：direct 延迟近 0，urltest 必定选中它，导致整组变直连！客户端渲染不会替你剔除 direct，请在成员里手动移除。
   - 策略组不可与入站/出站同名，组间不可循环引用（A->B->A）；改名入站/出站/策略组会自动级联重写引用，但删除仍被策略组引用的入站、停用或删除仍被引用的出站/策略组会被拒绝。
   - 兜底出站（set_route_final）可选 direct、启用中的出站或策略组（空串=内核默认首个出站）；**不能设为 block**（block 是规则拦截动作而非出站）。`,
	},
	{
		ID:      "dns",
		Title:   "双端生效 DNS 配置与常见避坑",
		Summary: "一份配置同时写入服务端 sing-box 与客户端订阅；建议先查 get_dns_config 的内置预设；注意 local 类型留空地址与 detour 回落逻辑。",
		Guide: `1. 双端生效语义：
   - 面板 DNS 配置同时作用于服务端内置 sing-box（控制出网域名解析与 route.default_domain_resolver）与下发给客户端的订阅（sing-box dns 段 + mihomo dns 段）。
2. 内置预设（推荐先调用 get_dns_config 查看 presets）：
   - direct 使用本地 DNS。anti_poll 推荐用于国内外分流，国内直连域名并发查询阿里和腾讯 DoH，UDP 用于引导解析。remote_doh 默认并发查询 Cloudflare 和 Google DoH。prefer_ipv6 沿用国内外分流并在 sing-box 上优先 IPv6。
   - sing-box 客户端须先升级至 1.14 或更高版本再刷新订阅。服务端和 sing-box 订阅会在手工 DNS 规则后补充直连域名和设为直连的 geosite-cn。
3. 易错点：
   - type="local"（系统本地解析）时 server 与 serverPort 必须留空；其它类型（udp/tcp/tls/https/h3）必须填写 server。
   - server 标签 tag 必须非空且唯一；final 若填写必须在 servers 中存在；rules 里的 server 也必须为单一已存在的服务器 tag，匹配条件（domain/domainSuffix/domainKeyword）的多值用英文逗号分隔。
   - **域名型 DoH/DoT 防死锁**：sing-box 1.14 要求域名型远程 DNS 必须有直连 domain_resolver；面板会自动选取无 detour 的 local 或纯 IP 明文服务器（全缺失时自动合成 dns-local 兜底）。
   - 若把某 DNS 服务器的 detour 指向面板上的自定义出站（客户端订阅里没有该出站），导出订阅时会自动回落到主策略组；若指向策略组则原样保留；指向 direct 时两端均省略 detour（默认直连，避免 sing-box 1.14 报错与 mihomo TUN 下 #DIRECT 超时）。
   - Mihomo 只有 IPv6 开关。选择 ipv4_only 时，域名型 IPv6 节点会让订阅保留 IPv6 解析。Clash Verge Rev 2.6.0 同时启用 TUN 和 Fake-IP 时会将全局 IPv6 开关同步到 dns.ipv6，即使关闭了 DNS 覆写。`,
	},
	{
		ID:      "certs",
		Title:   "TLS 证书管理与一键自签避坑",
		Summary: "支持自签、managed 粘贴 PEM（含 Cloudflare Origin CA）与 path 本地路径三种方式；自签主域名不能是 IP；被入站引用时禁止删除。",
		Guide: `1. 三种证书来源：
   - **一键自签（create_self_signed_cert）**：快速生成自签证书并存为 managed；**主域名 domain 不能是 IP**（IP 必须填在 sans 数组里），days 范围 1-36500，keyType 默认 p256（可选 rsa2048/ed25519）。适合测试、Hysteria2/TUIC（订阅会自动对自签证书设 insecure=true）。
   - **面板托管 PEM（create_cert mode="managed"）**：直接粘贴证书与私钥 PEM（例如 Cloudflare Origin CA 15 年证书、外部申请的 Let's Encrypt 证书），随面板数据目录持久化。
   - **服务器路径（create_cert mode="path"）**：引用服务器上由 acme.sh / certbot 等工具维护的 certPath 与 keyPath 绝对路径，需保证面板进程有读取权限；面板本身**不内置 ACME 自动续签**。
2. 删改坑点：
   - 被任何入站（TLS 证书或 ECH 密钥路径）引用的证书无法删除，必须先修改对应入站解除引用后才能删。
   - Hysteria2 / TUIC / AnyTLS / Trojan 开启 TLS（非 Reality）时必须绑定有效证书，否则内核重建会失败并回滚。`,
	},
}

// registerGuideAITools 注册配置指南与实时配置体检扩展 AI 工具。
func (a *API) registerGuideAITools() {
	topicIDs := make([]string, 0, len(guideTopics)+1)
	topicIDs = append(topicIDs, "all")
	for _, g := range guideTopics {
		topicIDs = append(topicIDs, g.ID)
	}
	a.ai.Register(ai.Tool{
		Name:  "get_config_guide",
		Defer: true,
		Description: "获取 proxy-ui 新版面板各项配置的最佳实践与常见坑点指南（涵盖 Cloudflare CDN 中转/优选 IP、七大入站协议与更新陷阱、" +
			"IPv6 双栈防风控与直连地址、路由规则顺序与规则集、DNS 预设、TLS 证书）。配置复杂功能前建议先查阅对应主题",
		Parameters: toolParams(map[string]any{
			"topic": toolProp("string", "指南主题（缺省 all 返回全部主题摘要，按主题查返回完整细节）", topicIDs...),
		}),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				Topic string `json:"topic"`
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			topic := strings.TrimSpace(arg.Topic)
			if topic == "" || topic == "all" {
				summaries := make([]map[string]string, 0, len(guideTopics))
				for _, g := range guideTopics {
					summaries = append(summaries, map[string]string{
						"topic": g.ID, "title": g.Title, "summary": g.Summary,
					})
				}
				return map[string]any{
					"topic":  "all",
					"topics": summaries,
					"hint":   "传入具体 topic（如 cloudflare_cdn、inbound_protocols、subscription_ipv6）可查看该主题完整避坑细则",
				}, nil
			}
			for _, g := range guideTopics {
				if g.ID == topic {
					return g, nil
				}
			}
			return nil, fmt.Errorf("未知指南主题 %q（可选：%s）", topic, strings.Join(topicIDs, " / "))
		},
	})
	a.ai.Register(ai.Tool{
		Name:  "diagnose_config",
		Defer: true,
		Description: "对当前面板全部配置执行实时避坑体检：检查内核运行/回滚状态、聚合构建报错、所有启用入站的弱配置与 Cloudflare CDN 坑点、" +
			"节点离线/版本不一致/配置待应用、无用户入站、证书解析与过期、面板套 CDN 缺失本机直连地址风险、IPv6 入口与 DNS 策略匹配、规则顺序（geoip-cn 早于海外域名）、" +
			"规则集缺失 singBoxUrl、策略组循环或混入 direct、兜底出站悬空及订阅用户异常",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.diagnoseConfig(), nil
		},
	})
}

// diagIssue 单条配置体检发现。
type diagIssue struct {
	Severity string `json:"severity"`         // error / warning / info
	Category string `json:"category"`         // 所属模块：kernel / inbound / cert / subscription / routing / dns
	Target   string `json:"target,omitempty"` // 定位对象（如入站名、证书名）
	Message  string `json:"message"`          // 问题描述与建议
}

// diagReport 配置实时体检报告。
type diagReport struct {
	KernelRunning    bool        `json:"kernelRunning"`              // 内核是否正在运行
	PendingChanges   bool        `json:"pendingChanges"`             // 是否有已保存但未生效的改动（内核跑在回滚配置上）
	BuildConfigError string      `json:"buildConfigError,omitempty"` // 试跑内核配置聚合的错误
	IssueCount       int         `json:"issueCount"`                 // 发现的问题总数
	Issues           []diagIssue `json:"issues"`                     // 体检发现列表
}

// diagnoseConfig 对当前面板全量配置执行只读避坑体检。
func (a *API) diagnoseConfig() diagReport {
	st := a.kernelStatusOf()
	report := diagReport{
		KernelRunning:  st.Running,
		PendingChanges: st.PendingChanges,
		Issues:         []diagIssue{},
	}
	add := func(severity, category, target, msg string) {
		report.Issues = append(report.Issues, diagIssue{
			Severity: severity, Category: category, Target: target, Message: msg,
		})
	}
	if !st.Running {
		add("error", "kernel", "", "内置 sing-box 内核当前未运行，请查看内核日志（get_kernel_logs）排查启动报错")
	}
	if st.PendingChanges {
		add("warning", "kernel", "", "存在已保存但未生效的配置变更，内核当前运行在上一份可用回滚配置上")
	}
	if _, err := a.buildKernelConfig(0); err != nil {
		report.BuildConfigError = err.Error()
		add("error", "kernel", "", "聚合内核配置失败: "+err.Error())
	}

	inSummary := a.diagnoseInbounds(add)
	a.diagnoseCerts(add)
	a.diagnoseServers(add)
	dnsCfg := a.diagnoseDNS(add)
	a.diagnoseSubscription(inSummary, dnsCfg, add)
	a.diagnoseRouting(add)

	report.IssueCount = len(report.Issues)
	return report
}

// inboundDiagSummary 启用入站体检阶段顺带收集的形态标记，供订阅/IPv6 联动体检复用。
type inboundDiagSummary struct {
	hasDualStack     bool
	hasCDNInbound    bool
	hasDirectInbound bool
}

// diagnoseInbounds 体检所有启用中的入站（连接层警示、CF CDN 坑点、无用户入站、托管证书缺失），
// 并顺带汇总双栈 / CF CDN / 直连入站的存在情况供后续订阅联动体检复用。
func (a *API) diagnoseInbounds(add func(severity, category, target, msg string)) inboundDiagSummary {
	var summary inboundDiagSummary
	var inbounds []db.Inbound
	if err := a.db.Where("enabled = ?", true).Order("id").Find(&inbounds).Error; err != nil {
		add("error", "inbound", "", "读取入站失败: "+err.Error())
		return summary
	}
	var users []db.InboundUser
	_ = a.db.Where("enabled = ? AND suspended = ?", true, false).Find(&users).Error
	activeUserCount := make(map[uint]int)
	for _, u := range users {
		activeUserCount[u.InboundID]++
	}
	certByID := map[uint]db.Certificate{}
	var certs []db.Certificate
	_ = a.db.Find(&certs).Error
	for _, c := range certs {
		certByID[c.ID] = c
	}

	for _, in := range inbounds {
		if in.ServerID == 0 && (in.Listen == "" || in.Listen == singbox.ListenAll) {
			summary.hasDualStack = true
		}
		if activeUserCount[in.ID] == 0 {
			add("info", "inbound", in.Name, "已启用但尚无可用入站用户，该入站暂不会写入内核配置；请新建或更新订阅用户勾选此入站")
		}
		cfg, err := singbox.ParseInboundConfig(in.Protocol, in.Config)
		if err != nil {
			add("error", "inbound", in.Name, "入站配置解析失败: "+err.Error())
			continue
		}
		if in.ServerID == 0 {
			relay := singbox.RelayOf(cfg)
			if relay.CDN {
				summary.hasCDNInbound = true
			} else if strings.TrimSpace(relay.OverrideAddress) == "" {
				summary.hasDirectInbound = true
			}
		}
		for _, w := range singbox.InboundWarnings(in.Protocol, cfg, in.ListenPort) {
			add("warning", "inbound", in.Name, w)
		}
		if tls := singbox.InboundTLS(cfg); tls != nil && tls.Enabled &&
			tls.CertMode == singbox.CertModeManaged && tls.CertID != 0 {
			cert, ok := certByID[tls.CertID]
			if !ok {
				add("error", "inbound", in.Name, fmt.Sprintf("引用的托管证书 ID=%d 不存在", tls.CertID))
			} else if in.ServerID != 0 && cert.Mode == singbox.CertModePath {
				add("error", "inbound", in.Name, fmt.Sprintf("远程服务器入站引用了路径证书 %s（主控本机路径），请在入站 TLS 中直接填写节点上的路径", cert.Name))
			}
		}
	}
	return summary
}

// diagnoseCerts 体检证书解析状态与有效期。
func (a *API) diagnoseCerts(add func(severity, category, target, msg string)) {
	views, err := a.certViews()
	if err != nil {
		add("error", "cert", "", "读取证书失败: "+err.Error())
		return
	}
	for _, v := range views {
		if v.CertError != "" {
			add("error", "cert", v.Name, "证书解析失败: "+v.CertError)
			continue
		}
		if v.DaysLeft == nil {
			continue
		}
		if *v.DaysLeft < 0 {
			add("error", "cert", v.Name, fmt.Sprintf("证书已过期（%d 天前）", -*v.DaysLeft))
		} else if *v.DaysLeft <= 14 {
			add("warning", "cert", v.Name, fmt.Sprintf("证书将在 %d 天内到期，请及时更新", *v.DaysLeft))
		}
	}
}

// diagnoseServers 体检远程节点：离线、配置待应用、最近错误、版本不一致与远程配置聚合失败。
func (a *API) diagnoseServers(add func(severity, category, target, msg string)) {
	views, err := a.serverViews()
	if err != nil {
		add("error", "server", "", "读取服务器列表失败: "+err.Error())
		return
	}
	current := ""
	if a.selfUpdates != nil {
		current = a.selfUpdates.CurrentVersion()
	}
	for _, view := range views {
		if view.Local {
			continue
		}
		if !view.Online {
			add("warning", "server", view.Name, "节点离线：主控无法连接 agent，保存时该节点的配置会先记为待应用，恢复连接后自动补推")
			if view.LastError != "" {
				add("info", "server", view.Name, "离线原因: "+view.LastError)
			}
			continue
		}
		if view.Pending {
			add("warning", "server", view.Name, "有已保存配置尚未在节点生效，主控会自动补推")
		}
		if view.LastError != "" {
			add("warning", "server", view.Name, "最近错误: "+view.LastError)
		}
		if current != "" && view.Version != "" && view.Version != current {
			add("warning", "server", view.Name, fmt.Sprintf("节点版本 %s 与主控版本 %s 不一致，可能在配置校验时被拒；可在服务器页更新节点到主控版本", view.Version, current))
		}
		if _, err := a.buildKernelConfig(view.ID); err != nil {
			add("error", "server", view.Name, "该服务器配置聚合失败: "+err.Error())
		}
	}
}

// diagnoseDNS 体检 DNS 配置及 detour 引用有效性，返回解析后的 DNSConfig（失败返回 nil）。
func (a *API) diagnoseDNS(add func(severity, category, target, msg string)) *singbox.DNSConfig {
	cfg, err := a.readDNS()
	if err != nil {
		add("error", "dns", "", err.Error())
		return nil
	}
	if cfg == nil || !cfg.Enabled {
		return cfg
	}
	validTags := a.activeOutboundTags()
	if groupTags, err := a.enabledGroupTags(); err == nil {
		for tag := range groupTags {
			validTags[tag] = true
		}
	}
	for _, s := range cfg.Servers {
		if s.Detour != "" && !validTags[s.Detour] {
			add("error", "dns", s.Tag, fmt.Sprintf("DNS 服务器 detour 指向的出站 %q 不存在或未启用", s.Detour))
		}
	}
	return cfg
}

// diagnoseSubscription 体检面板套 CDN 缺失 serverHost 风险、IPv6 入口与 DNS 策略匹配，以及订阅用户状态。
func (a *API) diagnoseSubscription(inSummary inboundDiagSummary, dnsCfg *singbox.DNSConfig, add func(severity, category, target, msg string)) {
	settings := a.subscriptionSettings()
	if inSummary.hasCDNInbound && inSummary.hasDirectInbound && settings.ServerHost == "" {
		add("warning", "subscription", "serverHost",
			"同时存在 Cloudflare CDN 入站与直连入站，但未设置节点直连地址（serverHost）：若通过 CDN 域名访问面板，直连节点将误连到 CDN 导致不可用")
	}
	if settings.ServerIPv6 != "" && !inSummary.hasDualStack {
		add("warning", "subscription", "serverIpv6",
			"已配置附加 IPv6 入口（serverIpv6），但当前没有监听 \"::\" 的启用入站，订阅不会生成 -ipv6 节点")
	}
	if settings.ServerIPv6 != "" && !singbox.IsIPAddr(settings.ServerIPv6) &&
		dnsCfg != nil && dnsCfg.Enabled && dnsCfg.Strategy == singbox.StrategyIPv4Only {
		add("info", "subscription", "serverIpv6",
			"serverIpv6 为域名且 DNS 策略为 ipv4_only，sing-box 订阅渲染会自动放宽为 prefer_ipv4；若希望服务端严格纯 IPv4 出站防风控，建议将 serverIpv6 改为裸 IPv6 地址")
	}
	tokens, err := a.tokenViews()
	if err != nil {
		add("error", "subscription", "", "读取订阅用户失败: "+err.Error())
		return
	}
	for _, t := range tokens {
		if t.Revoked {
			continue
		}
		label := t.Name
		if label == "" {
			label = fmt.Sprintf("订阅用户#%d", t.ID)
		}
		if len(t.Nodes) == 0 {
			add("info", "subscription", label, "未勾选任何入站节点，订阅无法拉取到节点")
		}
		if t.Expired {
			add("warning", "subscription", label, "订阅已到期，客户端将返回 403 且入站身份已暂停")
		}
		if t.OverQuota {
			add("warning", "subscription", label, "流量已超出配额，客户端将返回 403 且入站身份已暂停")
		}
	}
}

// diagnoseRouting 体检兜底出站、规则顺序、规则集可用性、策略组环及混入 direct 坑点。
func (a *API) diagnoseRouting(add func(severity, category, target, msg string)) {
	final := a.getSetting(db.SettingRouteFinal)
	if err := a.validateRouteFinal(final); err != nil {
		add("error", "routing", "final", err.Error())
	}

	var rules []db.Rule
	_ = a.db.Where("enabled = ?", true).Order("`order`").Find(&rules).Error
	setNames, _ := a.ruleSetNames()
	seenGeoIPCNDirect := false
	seenGeoNotCNBeforeGeoIP := false
	for _, r := range rules {
		if r.MatchType == db.RuleMatchRuleSet {
			src, err := a.ruleSetSourceOf(r.RuleSetID)
			name := setNames[r.RuleSetID]
			if err != nil {
				add("error", "routing", name, "路由规则引用的规则集异常: "+err.Error())
			} else if src.URL == "" {
				add("error", "routing", name, "规则集启用中的内容项缺少 sing-box 源地址（.srs），内核无法加载")
			}
			switch name {
			case singbox.GeoIPCNTag:
				if r.Outbound == "direct" {
					seenGeoIPCNDirect = true
				}
			case singbox.GeoNotCNTag:
				if r.Outbound != "direct" && r.Outbound != singbox.OutboundBlock {
					if seenGeoIPCNDirect && !seenGeoNotCNBeforeGeoIP {
						add("warning", "routing", name,
							"海外域名规则（geosite-geolocation-!cn）排在 geoip-cn（direct）之后，域名会先触发本地 DNS 解析才判断 IP，建议用 reorder_rules 将其移至 geoip-cn 之前")
					}
					seenGeoNotCNBeforeGeoIP = true
				}
			}
		}
	}

	var groups []db.PolicyGroup
	_ = a.db.Where("enabled = ?", true).Order("id").Find(&groups).Error
	entries := make([]singbox.GroupEntry, 0, len(groups))
	for _, g := range groups {
		e := groupEntryOf(g)
		entries = append(entries, e)
		// 客户端渲染不再替用户剔除 direct；auto/failover 只要含 direct 就会一直选中直连
		if (e.Mode == singbox.GroupModeAuto || e.Mode == singbox.GroupModeFailover) &&
			slices.Contains(e.Members, "direct") {
			add("warning", "routing", g.Name,
				fmt.Sprintf("%s 模式策略组中混入了 direct，direct 延迟近 0 会夺走整组流量，建议移除 direct", e.Mode))
		}
	}
	if cycle := singbox.FindGroupCycle(entries); cycle != nil {
		add("error", "routing", cycle[0], fmt.Sprintf("策略组存在循环引用: %s", strings.Join(cycle, " -> ")))
	}
}

// activeOutboundTags 返回当前可用的服务端出站 tag 集合（含内置 direct 与启用中的自定义出站）。
// 策略组只服务客户端，buildDNS 会把指向策略组的 detour 改写为 direct，因此这里不含策略组。
func (a *API) activeOutboundTags() map[string]bool {
	tags := map[string]bool{db.OutboundTypeDirect: true}
	var outbounds []db.Outbound
	_ = a.db.Where("enabled = ?", true).Select("name").Find(&outbounds).Error
	for _, ob := range outbounds {
		tags[ob.Name] = true
	}
	return tags
}
