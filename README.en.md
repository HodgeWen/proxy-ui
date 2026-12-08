<div align="center">
  <img src="web/public/favicon.svg" width="72" alt="proxy-ui" />

  <h1>proxy-ui</h1>

  <p><strong>A proxy panel built on sing-box: lightweight, good-looking and beginner-friendly, with native AI chat for configuration.</strong></p>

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

## Screenshots

### Dashboard

![Dashboard](docs/screenshots/dashboard-light.png)

### 12 themes

![Theme gallery](docs/screenshots/themes-gallery.png)

### AI workspace

![AI workspace](docs/screenshots/ai-workspace.png)

## Quick start

### One-command install (Linux / systemd)

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo bash
```

Downloads the latest `linux/amd64` binary, verifies its SHA256, then installs it, starts the service and enables it at boot. Run the same command again to upgrade.

It listens on `:8080` with data in `/var/lib/proxy-ui` by default. Override with environment variables:

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo PORT=9000 DATA_DIR=/srv/proxy-ui bash
```

To uninstall (keeps data by default; set `PURGE_DATA=1` to remove it as well):

```bash
curl -fsSL https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh | sudo bash -s uninstall
```

### Manual install

Grab the single-file binary for your platform from [GitHub Releases](https://github.com/HodgeWen/proxy-ui/releases):

```bash
# linux/amd64
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-linux-amd64

# darwin/arm64 (Apple Silicon)
curl -LO https://github.com/HodgeWen/proxy-ui/releases/latest/download/proxy-ui-darwin-arm64
```

On Linux, hand the binary to the install script (under `scripts/` in this repository) to register it as a service:

```bash
chmod +x proxy-ui-linux-amd64
sudo ./scripts/install.sh install ./proxy-ui-linux-amd64
sudo ./scripts/install.sh status
sudo ./scripts/install.sh uninstall   # uninstall (keeps data by default)
```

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

[MIT](LICENSE) © 2026 HodgeWen

The panel's own source code is released under MIT. The embedded sing-box kernel is licensed under [GPL-3.0](https://github.com/SagerNet/sing-box/blob/v1.14.4/LICENSE), and the released binaries that include it are distributed under GPL-3.0 as a whole.
