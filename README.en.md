<div align="center">
  <img src="web/public/favicon.svg" width="72" alt="proxy-ui" />

  <h1>proxy-ui</h1>

  <p><strong>A sing-box panel that actually pulls its weight.</strong><br />
  Embedded kernel · single binary · per-user accounting · AI-native workspace</p>

  <p>
    <a href="https://github.com/HodgeWen/proxy-ui/releases"><img src="https://img.shields.io/github/v/release/HodgeWen/proxy-ui?label=release&color=38bdf8" alt="Release" /></a>
    <a href="https://github.com/HodgeWen/proxy-ui/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/HodgeWen/proxy-ui/ci.yml?branch=main&label=CI" alt="CI" /></a>
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+" />
    <img src="https://img.shields.io/badge/sing--box-1.14.4-4ae3b5" alt="sing-box 1.14.4" />
    <img src="https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white" alt="Vue 3" />
  </p>

  <p><strong>English</strong> · <a href="README.md">简体中文</a></p>
</div>

![proxy-ui dashboard](docs/screenshots/dashboard-light.png)

## Why proxy-ui

- **One file, no moving parts**: the Vue 3 frontend is embedded with `go:embed`, and sing-box is linked into the same process as a library. One executable plus one data directory is all it takes; SQLite persists state, no CGO, no external services.
- **Save means applied**: there is no "apply config" button. Every write aggregates the config, validates it and hot-rebuilds the kernel; if the new config fails to start, the previous working one is restored automatically and the error is reported where you saved it.
- **Per-user accounting that holds up**: the embedded kernel is built with `v2ray_api`, so the panel reads `user>>>` counters directly. Even when several users share one inbound port, each subscription user gets independent upload/download totals, quota enforcement and expiry.
- **Subscriptions clients can consume**: the same `/sub/:token` returns sing-box JSON or Clash/mihomo YAML based on User-Agent. Preview both formats in the panel, scan a QR code, expose IPv6 nodes, or relay through Cloudflare CDN.
- **AI that does real work**: the full-screen AI workspace calls panel tools to inspect config, query traffic and run health checks, and can modify config after confirmation. Read tools reuse the existing management pages in a side panel.
- **Good-looking, and adjustable**: 12 themes (6 light, 6 dark), switched instantly across the whole app and remembered locally.

## At a glance

| Area | What you get |
| --- | --- |
| **Inbounds** | VLESS (Reality), Hysteria2, TUIC v5, AnyTLS, Trojan, VMess, Shadowsocks-2022; TLS / Reality / ECH, WebSocket / HTTPUpgrade, masquerade, bandwidth and congestion control, multiplexing, TCP Fast Open; weak-config warnings on save |
| **Subscriptions** | Per-user token, traffic quota and expiry; checking an inbound creates an independent identity for that user; sing-box / Clash formats, QR code, in-panel preview, IPv6 nodes, direct node address and Cloudflare CDN relay |
| **Routing** | Domain / IP / rule-set × exact / suffix / keyword / regex / CIDR; rule sets keep both sing-box `.srs` and mihomo `.mrs` / `.yaml` sources; policy groups, final outbound, and a built-in "China direct + overseas proxy + ad block" default route |
| **Dashboard** | Live rate with a 60-second sparkline, user stats and kernel status; hourly stacked traffic for today, a 7-day weekday × hour heatmap, per-inbound traffic trends and connection health; time-series data retained for 30 days |
| **DNS** | One configuration shared by server and subscriptions: presets or custom UDP / TCP / DoT / DoH / DoH3 with domain-based split; written to the server `dns` section and shipped to clients |
| **Certificates** | One-click self-signed (domain + IP SAN), upload / paste PEM, or reference a local path; shows domains, expiry and remaining days; referenced certificates cannot be deleted |
| **AI workspace** | Any OpenAI-compatible provider, multiple models and reasoning levels; import from `/models` or add manually; streaming chat, tool calls, write confirmation, read tools reuse existing pages |
| **Operations** | Embedded kernel, hot config reload, panel self-update (SHA-256 verification + same-PID restart), systemd installer, SQLite WAL |

## Screenshots

### Dashboard

Live rate, users and kernel status, plus hourly traffic, inbound trends and connection errors—open the panel and you know what is happening.

![Dashboard](docs/screenshots/dashboard-light.png)

### 12 themes

Classic Light / Iris / Celadon / Guochao / Wild / Newspaper, Classic Dark / Aurora / Midnight / Neon / Gilded / Metal. Six light and six dark, applied across the app on click.

![Theme gallery](docs/screenshots/themes-gallery.png)

### AI workspace

Open the full-screen AI workspace from the bottom dock. Ask it to run a config health check, query traffic or edit rules; tool calls are visible, writes require confirmation, and read tools open the corresponding management page on the right.

![AI workspace](docs/screenshots/ai-workspace.png)

> The current interface ships in Simplified Chinese.

## Quick start

### Download

Grab the single-file binary for your platform from [GitHub Releases](https://github.com/HodgeWen/proxy-ui/releases):

```bash
# linux/amd64
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-linux-amd64

# darwin/arm64 (Apple Silicon)
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-darwin-arm64
```

### Install on Linux (systemd)

```bash
chmod +x proxy-ui-linux-amd64
sudo ./scripts/install.sh install ./proxy-ui-linux-amd64   # install, start and enable at boot
sudo ./scripts/install.sh status                           # service status
sudo ./scripts/install.sh uninstall                        # uninstall (keeps data by default)
```

`install.sh` lives in the repository under `scripts/`; download that script or clone the repo if you only grabbed the binary. It listens on `:8080` with data in `/var/lib/proxy-ui` by default. Override with environment variables:

```bash
PORT=9000 DATA_DIR=/srv/proxy-ui sudo -E ./scripts/install.sh install ./proxy-ui-linux-amd64
```

To upgrade, run `install` again with the new binary; the service restarts onto it automatically.

Run manually (macOS / temporary debugging):

```bash
./proxy-ui-darwin-arm64 -addr :8080 -data ./data
```

Flags: `-addr` listen address (default `:8080`), `-data` data directory (default `data`), `-db` database path (default `<data>/panel.db`).

### First-time setup

1. Open the panel in a browser; a fresh instance enters the setup wizard automatically.
2. Read the 8-character one-time setup code from the server log:

   ```bash
   sudo journalctl -u proxy-ui -n 50 --no-pager
   ```

3. Create the only admin account with that code. There are no default credentials; the code is invalidated as soon as setup succeeds.

### From zero to a subscription

1. **Create an inbound** on the Inbounds page: pick a protocol, listen address and port (leave the port empty to auto-assign a free one), and configure TLS / Reality / certificates as needed.
2. **Create a subscription user** on the Subscriptions page and check the inbounds to expose. The panel creates a separate identity for that user inside each inbound—different credentials, shared port.
3. **Export the subscription** via "View subscription": copy the link or scan the QR code. sing-box clients receive a sing-box config, Clash/mihomo clients receive Clash YAML; use `?format=sing-box|clash` to force a format.
4. **Save and it is live**: changes to inbounds, users, outbounds, rules, DNS or certificates rebuild the kernel; failures roll back with an explanation, so you can fix and save again.

> **Why per-user identities?** Quotas and expiry are only meaningful if traffic can be attributed to a user. The panel links sing-box as a library with `v2ray_api` enabled and reads `user>>>` counters, so shared inbound ports are still billed precisely. The same collection pass reads `inbound>>>` counters into 5-minute buckets for the dashboard's time-series and connection health charts.

## Going further

### Subscription publishing and IPv6

"Settings → Subscription publishing" lets you set a **direct node address**: when the panel is served through a CDN, use a non-proxied domain or server IP here so direct nodes do not resolve to CDN edges. VLESS / Trojan / VMess inbounds also support a "via Cloudflare CDN" switch with relay address and port overrides.

If the server has public IPv6, enable the **IPv6 node entry** on the same page (public IPv6 address or AAAA-only domain, with one-click detection of the local address). Dual-stack inbounds listening on `::` then publish extra `-ipv6` nodes and include them in policy groups; clients just refresh their subscription, no kernel restart.

### Traffic quotas and expiry

Subscription users can set a traffic quota (upload + download) and an expiry time precise to the minute. When either is exceeded, the user's identities are suspended across all inbounds and removed from the kernel config; the subscription endpoint returns `403`. Resetting traffic or extending expiry restores them automatically.

### DNS

"Settings → DNS" supports presets (split China/overseas, all-DoH, local, IPv6-first dual stack) and custom servers (UDP / TCP / DoT / DoH / DoH3 / local), plus domain-based split rules. Once enabled, the configuration is written to both the server `dns` section and `route.default_domain_resolver`, and shipped with subscriptions; mihomo clients receive an equivalent `dns:` block.

### Certificates

The Certificates page manages all TLS certificates from three sources: one-click self-signed, uploaded / pasted PEM, or a referenced server path. The list shows domains, expiry and remaining days, with a clear warning for expired certificates. Certificates still referenced by an inbound are protected from deletion with an explicit reason.

### BBR and Hysteria2 bandwidth

QUIC-based protocols do not depend on system congestion control: TUIC uses `bbr` by default; Hysteria2 also uses BBR when bandwidth is left empty, which works well on uncongested links but gives way under loss. To use Hysteria2's Brutal congestion control on congested evening links, fill in the downlink bandwidth on the inbound (the smaller of the VPS bandwidth and your local downlink; this is a hard cap).

TCP protocols (VLESS / Trojan / VMess / Shadowsocks) use the system TCP congestion control. Enabling BBR for them requires sysctl on the server (the panel does not modify system settings):

```bash
cat > /etc/sysctl.d/99-bbr.conf <<'EOF'
net.core.default_qdisc=fq
net.ipv4.tcp_congestion_control=bbr
EOF
sysctl --system
```

The kernel must provide the BBR module (run `modprobe tcp_bbr` first if needed).

### AI providers

"Settings → AI providers" holds any number of OpenAI-compatible providers (OpenAI, DeepSeek, Moonshot, local vLLM, …). Add a provider (base URL + API key; the key stays server-side and chat is proxied by the panel), then import models from its `/models` endpoint or add them manually. Each model can define several reasoning levels and a default. Model IDs are globally unique across providers.

### Kernel and panel updates

sing-box **1.14.4 is compiled into the panel**; there is no separate kernel download and no version switch—kernel upgrades ship with panel releases. The kernel runs with the panel, applies config on save, and the dashboard exposes read-only status and logs.

"Settings → Panel update" checks GitHub Releases and updates in place: download, verify SHA-256, replace the running binary and restart under the same PID. Data is preserved.

## Reverse proxy and TLS

The panel only speaks HTTP; terminate HTTPS at a reverse proxy.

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

        # Subscriptions are streamed text and AI chat uses SSE: buffering must be off
        proxy_buffering off;
    }
}
```

**Caddy (automatic certificates)**

```caddy
panel.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

> The panel does not trust `X-Forwarded-For` from reverse proxies. Failed login and first-time setup rate limits count against the direct peer address (the proxy IP), so all visitors behind a proxy share one bucket. This is fine for single-user deployments; multi-user setups that need real-IP limiting must configure trusted proxies on the panel side.

## Architecture

Single process: one Go binary carries the kernel instance, the embedded Vue SPA, the REST API, subscription endpoints and the AI proxy.

```mermaid
flowchart LR
    Browser["Browser / Vue 3 SPA"] -->|REST + SSE| API["Gin API / auth"]
    API --> DB[("SQLite")]
    API --> AI["AI proxy / tool registry"]
    API --> Kernel["sing-box 1.14.4<br/>in-process kernel"]
    API --> Sub["/sub/:token"]
    Kernel --> Net["Inbounds / outbounds / rules / DNS"]
    Sub --> S1["sing-box clients"]
    Sub --> S2["Clash / mihomo clients"]
    AI <-->|OpenAI-compatible SSE| Upstream["OpenAI / DeepSeek / local vLLM …"]
```

| Layer | Choice |
| --- | --- |
| Language / runtime | Go 1.26; TypeScript (Node 26 + bun) |
| Kernel | `github.com/sagernet/sing-box v1.14.4` (linked as a library) |
| Frameworks | Gin; Vue 3 + Vue Router + Pinia + `@veltra/desktop` + `@veltra/ai` |
| Data | SQLite (glebarez/sqlite + GORM, pure Go, no CGO) |
| Build | go modules; bun + Vite; frontend `dist` embedded via `go:embed` |
| Deployment | Single binary + GitHub Releases + panel self-update |

> **Why the kernel must be embedded**: official sing-box release binaries are not built with `with_v2ray_api`, so per-user traffic is unavailable; Clash API connection metadata has no user field either. Only an embedded kernel with that tag makes per-user quotas work on shared inbound ports.

## Development

Go 1.26+ and [bun](https://bun.sh) are required.

```bash
make dev     # run frontend + backend (Vite HMR on http://localhost:5173, dev data in .devdata/)
make test    # all Go tests (kernel build tags included)
make build   # frontend build + linux/amd64 and darwin/arm64 cross-compile into bin/
```

`make help` lists every command. The version is injected via `git describe`; `make dev` / `make test` / `make build` already include the required kernel build tags. If you run `go run .` or `go build` directly, add:

```bash
-tags "with_v2ray_api,with_quic,with_utls,with_acme,with_clash_api,with_gvisor"
```

Without `with_v2ray_api`, per-user traffic accounting disappears and quota enforcement is effectively meaningless.

## License

Personal project; no open-source license is provided.
