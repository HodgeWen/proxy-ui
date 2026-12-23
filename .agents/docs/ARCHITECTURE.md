# 架构

## 业务架构

面向个人自用的代理面板：sing-box 内核**以内置库形式编进面板**，管理入站、出站、规则集与全局路由规则、DNS 与系统优化，入站用户由订阅用户勾选生成，并按订阅用户分发节点。无套餐、计费、多租户概念，单管理员使用。

同一个二进制有两种运行形态：默认是**主控**（完整面板 + 本机内核），`proxy-ui node` 启动**节点**（只有内置内核 + HTTPS agent，无 UI / 数据库）。主控统一管理全部服务器的入站（入站归属 `server_id`，0 = 本机），出站 / 规则 / 规则集 / DNS 全局一份下发到每台服务器。

核心域与流程：

1. **内核内置且随面板自运行**：`github.com/sagernet/sing-box v1.14.10` 编进面板进程（不再下载外部二进制），带 `with_v2ray_api` 标签，因此可按**用户**统计流量。面板启动即拉起内核（无可用入站时以最小配置运行）；此后面板内**任何写操作保存即热应用**——聚合配置 → 校验 → 重建实例，失败自动回滚上一份可用配置并在该次保存处报错。「应用配置」「启动 / 停止 / 重启」概念与接口整体删除。详见 `.agents/docs/SPEC-core-embedded.md`
2. **入站与用户**：入站是真实监听（协议 + 监听地址 + 端口 + 连接层参数：TLS/Reality/ECH/混淆/masquerade/带宽/拥塞算法/多路复用/TCP Fast Open）；端口默认随机空闲端口（**不默认 443**）。字段与 sing-box `option` 包一一对应；单字段说明留在 `web/src/inbound-schema.ts`，默认值经 `GET /api/inbounds/template/:protocol` 取自后端单一来源。入站内可挂多个用户，各自凭据、**共享入站端口**
3. **订阅用户**：每用户独立匿名 token、流量配额与到期；勾选某入站即在该入站内创建该人的身份。订阅链接走面板同源子路径 `/sub/:token`（按客户端访问地址自适应）+ 二维码，按客户端返回 sing-box 或 clash/mihomo 格式（含 DNS 段）；节点地址按入站所属服务器取：本机使用 `server_host`（空则回落请求 Host）与 `server_ipv6`，远程服务器使用其 `host` / `ipv6`；VLESS/Trojan/VMess 支持中转地址/端口覆盖与「经 Cloudflare CDN」开关（`cdn=true` 时主节点不跳过 TLS 证书校验，IPv6 附加节点与非 CDN 节点保持自签判断）。管理端可按订阅用户预览双格式真实导出（忽略配额与到期，与匿名端点共用同一组装与渲染）
4. **配额执行**：达到配额或到期 → 该用户在各服务器各入站的身份被停用并从内核配置移除（配额核对循环发现状态变化时走同一条热应用路径，推送到全部服务器），订阅端点 403。配额按订阅用户**跨服务器统一累计**
5. **规则体系（两层）**：规则 = 匹配对象（域名 / IP / 规则集）× 匹配方式（精确 / 后缀 / 关键字 / 正则 / 网段）；规则集 = 一个 tag + 多条内容项，每条内容携带 sing-box(.srs) 与 mihomo(.mrs/.yaml) 两个源，同一规则集只启用一条。策略组只服务客户端订阅：成员可选入站 / direct / 其它策略组，客户端严格按所选成员下发；服务端内核不使用策略组，规则 / 兜底 / DNS 指向组时按 direct 处理
6. **DNS**：服务端和 sing-box 1.14+ 订阅共用预设双上游并发查询与直连域名分流，手工 DNS 规则优先于自动补充的直连域名和 geosite-cn。`route.default_domain_resolver` 负责直连引导解析。Mihomo 订阅仅在默认解析、域名策略和直连上游一致且无 fallback 时复用默认解析缓存
7. **面板更新**：面板与节点二进制从 GitHub Releases 更新（二进制替换 + 同 PID 重启）；内核随二进制版本走；节点更新由服务器页触发，节点下载后自动重启 agent
8. **AI 助手**：设置页配置多供应商 → 每供应商多模型 → 每模型多推理等级（模型 id 跨供应商全局唯一）；模型可从供应商 `/models` 拉取导入或手工添加；对话按供应商代理（OpenAI 兼容 SSE），前端经 `GET /api/ai/transport` 元数据喂 `@veltra/ai` 的 `createOpenAITransport`；AI 能以工具（function calling）方式调用面板接口
9. **证书**：一级导航「证书」页统一管理 TLS 证书——一键自签（域名 + 有效期）、上传/粘贴 PEM（面板存储 managed）、引用服务器路径（path）三种来源；列表解析并展示域名、到期时间与剩余天数，入站 TLS 可直接选引用，被引用的证书删除被拒；不做 ACME。远程服务器入站使用 managed 证书时，主控把 PEM 内联写进配置；path 模式指主控本机路径，远程入站不能引用，需直接在入站 TLS 里填节点本地路径
10. **多服务器（主控 + 节点）**：主控持有全部配置与数据库，节点只跑内核与 agent。连接方向为主控 → 节点（HTTPS + Bearer）：`PUT /agent/v1/config` 保存即推送，节点校验/应用/失败回滚后同步返回；`POST /agent/v1/stats` 每 2 秒心跳并回收流量增量，节点侧「增量暂存 + 主控 ack 后清除」，主控宕机期间流量照常累计、恢复后补齐。接入密钥 `pxn1_...` 经 HKDF 派生 Ed25519 TLS 密钥（主控钉公钥）与 Bearer 令牌；节点重启后按落盘配置自恢复，主控按 `configHash` 自动补推离线期间保存的配置。节点离线时保存不阻塞，错误与 pending 标记在服务器页可见。版本不一致时服务器页提示并可一键更新节点到主控版本

参考形态：alireza0/s-ui（入站内多用户 + 每用户一条订阅），本面板的累计流量与配额统一按订阅用户统计。

## 技术架构

单二进制两种运行形态：主控进程同时承载本机内核、嵌入的 Vue SPA、REST API、订阅端点、统计落库与节点 Hub；`proxy-ui node` 只承载内置内核、统计采集与 HTTPS agent。主控通过 `/agent/v1/*` 主动连接节点，不要求节点反连。

- **web（Vue3 SPA）**：`@veltra/desktop`（ultra-ui）组件 + `@veltra/ai`（AI 助手对话组件），前端多语言（简体中文 / 英文 / 俄语 / 法语，界面语言可在导航坞或设置页切换并持久化），构建产物经 `go:embed` 打进二进制
- **api（Gin）**：REST + JSON 统一响应；会话鉴权（动态 Secure Cookie、改密吊销全部会话），首次设置一次性设置码（启动日志下发）+ 登录/设置按 IP 失败限流；单管理员；服务器 CRUD、接入命令、按服务器生成/推送内核配置
- **agent**：主控 Hub（服务器连接、2 秒心跳、流量增量回收、configHash 补推、日志/更新代理）与节点运行时（HTTPS agent、ack 批次、配置落盘、自更新重启）。密钥经 HKDF 派生 Ed25519 TLS 证书钉公钥 + Bearer 令牌
- **subscription**：匿名 token 鉴权的 GET 订阅端点，按 User-Agent/查询参数输出 sing-box / clash(mihomo) 配置；节点地址按入站所属服务器取，本机与各节点分别派生 IPv6 附加节点；另供 api 以订阅用户 ID 做面板内预览（跳过停用/配额/到期校验，共用同一组装与渲染）
- **singbox**：配置生成（入站+多用户/出站/路由/规则集/DNS）、**进程内内核实例生命周期**（`box.New`/`Start`/`Close`；`Apply` 配置未变则跳过重建、失败回滚 `lastGood`、统计监听端口按实例动态分配）、统计采集与落库拆分：`Collector` 每节点/本机各一个（v2ray gRPC 差分 + 日志连接事件），`Recorder` 汇总多个来源每 5 秒单事务批量落库（失败重试不丢数，flush 后对有流量 token 即时配额核对）
- **update**：面板与节点自身的 GitHub Releases 版本查询、下载校验与二进制替换重启（节点经 agent 触发）
- **ai**：多供应商与多模型配置存取（key 不回显、模型 id 跨供应商全局唯一）、上游 `/models` 拉取、`@veltra/ai` transport 元数据构造、按供应商路由的 OpenAI 兼容 SSE 对话代理与工具注册表
- **db**：SQLite 单文件（glebarez 纯 Go 驱动 + GORM，连接带 busy_timeout 与 WAL），存面板配置、账号、服务器、订阅用户/节点绑定、累计流量、5 分钟流量桶与入站连接事件桶；结构版本写在 `PRAGMA user_version`，启动时按 `migrate.go` 的迁移注册表升级（append-only，每个版本与版本号写入同一事务）：当前 v3（多服务器结构，含 `servers` 表、`inbounds.server_id` 与同服务器端口复合索引），v2 → v3 自动迁移并保留全部数据，旧入站全部归本机 `server_id=0`；迁移前用 `VACUUM INTO` 备份为 `<db>.bak-<旧版本>`，失败回滚且不动原库；版本高于面板时直接拒绝启动，低于可迁移下限（v2）时备份后拒绝启动，全新库直接建表并标记当前版本；启动时清理无对应用户的孤儿展示流量

> **为什么内核必须内置**：官方 Release 二进制未编入 `with_v2ray_api`，拿不到按用户流量；Clash API 的连接元数据也没有用户字段。只有把内核作为库编进来并启用该标签，共享入站下的按用户配额才成立。

架构形态与 `PROJECT.md` 一致：前后端分离（独立前端 + REST API），部署为单二进制。

### 技术栈

| 层 | 选型 | 备注 |
| --- | --- | --- |
| 语言 / runtime | Go 1.26；TypeScript（Node 26 + bun） | 后端 Go，前端 TS |
| 内核 | `github.com/sagernet/sing-box v1.14.10`（库内嵌） | 构建标签固定，见 Makefile |
| 框架 | Gin；Vue3 + Vue Router + Pinia + `@veltra/desktop` + `@veltra/ai` | ultra-ui npm 包名为 `@veltra/*` |
| 数据 | SQLite（glebarez/sqlite + GORM） | 纯 Go 无 CGO |
| 构建 / 包管理 | go modules；bun + Vite+（TypeScript 7.1 + @vue/content-mapper 类型检查） | 前端 dist 经 go:embed 嵌入 |
| 测试 | go test（需带内核构建标签） | `make test` |
| 部署 | 单二进制（主控 / `node` 子命令两种形态）+ GitHub Releases + 主控/节点自更新 | 交叉编译，禁 CGO |

## 未决

- CI 与公开发版流水线均已接入（`.github/workflows/ci.yml`：前端构建 + `make test` + 双平台编译；`.pe.jsonc`、`scripts/release.sh`、`.github/workflows/release.yml`、`CHANGELOG.md`：`app` + `public` 标准，触发 `v*` tag 后产出双平台二进制与 `SHA256SUMS` 并建 GitHub Release）
