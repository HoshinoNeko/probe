#!/usr/bin/env bash
# Probe Server 一键部署 / 升级脚本（幂等，支持 Docker Compose [GHCR 预构建镜像] 与 systemd 原生模式）
#
# Docker 一键部署示例（默认拉取 ghcr.io/hoshinoneko/probe-server，Fork 可用 --owner 覆盖）:
#   curl -fsSL https://raw.githubusercontent.com/hoshinoneko/probe/main/deploy/install-server.sh \
#     | sudo bash -s -- --mode docker --domain probe.example.com
#
# 无域名（自签 TLS :8443）或配合宿主机现有 Nginx（--proxy-only）:
#   ... --mode docker
#   ... --mode docker --domain probe.example.com --proxy-only
set -euo pipefail

GHCR_OWNER="${GHCR_OWNER:-hoshinoneko}"
REPO="${PROBE_REPO:-}"
MODE="docker"
DOMAIN=""
PROXY_ONLY=0
VERSION="latest"
VM_VERSION="v1.110.0"
PREFIX="/opt/probe"

log() { printf '\033[32m[probe]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[probe]\033[0m %s\n' "$*" >&2; exit 1; }
rand() { openssl rand -hex "$1"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) MODE="$2"; shift 2 ;;
    --owner) GHCR_OWNER="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --domain) DOMAIN="$2"; shift 2 ;;
    --proxy-only) PROXY_ONLY=1; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --prefix) PREFIX="$2"; shift 2 ;;
    *) die "未知参数: $1" ;;
  esac
done

[[ $EUID -eq 0 ]] || die "请以 root 权限运行"
command -v curl >/dev/null && command -v openssl >/dev/null || die "需要 curl 和 openssl"

# Validate inputs to prevent shell/config injection
if [[ -z "$GHCR_OWNER" && -n "$REPO" ]]; then
  GHCR_OWNER="${REPO%%/*}"
fi
[[ -n "$GHCR_OWNER" ]] || die "请通过 --owner <github-username> 或环境变量 GHCR_OWNER 指定 GitHub 用户名（用于拉取 GHCR 镜像）"
GHCR_OWNER=$(printf '%s' "$GHCR_OWNER" | tr '[:upper:]' '[:lower:]')
[[ "$GHCR_OWNER" =~ ^[a-z0-9][a-z0-9._-]*$ ]] || die "非法的 --owner 值: $GHCR_OWNER"

if [[ -z "$REPO" ]]; then
  REPO="${GHCR_OWNER}/probe"
fi
[[ "$REPO" =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ ]] || die "非法的 --repo 值: $REPO"
[[ "$VERSION" =~ ^[A-Za-z0-9._-]+$ ]] || die "非法的 --version 值: $VERSION"
if [[ -n "$DOMAIN" ]]; then
  [[ "$DOMAIN" =~ ^[A-Za-z0-9.-]+$ ]] || die "非法的 --domain 值: $DOMAIN"
fi

if [[ "$VERSION" == "latest" ]]; then
  VERSION=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null \
    | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' || true)
  [[ -n "$VERSION" ]] || VERSION="main"
fi

RAW="https://raw.githubusercontent.com/$REPO/$VERSION/deploy"
REL="https://github.com/$REPO/releases/download/$VERSION"

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "不支持的架构: $(uname -m)" ;;
esac

verify_download() {
  local filename="$1" target="$2" tmp
  tmp=$(mktemp -d)
  curl -fsSL -o "$tmp/$filename" "$REL/$filename"
  curl -fsSL -o "$tmp/SHA256SUMS" "$REL/SHA256SUMS"
  (cd "$tmp" && grep " ${filename}\$" SHA256SUMS | sha256sum -c -) || die "$filename SHA256 校验失败"
  install -m 0755 "$tmp/$filename" "$target"
  rm -rf "$tmp"
}

upsert_env_var() {
  local file="$1" key="$2" val="$3" tmp
  tmp=$(mktemp)
  awk -v k="$key" -v v="$val" '
    BEGIN { found = 0 }
    index($0, k "=") == 1 { print k "=" v; found = 1; next }
    { print }
    END { if (!found) print k "=" v }
  ' "$file" > "$tmp"
  chmod 0600 "$tmp"
  mv "$tmp" "$file"
}

install_docker_mode() {
  if ! command -v docker >/dev/null; then
    log "未检测到 Docker，请先安装 Docker Engine + Compose v2（或手动执行官方安装脚本）"
    die "缺少 docker 命令"
  fi
  docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2"

  mkdir -p "$PREFIX"/data/{pg,vm-hot,vm-archive,server,caddy}
  # distroless/static:nonroot runs as uid 65532
  chown -R 65532:65532 "$PREFIX/data/server"
  cd "$PREFIX"

  for f in docker-compose.yml Caddyfile vmalert-rollup.yml; do
    curl -fsSL -o "$f" "$RAW/$f"
  done

  local img_tag="${VERSION#v}"
  [[ "$VERSION" == "main" ]] && img_tag="latest"

  if [[ ! -f .env ]]; then
    log "初始化 $PREFIX/.env..."
    umask 077
    cat > .env <<EOF
GHCR_OWNER=$GHCR_OWNER
PROBE_REPO=$REPO
PROBE_VERSION=$img_tag
VM_VERSION=$VM_VERSION
VM_HOT_RETENTION=90d
VM_ARCHIVE_RETENTION=3y
PG_PASSWORD=$(rand 24)
PROBE_SECRET_KEY=$(rand 32)
PROBE_ADMIN_INIT_PASSWORD=$(rand 12)
PROBE_DOMAIN=$DOMAIN
TZ=Asia/Shanghai
EOF
    if [[ -n "$DOMAIN" && $PROXY_ONLY -eq 0 ]]; then
      cat >> .env <<EOF
COMPOSE_PROFILES=caddy
PROBE_TLS_MODE=proxy
PROBE_LISTEN_ADDR=:8080
PROBE_BIND_PORT=127.0.0.1:18080:8080
PROBE_CORS_ORIGINS=https://$DOMAIN
EOF
    elif [[ $PROXY_ONLY -eq 1 ]]; then
      cat >> .env <<EOF
PROBE_TLS_MODE=proxy
PROBE_LISTEN_ADDR=:8080
PROBE_BIND_PORT=127.0.0.1:18080:8080
EOF
      [[ -n "$DOMAIN" ]] && printf 'PROBE_CORS_ORIGINS=https://%s\n' "$DOMAIN" >> .env
    else
      cat >> .env <<EOF
PROBE_TLS_MODE=self
PROBE_LISTEN_ADDR=:8443
PROBE_BIND_PORT=8443:8443
EOF
    fi
    chmod 0600 .env
  else
    log "已存在 .env，保留密钥并更新镜像版本为 ghcr.io/${GHCR_OWNER}/probe-server:${img_tag}"
    upsert_env_var .env "GHCR_OWNER" "$GHCR_OWNER"
    upsert_env_var .env "PROBE_VERSION" "$img_tag"
  fi

  log "拉取 GHCR 预构建镜像（不在宿主机 build）..."
  docker compose pull
  docker compose up -d

  log "部署完成！"
  log "初始管理员账号: admin"
  log "初始管理员密码: $(grep '^PROBE_ADMIN_INIT_PASSWORD=' .env | cut -d= -f2)"
  if [[ -n "$DOMAIN" && $PROXY_ONLY -eq 0 ]]; then
    log "访问地址: https://$DOMAIN (Caddy 自动 HTTPS)"
  elif [[ $PROXY_ONLY -eq 1 ]]; then
    log "服务已监听 127.0.0.1:18080，请参考 deploy/nginx.example.conf 配置宿主机 Nginx"
  else
    log "访问地址: https://<服务器IP>:8443 (自签 TLS 证书)"
  fi
}

install_systemd_mode() {
  [[ "$VERSION" != "main" ]] || die "systemd 模式需要已发布的 Release Tag（例如 --version v1.0.0）"
  . /etc/os-release
  case "$ID" in
    debian|ubuntu)
      apt-get update -y
      apt-get install -y postgresql ca-certificates tar
      ;;
    rhel|rocky|almalinux|centos)
      dnf install -y postgresql-server tar
      [[ -f /var/lib/pgsql/data/PG_VERSION ]] || postgresql-setup --initdb
      ;;
    *)
      die "不支持的发行版: $ID"
      ;;
  esac
  systemctl enable --now postgresql

  id probe >/dev/null 2>&1 || useradd --system --home-dir /var/lib/probe --shell /usr/sbin/nologin probe
  install -d -o probe -g probe -m 0750 /var/lib/probe /var/lib/probe/vm-hot /var/lib/probe/vm-archive
  install -d -o root  -g probe -m 0750 /etc/probe

  su - postgres -c "psql -tAc \"SELECT 1 FROM pg_roles WHERE rolname='probe'\"" | grep -q 1 \
    || su - postgres -c "psql -c 'CREATE ROLE probe LOGIN'"
  su - postgres -c "psql -tAc \"SELECT 1 FROM pg_database WHERE datname='probe'\"" | grep -q 1 \
    || su - postgres -c "createdb -O probe probe"

  log "下载并校验 probe-server..."
  verify_download "probe-server-linux-$ARCH" /usr/local/bin/probe-server

  log "安装 VictoriaMetrics ($VM_VERSION)..."
  local vmtmp; vmtmp=$(mktemp -d)
  curl -fsSL "https://github.com/VictoriaMetrics/VictoriaMetrics/releases/download/$VM_VERSION/victoria-metrics-linux-$ARCH-$VM_VERSION.tar.gz" | tar -xz -C "$vmtmp"
  curl -fsSL "https://github.com/VictoriaMetrics/VictoriaMetrics/releases/download/$VM_VERSION/vmutils-linux-$ARCH-$VM_VERSION.tar.gz" | tar -xz -C "$vmtmp"
  install -m 0755 "$vmtmp/victoria-metrics-prod" "$vmtmp/vmalert-prod" "$vmtmp/vmbackup-prod" /usr/local/bin/
  rm -rf "$vmtmp"

  curl -fsSL -o /etc/probe/vmalert-rollup.yml "$RAW/vmalert-rollup.yml"

  if [[ ! -f /etc/probe/server.env ]]; then
    umask 077
    local tls_mode="self"
    [[ -n "$DOMAIN" || $PROXY_ONLY -eq 1 ]] && tls_mode="proxy"
    cat > /etc/probe/server.env <<EOF
PROBE_DB_DSN=postgres:///probe?host=/var/run/postgresql
PROBE_VM_HOT_URL=http://127.0.0.1:8428
PROBE_VM_ARCHIVE_URL=http://127.0.0.1:8429
PROBE_DATA_DIR=/var/lib/probe
PROBE_SECRET_KEY=$(rand 32)
PROBE_ADMIN_INIT_PASSWORD=$(rand 12)
PROBE_TLS_MODE=$tls_mode
TZ=Asia/Shanghai
EOF
    chgrp probe /etc/probe/server.env
    chmod 0640 /etc/probe/server.env
  else
    log "已存在 /etc/probe/server.env，保留现有密钥"
  fi

  for u in probe-vm-hot probe-vm-archive probe-vmalert probe-server; do
    curl -fsSL -o "/etc/systemd/system/$u.service" "$RAW/systemd/$u.service"
  done
  systemctl daemon-reload
  systemctl enable --now probe-vm-hot probe-vm-archive probe-vmalert probe-server
  systemctl restart probe-server

  if [[ -n "$DOMAIN" && $PROXY_ONLY -eq 0 ]]; then
    if ! command -v caddy >/dev/null; then
      log "安装 Caddy..."
      case "$ID" in
        debian|ubuntu)
          apt-get install -y debian-keyring debian-archive-keyring apt-transport-https curl
          curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
          curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
          apt-get update -y && apt-get install -y caddy
          ;;
        rhel|rocky|almalinux|centos)
          dnf install -y 'dnf-command(copr)' && dnf copr enable -y @caddy/caddy && dnf install -y caddy
          ;;
      esac
    fi
    cat > /etc/caddy/Caddyfile <<EOF
$DOMAIN {
    encode zstd gzip
    @grpc protocol grpc
    reverse_proxy @grpc h2c://127.0.0.1:8080
    reverse_proxy 127.0.0.1:8080
}
EOF
    systemctl enable --now caddy
    systemctl reload caddy
  fi

  log "systemd 模式部署完成！"
  log "初始管理员账号: admin"
  log "初始管理员密码: $(grep '^PROBE_ADMIN_INIT_PASSWORD=' /etc/probe/server.env | cut -d= -f2)"
}

case "$MODE" in
  docker) install_docker_mode ;;
  systemd) install_systemd_mode ;;
  *) die "--mode 只能为 docker 或 systemd" ;;
esac
