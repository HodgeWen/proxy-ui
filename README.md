<div align="center">
  <img src="web/public/favicon.svg" width="72" alt="proxy-ui" />

  <h1>proxy-ui</h1>

  <p><strong>一块真正能用的 sing-box 代理面板。</strong><br />
  内核内置 · 单文件部署 · 按用户计量 · AI 原生工作台</p>

  <p>
    <a href="https://github.com/HodgeWen/proxy-ui/releases"><img src="https://img.shields.io/github/v/release/HodgeWen/proxy-ui?label=release&color=38bdf8" alt="Release" /></a>
    <a href="https://github.com/HodgeWen/proxy-ui/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/HodgeWen/proxy-ui/ci.yml?branch=main&label=CI" alt="CI" /></a>
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+" />
    <img src="https://img.shields.io/badge/sing--box-1.14.4-4ae3b5" alt="sing-box 1.14.4" />
    <img src="https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white" alt="Vue 3" />
  </p>

  <p><a href="README.en.md">English</a> · <strong>简体中文</strong></p>
</div>

![proxy-ui 仪表盘](docs/screenshots/dashboard-light.png)

## 为什么是 proxy-ui

- **单文件，不折腾**：Vue 3 前端经 `go:embed` 打进二进制，sing-box 以库的形式编进同一进程。跑起来只需要一个可执行文件和一个数据目录，SQLite 落盘，无 CGO、无外部依赖。
- **保存即生效**：没有「应用配置」这一步。任何写操作保存后都会聚合配置、校验并热重建内核；新配置起不来时自动回滚到上一份可用配置，失败原因留在保存处。
- **按用户计量，配额才作数**：内置内核启用了 `v2ray_api`，直接读取 `user>>>` 计数器。多人共享同一个入站端口也没关系，每个订阅用户仍有独立的上下行、配额与到期判定。
- **客户端拿到就能用**：同一个 `/sub/:token` 按 User-Agent 自动输出 sing-box 或 Clash/mihomo 配置；面板内可预览两种格式的真实导出，支持二维码、IPv6 节点入口与 CDN 中转。
- **AI 不是装饰**：全屏 AI 工作台通过工具调用真正操作面板——查配置、查流量、做体检，也能在确认后改配置；读类结果直接在右侧复用现有管理页面。
- **好看，而且能换**：12 套主题（6 套浅色 + 6 套深色），整站即时切换，偏好本地记忆。

## 能力一览

| 模块 | 能力 |
| --- | --- |
| **入站** | VLESS（Reality）、Hysteria2、TUIC v5、AnyTLS、Trojan、VMess、Shadowsocks-2022；TLS / Reality / ECH、WebSocket / HTTPUpgrade、masquerade、带宽与拥塞控制、多路复用、TCP Fast Open；保存时给出弱配置警示 |
| **订阅** | 每个订阅用户独立 token、流量配额与到期；勾选入站即生成该用户的独立身份；`sing-box` / `clash` 双格式、二维码、面板内预览、IPv6 附加节点、节点直连地址与 Cloudflare CDN 中转 |
| **路由** | 域名 / IP / 规则集 × 精确 / 后缀 / 关键字 / 正则 / 网段；规则集同时维护 sing-box `.srs` 与 mihomo `.mrs` / `.yaml` 源；策略组、兜底出站、内置「国内直连 + 海外代理 + 广告拦截」默认分流 |
| **仪表盘** | 实时速率与 60 秒迷你曲线、用户统计、内核状态；今日分时堆叠、近 7 天「星期 × 小时」热力图、按入站拆分的流量趋势与连接健康度；分时数据保留 30 天 |
| **DNS** | 服务端与订阅共用一份配置：预设或自定义 UDP / TCP / DoT / DoH / DoH3，按域名分流；同时写入服务端 `dns` 与客户端订阅 |
| **证书** | 一键自签（域名 + IP SAN）、上传 / 粘贴 PEM、引用服务器本地路径；展示域名、到期时间与剩余天数，被入站引用的证书禁止删除 |
| **AI 工作台** | 任意 OpenAI 兼容供应商、多模型、多推理等级；从 `/models` 拉取或手工添加；流式对话、工具调用、写操作确认、读类工具页面复用 |
| **运维** | 内核内置、配置热应用、面板在线更新（SHA-256 校验 + 同 PID 重启）、systemd 安装脚本、SQLite WAL |

## 界面

### 仪表盘

实时速率、用户与内核状态，加上今日分时、入站趋势和连接错误统计——打开面板就知道现在发生了什么。

![仪表盘](docs/screenshots/dashboard-light.png)

### 12 套主题

经典浅色 / 鸢尾 / 青瓷 / 国潮 / 旷野 / 报纸，经典暗色 / 极光 / 午夜 / 霓虹 / 鎏金 / 金属。明暗各 6 套，点选即整站生效。

![主题展示](docs/screenshots/themes-gallery.png)

### AI 工作台

底部导航坞进入全屏 AI 工作台。用自然语言做配置体检、查流量、改规则；工具调用过程可见，写操作先确认，读类工具直接打开右侧管理页面。

![AI 工作台](docs/screenshots/ai-workspace.png)

> 界面目前为简体中文。

## 快速开始

### 下载

从 [GitHub Releases](https://github.com/HodgeWen/proxy-ui/releases) 下载对应平台的单文件产物：

```bash
# linux/amd64
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-linux-amd64

# darwin/arm64（Apple Silicon）
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-darwin-arm64
```

### 安装（Linux / systemd）

```bash
chmod +x proxy-ui-linux-amd64
sudo ./scripts/install.sh install ./proxy-ui-linux-amd64   # 安装、启动并设置开机自启
sudo ./scripts/install.sh status                           # 查看服务状态
sudo ./scripts/install.sh uninstall                        # 卸载（默认保留数据目录）
```

`install.sh` 在仓库的 `scripts/` 目录；只下载了二进制的，先取这个脚本或直接克隆仓库。默认监听 `:8080`，数据目录 `/var/lib/proxy-ui`，可用环境变量覆盖：

```bash
PORT=9000 DATA_DIR=/srv/proxy-ui sudo -E ./scripts/install.sh install ./proxy-ui-linux-amd64
```

升级时重新执行 `install` 即可，服务会自动重启加载新二进制。

手动运行（macOS / 临时调试）：

```bash
./proxy-ui-darwin-arm64 -addr :8080 -data ./data
```

启动参数：`-addr` 监听地址（默认 `:8080`）、`-data` 数据目录（默认 `data`）、`-db` 数据库路径（默认 `<data>/panel.db`）。

### 首次设置

1. 浏览器打开面板地址，首次访问自动进入初始化向导。
2. 在服务器上查看启动日志，找到 8 位一次性设置码：

   ```bash
   sudo journalctl -u proxy-ui -n 50 --no-pager
   ```

3. 用设置码创建唯一管理员。面板没有默认账号口令，设置码在创建成功后立即失效。

### 一条订阅，从零开始

1. **创建入站**：在「入站」页选择协议、监听地址与端口（端口留空会自动分配随机空闲端口），按需配置 TLS / Reality / 证书等连接参数。
2. **创建订阅用户**：在「订阅用户」页新建用户，勾选要下发的入站。面板会在每个入站内为该用户创建独立身份，凭据互不相同，但共享入站端口。
3. **导出订阅**：点该用户的「查看订阅」获取链接或二维码。sing-box 客户端会自动拿到 sing-box 配置，Clash/mihomo 客户端拿到 Clash 配置，也可用 `?format=sing-box|clash` 显式指定。
4. **保存即生效**：改动入站、用户、出站、规则、DNS 或证书后，内核按新配置重建；失败会回滚并提示原因，修好再保存即可。

> **为什么按用户生成身份**：配额与到期要真正生效，必须能按用户统计流量。面板把 sing-box 作为库编进进程并启用 `v2ray_api`，读取 `user>>>` 计数器，因此共享入站端口也能精确计费。同一轮采集还会读取 `inbound>>>` 计数器生成 5 分钟分桶，用于仪表盘的分时趋势与连接健康度。

## 进阶配置

### 订阅发布与 IPv6

「设置 → 订阅发布」可配置**节点直连地址**：面板经 CDN 访问时，填写未走 CDN 的域名或服务器 IP，避免直连节点被解析到 CDN 边缘。VLESS / Trojan / VMess 入站还支持「经 Cloudflare CDN」开关、中转地址与端口覆盖。

服务器有公网 IPv6 时，可在同一页启用 **IPv6 节点入口**（填公网 IPv6 或纯 AAAA 域名，可一键填入探测到的本机地址）。启用后，监听 `::` 的双栈入站会额外下发 `-ipv6` 节点并纳入策略组，客户端更新订阅即可使用，无需重启内核。

### 流量配额与到期

订阅用户可设流量配额（上行 + 下行）与精确到时刻的到期时间。达到配额或到期后，该用户在所有入站中的身份会被暂停并从内核配置移除，订阅端点返回 `403`；清零流量或延长到期后自动恢复。

### DNS

「设置 → DNS」支持预设（国内外分流 / 全 DoH / 本地 / 双栈 IPv6 优先）与自定义服务器（UDP / TCP / DoT / DoH / DoH3 / 本地），并可配置按域名的分流规则。启用后同时写入服务端 `dns` 段与 `route.default_domain_resolver`，并随订阅下发；mihomo 客户端会拿到等价的 `dns:` 段。

### 证书

「证书」页统一管理 TLS 证书，三种来源：一键自签、上传 / 粘贴 PEM、引用服务器本地路径。列表展示域名、到期时间与剩余天数，已过期证书有醒目提示；被入站引用的证书会在删除时给出明确拒绝原因。

### BBR 与 Hysteria2 带宽

QUIC 类协议的拥塞控制不依赖系统配置：TUIC 默认使用 `bbr`；Hysteria2 带宽留空时同样走 BBR，线路不拥塞时表现良好，但拥塞丢包时会降速。要在晚高峰等拥塞链路上发挥 Hysteria2 的优势，需在入站填写下行带宽以启用 Brutal（取 VPS 带宽与本地宽带下行中的较小值，该值是硬上限）。

TCP 类协议（VLESS / Trojan / VMess / Shadowsocks）走系统 TCP 拥塞控制。为其开启 BBR 需在服务器上手动写 sysctl（面板不修改系统参数）：

```bash
cat > /etc/sysctl.d/99-bbr.conf <<'EOF'
net.core.default_qdisc=fq
net.ipv4.tcp_congestion_control=bbr
EOF
sysctl --system
```

前提是内核已带 BBR 模块（必要时先 `modprobe tcp_bbr`）。

### AI 供应商

在「设置 → AI 供应商」维护任意 OpenAI 兼容供应商（OpenAI、DeepSeek、Moonshot、本地 vLLM 等）：新增供应商（base-url + API Key，Key 只存服务端，对话经面板代理转发）后，可从供应商 `/models` 接口拉取并多选导入模型，也可手工添加；每个模型可维护推理等级列表与默认等级。模型 id 跨供应商全局唯一。

### 内核与面板更新

sing-box **1.14.4 已编进面板**，无需下载也无法单独更换版本；升级内核随面板版本一起发布。内核随面板自动运行，配置保存即热应用，仪表盘只读查看状态与日志。

「设置 → 面板更新」可从 GitHub Releases 检查新版本并一键更新：下载、校验 SHA-256、替换自身二进制并同 PID 重启，数据保留。

## 反向代理与 TLS

面板自身只监听 HTTP，HTTPS 建议交给反向代理终止。

**Nginx**

```nginx
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name panel.example.com;

    ssl_certificate     /etc/letsencrypt/live/panel.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/panel.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;

        # 订阅是流式纯文本，AI 对话走 SSE，必须关闭代理缓冲
        proxy_buffering off;
    }
}
```

**Caddy（自动签发证书）**

```caddy
panel.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

> 面板不信任反向代理传来的 `X-Forwarded-For`，登录与首次设置的失败限流按直连地址（即反代 IP）计数。反代部署下所有访问者共享同一个限流桶；单人自用不受影响，多人共用且需按真实 IP 限流时需在面板侧配置受信代理。

## 架构

单进程架构：一个 Go 二进制同时承载内核实例、嵌入的 Vue SPA、REST API、订阅端点与 AI 代理。

```mermaid
flowchart LR
    Browser["浏览器 / Vue 3 SPA"] -->|REST + SSE| API["Gin API / 鉴权"]
    API --> DB[("SQLite")]
    API --> AI["AI 代理 / 工具注册表"]
    API --> Kernel["sing-box 1.14.4<br/>同进程内核"]
    API --> Sub["/sub/:token"]
    Kernel --> Net["入站 / 出站 / 规则 / DNS"]
    Sub --> S1["sing-box 客户端"]
    Sub --> S2["Clash / mihomo 客户端"]
    AI <-->|OpenAI 兼容 SSE| Upstream["OpenAI / DeepSeek / 本地 vLLM …"]
```

| 层 | 选型 |
| --- | --- |
| 语言 / runtime | Go 1.26；TypeScript（Node 26 + bun） |
| 内核 | `github.com/sagernet/sing-box v1.14.4`（库内嵌） |
| 框架 | Gin；Vue 3 + Vue Router + Pinia + `@veltra/desktop` + `@veltra/ai` |
| 数据 | SQLite（glebarez/sqlite + GORM，纯 Go 无 CGO） |
| 构建 | go modules；bun + Vite；前端 `dist` 经 `go:embed` 嵌入 |
| 部署 | 单二进制 + GitHub Releases + 面板自更新 |

> **为什么内核必须内置**：官方 Release 二进制未编入 `with_v2ray_api`，拿不到按用户流量；Clash API 的连接元数据也没有用户字段。只有把内核作为库编进来并启用该标签，共享入站下的按用户配额才成立。

## 开发与构建

需要 Go 1.26+ 与 [bun](https://bun.sh)。

```bash
make dev     # 同起前后端（Vite 热更新，访问 http://localhost:5173，开发数据在 .devdata/）
make test    # 运行全部 Go 测试（已内置必需的内核构建标签）
make build   # 前端构建 + linux/amd64、darwin/arm64 交叉编译，产物在 bin/
```

`make help` 可查看全部命令。版本号经 `git describe` 注入；`make dev` / `make test` / `make build` 已固定带上内核构建标签。若直接 `go run .` 或 `go build`，需要自行加：

```bash
-tags "with_v2ray_api,with_quic,with_utls,with_acme,with_clash_api,with_gvisor"
```

缺少 `with_v2ray_api` 会丢失按用户流量统计，配额功能形同虚设。

## 许可证

个人自用项目，未附开源许可证。
