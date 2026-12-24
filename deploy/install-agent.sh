#!/bin/sh
# Probe Linux Agent 一键安装 / 升级 / 卸载脚本（POSIX sh 兼容：systemd / OpenRC [Alpine] / procd [OpenWrt]）
# 用法:
#   curl -fsSL https://probe.example.com/install-agent.sh | sudo sh -s -- \
#     --server probe.example.com:443 --uuid <uuid> --secret <secret> [--repo hoshinoneko/probe] [--fingerprint <sha256>] [--version v1.0.0]
#   卸载:
#   curl -fsSL https://probe.example.com/install-agent.sh | sudo sh -s -- --uninstall
set -eu

REPO="${PROBE_REPO:-hoshinoneko/probe}"
VERSION="latest"
SERVER=""
UUID=""
SECRET=""
FINGERPRINT=""
UNINSTALL=0

log() { printf '\033[32m[probe-agent]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[probe-agent]\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --repo) REPO="$2"; shift 2 ;;
    --server) SERVER="$2"; shift 2 ;;
    --uuid) UUID="$2"; shift 2 ;;
    --secret) SECRET="$2"; shift 2 ;;
    --fingerprint) FINGERPRINT="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    *) die "未知参数: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || die "请以 root 权限运行"
[ "$(uname -s)" = "Linux" ] || die "仅支持 Linux 系统"
export PATH="$PATH:/usr/local/bin:/usr/sbin:/sbin"

if [ "$UNINSTALL" -eq 1 ]; then
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now probe-agent 2>/dev/null || true
    rm -f /etc/systemd/system/probe-agent.service
    systemctl daemon-reload 2>/dev/null || true
  fi
  if [ -f /etc/init.d/probe-agent ]; then
    /etc/init.d/probe-agent stop 2>/dev/null || true
    /etc/init.d/probe-agent disable 2>/dev/null || true
    command -v rc-update >/dev/null 2>&1 && rc-update del probe-agent default 2>/dev/null || true
    rm -f /etc/init.d/probe-agent
  fi
  rm -f /usr/local/bin/probe-agent /usr/bin/probe-agent
  rm -rf /etc/probe-agent
  log "已卸载 probe-agent"
  exit 0
fi

command -v curl >/dev/null 2>&1 || die "需要 curl"
[ -n "$REPO" ] || die "请通过 --repo <github-owner>/probe 或环境变量 PROBE_REPO 指定发布仓库"

if [ ! -f /etc/probe-agent/agent.env ]; then
  [ -n "$SERVER" ] && [ -n "$UUID" ] && [ -n "$SECRET" ] || die "首次安装需要 --server, --uuid, --secret 参数"
fi

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "暂不支持的 CPU 架构: $(uname -m)" ;;
esac

if [ "$VERSION" = "latest" ]; then
  BASE="https://github.com/$REPO/releases/latest/download"
else
  BASE="https://github.com/$REPO/releases/download/$VERSION"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

BIN="probe-agent-linux-$ARCH"
log "下载 $BIN ($VERSION)..."
curl -fsSL -o "$TMP/$BIN" "$BASE/$BIN"
curl -fsSL -o "$TMP/SHA256SUMS" "$BASE/SHA256SUMS"
(cd "$TMP" && grep " ${BIN}\$" SHA256SUMS | sha256sum -c -) || die "SHA256 校验失败，已中止安装"

BIN_DIR="/usr/local/bin"
[ -d "$BIN_DIR" ] || BIN_DIR="/usr/bin"
mkdir -p "$BIN_DIR"
cp "$TMP/$BIN" "$BIN_DIR/probe-agent.new"
chmod 0755 "$BIN_DIR/probe-agent.new"
mv "$BIN_DIR/probe-agent.new" "$BIN_DIR/probe-agent"

mkdir -p /etc/probe-agent
chmod 0700 /etc/probe-agent
if [ -n "$SERVER" ] && [ -n "$UUID" ] && [ -n "$SECRET" ]; then
  umask 077
  cat > /etc/probe-agent/agent.env <<EOF
PROBE_SERVER=$SERVER
PROBE_UUID=$UUID
PROBE_SECRET=$SECRET
PROBE_TLS_FINGERPRINT=$FINGERPRINT
EOF
  log "已写入 /etc/probe-agent/agent.env"
else
  log "保留现有 /etc/probe-agent/agent.env（仅升级二进制）"
fi

# 1. systemd (Debian / Ubuntu / Rocky / RHEL / Fedora / Arch)
if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  VIRT=$(systemd-detect-virt 2>/dev/null || echo none)
  case "$VIRT" in
    openvz|lxc|lxc-libvirt|podman|docker)
      # Container environments often disallow mount namespaces; use dedicated unprivileged user
      id probe-agent >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin probe-agent
      chown root:probe-agent /etc/probe-agent /etc/probe-agent/agent.env
      chmod 0750 /etc/probe-agent
      chmod 0640 /etc/probe-agent/agent.env
      cat > /etc/systemd/system/probe-agent.service <<EOF
[Unit]
Description=Probe Linux Monitoring Agent
After=network-online.target
Wants=network-online.target

[Service]
User=probe-agent
Group=probe-agent
EnvironmentFile=/etc/probe-agent/agent.env
ExecStart=$BIN_DIR/probe-agent
NoNewPrivileges=yes
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
      ;;
    *)
      cat > /etc/systemd/system/probe-agent.service <<EOF
[Unit]
Description=Probe Linux Monitoring Agent
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=/etc/probe-agent/agent.env
ExecStart=$BIN_DIR/probe-agent
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
MemoryMax=64M
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
      ;;
  esac
  systemctl daemon-reload
  systemctl enable --now probe-agent
  systemctl restart probe-agent
  log "probe-agent (systemd) 启动完成"

# 2. OpenWrt (procd)
elif [ -f /etc/openwrt_release ] || [ -f /lib/functions/procd.sh ]; then
  cat > /etc/init.d/probe-agent <<EOF
#!/bin/sh /etc/rc.common
START=99
STOP=10
USE_PROCD=1

start_service() {
    [ -f /etc/probe-agent/agent.env ] || return 1
    procd_open_instance
    procd_set_param command $BIN_DIR/probe-agent
    set -a
    . /etc/probe-agent/agent.env
    set +a
    procd_set_param env PROBE_SERVER="\$PROBE_SERVER" PROBE_UUID="\$PROBE_UUID" PROBE_SECRET="\$PROBE_SECRET" PROBE_TLS_FINGERPRINT="\$PROBE_TLS_FINGERPRINT"
    procd_set_param respawn 3600 5 0
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
EOF
  chmod 0755 /etc/init.d/probe-agent
  /etc/init.d/probe-agent enable
  /etc/init.d/probe-agent restart
  log "probe-agent (OpenWrt procd) 启动完成"

# 3. Alpine Linux (OpenRC)
elif command -v rc-service >/dev/null 2>&1; then
  cat > /etc/init.d/probe-agent <<EOF
#!/sbin/openrc-run
name="probe-agent"
description="Probe Linux Monitoring Agent"
command="$BIN_DIR/probe-agent"
command_background=true
pidfile="/run/\${RC_SVCNAME}.pid"

start_pre() {
    if [ -f /etc/probe-agent/agent.env ]; then
        set -a
        . /etc/probe-agent/agent.env
        set +a
    fi
}

depend() {
    need net
    after firewall
}
EOF
  chmod 0755 /etc/init.d/probe-agent
  rc-update add probe-agent default
  rc-service probe-agent restart
  log "probe-agent (Alpine OpenRC) 启动完成"
else
  die "未识别的 init 系统（支持 systemd / OpenRC / OpenWrt procd），可手动后台运行 $BIN_DIR/probe-agent"
fi
