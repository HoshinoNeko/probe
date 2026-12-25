# AGENTS.md — AI Coding Agent Handoff & Architecture Guide

This document is written for AI coding agents (and human contributors) taking over or extending the **Probe** repository. Read this before editing code.

---

## 1. Repository Map

```text
probe/
├── cmd/
│   ├── server/main.go               # Server entrypoint: single-port HTTP/WS/gRPC mux + subcommands (migrate, admin reset, backup, version)
│   └── agent/main.go                # Optional Go gRPC agent entrypoint
├── agent-rs/                        # PRIMARY Linux Agent (Rust, ~1.5 MB static musl, ~1.5 MB RSS, zero async runtime)
│   ├── Cargo.toml                   # opt-level="z", lto="fat", panic="abort", strip=true
│   └── src/{main.rs,ws.rs,collector.rs,ping.rs}
├── proto/probe/v1/probe.proto       # gRPC protobuf schema (for Go agent)
├── gen/probe/v1/                    # Generated protobuf Go stubs (do not edit by hand)
├── migrations/
│   ├── migrations.go                # //go:embed *.sql
│   └── 00001_init.sql               # PostgreSQL schema + default CT/CU/CM ping targets & alert rules
├── internal/
│   ├── model/models.go              # Shared domain structs (Node, TrafficPeriod, PingTarget, GuestVisibilityConfig, etc.)
│   ├── crypto/crypto.go             # Argon2id, AES-256-GCM Box, HMAC-SHA256, self-signed TLS + SHA-256 fingerprint
│   ├── webui/                       # //go:embed all:dist  <-- built Vue 3 frontend copied here before `go build`
│   ├── agent/                       # Go agent internals (collector, ping, gRPC transport)
│   └── server/
│       ├── api/router.go            # REST API, security headers, SPA fallback, /install-agent.sh
│       ├── auth/auth.go             # Sessions, HttpOnly/Strict cookies, CSRF, TOTP 2FA, login rate limit & lockout
│       ├── ingest/
│       │   ├── server.go            # gRPC Stream handler, HMAC challenge-response, nonce anti-replay, live config push
│       │   └── ws_agent.go          # Lightweight /agent/ws WebSocket handler (used by Rust agent), shares state/auth/broadcast
│       ├── state/manager.go         # In-memory node runtime, 10m ring buffer, 24-slot ISP ping buffers, status evaluator
│       ├── traffic/traffic.go       # Server-side NIC counter delta (reboot/wrap safe), sum/out/max modes, reset day window
│       ├── visibility/visibility.go # Three-tier guest visibility bitmask & server-side JSON pruning DTOs
│       ├── fx/fx.go                 # Hourly Frankfurter ECB FX fetcher with DB fallback + stale/calculating flags
│       ├── billing/billing.go       # Annualized cost, monthly avg, remaining value calculator
│       ├── alert/engine.go          # Hysteresis alert engine (N trigger, M recover, silence window)
│       ├── notify/notify.go         # Telegram + Webhook dispatcher with DNS-level SSRF protection
│       ├── store/pg/store.go        # pgxpool repository + embedded goose migrations
│       ├── store/vm/client.go       # VictoriaMetrics batch writer (10s agg) & time-range query router (<=7d hot, >7d archive)
│       └── ws/hub.go                # Dual-channel (guest/admin) dashboard WebSocket broadcaster
├── web/                             # Vue 3 + TypeScript + Vite + Pinia + vue-i18n + UnoCSS + ECharts + flag-icons
│   ├── index.html                   # Inline dark-mode bootstrap + mobile viewport anti-zoom
│   └── src/
│       ├── style.css                # Custom CSS preflight reset + light/dark CSS vars + 16px mobile input anti-zoom
│       ├── i18n/                    # vue-i18n setup (auto-detect + localStorage) & zh-CN / en-US locale dictionaries
│       ├── api/client.ts            # Fetch wrapper (auto X-CSRF-Token + Accept-Language) + reconnecting ProbeWS
│       ├── types/probe.ts           # TS interfaces mirroring Go DTOs
│       ├── utils/format.ts          # Byte/speed/uptime/currency & server-message localization helpers
│       ├── components/              # OverviewCards, NodeCard, SegmentedBar, PingStrip, OsIcon, LangToggle, HistoryModal, TrafficModal
│       └── views/                   # DashboardView, LoginView, AdminView
├── deploy/
│   ├── embed.go                     # //go:embed install-agent.sh (served by /install-agent.sh)
│   ├── docker-compose.yml           # Production Compose stack pulling GHCR prebuilt images
│   ├── .env.example                 # Template env file (defaults to GHCR_OWNER=hoshinoneko)
│   ├── Caddyfile / nginx.example.conf / vmalert-rollup.yml
│   ├── install-server.sh            # Idempotent Docker / systemd server installer
│   ├── install-agent.sh             # POSIX sh universal agent installer (systemd KVM/container, Alpine OpenRC, OpenWrt procd)
│   └── systemd/                     # 4 systemd units for native server deployment
├── Dockerfile.server / Dockerfile.agent / Dockerfile.agent-rs
└── .github/workflows/{ci.yml,release.yml}
```

---

## 2. Critical Architectural Invariants (DO NOT BREAK)

1. **Agents are strictly read-only**: Never add remote command execution, WebShell, or arbitrary file read/write to either `agent-rs` or `cmd/agent`. Agents only collect metrics/probes and initiate outbound TLS connections.
2. **Server-side guest visibility pruning**: Hidden nodes and hidden fields MUST be omitted before JSON serialization inside `internal/server/visibility`. Guest overview totals (`online`, `bandwidth`, `traffic`, `assets`) MUST be aggregated ONLY across guest-visible nodes. Always run `go test ./internal/server/visibility/...` after changing DTOs or fields.
3. **Ping failures do NOT mark node cards red**: In `internal/server/state/manager.go` (`evaluateAll`), three-network ping timeouts or missing probe data MUST NOT set `status = anomaly` or `alert_highlight = true`. Ping quality is shown solely in the three-network strip. Only offline (>30s), frozen metrics (>5m), invalid metric ranges, disk >95%, or expired nodes trigger red card highlighting.
4. **Traffic accounting is server-side**: Agents report raw NIC byte counters (`rx_tot`, `tx_tot`) and `boot_id`. The server computes deltas (`internal/server/traffic/traffic.go`), handling reboots (`boot_id` change) and counter wraps (`curr < prev`), then persists periodically to `traffic_period` and `traffic_daily`.
5. **Single-port multiplexing**: `probe-server` serves Web UI, REST API, `/ws`, `/agent/ws`, and gRPC on ONE port (`:8080` with `h2c` when `PROBE_TLS_MODE=proxy`, or `:8443` with self-signed TLS 1.3 when `PROBE_TLS_MODE=self`).
6. **Frontend embed build order**: `internal/webui/embed.go` embeds `internal/webui/dist/`. Whenever you edit anything under `web/`, you MUST run:
   ```bash
   cd web && npm run build && cd ..
   rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist
   ```
   before building `cmd/server` or `Dockerfile.server`.
7. **Frontend CSS & mobile rules**:
   - Do NOT add `bg-*` or `text-*` utility classes onto `<body>` in `web/index.html`; `web/src/style.css` owns `--bg-page` and `--text-main` for light/dark themes.
   - Keep the CSS preflight reset and the `@media (max-width: 768px)` `font-size: 16px !important` rule in `web/src/style.css` so iOS browsers do not zoom on input focus and do not render native iOS pill chrome on buttons.
   - Keep `OsIcon.vue`, `agent-rs/src/collector.rs`, and `internal/agent/collector/collector.go` in sync whenever adding a new OS distro.

---

## 3. Wire Protocols

### Primary: Rust Agent WebSocket (`/agent/ws`, JSON text frames)
Implemented in `internal/server/ingest/ws_agent.go` and `agent-rs/src/{main.rs,ws.rs}`:
1. Client → Server: `{"t":"hello","uuid":"<uuid>","v":"1.0.0-rs"}`
2. Server → Client: `{"t":"challenge","nonce":"<32-hex>","ts":<unix_sec>}`
3. Client → Server: `{"t":"auth","uuid":"<uuid>","nonce":"<nonce>","ts":<unix_sec>,"hmac":"<hmac_sha256_hex>"}`
   where HMAC message is `"{uuid}|{nonce}|{ts}"` keyed by raw node secret.
4. Server → Client: `{"t":"auth_ok","ok":true,"cfg":{"report_sec":2,"ping_sec":60,"ping_cnt":10,"net_exclude":[...],"targets":[...]}}`
5. Steady state:
   - Client → Server: `{"t":"static",...}`, `{"t":"metric",...}`, `{"t":"ping",...}`
   - Server → Client (async push on config change): `{"t":"cfg","cfg":{...}}`

### Secondary: Go Agent gRPC (`proto/probe/v1/probe.proto`)
Implemented in `internal/server/ingest/server.go` and `internal/agent/transport/client.go`. Uses the exact same HMAC challenge-response formula and pushes into the exact same `state.Manager`.

---

## 4. Security Invariants (Post-Audit Baseline)

Preserve all of the following controls when adding endpoints or features:
- **No shell execution in Go**: `cmd/server/main.go` (`runPGDumpGzip`) invokes `pg_dump` directly with `compress/gzip` — never introduce `sh -c` with interpolated variables.
- **Strict WebSocket `Origin` check**: `internal/server/ws/hub.go` parses `Origin` with `url.Parse` and checks exact host equality (`strings.EqualFold(u.Host, r.Host)`). Never regress to `strings.Contains`.
- **SSRF protection on outbound notifications**: `internal/server/notify/notify.go` validates URL schemes (`http`/`https`), disables redirects, and blocks loopback / link-local / IMDS (`169.254.169.254`) / unspecified (and private IPs unless `PROBE_NOTIFY_ALLOW_PRIVATE=true`) at dial time.
- **Request limits & error hygiene**: `api/router.go` wraps all request bodies in `http.MaxBytesReader(..., 1<<20)` and logs 500 errors server-side via `writeInternalError` without leaking raw DB/internal error strings to clients.
- **Auth & session hygiene**:
  - `auth.Login` equalizes timing for non-existent usernames using `dummyPasswordHash`.
  - `auth.ClientIP` only trusts `X-Real-IP` / `X-Forwarded-For` when `PROBE_TLS_MODE=proxy` and `RemoteAddr` is loopback/private.
  - Password change revokes all other sessions (`DeleteUserSessionsExcept`).
  - Disabling TOTP requires `current_password`.
  - `POST /api/v1/auth/logout` enforces CSRF when a session is present.
- **Rust agent safety**: `agent-rs/src/ws.rs` uses constant-time fingerprint comparison, bounds handshake header count (≤ 64) and line length (≤ 4096), and bounds WS frame size (≤ 256 KB). Keep `agent-rs` free of Tokio and avoid panicking `.unwrap()` on network/untrusted data.

---

## 5. Build, Test & Verification Commands

```bash
# Go tests (race detector)
go test -race -v ./...

# Regenerate protobuf stubs (only if proto/probe/v1/probe.proto changed)
make proto

# Frontend typecheck + production bundle + embed sync
cd web && npm run build && cd ..
rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist

# Build Linux server binary (embeds web UI + SQL migrations + install-agent.sh)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X main.version=dev" -o bin/probe-server-linux-amd64 ./cmd/server

# Build static musl Rust agent (x86_64 & aarch64) via Docker
docker run --rm -v "$PWD/agent-rs:/src" -w /src rust:1-alpine \
  sh -c 'apk add --no-cache musl-dev && cargo build --release'
docker run --rm -v "$PWD/agent-rs:/home/rust/src" messense/rust-musl-cross:aarch64-musl \
  cargo build --release --target aarch64-unknown-linux-musl

# Lint deployment shell scripts
bash -n deploy/install-server.sh
sh -n deploy/install-agent.sh
```

---

## 6. Common Extension Recipes

- **Add a new OS distro icon**:
  1. Normalize `/etc/os-release` (or custom release file) in BOTH `agent-rs/src/collector.rs` (`read_os_release`) and `internal/agent/collector/collector.go` (`readOSRelease` / `normalizeOSID`).
  2. Add matching color + inline SVG in `web/src/components/OsIcon.vue`.
- **Add a new guest visibility field**:
  1. Define constant & append `FieldMeta` to `AllFields` in `internal/server/visibility/visibility.go` (note: bitmask uses `uint64`, supports up to 64 fields).
  2. Enforce `HasField(mask, ...)` in `PruneNodeCard` using pointer + `omitempty` on `NodeCardDTO`.
  3. Add a regression assertion in `internal/server/visibility/visibility_test.go`.
  4. The Admin visibility matrix UI (`web/src/views/AdminView.vue`) renders dynamically from `/api/v1/admin/visibility` `fields`, so no manual column wiring is needed.
- **Container & embedded Linux quirks**:
  - Podman/Docker containers mount `/` as `overlayfs` -> disk collectors fall back to `statvfs(HOST_ROOT || "/")` when physical mount total is 0.
  - OpenVZ / LXC / Podman disallow systemd mount namespaces (`DynamicUser`, `ProtectSystem`) -> `deploy/install-agent.sh` detects `systemd-detect-virt` and switches to a dedicated `probe-agent` system user.
  - Alpine & OpenWrt lack `bash` and `systemd` -> `deploy/install-agent.sh` MUST remain POSIX `#!/bin/sh` and maintain OpenRC + OpenWrt `procd` init branches.
