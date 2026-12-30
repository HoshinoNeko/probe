# Probe — 轻量级、高安全的 Linux 服务器实时探针与资产监控系统

[English](README.md) | 简体中文

**Probe** 是一套面向个人与中小规模集群（≤ 100 台服务器）设计的实时监控探针系统。控制面采用 **Go + Vue 3 + PostgreSQL + VictoriaMetrics**，采集端默认提供 **1.5 MB 静态链接 Rust Agent**（常驻物理内存仅 **~1.5 MB**，私有堆 ~200 KB），可在 128 MB 小鸡、OpenVZ/LXC/Podman 容器、Alpine Linux 与 OpenWrt 路由器上极低负载稳定运行。

---

## 目录

- [核心功能](#核心功能)
- [核心优势](#核心优势)
- [系统架构与设计](#系统架构与设计)
- [发布到 GitHub 与自动构建 GHCR 镜像](#发布到-github-与自动构建-ghcr-镜像)
- [Docker 一键部署（推荐）](#docker-一键部署推荐)
- [配合宿主机现有 Nginx 反向代理](#配合宿主机现有-nginx-反向代理)
- [systemd 原生部署](#systemd-原生部署)
- [安装被监控节点 Agent](#安装被监控节点-agent)
- [从源码编译与本地开发](#从源码编译与本地开发)
- [常用运维与环境变量](#常用运维与环境变量)

---

## 核心功能

- **全局概览**：
  - 在线节点统计与逐节点状态条（绿/红分段条，悬停查看节点名与状态）。
  - 总实时带宽（上行 + 下行）及全局轻载 / 中载 / 重载等级。
  - 本计费周期累计总流量（出站 / 入站），支持查看永久日汇总柱状图与管理员一键重置。
  - **实时汇率资产概览**：每小时从 ECB（Frankfurter）拉取实时汇率，支持 CNY / USD / EUR / HKD / JPY / GBP / SGD 切换，自动汇总年化总成本、月均成本与剩余价值估算；汇率拉取失败时自动沿用缓存并标注过期状态。
- **筛选与排序**：
  - 按机房国家 / 地区快捷多选过滤（带国旗与节点计数，同步至 URL 方便分享）。
  - 支持按默认排序、名称、CPU、内存、磁盘、上行、下行、流量使用率、三网延迟、在线天数、到期时间、价格升降序排列。
- **硬件与系统监控**：
  - 实时展示 CPU（20 格 CSS 分段条 + 核数）、内存、磁盘（含 Podman/Docker `overlayfs` 根目录回退统计）、系统负载（1/5/15 分钟）。
  - IPv4 / IPv6 双栈可达状态标签与发行版矢量图标（支持 Debian、Ubuntu、Alpine、OpenWrt/ImmortalWrt、Arch、Rocky、AlmaLinux、CentOS、Fedora、Synology DSM 及通用 Linux）。
  - 点击图表入口查看 ECharts 历史趋势（`1h / 6h / 24h / 7d / 30d / 90d / 1y`）。
- **流量与配额管理**：
  - 实时上下行网速（按量级区分颜色 + 实时走势圆点）与本周期累计出入站流量。
  - 服务端按网卡计数器增量持久化（节点重启、网卡变更或误复用密钥时自动安全基线化，防止流量跳变）。
  - 支持三种计费规则：`sum`（双向合计）、`out`（仅计出站）、`max`（取较大一侧），以及自定义每月重置日（自动适配 2 月等大小月）。
- **三网线路拨测**：
  - 独立监测电信（CT）、联通（CU）、移动（CM）的延迟（ms）与丢包率（%），支持内置目标与后台自定义目标实时下发。
  - 每个运营商独立渲染**延迟 + 丢包双 24 格历史色块条**（绿 / 黄 / 红阈值可配置）。
  - 拨测不通仅在三网拨测栏呈现，不会将健康的服务器卡片误标为红框异常。
- **生命周期与异常告警**：
  - 连续在线天数、到期倒计时（按剩余天数变色）、续费价格徽章。
  - 节点离线、指标停滞、数据越界、磁盘 > 95% 或已过期时卡片自动红框高亮预警。
  - 内置迟滞防抖（连续 N 次触发、M 次恢复）与静默期告警引擎，支持 **Telegram Bot**、**邮件通知（支持总开关与单渠道开关，内置 Resend / SendGrid / Mailgun / Brevo / Postmark / Mailjet / MailerSend / 阿里云邮件推送 / 通用 SMTP）** 与 **Webhook（可选 HMAC-SHA256 签名）**。
- **三层访客可见性权限矩阵**：
  - 后台可一键控制**总开关 → 单节点可见 → 24 项字段的全局默认与三态节点覆盖（继承 / 显示 / 隐藏）**。
  - 严格在**服务端裁剪 JSON**：被隐藏的节点与字段不会下发到访客浏览器，且访客概览统计仅基于可见节点聚合。
- **国际化（i18n）与移动端体验**：
  - 内置 **简体中文（`zh-CN`）** 与 **English（`en-US`）** 双语切换（基于 `vue-i18n`，首次访问自动匹配浏览器语言，支持顶部一键切换，后端 API 报错同步根据 `Accept-Language` 返回对应语言）。
  - 默认亮色 + 暗色主题无闪烁切换，紧凑模式切换，移动端 2×2 概览网格、卡片式后台管理及防 iOS 聚焦自动缩放优化。

---

## 核心优势

| 维度 | Probe 实现方案 | 实测表现 |
|---|---|---|
| **极致轻量的采集端** | Rust 无异步运行时（`std` + `rustls` + 直读 `/proc` & `statvfs`），静态链接 `musl` | 二进制 **`1.3–1.5 MB`**，物理内存 `VmRSS` **`1.2–1.6 MB`**（私有堆 ~200 KB），稳态仅 2 个线程 |
| **广泛环境兼容** | 零 glibc 依赖，兼容 systemd（KVM 完整沙箱 & 容器安全模式）、Alpine OpenRC、OpenWrt procd | 已在 Debian 11/12/13、Alpine、128M OpenVZ、256M LXC、Podman (x86_64 & ARM64) 实测验证 |
| **安全默认收紧** | Agent 只读无 WebShell/远程命令执行；每节点独立密钥 HMAC-SHA256 挑战认证；单向连出免开入站端口 | 服务端支持 Argon2id、TOTP 2FA、CSRF、SSRF 防护、严格 CSWSH Origin 校验、操作审计日志 |
| **长期归档与低占用** | 热数据存内存（2s 实时）→ `vm-hot`（10s/90天）→ `vmalert` 降采样 → `vm-archive`（5m/3年）→ PG 日汇总永久 | 100 节点 3 年总磁盘仅约 6 GB，服务端 1C2G VPS 即可流畅托管 |
| **零现场编译部署** | GitHub Actions 自动构建多架构（`amd64` / `arm64`）GHCR & Docker Hub 镜像与 Release 二进制并签名 | 生产主机只需 `docker compose pull && docker compose up -d` |

---

## 系统架构与设计

```mermaid
flowchart LR
    subgraph Nodes["被监控 Linux 节点"]
        AR["probe-agent (Rust, ~1.5MB)<br/>WSS /agent/ws"]
        AG["probe-agent (Go, 可选)<br/>gRPC over TLS"]
    end

    subgraph ControlPlane["控制面主机 (Docker Compose / systemd)"]
        PX["Caddy / Nginx<br/>TLS 1.3 :443"]
        SV["probe-server (Go)<br/>内嵌 Vue 3 · 单端口复用"]
        PG[("PostgreSQL 17<br/>元数据/流量/告警/权限")]
        VH[("vm-hot<br/>10s 原始 · 90天")]
        VA[("vm-archive<br/>5m 降采样 · 3年")]
        VR["vmalert<br/>每 5 分钟降采样"]
    end

    UI["浏览器 (访客 / 管理员)"]
    NT["Telegram / Webhook"]

    AR & AG -->|"单向推送 · HMAC 挑战认证"| PX --> SV
    UI -->|"HTTPS + WebSocket /ws"| PX
    SV --> PG
    SV -->|"10s 聚合批量写"| VH
    VH --> VR -->|"remote write"| VA
    SV -->|"≤7d 查热库 / >7d 查归档"| VH & VA
    SV --> NT
```

### 存储分层设计

| 层级 | 采样精度 | 保留时长 | 存储位置 | 用途 |
|---|---|---|---|---|
| 实时层 | 2s | 10 分钟 + 三网最近 24 轮 | Server 内存 | 首页实时快照与 WebSocket 推送（零查库） |
| 热数据 | 10s | 90 天（可配） | `vm-hot` (VictoriaMetrics) | 1h / 6h / 24h / 7d 历史曲线 |
| 归档层 | 5m (`avg/max/last`) | 3 年（可配） | `vm-archive` (VictoriaMetrics) | 30d / 90d / 1y 长期趋势（自动路由） |
| 日汇总 | 1 天 | 永久 | PostgreSQL | 每日流量统计、三网日均、在线率与账单 |

### 安全设计要点
- **传输安全**：全链路 TLS 1.3；无域名自签模式自动生成证书并在安装命令中附带 SHA-256 指纹固定（constant-time 比对）。
- **节点隔离**：每节点独立 UUID + 32 字节密钥，服务端采用 `AES-256-GCM`（由 `PROBE_SECRET_KEY` 派生）加密存储，连接采用 HMAC-SHA256 挑战认证 + ±120s 时间戳 + Nonce 防重放 + 单节点限流。
- **后台与 API**：Argon2id 密码哈希（防用户名枚举等时验证）、登录限流与失败锁定、强制修改初始密码、TOTP 二步验证（关闭需校验当前密码）、修改密码自动吊销其他会话、`HttpOnly + Secure + SameSite=Strict` Cookie + CSRF 双重校验、1 MiB 请求体上限。
- **防攻击加固**：WebSocket 严格解析并精确匹配 `Origin` Host（防 CSWSH）；通知渠道内置 DNS 解析级 SSRF 防护（默认阻断回环、云元数据 `169.254.169.254` 与私网 IP，私网可通过 `PROBE_NOTIFY_ALLOW_PRIVATE=true` 按需放行）；备份命令零 Shell 拼接。

---

## 发布到 GitHub 与自动构建 GHCR 镜像

本项目已内置完整的 GitHub Actions 工作流，**无需硬编码用户名**，推送到你的 GitHub 仓库后会自动使用 `${{ github.repository_owner }}` 构建并发布到 **GHCR**：

1. **推送仓库到 GitHub**（默认仓库 `hoshinoneko/probe`，Fork 用户推送到自己的仓库即可）。
2. **发布方式（二选一）**：
   - **打版本标签发布（推荐）**：
     ```bash
     git tag v1.0.0
     git push origin v1.0.0
     ```
     将自动触发 [.github/workflows/release.yml](.github/workflows/release.yml)：
     - 编译静态 Rust Agent（`probe-agent-linux-amd64` / `probe-agent-linux-arm64`）与 Go Server 二进制并生成 `SHA256SUMS`，创建 GitHub Release；
     - 构建并推送多架构（`linux/amd64`, `linux/arm64`）镜像至：
       - `ghcr.io/hoshinoneko/probe-server:<version>` & `:latest`（Fork 自动发布到 `ghcr.io/<your-owner>/...`）
       - `ghcr.io/hoshinoneko/probe-agent:<version>` & `:latest`
     - 自动生成 SBOM、Provenance 并使用 Cosign 无密钥签名。
   - **手动触发镜像构建**：在 GitHub 仓库 `Actions → Release & Publish GHCR Images → Run workflow` 直接触发。
3. **设置镜像可见性**：首次推送后，在 GitHub 个人/组织主页的 `Packages` 中将 `probe-server` 与 `probe-agent` 的可见性设为 **Public**，即可免登录拉取。
4. *（可选同步 Docker Hub）*：在仓库 `Settings → Secrets → Actions` 中配置 `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN` 后，工作流会自动同步推送至 Docker Hub。

---

## Docker 一键部署（推荐）

生产环境**全部拉取 GHCR 预构建镜像，不在服务器现场编译**。

### 方式一：一键初始化脚本（自动生成随机密钥与 `.env`）

> 默认拉取 `ghcr.io/hoshinoneko/probe-server`（Fork 用户可传入 `--owner <your-owner>` 覆盖）。重复运行该脚本是幂等的，不会覆盖已有密钥与数据，传入 `--version v1.x.x` 即可一键升级。

**1. 绑定域名 + 内置 Caddy 自动申请 HTTPS 证书（最省心）：**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker --domain probe.example.com
```

**2. 宿主机已有 Nginx / Caddy（仅监听 `127.0.0.1:18080`）：**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker --domain probe.example.com --proxy-only
```

**3. 无域名直接 IP 访问（内置自签 TLS 1.3，监听 `:8443`）：**
```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode docker
```

### 方式二：手动 Docker Compose 部署

```bash
mkdir -p /opt/probe/data/{pg,vm-hot,vm-archive,server,caddy}
sudo chown -R 65532:65532 /opt/probe/data/server
cd /opt/probe

# 复制 deploy/docker-compose.yml、deploy/Caddyfile、deploy/vmalert-rollup.yml 与 deploy/.env.example
cp /path/to/repo/deploy/{docker-compose.yml,Caddyfile,vmalert-rollup.yml} .
cp /path/to/repo/deploy/.env.example .env
chmod 600 .env
```

编辑 `.env`（默认已设置 `GHCR_OWNER=hoshinoneko`，请用 `openssl rand -hex 32` 替换默认密钥）：
```ini
GHCR_OWNER=hoshinoneko
PROBE_REPO=hoshinoneko/probe
PROBE_VERSION=latest
PG_PASSWORD=<随机密码>
PROBE_SECRET_KEY=<64位随机hex>
PROBE_ADMIN_INIT_PASSWORD=<初始管理员密码>
```

启动服务栈：
```bash
docker compose pull
docker compose up -d
```

---

## 配合宿主机现有 Nginx 反向代理

当使用 `--proxy-only` 模式部署后，`probe-server` 仅监听 `127.0.0.1:18080`。参考仓库内置模板 [deploy/nginx.example.conf](deploy/nginx.example.conf) 配置站点，重点包含三组路由：
- `location /agent/ws`：WebSocket 升级转发（供 Rust Agent 上报）
- `location /ws`：WebSocket 升级转发（供仪表盘实时刷新）
- `location /probe.v1.ProbeService/`：`grpc_pass grpc://127.0.0.1:18080;`（可选，供 Go gRPC Agent 上报）
- `location /`：常规 HTTP / API / 前端静态资源反代

---

## systemd 原生部署

支持 Debian 11+、Ubuntu 20.04+、Rocky / Alma / RHEL 8+，PostgreSQL 采用本机 Unix Socket + peer 认证（无需密码）：

```bash
curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
  | sudo bash -s -- --mode systemd --domain probe.example.com --version v1.0.0
```

安装后生成 4 个服务单元：`probe-vm-hot`、`probe-vm-archive`、`probe-vmalert`、`probe-server`。

---

## 安装被监控节点 Agent

### 1. 一键安装脚本（自动识别 systemd / 容器 / Alpine OpenRC / OpenWrt procd）

登录管理后台（`https://<你的域名>/admin`）→ **节点管理** → **+ 添加节点**，系统会自动生成携带独立 UUID 与一次性密钥的安装命令：

```bash
curl -fsSL 'https://probe.example.com/install-agent.sh' | sudo sh -s -- \
  --server 'probe.example.com:443' \
  --uuid '<node-uuid>' \
  --secret '<node-secret>'
```

- 兼容无 `bash` 的最小系统（脚本采用纯 POSIX `sh`）。
- 自动校验 Release 中的 `SHA256SUMS`。
- 自动检测虚拟化环境：KVM / 物理机启用完整 systemd 沙箱（`DynamicUser`、`ProtectSystem=strict`、`MemoryMax=64M`）；OpenVZ / LXC / Podman 自动切换为无 mount namespace 的非特权 `probe-agent` 用户；Alpine 自动注册 OpenRC 服务；OpenWrt 自动注册 `procd` 服务。
- 卸载：`curl -fsSL 'https://probe.example.com/install-agent.sh' | sudo sh -s -- --uninstall`

### 2. Docker 容器运行 Agent（GHCR `scratch` 镜像，仅 ~1.5 MB）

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

## 从源码编译与本地开发

### 环境要求
- Go `1.23+`
- Node.js `22+`
- Rust `1.80+`（仅编译 Rust Agent 时需要，静态 musl 推荐使用 Docker `rust:1-alpine` 或 `messense/rust-musl-cross`）
- `protoc` + `protoc-gen-go` + `protoc-gen-go-grpc`（仅修改 `.proto` 时需要）

### 编译命令

```bash
# 1. 构建 Vue 3 前端并嵌入到 Go 服务端资源目录
cd web && npm ci && npm run build && cd ..
rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist

# 2. 运行 Go 单元测试（含竞争检测、访客裁剪、SSRF、CSWSH、流量计费测试）
go test -race -v ./...

# 3. 编译 Linux 服务端二进制
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X main.version=1.0.0" -o bin/probe-server-linux-amd64 ./cmd/server

# 4. 使用 Docker 编译静态链接 musl Rust Agent（amd64 / arm64）
docker run --rm -v "$PWD/agent-rs:/src" -w /src rust:1-alpine \
  sh -c 'apk add --no-cache musl-dev && cargo build --release'
# 输出位于 agent-rs/target/release/probe-agent（~1.5 MB）

docker run --rm -v "$PWD/agent-rs:/home/rust/src" messense/rust-musl-cross:aarch64-musl \
  cargo build --release --target aarch64-unknown-linux-musl
# 输出位于 agent-rs/target/aarch64-unknown-linux-musl/release/probe-agent（~1.3 MB）
```

也可以使用根目录的 `Makefile`：`make test`、`make web`、`make build-server`、`make proto`。

---

## 常用运维与环境变量

### 运维命令

| 操作 | Docker Compose | systemd |
|---|---|---|
| 重置管理员密码并关闭 TOTP | `docker compose exec server /probe-server admin reset` | `sudo -u probe probe-server admin reset` |
| 手动执行数据库迁移 | `docker compose exec server /probe-server migrate` | `sudo -u probe probe-server migrate` |
| 备份 PG + VictoriaMetrics | `docker compose exec server /probe-server backup --dir /data/backup` | `sudo -u probe probe-server backup --s3 s3://bucket/probe` |
| 查看实时日志 | `docker compose logs -f server` | `journalctl -u probe-server -f` |
| 升级版本 | 修改 `.env` 中 `PROBE_VERSION` 后 `docker compose pull && docker compose up -d` | 重跑 `install-server.sh --mode systemd --version vX.Y.Z` |

### 服务端主要环境变量

| 变量 | 说明 | 默认值 |
|---|---|---|
| `PROBE_DB_DSN` | PostgreSQL 连接串（必填） | — |
| `PROBE_SECRET_KEY` | 主加密密钥，用于 AES-256-GCM 加密节点密钥/通知配置/TOTP（必填） | — |
| `PROBE_ADMIN_INIT_PASSWORD` | 首次启动自动创建的 `admin` 初始密码 | 随机生成 |
| `PROBE_TLS_MODE` | `self`（内置自签 TLS 1.3 `:8443`）/ `proxy`（反代后端 h2c `:8080`） | `self` |
| `PROBE_LISTEN_ADDR` | 监听地址 | `:8443` / `:8080` |
| `PROBE_VM_HOT_URL` | 热数据 VictoriaMetrics 地址 | `http://127.0.0.1:8428` |
| `PROBE_VM_ARCHIVE_URL` | 归档 VictoriaMetrics 地址 | `http://127.0.0.1:8429` |
| `PROBE_CORS_ORIGINS` | 允许的 WebSocket `Origin` 列表（逗号分隔，留空时精确匹配 `r.Host`） | — |
| `PROBE_REPO` | GitHub 仓库（`<owner>/probe`），用于后台生成一键安装命令 | `hoshinoneko/probe` |
| `PROBE_NOTIFY_ALLOW_PRIVATE` | 是否允许 Webhook 访问内网私网 IP（回环与 IMDS 始终拦截） | `false` |

---

## License

MIT License
