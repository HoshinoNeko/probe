# Probe — Lightweight, High-Security Linux Server Monitor & Asset Dashboard

English | [简体中文](README.zh-CN.md)

**Probe** is a real-time server monitoring and asset-tracking system built for personal fleets and small-to-medium clusters (≤ 100 Linux servers). The control plane runs on **Go + Vue 3 + PostgreSQL + VictoriaMetrics**, while the collector ships by default as a **1.5 MB statically linked Rust Agent** consuming only **~1.5 MB RSS** (~200 KB private heap)—light enough for 128 MB micro-VPS instances, OpenVZ/LXC/Podman containers, Alpine Linux, and OpenWrt routers.

---

## Table of Contents

- [Features](#features)
- [Why Probe](#why-probe)
- [Architecture & Storage Tiering](#architecture--storage-tiering)
- [GitHub Releases & Multi-Arch GHCR / Docker Hub Images](#github-releases--multi-arch-ghcr--docker-hub-images)
- [Docker One-Click Deployment (Recommended)](#docker-one-click-deployment-recommended)
- [Using an Existing Host Nginx Reverse Proxy](#using-an-existing-host-nginx-reverse-proxy)
- [Native systemd Deployment](#native-systemd-deployment)
- [Installing Linux Agents](#installing-linux-agents)
- [Building from Source & Local Development](#building-from-source--local-development)
- [Operations & Environment Variables](#operations--environment-variables)

---

## Features

- **Global Overview**:
  - Online node counter with per-node green/red status strip (hover to inspect node name and status).
  - Aggregate real-time bandwidth (upload + download) with automatic Low / Medium / High load badge.
  - Current billing-cycle cumulative traffic (outbound / inbound), permanent daily bar chart modal, and one-click admin reset.
  - **Live-FX Asset Valuation**: Hourly exchange rates fetched from ECB (Frankfurter) supporting CNY / USD / EUR / HKD / JPY / GBP / SGD, computing annualized cost, monthly average, and remaining asset value; gracefully falls back to cached rates with a stale badge on outage.
- **Filtering & Sorting**:
  - Multi-select country/region filter with flag icons and node counts (URL-synced for easy sharing).
  - Sort ascending/descending by default order, name, CPU, memory, disk, upload speed, download speed, quota usage, average ping latency, uptime, expiry date, or renewal price.
- **Hardware & OS Monitoring**:
  - Real-time CPU (20-segment CSS bar + core count), memory, disk (with root `/` fallback for Podman/Docker `overlayfs`), and 1/5/15-minute load averages.
  - IPv4 / IPv6 stack reachability badges and vector OS icons (Debian, Ubuntu, Alpine, OpenWrt/ImmortalWrt, Arch, Rocky, AlmaLinux, CentOS, Fedora, Synology DSM, and generic Linux).
  - ECharts historical charts (`1h / 6h / 24h / 7d / 30d / 90d / 1y`) with automatic hot/archive query routing.
- **Traffic & Quota Accounting**:
  - Live upload/download speed (color-coded by magnitude + live activity dots) and cycle-to-date in/out totals.
  - Server-side NIC counter delta accounting resilient against reboots, NIC reconfiguration, and duplicate-agent misconfigurations.
  - Supports three billing modes: `sum` (in + out), `out` (outbound only), and `max` (`max(in, out)`), plus custom monthly reset day (clamped safely for short months like February).
- **ISP Route Probing (CT / CU / CM)**:
  - Independent latency (ms) and packet loss (%) probing against China Telecom (CT), China Unicom (CU), and China Mobile (CM), with built-in and custom targets pushed live to all online agents.
  - Dual 24-slot historical strips (latency + packet loss) per ISP with configurable green/yellow/red thresholds.
  - Ping timeouts only reflect in the route-probing strip and never falsely flag healthy servers with a red anomaly card border.
- **Lifecycle & Alerting**:
  - Continuous uptime, color-coded expiry countdown, and renewal price badge.
  - Red card highlight for offline nodes, stagnant/out-of-range metrics, critical disk usage (> 95%), or expired nodes.
  - Hysteresis-debounced alert engine (N consecutive triggers, M recoveries, silence window) supporting **Telegram Bot**, **Email (Resend / SendGrid / Mailgun / Brevo / Postmark / Mailjet / MailerSend / Aliyun DirectMail / SMTP)** with global & per-channel toggles, and **Webhook (optional HMAC-SHA256 signing)**.
- **Three-Layer Guest Visibility Matrix**:
  - Control **Master Switch → Per-Node Visibility → 24-Field Global Defaults & 3-State Node Overrides (Inherit / Show / Hide)**.
  - Enforced via **strict server-side JSON pruning**: hidden nodes and fields never leave the server for guests, and guest overview totals aggregate only visible nodes.
- **Internationalization (i18n) & Mobile UX**:
  - Built-in **English (`en-US`)** and **Simplified Chinese (`zh-CN`)** UI powered by `vue-i18n` with automatic browser locale detection, one-click switcher, and `Accept-Language`-aware backend API errors.
  - Flicker-free Light/Dark theme toggle, compact card mode, mobile 2×2 overview grid, responsive card-based admin UI, and iOS input focus zoom prevention.

---

## Why Probe

| Dimension | Probe Design | Measured Performance |
|---|---|---|
| **Ultra-Light Agent** | Zero-async-runtime Rust (`std` + `rustls` + direct `/proc` & `statvfs`), static `musl` binary | Binary **`1.3–1.5 MB`**, `VmRSS` **`1.2–1.6 MB`** (~200 KB private heap), 2 steady-state threads |
| **Broad Compatibility** | Zero glibc dependency; supports systemd (hardened KVM & container-safe), Alpine OpenRC, OpenWrt procd | Tested on Debian 11/12/13, Alpine, 128 MB OpenVZ, 256 MB LXC, Podman (`x86_64` & `arm64`) |
| **Secure by Default** | Read-only agent (no WebShell / remote exec); per-node HMAC-SHA256 challenge-response; outbound-only (zero inbound ports on monitored hosts) | Argon2id, TOTP 2FA, CSRF, DNS-level SSRF protection, strict CSWSH Origin check, audit logs |
| **Long-Term Archiving** | Memory (2s live) → `vm-hot` (10s / 90d) → `vmalert` rollup → `vm-archive` (5m / 3y) → PG daily rollup (forever) | ~6 GB total disk for 100 nodes over 3 years; runs smoothly on a 1 vCPU / 2 GB VPS |
| **Zero On-Host Builds** | GitHub Actions builds multi-arch (`amd64` / `arm64`) GHCR & Docker Hub images + Cosign signatures + Release binaries | Production deploys require only `docker compose pull && docker compose up -d` |

---

## Architecture & Storage Tiering

```mermaid
flowchart LR
    subgraph Nodes["Monitored Linux Nodes"]
        AR["probe-agent (Rust, ~1.5MB)<br/>WSS /agent/ws"]
        AG["probe-agent (Go, optional)<br/>gRPC over TLS"]
    end

    subgraph ControlPlane["Control Plane (Docker Compose / systemd)"]
        PX["Caddy / Nginx<br/>TLS 1.3 :443"]
        SV["probe-server (Go)<br/>Embedded Vue 3 · Single-Port Mux"]
        PG[("PostgreSQL 17<br/>Metadata / Traffic / Alerts / RBAC")]
        VH[("vm-hot<br/>10s raw · 90d")]
        VA[("vm-archive<br/>5m rollup · 3y")]
        VR["vmalert<br/>5m downsampling"]
    end

    UI["Browser (Guest / Admin)"]
    NT["Telegram / Webhook"]

    AR & AG -->|"Outbound Push · HMAC Challenge"| PX --> SV
    UI -->|"HTTPS + WebSocket /ws"| PX
    SV --> PG
    SV -->|"10s batch write"| VH
    VH --> VR -->|"remote write"| VA
    SV -->|"≤7d hot / >7d archive"| VH & VA
    SV --> NT
```

### Storage Tiers

| Tier | Resolution | Retention | Backend | Purpose |
|---|---|---|---|---|
| Real-time | 2s | 10 min + last 24 ping rounds | Server RAM | Live dashboard snapshot & WebSocket push (zero DB queries) |
| Hot TSDB | 10s | 90 days (configurable) | `vm-hot` (VictoriaMetrics) | `1h / 6h / 24h / 7d` historical charts |
| Archive TSDB | 5m (`avg/max/last`) | 3 years (configurable) | `vm-archive` (VictoriaMetrics) | `30d / 90d / 1y` long-term trends (routed automatically) |
| Daily Rollup | 1 day | Permanent | PostgreSQL | Daily traffic bar chart, billing quota ledger, audit history |

### Security Highlights
- **Transport**: Full TLS 1.3; domainless self-signed mode auto-generates an ECDSA P-256 cert and pins its SHA-256 fingerprint (constant-time verification) in the generated agent install command.
- **Per-Node Isolation**: Every node has a unique UUID and 32-byte secret encrypted at rest with AES-256-GCM (`PROBE_SECRET_KEY`). Agent handshakes use HMAC-SHA256 challenge-response + ±120s clock skew check + anti-replay nonce cache + per-connection rate limiting.
- **Admin & API Hardening**: Argon2id password hashing (with constant-time dummy verification against username enumeration), login rate-limiting & lockout, mandatory initial password change, TOTP 2FA (password required to disable), automatic revocation of other sessions on password change, `HttpOnly + Secure + SameSite=Strict` cookies + CSRF token validation, and 1 MiB request body cap.
- **Attack Surface Controls**: Strict `url.Parse` host equality for WebSocket `Origin` (blocks CSWSH); DNS-resolving SSRF dialer on outbound notifications (blocks loopback, cloud metadata `169.254.169.254`, multicast, and private IPs unless `PROBE_NOTIFY_ALLOW_PRIVATE=true`); zero shell interpolation in `pg_dump` backups.

---

## GitHub Releases & Multi-Arch GHCR / Docker Hub Images

This repository ships with ready-to-use GitHub Actions workflows that dynamically use `${{ github.repository_owner }}` so forks work with zero hardcoded usernames:

1. **Release via Git Tag (recommended)**:
   ```bash
   git tag v1.0.0
   git push origin v1.0.0
   ```
   Triggers [.github/workflows/release.yml](.github/workflows/release.yml) to:
   - Cross-compile static musl Rust Agents (`probe-agent-linux-amd64` / `probe-agent-linux-arm64`) and Go Server binaries with `SHA256SUMS` and publish a GitHub Release.
   - Build & push multi-arch (`linux/amd64`, `linux/arm64`) images with SBOM, Provenance, and keyless Cosign signatures to:
     - `ghcr.io/hoshinoneko/probe-server:<version>` & `:latest` (or `ghcr.io/<your-owner>/...` on forks)
     - `ghcr.io/hoshinoneko/probe-agent:<version>` & `:latest`
2. **Manual Dispatch**: Run `Actions → Release & Publish GHCR Images → Run workflow` to rebuild and push images on demand.
3. **Make GHCR Packages Public**: After the first publish, set `probe-server` and `probe-agent` visibility to **Public** under GitHub **Packages** so hosts can pull without authenticating.
4. *(Optional Docker Hub Mirror)*: Add `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` in `Settings → Secrets → Actions` to simultaneously mirror images to Docker Hub (`docker.io/<user>/probe-server` and `probe-agent`).

---

## Docker One-Click Deployment (Recommended)

Production hosts pull prebuilt GHCR images directly—**no on-host compilation required**.

### Option 1: One-Click Installer Script (Idempotent, Auto-Generates Secrets)

> Defaults to `ghcr.io/hoshinoneko/probe-server` (pass `--owner <your-owner>` for forks). Re-running the script preserves existing secrets and data; pass `--version v1.x.x` to upgrade.

**1. With Domain + Built-in Caddy Auto-HTTPS (easiest):**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker --domain probe.example.com
```

**2. Behind an Existing Host Nginx / Caddy (listens on `127.0.0.1:18080` only):**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker --domain probe.example.com --proxy-only
```

**3. IP-Only Mode (built-in self-signed TLS 1.3 on `:8443`):**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker
```

### Option 2: Manual Docker Compose Setup

```bash
mkdir -p /opt/probe/data/{pg,vm-hot,vm-archive,server,caddy}
sudo chown -R 65532:65532 /opt/probe/data/server
cd /opt/probe

cp /path/to/repo/deploy/{docker-compose.yml,Caddyfile,vmalert-rollup.yml} .
cp /path/to/repo/deploy/.env.example .env
chmod 600 .env
```

Edit `.env` (defaults to `GHCR_OWNER=hoshinoneko`; replace all placeholder secrets using `openssl rand -hex 32`):
```ini
GHCR_OWNER=hoshinoneko
PROBE_REPO=hoshinoneko/probe
PROBE_VERSION=latest
PG_PASSWORD=<random-password>
PROBE_SECRET_KEY=<64-hex-master-key>
PROBE_ADMIN_INIT_PASSWORD=<initial-admin-password>
```

Start the stack:
```bash
docker compose pull
docker compose up -d
```

---

## Using an Existing Host Nginx Reverse Proxy

In `--proxy-only` mode, `probe-server` binds only to `127.0.0.1:18080`. Use the included template [deploy/nginx.example.conf](deploy/nginx.example.conf), which configures:
- `location /agent/ws`: WebSocket upgrade proxy for the Rust Agent
- `location /ws`: WebSocket upgrade proxy for real-time browser updates
- `location /probe.v1.ProbeService/`: `grpc_pass grpc://127.0.0.1:18080;` (optional, for Go gRPC Agent)
- `location /`: HTTP API and embedded Vue 3 SPA

---

## Native systemd Deployment

Supports Debian 11+, Ubuntu 20.04+, and Rocky / Alma / RHEL 8+ using local PostgreSQL Unix socket peer auth (no DB password required):

```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode systemd --domain probe.example.com --version v1.0.0
```

Creates four systemd units: `probe-vm-hot`, `probe-vm-archive`, `probe-vmalert`, and `probe-server`.

---

## Installing Linux Agents

### 1. One-Click POSIX Script (systemd / Containers / Alpine OpenRC / OpenWrt procd)

Sign in to the Admin Panel (`https://<your-domain>/admin`) → **Nodes** → **+ Add Node** to generate a ready-to-paste command with a unique UUID and one-time secret:

```bash
curl -fsSL 'https://probe.example.com/install-agent.sh' | sudo sh -s -- \
  --server 'probe.example.com:443' \
  --uuid '<node-uuid>' \
  --secret '<node-secret>'
```

- Pure POSIX `#!/bin/sh` (works even without `bash`, e.g. Alpine & OpenWrt).
- Verifies binary checksums against `SHA256SUMS` from GitHub Releases.
- Auto-detects environment: full hardened systemd sandbox (`DynamicUser`, `ProtectSystem=strict`, `MemoryMax=64M`) on KVM/bare-metal; container-safe unprivileged user on OpenVZ/LXC/Podman; OpenRC on Alpine; `procd` on OpenWrt.
- Uninstall: `curl -fsSL 'https://probe.example.com/install-agent.sh' | sudo sh -s -- --uninstall`

### 2. Docker Agent (`scratch` image, ~1.5 MB)

```bash
docker run -d --name probe-agent --restart unless-stopped \
  --net host --pid host --cap-drop ALL --read-only \
  -v /:/host:ro \
  -e HOST_PROC=/host/proc -e HOST_SYS=/host/sys -e HOST_ETC=/host/etc -e HOST_ROOT=/host \
  -e PROBE_SERVER=probe.example.com:443 \
  -e PROBE_UUID=<node-uuid> \
  -e PROBE_SECRET=<node-secret> \
  ghcr.io/hoshinoneko/probe-agent:latest
```

---

## Building from Source & Local Development

### Prerequisites
- Go `1.23+`
- Node.js `22+`
- Rust `1.80+` (or Docker `rust:1-alpine` / `messense/rust-musl-cross` for static musl agent builds)
- `protoc`, `protoc-gen-go`, `protoc-gen-go-grpc` (only if modifying `.proto`)

### Build Commands

```bash
# 1. Build Vue 3 frontend and embed into Go server
cd web && npm ci && npm run build && cd ..
rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist

# 2. Run Go test suite with race detector
go test -race -v ./...

# 3. Build Linux server binary
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X main.version=1.0.0" -o bin/probe-server-linux-amd64 ./cmd/server

# 4. Build static musl Rust Agent via Docker (amd64 / arm64)
docker run --rm -v "$PWD/agent-rs:/src" -w /src rust:1-alpine \
  sh -c 'apk add --no-cache musl-dev && cargo build --release'
# Output: agent-rs/target/release/probe-agent (~1.5 MB)

docker run --rm -v "$PWD/agent-rs:/home/rust/src" messense/rust-musl-cross:aarch64-musl \
  cargo build --release --target aarch64-unknown-linux-musl
# Output: agent-rs/target/aarch64-unknown-linux-musl/release/probe-agent (~1.3 MB)
```

Or use the root `Makefile`: `make test`, `make web`, `make build-server`, `make proto`.

---

## Operations & Environment Variables

### Common Operations

| Action | Docker Compose | systemd |
|---|---|---|
| Reset admin password & disable TOTP | `docker compose exec server /probe-server admin reset` | `sudo -u probe probe-server admin reset` |
| Run DB migrations manually | `docker compose exec server /probe-server migrate` | `sudo -u probe probe-server migrate` |
| Backup PG + VictoriaMetrics | `docker compose exec server /probe-server backup --dir /data/backup` | `sudo -u probe probe-server backup --s3 s3://bucket/probe` |
| Stream server logs | `docker compose logs -f server` | `journalctl -u probe-server -f` |
| Upgrade version | Bump `PROBE_VERSION` in `.env`, then `docker compose pull && docker compose up -d` | Re-run `install-server.sh --mode systemd --version vX.Y.Z` |

### Server Environment Variables

| Variable | Description | Default |
|---|---|---|
| `PROBE_DB_DSN` | PostgreSQL connection string (required) | — |
| `PROBE_SECRET_KEY` | Master key for AES-256-GCM encryption of node secrets, notify configs, and TOTP (required) | — |
| `PROBE_ADMIN_INIT_PASSWORD` | Initial `admin` password created on first boot | Random |
| `PROBE_TLS_MODE` | `self` (built-in self-signed TLS 1.3 `:8443`) / `proxy` (h2c behind reverse proxy `:8080`) | `self` |
| `PROBE_LISTEN_ADDR` | HTTP/gRPC/WS listen address | `:8443` / `:8080` |
| `PROBE_VM_HOT_URL` | Hot VictoriaMetrics endpoint | `http://127.0.0.1:8428` |
| `PROBE_VM_ARCHIVE_URL` | Archive VictoriaMetrics endpoint | `http://127.0.0.1:8429` |
| `PROBE_CORS_ORIGINS` | Allowed WebSocket `Origin` list (comma-separated; exact `r.Host` match when empty) | — |
| `PROBE_REPO` | GitHub repository (`<owner>/probe`) used in generated agent install commands | `hoshinoneko/probe` |
| `PROBE_NOTIFY_ALLOW_PRIVATE` | Allow webhooks to target RFC1918/private IPs (loopback & IMDS always blocked) | `false` |

---

## License

MIT License
