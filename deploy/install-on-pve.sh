#!/usr/bin/env bash
# Stratos Cloud — Turnkey Installer for Proxmox VE 8/9 Hosts
#
# Installs and configures BOTH Stratos Cloud (Go API + React/Vite + noVNC) and
# the internal Proxmox VE MCP Server (Streamable HTTP) as systemd services,
# using a least-privilege privsep=1 API token and verified TLS (/etc/pve/pve-root-ca.pem).
#
# Usage:
#   sudo bash deploy/install-on-pve.sh [options] [pool-name-1 pool-name-2 ...]
#
# Options:
#   --port PORT            Web console HTTP port (default: 8080)
#   --mcp-port PORT        Internal loopback MCP HTTP port (default: 8811)
#   --cluster-name NAME    Display region/cluster name (default: hostname -s)
#   --protect-existing     Add all current non-template VMIDs to PROXMOX_PROTECTED_VMIDS (default: on)
#   --no-protect-existing  Do not auto-populate PROXMOX_PROTECTED_VMIDS
#   --force-env            Regenerate .env (preserves existing PROXMOX_TOKEN_SECRET if set)
#   -h, --help             Show this help
#
# Safe to re-run (idempotent). Never modifies or deletes existing user VMs.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
PORT="8080"
MCP_PORT="8811"
CLUSTER_NAME="$(hostname -s)"
PROTECT_EXISTING=true
FORCE_ENV=false
POOLS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift 2 ;;
    --mcp-port) MCP_PORT="$2"; shift 2 ;;
    --cluster-name) CLUSTER_NAME="$2"; shift 2 ;;
    --protect-existing) PROTECT_EXISTING=true; shift ;;
    --no-protect-existing) PROTECT_EXISTING=false; shift ;;
    --force-env) FORCE_ENV=true; shift ;;
    -h|--help)
      sed -n '2,20p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      POOLS+=("$1")
      shift
      ;;
  esac
done

if [[ ${#POOLS[@]} -eq 0 ]]; then
  POOLS=("pool-prod-core" "pool-eng-platform" "pool-analytics-stage")
fi

if [[ "${EUID}" -ne 0 ]]; then
  echo "ERROR: Please run this installer as root on a Proxmox VE node." >&2
  exit 1
fi

if ! command -v pveum >/dev/null 2>&1; then
  echo "ERROR: pveum not found. Run this installer directly on a Proxmox VE 8/9 host." >&2
  exit 1
fi

echo "==> [1/7] Installing system packages (git, jq, curl, python3-venv)..."
# Use Debian sources directly so unsubscribed Proxmox enterprise repos don't block apt.
APT_OPTS=()
if [[ -f /etc/apt/sources.list.d/debian.sources ]]; then
  APT_OPTS=(-o Dir::Etc::sourcelist=/etc/apt/sources.list.d/debian.sources -o Dir::Etc::sourceparts=-)
fi
DEBIAN_FRONTEND=noninteractive apt-get "${APT_OPTS[@]}" update -qq
DEBIAN_FRONTEND=noninteractive apt-get "${APT_OPTS[@]}" install -y -qq git jq curl ca-certificates tar xz-utils python3-venv python3-pip openssl

echo "==> [2/7] Checking build runtimes (Go, Node.js 22, uv)..."
if ! command -v go >/dev/null 2>&1; then
  GO_VER="$(curl -fsSL "https://go.dev/VERSION?m=text" | head -n 1)"
  echo "    Installing ${GO_VER}..."
  curl -fsSL "https://go.dev/dl/${GO_VER}.linux-amd64.tar.gz" -o /tmp/go.tar.gz
  rm -rf /usr/local/go
  tar -C /usr/local -xzf /tmp/go.tar.gz
  rm -f /tmp/go.tar.gz
  ln -sf /usr/local/go/bin/go /usr/local/bin/go
  ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
fi

if ! command -v node >/dev/null 2>&1 || [[ "$(node -v | sed 's/v//' | cut -d. -f1)" -lt 20 ]]; then
  NODE_VER="$(curl -fsSL "https://nodejs.org/dist/latest-v22.x/SHASUMS256.txt" | head -n 1 | awk '{print $2}' | sed -E 's/node-(v[0-9.]+)-.*/\1/')"
  echo "    Installing Node.js ${NODE_VER}..."
  curl -fsSL "https://nodejs.org/dist/latest-v22.x/node-${NODE_VER}-linux-x64.tar.xz" -o /tmp/node.tar.xz
  rm -rf /usr/local/node
  mkdir -p /usr/local/node
  tar -C /usr/local/node --strip-components=1 -xJf /tmp/node.tar.xz
  rm -f /tmp/node.tar.xz
  ln -sf /usr/local/node/bin/node /usr/local/bin/node
  ln -sf /usr/local/node/bin/npm /usr/local/bin/npm
  ln -sf /usr/local/node/bin/npx /usr/local/bin/npx
fi

if ! command -v uv >/dev/null 2>&1; then
  echo "    Installing uv..."
  curl -LsSf https://astral.sh/uv/install.sh | env UV_INSTALL_DIR=/usr/local/bin sh
fi

echo "==> [3/7] Bootstrapping least-privilege Proxmox VE role, token & pools..."
BOOTSTRAP_OUT="$(bash "${REPO_DIR}/deploy/pve-bootstrap.sh" "${POOLS[@]}")"
echo "${BOOTSTRAP_OUT}"
NEW_TOKEN_SECRET="$(printf '%s\n' "${BOOTSTRAP_OUT}" | awk -F'│' '/value/{gsub(/[[:space:]]/,"",$3); print $3}' | tail -n 1 || true)"

EXISTING_SECRET=""
if [[ -f "${REPO_DIR}/.env" ]]; then
  EXISTING_SECRET="$(grep -E '^PROXMOX_TOKEN_SECRET=' "${REPO_DIR}/.env" | head -n 1 | cut -d= -f2- || true)"
fi
PVE_SECRET="${NEW_TOKEN_SECRET:-${EXISTING_SECRET}}"

echo "==> [4/7] Configuring ${REPO_DIR}/.env..."
mkdir -p "${REPO_DIR}/data"
if [[ ! -f "${REPO_DIR}/.env" || "${FORCE_ENV}" == true ]]; then
  if [[ -z "${PVE_SECRET}" ]]; then
    echo "ERROR: Token cloudplatform@pve!api already exists on PVE, but PROXMOX_TOKEN_SECRET is missing." >&2
    echo "       Either pass it via existing .env or remove the old token with:" >&2
    echo "         pveum user token remove cloudplatform@pve api" >&2
    echo "       and re-run this installer." >&2
    exit 1
  fi

  # Auto-detect storages, bridge, and existing guests to protect
  DEF_STORAGE="$(pvesh get /nodes/"$(hostname -s)"/storage --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("images")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.content|contains("images")))][0].storage // "local-lvm"')"
  BKP_STORAGE="$(pvesh get /nodes/"$(hostname -s)"/storage --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("backup")) and .storage!="local")][0].storage // [.[] | select(.active==1 and (.content|contains("backup")))][0].storage // "local"')"
  DEF_BRIDGE="$(pvesh get /nodes/"$(hostname -s)"/network --output-format json | jq -r '[.[] | select(.type=="bridge")][0].iface // "vmbr0"')"
  HOST_IP="$(ip -4 -o addr show "${DEF_BRIDGE}" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1 || hostname -I | awk '{print $1}')"
  DEF_SUBNET="10.10.0.0/24"
  if [[ "${HOST_IP}" =~ ^([0-9]+\.[0-9]+\.[0-9]+)\.[0-9]+$ ]]; then
    DEF_SUBNET="${BASH_REMATCH[1]}.0/24"
  fi
  PROTECTED_VMIDS=""
  if [[ "${PROTECT_EXISTING}" == true ]]; then
    PROTECTED_VMIDS="$(qm list | awk 'NR>1 {print $1}' | paste -sd, - || true)"
  fi

  SESSION_SECRET="$(openssl rand -hex 32)"
  MCP_READ="$(openssl rand -hex 24)"
  MCP_OP="$(openssl rand -hex 24)"
  MCP_ADMIN="$(openssl rand -hex 24)"

  cat > "${REPO_DIR}/.env" <<EOF
# Platform Runtime
PORT=${PORT}
STATIC_DIR=${REPO_DIR}/frontend/dist
DB_DRIVER=sqlite
DATABASE_URL=${REPO_DIR}/data/platform.db
COOKIE_SECURE=false
ALLOWED_ORIGIN=
SESSION_SECRET=${SESSION_SECRET}

# Live Proxmox VE (Verified TLS via cluster root CA)
PROXMOX_MODE=live
PROXMOX_URL=https://127.0.0.1:8006
PROXMOX_HOST=127.0.0.1
PROXMOX_PORT=8006
PROXMOX_USER=cloudplatform@pve
PROXMOX_TOKEN_NAME=api
PROXMOX_TOKEN_ID=cloudplatform@pve!api
PROXMOX_TOKEN_SECRET=${PVE_SECRET}
PROXMOX_TOKEN_VALUE=${PVE_SECRET}
PROXMOX_CA_BUNDLE=/etc/pve/pve-root-ca.pem
PROXMOX_TLS_SKIP_VERIFY=false
PROXMOX_INSECURE_TLS=false
PROXMOX_CLUSTER_NAME=${CLUSTER_NAME}
PROXMOX_DEFAULT_STORAGE=${DEF_STORAGE}
PROXMOX_BACKUP_STORAGE=${BKP_STORAGE}
PROXMOX_DEFAULT_BRIDGE=${DEF_BRIDGE}
PROXMOX_DEFAULT_SUBNET=${DEF_SUBNET}
PROXMOX_PROTECTED_VMIDS=${PROTECTED_VMIDS}

# Authentication (set AUTH_MODE=oidc and AUTHENTIK_* vars for SSO)
AUTH_MODE=demo
AUTH_ALLOW_DEMO_FALLBACK=true
AUTH_ALLOW_LOCAL_LOGIN=true
AUTH_ALLOW_SIGNUP=true
AUTHENTIK_ISSUER_URL=https://sso.cloud.internal/application/o/stratos-cloud
AUTHENTIK_CLIENT_ID=stratos-cloud-console
AUTHENTIK_CLIENT_SECRET=
AUTHENTIK_REDIRECT_URI=http://${HOST_IP}:${PORT}/api/v1/auth/oidc/callback
AUTHENTIK_GROUPS_CLAIM=groups
AUTHENTIK_SUPERADMIN_GROUP=cloud-superadmins
AUTHENTIK_SCOPES="openid profile email groups"

# Internal Proxmox MCP Server (loopback Streamable HTTP)
MCP_ENABLED=true
MCP_HTTP_HOST=127.0.0.1
MCP_HTTP_PORT=${MCP_PORT}
MCP_SERVER_URL=http://127.0.0.1:${MCP_PORT}/mcp
MCP_AUTH_TOKEN_READ=${MCP_READ}
MCP_AUTH_TOKEN_OPERATOR=${MCP_OP}
MCP_AUTH_TOKEN_ADMIN=${MCP_ADMIN}
MCP_AUTH_TOKENS=stratos-read:read:${MCP_READ},stratos-op:operator:${MCP_OP},stratos-admin:admin:${MCP_ADMIN}
EOF
  chmod 600 "${REPO_DIR}/.env"
  echo "    Wrote ${REPO_DIR}/.env (chmod 600, storage=${DEF_STORAGE}, backup=${BKP_STORAGE}, bridge=${DEF_BRIDGE}, protected=${PROTECTED_VMIDS:-none})"
else
  echo "    Keeping existing ${REPO_DIR}/.env (pass --force-env to regenerate)."
fi

echo "==> [5/7] Building Go backend, React/noVNC frontend, and MCP Python venv..."
if [[ ! -f "${REPO_DIR}/integrations/proxmox-mcp-server/pyproject.toml" ]]; then
  git -C "${REPO_DIR}" submodule update --init --recursive
fi
(cd "${REPO_DIR}/integrations/proxmox-mcp-server" && uv sync --locked --no-dev)
(cd "${REPO_DIR}/backend" && go build -o "${REPO_DIR}/stratos-api" .)
(cd "${REPO_DIR}/frontend" && npm ci && npm run build)

echo "==> [6/7] Installing systemd units (proxmox-mcp-server & stratos-cloud)..."
cat > /etc/systemd/system/proxmox-mcp-server.service <<EOF
[Unit]
Description=Proxmox VE MCP Server (Streamable HTTP for Stratos Cloud Copilot)
After=network.target pveproxy.service

[Service]
Type=simple
WorkingDirectory=${REPO_DIR}/integrations/proxmox-mcp-server
EnvironmentFile=${REPO_DIR}/.env
ExecStart=${REPO_DIR}/integrations/proxmox-mcp-server/.venv/bin/proxmox-mcp-server-http
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

cat > /etc/systemd/system/stratos-cloud.service <<EOF
[Unit]
Description=Stratos Cloud Control Plane API & Web Console
After=network.target pveproxy.service proxmox-mcp-server.service
Wants=proxmox-mcp-server.service

[Service]
Type=simple
WorkingDirectory=${REPO_DIR}
EnvironmentFile=${REPO_DIR}/.env
ExecStart=${REPO_DIR}/stratos-api
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable proxmox-mcp-server.service stratos-cloud.service
systemctl restart proxmox-mcp-server.service
systemctl restart stratos-cloud.service

echo "==> [7/7] Verifying live health endpoints..."
for i in $(seq 1 15); do
  if curl -fsS "http://127.0.0.1:${MCP_PORT}/healthz" >/dev/null 2>&1 && \
     curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

curl -fsS "http://127.0.0.1:${MCP_PORT}/healthz" | jq .
curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" | jq '{status, proxmoxMode, database, allowLocalLogin, allowLocalSignup}'

ACCESS_IP="$(ip -4 -o addr show vmbr0 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1 || hostname -I | awk '{print $1}')"
echo ""
echo "===================================================================="
echo "Stratos Cloud is live!"
echo "  Web Console : http://${ACCESS_IP}:${PORT}"
echo "  MCP Server  : http://127.0.0.1:${MCP_PORT}/mcp (loopback only)"
echo "  Config file : ${REPO_DIR}/.env (chmod 600)"
echo "  Logs        : journalctl -u stratos-cloud -u proxmox-mcp-server -f"
echo "===================================================================="
