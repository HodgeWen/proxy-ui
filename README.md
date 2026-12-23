<div align="center">
  <img src="web/public/favicon.svg" width="72" alt="proxy-ui" />

  <h1>proxy-ui</h1>

  <p><strong>一个基于 sing-box 的代理面板：轻量、高颜值、小白友好，支持用原生 AI 对话来配置。</strong></p>

  <p>
    <a href="https://github.com/HodgeWen/proxy-ui/releases"><img src="https://img.shields.io/github/v/release/HodgeWen/proxy-ui?label=release&color=38bdf8" alt="Release" /></a>
    <a href="https://github.com/HodgeWen/proxy-ui/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/HodgeWen/proxy-ui/ci.yml?branch=main&label=CI" alt="CI" /></a>
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+" />
    <img src="https://img.shields.io/badge/sing--box-1.14.10-4ae3b5" alt="sing-box 1.14.10" />
    <img src="https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white" alt="Vue 3" />
  </p>

  <p><a href="README.en.md">English</a> · <strong>简体中文</strong></p>
</div>

![proxy-ui 仪表盘](docs/screenshots/dashboard-light.png)

## 界面

### 仪表盘

![仪表盘](docs/screenshots/dashboard-light.png)

### 12 套主题

![主题展示](docs/screenshots/themes-gallery.png)

### 代理管家

![代理管家](docs/screenshots/ai-workspace.png)

## 快速开始

### 一键安装（Linux / systemd）

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo bash
```

自动下载最新版 `linux/amd64` 二进制，校验 SHA256 后安装、启动并设置开机自启；升级时重新执行同一条命令。

默认监听 `:8080`，数据目录 `/var/lib/proxy-ui`，可用环境变量覆盖：

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo PORT=9000 DATA_DIR=/srv/proxy-ui bash
```

卸载（默认保留数据目录，`PURGE_DATA=1` 时一并删除）：

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo bash -s uninstall
```

### 多服务器节点

主控可以在「服务器」页添加远程节点：节点只运行内置内核与 HTTPS agent，不占数据库、不提供 UI。新建服务器后复制接入命令到节点服务器执行：

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo bash -s -- node <接入密钥> 2096
```

- 节点数据目录默认 `/var/lib/proxy-ui-node`，agent 端口默认 `2096`。
- **请只在防火墙 / 云安全组中对该端口放行主控服务器 IP**；节点与主控之间还使用接入密钥派生的 TLS 公钥钉死 + Bearer 鉴权。
- 节点的入站在主控「入站」页创建时选择所属服务器；出站 / 规则 / DNS 全局共用并自动下发。
- 证书：远程入站选择「面板存储证书」时，主控会把 managed 证书的 PEM 内联写进节点配置，节点无需放证书文件；不同服务器使用不同域名时，按域名分别上传证书并在对应入站选择。证书页的「主控本机路径」只适用于主控本机；远程节点请在入站 TLS 中直接填写节点本地路径（适合节点自行 ACME 续期，但面板不会监控该文件）。
- 节点离线时保存不会阻塞，配置标记为「待应用」，恢复连接后自动补推；主控宕机期间节点流量继续累计，恢复后补齐。
- 节点重启会先按本地落盘配置恢复代理，无需等待主控；主控上线后按 `configHash` 自动补推差异。

节点更新与卸载：

```bash
sudo ./scripts/install.sh status
sudo ./scripts/install.sh uninstall   # 同时卸载面板与节点服务（默认保留数据）
```

### 手动安装

从 [GitHub Releases](https://github.com/HodgeWen/proxy-ui/releases) 下载对应平台的单文件产物：

```bash
# linux/amd64
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-linux-amd64

# darwin/arm64（Apple Silicon）
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-darwin-arm64
```

Linux 下把二进制交给安装脚本（仓库 `scripts/` 目录）注册为服务：

```bash
chmod +x proxy-ui-linux-amd64
sudo ./scripts/install.sh install ./proxy-ui-linux-amd64
sudo ./scripts/install.sh status
sudo ./scripts/install.sh uninstall   # 卸载（默认保留数据目录）
```

手动运行（macOS / 临时调试）：

```bash
./proxy-ui-darwin-arm64 -addr :8080 -data ./data
```

启动参数：`-addr` 监听地址（默认 `:8080`）、`-data` 数据目录（默认 `data`）、`-db` 数据库路径（默认 `<data>/panel.db`）。节点模式：`./proxy-ui node -addr :2096 -data ./node-data`（数据目录需先放好 `node.key`）。

### 数据库升级

面板使用显式版本迁移。从 v2（单机结构）升级到 v3（多服务器结构）时，启动会自动迁移并保留管理员、设置、入站/用户、出站、规则、订阅用户与流量、证书、AI 配置，旧入站统一归到本机（`server_id=0`）。

迁移前会自动把数据库备份到同目录的 `panel.db.bak-2`（文件已存在时追加时间戳），请保留备份直到确认新版本运行正常；systemd 安装的数据目录默认是 `/var/lib/proxy-ui`。

数据库版本低于 v2（不支持自动迁移）或高于当前面板时，面板会拒绝启动且不修改原库（低版本会先备份），按启动日志提示处理后再启动；全新数据库会自动建表并标记当前版本。

### 首次设置

1. 浏览器打开面板地址，首次访问自动进入初始化向导。
2. 在服务器上查看启动日志，找到 8 位一次性设置码：

   ```bash
   sudo journalctl -u proxy-ui -n 50 --no-pager
   ```

3. 用设置码创建唯一管理员。面板没有默认账号口令，设置码在创建成功后立即失效。

导入或刷新 sing-box 订阅前，请先将客户端内核升级至 **1.14 或更高版本**，以支持预设的双上游并发 DNS 查询。Mihomo 用户可直接刷新订阅。Clash Verge Rev 2.6.0 同时启用 TUN 和 Fake-IP 时会将全局 IPv6 开关同步到 DNS，选择「仅 IPv4」后请检查实际生效的 `dns.ipv6`。

### Hysteria2 下行带宽调优

在客户端选定待测节点，确保浏览器访问 `speed.cloudflare.com` 时走该节点。编辑已有 Hysteria2 入站，展开「高级选项」，关闭「忽略客户端带宽设置」后点击「开始测速」。每次最多下载约 19 MB。面板根据浏览器当前线路的下载速度、空闲延迟和下载时的延迟估算 Brutal 下行带宽，无法自动识别出口或切换速率逐档验证。

「采用推荐值」只填入下行带宽。保存会影响该入站的所有用户，客户端需要刷新订阅。

## 架构

单二进制两种运行形态：主控同时承载本机内核、嵌入的 Vue SPA、REST API、订阅端点、统计落库与节点 Hub；`proxy-ui node` 只承载内置内核与 HTTPS agent。主控主动连接节点（HTTPS + Bearer），保存即推送、每 2 秒回收流量增量。

```mermaid
flowchart LR
    Browser["浏览器 / Vue 3 SPA"] -->|REST + SSE| API["Gin API / 鉴权"]
    API --> DB[("SQLite")]
    API --> AI["AI 代理 / 工具注册表"]
    API --> Kernel["sing-box 1.14.10<br/>本机内核"]
    API --> Hub["agent Hub"]
    Hub -->|"HTTPS 推送配置 / 回收增量"| Node["节点<br/>sing-box + agent"]
    API --> Sub["/sub/:token"]
    Kernel --> Net["入站 / 出站 / 规则 / DNS"]
    Node --> Net
    Sub --> S1["sing-box 客户端"]
    Sub --> S2["Clash / mihomo 客户端"]
    AI <-->|OpenAI 兼容 SSE| Upstream["OpenAI / DeepSeek / 本地 vLLM …"]
```

| 层 | 选型 |
| --- | --- |
| 语言 / runtime | Go 1.26；TypeScript（Node 26 + bun） |
| 内核 | `github.com/sagernet/sing-box v1.14.10`（库内嵌） |
| 框架 | Gin；Vue 3 + Vue Router + Pinia + `@veltra/desktop` + `@veltra/ai` |
| 数据 | SQLite（glebarez/sqlite + GORM，纯 Go 无 CGO） |
| 构建 | go modules；bun + Vite+；前端 `dist` 经 `go:embed` 嵌入 |
| 部署 | 单二进制（主控 / `node` 子命令）+ GitHub Releases + 主控 / 节点自更新 |

> **为什么内核必须内置**：官方 Release 二进制未编入 `with_v2ray_api`，拿不到按用户流量；Clash API 的连接元数据也没有用户字段。只有把内核作为库编进来并启用该标签，共享入站下的按用户配额才成立。

## 开发与构建

需要 Go 1.26+ 与 [bun](https://bun.sh)。

```bash
make dev     # 同起前后端（Vite+ 热更新，访问 http://localhost:5173，开发数据在 .devdata/）
make test    # 运行全部 Go 测试（已内置必需的内核构建标签）
make build   # 前端构建 + linux/amd64、darwin/arm64 交叉编译，产物在 bin/
```

`make help` 可查看全部命令。版本号经 `git describe` 注入；`make dev` / `make test` / `make build` 已固定带上内核构建标签。若直接 `go run .` 或 `go build`，需要自行加：

```bash
-tags "with_v2ray_api,with_quic,with_utls,with_acme,with_clash_api,with_gvisor"
```

缺少 `with_v2ray_api` 会丢失按用户流量统计，配额功能形同虚设。

## 许可证

[MIT](LICENSE) © 2026 HodgeWen

面板源码以 MIT 许可发布；内嵌的 sing-box 内核为 [GPL-3.0](https://github.com/SagerNet/sing-box/blob/v1.14.10/LICENSE) 许可，包含它的发行二进制整体按 GPL-3.0 分发。
