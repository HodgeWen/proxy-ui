# 代码地图

> 内核以库形式内嵌（`github.com/sagernet/sing-box v1.14.10`），构建需带 `with_v2ray_api` 等标签，详见 `.agents/docs/SPEC-core-embedded.md`。

## 树

```text
proxy-ui/
├── main.go               # 入口：默认启动面板（addr/data/db）；`proxy-ui node` 启动节点模式（仅内核 + HTTPS agent）；Version 经 ldflags 注入
├── embed.go              # //go:embed all:web/dist 嵌入前端构建产物
├── internal/
│   ├── server/           # Gin 路由装配、会话中间件与统一守卫、SPA 静态资源回退；构造本机内核、Collector/Recorder、节点 Hub，注册 /api/servers* 与匿名订阅端点 /sub/:token
│   ├── api/              # REST handlers：鉴权（一次性设置码/登录限流/改密吊销会话）；服务器 CRUD / 接入命令 / 重置密钥 / 节点日志、测速与更新；按服务器生成并推送内核配置（applyKernelConfig / applyThenOK，所有写 handler 复用；本机失败置 pendingChanges，远程 pending 由 Hub 记录）；面板自更新；实时速率、按订阅用户累计流量（节点可展开）、分时流量趋势与入站连接健康度、按服务器聚合的流量排名；入站 CRUD（分页 + all=true + serverId 过滤，随机端口按服务器分配，视图只带用户数；用户统一由订阅勾选生成；协议默认值 template 端点；保存远程入站后可从主控探测端口连通性）；订阅用户（分页，配额/到期/勾选入站/重置链接/清零流量/双格式配置预览）；出站/证书（分页 + all=true）；规则集与规则（两层模型，默认规则可编辑不可删、被引用规则集不可删）/策略组（仅客户端订阅，成员为入站 / 策略组 / direct，留空自动包含全部节点，服务端引用按 direct）/兜底出站/默认分流重置（保留自定义规则与规则集；tag 引用一致性：入站改名级联组成员，出站与策略组改名级联规则 / 组成员 / 兜底 / DNS detour，删除或停用被引用项拒绝，成员与循环引用在保存处校验）；DNS；AI（工具与 REST 共用各资源 createXxx/updateXxx/deleteXxx 编排，覆盖全部面板配置、配置指南 get_config_guide 与实时体检 diagnose_config）
│   ├── agent/            # 主控 ↔ 节点：接入密钥派生（HKDF → Ed25519 TLS 钉公钥 + Bearer）、协议类型、节点 HTTPS agent（stats ack 批次、PUT config 校验/应用/落盘、日志、自更新）、主控 Hub（2s 心跳、流量增量回收、configHash 补推、在线/版本/pending 状态）
│   ├── db/               # SQLite（glebarez+GORM）连接、全量模型（含服务器、分时流量与入站连接事件桶）、显式版本迁移（migrate.go：PRAGMA user_version + 迁移注册表，append-only）；v2 → v3 自动迁移并保留数据（旧入站归本机 server_id=0），迁移前 VACUUM INTO 备份为 <db>.bak-<旧版本>，版本高于面板或低于 v2 时拒绝启动；启动时清理无对应用户的孤儿展示流量
│   ├── singbox/          # 内置内核：连接层配置模型与协议映射、多用户凭据生成与 users 渲染、路由规则与规则集、DNS 模型与预设、配置聚合（BuildConfig）、进程内实例生命周期（manager.go：Start 失败回滚 lastGood、Apply 配置未变则跳过重建、统计端口按实例动态分配）、统计采集与落库拆分（collector.go 每秒差分 user/inbound 与日志事件为 Delta；stats.go Recorder 汇总本机与各节点增量、5 分钟桶、5 秒单事务落库、失败重试不丢数）、配置哈希（ConfigHash）
│   ├── subscription/     # 订阅导出：按 token 取用户在各入站的身份→客户端节点（按入站所属服务器取 host / ipv6：本机 server_host 回落请求 Host，远程用 Server.Host / IPv6；中转覆盖与 Cloudflare CDN 开关处理）、策略组/规则映射（成员留空自动包含全部用户节点；显式指定成员时严格按成员下发：入站 / direct / 策略组）、sing-box 与 mihomo 双格式渲染（含 DNS 段、IPv6 支持与 rule-providers）、配额/到期拒绝、匿名端点、面板内预览（按订阅用户 ID，跳过校验）
│   ├── update/           # 面板与节点自身更新：GitHub Releases 版本查询、下载校验、二进制替换与同 PID 重启（主控经 server 接口、节点经 agent 触发）
│   └── ai/               # AI 多供应商/多模型配置存取、上游 /models 拉取、@veltra/ai transport 元数据、按供应商 SSE 对话代理、面板工具注册表（defer 延迟加载标记）
├── README.md             # 运行说明：一句话介绍、界面截图、一键安装（自动下载最新版）/ 手动安装、首次向导（一次性设置码）、架构、开发构建、许可证
├── CHANGELOG.md          # 发行变更日志（按版本记录面向使用者的变更）
├── Makefile              # dev/dev-api/dev-web/run/build/test/clean（已内置内核构建标签）
├── .github/workflows/
│   ├── ci.yml            # CI：前端构建 + make test + 双平台编译（push/PR 触发）
│   └── release.yml       # 公开发版流水线：v* tag 触发测试、双平台编译（注入 main.Version）、SHA256SUMS 与 GitHub Release
├── scripts/
│   ├── build.sh          # 一键构建：前端 + linux/amd64、darwin/arm64 交叉编译（禁 CGO，含内置内核标签）；产出 bin/checksums.txt，dirty 树默认拒绝（ALLOW_DIRTY=1 放行）
│   ├── install.sh        # linux systemd 安装脚本：自动下载最新版并校验 SHA256，可传本地二进制；支持 install / node <key> [port] / status / uninstall（面板与节点两个 unit）
│   └── release.sh        # Go 应用公开发版入口脚本（检查、门禁、--dry-run、提交 CHANGELOG 并推送分支与附注 tag）
└── web/                  # Vue3 SPA（独立 npm 包，bun + Vite+）
    ├── dist/             # 前端构建产物（go:embed 嵌入）
    ├── public/           # 原样拷进构建产物根的静态文件：站点图标 favicon.svg 及其 32px PNG 回退（Safari 不支持 SVG 站点图标）
    └── src/
        ├── api/          # 请求封装与各资源接口（入站/服务器/出站/证书/规则+规则集/策略组/订阅用户/统计/DNS/AI/面板更新）
        ├── stores/       # Pinia：auth
        ├── views/        # 向导（一次性设置码）/登录（共用 AuthShell 品牌认证外壳）/仪表盘（服务器在线数/离线/待应用汇总，点击进服务器页；实时速率与 60 秒曲线，用户统计，分时流量/时段热力，服务器流量排名且点击联动过滤入站趋势，入站趋势与入站稳定性）/入站（分页列表，服务器列与筛选带离线标识，保存远程入站后自动探测端口，用户数只读）/服务器（ServersView，本机固定在首行 + 远程节点：在线/版本/内核/pending/延迟、进入时一次性加载、手动检测节点速度、创建后同弹框展示接入命令并轮询上线信息、日志、更新、重置密钥、删除）/出站/证书（分页列表，一键自签、上传/粘贴 PEM、路径引用，到期倒计时）/规则（按对象分四 tab：路由规则/规则集/策略组/兜底与默认）/订阅用户（分页列表 + 配额用量；「服务器设置」入口跳服务器页；链接弹框按格式分 tab 带各自二维码；双格式配置预览弹框；勾选入站按服务器分组展示）/设置（拆分为 settings/ 四个平级 tab：账号/面板更新/AI/DNS；DNS 采用三卡分块 + 表格/弹框维护服务器与规则；主题在底部导航坞按钮的就近气泡面板里选）
        ├── settings/     # 设置页四个 tab 组件（AccountTab/PanelUpdateTab/AiTab/DnsTab）、AI 弹框（AiProviderDialog/AiModelDialog/AiImportDialog）与 DNS 弹框（DnsServerDialog/DnsRuleDialog）
        ├── components/   # AppLayout（无侧栏/顶栏：UScroll 内容画布 + 全宽吸附玻璃页头（独立毛玻璃参数、按滚动距离连续收起）/Teleport 动作槽 + 底部悬浮导航坞（页面 / 主题 / 退出）+ 右下角独立 AI 浮动按钮；AI 模式用全屏工作台覆盖经典布局并隐藏 Dock，由浮动按钮双向切换；跨页入口经 app-navigation 在 AI 模式先切回经典再导航）、AuthShell（登录/向导品牌外壳：主题氛围背景 + 代理路由动效 + 玻璃表单）、BrandLogo（P 形中继标识 + 字标，与站点图标同源）、ListSurface（表格即表面的列表容器：可选工具条 / 加载遮罩 / 底部分页栏，表格无内层边框）、AiWorkspace（AI 浮动按钮进入的全屏 UAiChat 工作台：对话、工具卡片、加载/失败/无供应商三态）、AiPagePanel（读工具映射到复用页面组件的右侧面板内容）、EmbeddedPage（嵌入页头标题/副标题 + 页面级操作槽，内容随侧边面板滚动）、ThemePicker（导航坞主题按钮的就近气泡面板：13 预设迷你界面缩略图网格，点选即时热切换）、LanguagePicker（导航坞语言按钮气泡面板，四种界面语言即时切换）、ChartCanvas（Chart.js 画布：ResizeObserver、主题换色、卸载销毁）、EmptyState、FormGroupCard、InboundForm、BrutalTuner（Hysteria2 下行 Brutal 一键测速与采用推荐）、OutboundEditorDialog、RuleListCard、RuleSetCard、RuleSetDialog、RuleEditDialog、PolicyGroupCard、RouteDefaultCard、SubscriptionLinksDialog、SubscriptionEditorDialog、SubscriptionPreviewDialog（sing-box/mihomo 双格式只读预览）、KernelLogDialog（本机 / 节点内核日志弹框，传 serverId，仅打开期间轮询）、DialogFooter
        ├── i18n/         # 轻量多语言（简体中文 / 英文 / 俄语 / 法语）：中文源文案作 key 的扁平词典 + t() 插值 + 语言持久化与 html lang 同步；messages/ 存三份译文
        ├── composables/  # useEnabledOverride（USwitch 失败不下刷 workaround，多列表/卡片共用）
        ├── utils/        # format.ts（formatBytes/formatUptime/formatDateTime）、clipboard.ts（copyText）
        ├── brutal-speed.ts # Hysteria2 浏览器测速（固定 speed.cloudflare.com 流式采样）与下行推荐启发式
        ├── inbound-schema.ts # 七协议字段 schema 与弱配置警示（默认值经 template 端点取后端单一来源）
        └── router/       # 路由与守卫
```

## 模块

| 模块 | 路径 | 职责 | 主要入口 |
| --- | --- | --- | --- |
| server | `internal/server/` | 路由装配、会话守卫、SPA 静态资源、匿名订阅端点；装配本机内核、Collector/Recorder 与节点 Hub，后台启动采集/落库/心跳并异步 `StartKernel` | `New(Options)` |
| api | `internal/api/` | REST handlers（见上）；`applyKernelConfig` 本机 + 各节点热应用编排（串行化，本机失败置 pendingChanges、远程 pending 在 Hub）、`applyThenOK` 落库后热应用并写响应（失败仍成功响应、msg 按服务器带原因）；REST 与 AI 工具共用各资源 createXxx/updateXxx/deleteXxx 编排；`ReconcileQuota` 全量 / `ReconcileQuotaTokens` 增量刷新配额暂停状态 | `New(db, sessions, core, selfUpdates, rec, local, hub, dataDir)` |
| agent | `internal/agent/` | 主控 Hub 与节点运行时：接入密钥派生、HTTPS 公钥钉死、Bearer 鉴权、stats ack 批次、配置校验/应用/落盘、日志、自更新、2 秒心跳与 configHash 补推 | `NewHub(rec)` / `RunNode(ctx, options)` |
| db | `internal/db/` | SQLite 连接、模型、显式版本迁移（`migrate.go`：v2 → v3 自动迁移并保留数据，迁移前备份；未知版本拒绝启动）；v3 多服务器结构 | `Open(path)` |
| singbox | `internal/singbox/` | 配置模型与映射、多用户渲染、路由与规则集、DNS、进程内内核生命周期（`Apply` 幂等应用 + 失败回滚）、Collector 采集、Recorder 多来源落库、5 分钟分时桶、ConfigHash | `New(dir)` / `NewCollector(mgr)` / `NewRecorder(db)` |
| subscription | `internal/subscription/` | 订阅组装与双格式渲染（节点按所属服务器取 host / ipv6）、配额拒绝、匿名端点、面板内预览（跳过停用/配额/到期校验） | `New(db, dataDir)` |
| update | `internal/update/` | 面板与节点自身版本查询与自更新 | `NewSelfUpdate(version)` |
| ai | `internal/ai/` | 多供应商与多模型配置（key 不回显、模型 id 全局唯一）、上游 /models 拉取、transport 元数据、按供应商 SSE 对话代理、工具注册表 | `New(db)` |
| web | `web/` | Vue3 SPA | `src/main.ts` |

## 依赖

`web` → `api`（REST，开发模式经 Vite 代理）、`server` → `api` → `db`、`server` → `subscription` → `db`、`api` → `singbox`（内核实例 + 统计落库）→ `db`、`api` → `agent`（节点推送/状态）→ `singbox` / `db`、`server` → `agent`（Hub 生命周期）、`api` → `update`（面板自更新）、`api` → `ai` → `db`、`api` → `subscription`（订阅预览）。

```mermaid
graph TD
    web[web Vue3 SPA] --> api[api]
    api --> db[(db)]
    api --> singbox[singbox 内置内核]
    api --> agent[agent Hub / 节点]
    api --> update[update 自更新]
    api --> ai[ai]
    api --> subscription
    agent --> singbox
    agent --> db
    singbox --> db
    subscription[subscription] --> db
    ai --> db
    server[server] --> api
    server --> agent
    server --> subscription
```

## 关键路径

- **启动**：`main.go` → 默认面板 / `node` 子命令分流；主控 `db.Open` 按 `PRAGMA user_version` 初始化或迁移库结构（v2 → v3 自动迁移并保留数据，迁移前 `VACUUM INTO` 备份为 `*.bak-<旧版本>`；版本高于面板或低于 v2 时拒绝启动）→ `server.New` 装配路由、本机内核、Collector/Recorder、节点 Hub（读 servers 并建立连接）与嵌入资源（未初始化时生成一次性设置码打印进启动日志）→ 后台运行本机采集、统计落库、Hub 心跳，并 `api.StartKernel` 立即拉起本机内核、向全部节点推送配置（失败只告警，面板照常可用）→ HTTP 服务。节点模式读 `node.key` 派生密钥，按 `<data>/core/config.json` 恢复内核（无配置用最小配置），起 HTTPS agent
- **入站 → 用户**：创建入站（端口留空则分配随机空闲端口；指定 `serverId` 决定归属服务器）→ 订阅用户勾选该入站 → `api.syncTokenNodes` 在该入站下建 `InboundUser` 并写 `SubscriptionNode` 绑定
- **订阅拉取**：客户端 GET `/sub/:token` → subscription 校验停用/到期/配额 → 取该 token 在各入站中未暂停的用户 → 按入站所属服务器取 host / ipv6，渲染 sing-box / mihomo 配置（同一入站的节点共享 `server_port`）
- **订阅预览**：管理端 GET `/api/subscription/tokens/:id/preview?format=sing-box|mihomo` → `subscription.Preview` 跳过停用/配额/到期校验，共用匿名端点同一 `assemble`/`Render`（内容一致，差异只在校验）；无可用节点时返回 400 与原因。AI 工具 `preview_subscription` 走同一路径
- **节点接入**：服务器页新建服务器（`agent.NewKey` 生成 `pxn1_` 密钥）→ 复制接入命令到节点执行 `install.sh node <key> [port]` → 节点写 `node.key` 并启动 agent（HKDF 派生 TLS 公钥/令牌）→ 主控 Hub 每 2 秒 `/agent/v1/stats` 心跳，按 `configHash` 补推配置；节点离线时保存不阻塞、记 pending，恢复后自动补推
- **节点统计回收**：节点 Collector 每秒差分，增量在节点内存暂存；主控 `POST /stats` 带 ack 拉取批次 → 主控 `Recorder.Add` 并入落库窗口 → 下次请求 ack 后节点清除批次。响应丢失时节点重发同序号批次，不重复计数；主控重启（空 bootId）丢弃未确认批次但保留 pending，宁可少记几秒也不重复
- **配额执行**：本机与各节点 `Collector` 每秒经 v2ray 统计 gRPC 读 `user>>>` 与 `inbound>>>` 计数器，差分后分别进入本机 `Drain` / 节点批次；主控 `Recorder` 每 5 秒单事务批量累加进 `user_traffics` / `token_traffics`，同时 upsert 5 分钟 `traffic_buckets` 与 `inbound_event_buckets`（失败重试不丢数）→ flush 成功即对本轮有流量的 token 调 `api.ReconcileQuotaTokens` 即时核对，超限/到期/停用则置 `InboundUser.enabled=false`（30s `ReconcileQuota` 循环兜底）→ `buildKernelConfig(serverID)` 只输出该服务器的启用用户（无用户的入站跳过），推送到全部服务器，订阅端点返回 403
- **分时与健康度**：`GET /api/stats/traffic-series` 按 `scope=total|inbound` 聚合 `traffic_buckets`，`GET /api/stats/inbound-health` 聚合 `inbound_event_buckets`；都是 5 分钟落库、30 天保留，前端按浏览器时区对齐小时/6 小时桶
- **保存即热应用**：任一写 handler 落库成功后调 `api.applyKernelConfig`（`applyMu` 串行化）→ 本机 `buildKernelConfig(0)` 聚合入站+用户/出站/规则/DNS，各远程服务器并发 `buildKernelConfig(serverID)` → 本机 `core.CheckConfig` + `core.Apply`（配置未变跳过；失败由 Manager 回滚 `lastGood`），远程 `hub.Apply` 同步 PUT 配置（节点侧校验/应用/失败回滚）→ 任一服务器失败时 `applyThenOK` 仍写成功响应、msg 按「本机: …；服务器名: …」携带原因（前端 `request()` 对非 ok msg 弹警告；数据保留），本机失败置 `pendingChanges`、远程 pending 由 Hub 记录，仪表盘/服务器页常驻黄条直到应用成功。不存在「应用配置」接口与按钮
- **DNS 双端生效**：设置页保存到 `SettingDNS` → `BuildConfig` 与 `RenderSingBox` 共用 `DNSConfig.JSON` 生成并发查询和直连域名规则，分别设置 `route.default_domain_resolver`。`RenderClash` 根据分流策略决定能否省略 `direct-nameserver` 以复用缓存
- **AI 工具调用**：后端 `ai.Tool` 全部标记 `defer` 延迟加载；前端 `@veltra/ai` 顶层仅暴露 `search_tools` 与 `call_tool` 元工具，模型按需检索 Schema 后经 `call_tool` 下发 → POST `/api/ai/tools/call` → api 按名回落业务模块 → 结果回灌模型；对话本体按供应商经 `/api/ai/providers/:id/chat` 代理上游 SSE（transport 元数据来自 `GET /api/ai/transport`）
