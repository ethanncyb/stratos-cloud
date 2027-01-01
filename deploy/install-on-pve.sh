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
#   --token-name NAME      API token name on cloudplatform@pve (default: api)
#   --protect-existing     Add all current VMIDs to PROXMOX_PROTECTED_VMIDS (default: on)
#   --no-protect-existing  Do not auto-populate PROXMOX_PROTECTED_VMIDS
#   --force-env            Regenerate .env (preserves existing PROXMOX_TOKEN_SECRET if set)
#   -h, --help             Show this help
#
# Safe to re-run (idempotent). Never modifies or deletes existing user VMs.

set -euo pipefail

TMP_FILES=()
cleanup() {
  for f in "${TMP_FILES[@]:-}"; do
    [[ -n "${f}" && -e "${f}" ]] && rm -f "${f}" || true
  done
}
trap cleanup EXIT

need_arg() {
  if [[ "$1" -lt 2 ]]; then
    echo "ERROR: Option $2 requires a value." >&2
    exit 1
  fi
}

validate_port() {
  local label="$1" val="$2"
  if [[ ! "${val}" =~ ^[0-9]+$ ]] || (( val < 1 || val > 65535 )); then
    echo "ERROR: Invalid ${label} '${val}' (expected 1-65535)." >&2
    exit 1
  fi
}

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
PORT="8080"
MCP_PORT="8811"
CLUSTER_NAME="$(hostname -s)"
TOKEN_NAME="${PROXMOX_TOKEN_NAME:-api}"
PROTECT_EXISTING=true
FORCE_ENV=false
POOLS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) need_arg "$#" "$1"; PORT="$2"; shift 2 ;;
    --mcp-port) need_arg "$#" "$1"; MCP_PORT="$2"; shift 2 ;;
    --cluster-name) need_arg "$#" "$1"; CLUSTER_NAME="$2"; shift 2 ;;
    --token-name) need_arg "$#" "$1"; TOKEN_NAME="$2"; shift 2 ;;
    --protect-existing) PROTECT_EXISTING=true; shift ;;
    --no-protect-existing) PROTECT_EXISTING=false; shift ;;
    --force-env) FORCE_ENV=true; shift ;;
    -h|--help)
      sed -n '2,21p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    --)
      shift
      POOLS+=("$@")
      break
      ;;
    -*)
      echo "ERROR: Unknown option: $1 (try --help)" >&2
      exit 1
      ;;
    *)
      POOLS+=("$1")
      shift
      ;;
  esac
done

validate_port "port" "${PORT}"
validate_port "mcp-port" "${MCP_PORT}"
if [[ ! "${TOKEN_NAME}" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "ERROR: Invalid --token-name '${TOKEN_NAME}'." >&2
  exit 1
fi

if [[ ${#POOLS[@]} -eq 0 ]]; then
  POOLS=("pool-prod-core" "pool-eng-platform" "pool-analytics-stage")
fi

if [[ "${EUID}" -ne 0 ]]; then
  echo "ERROR: Please run this installer as root on a Proxmox VE node." >&2
  exit 1
fi

if ! command -v pveum >/dev/null 2>&1 || ! command -v pvesh >/dev/null 2>&1; then
  echo "ERROR: pveum/pvesh not found. Run this installer directly on a Proxmox VE 8/9 host." >&2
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
export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:"${PATH}"
if ! command -v go >/dev/null 2>&1; then
  GO_VER_RAW="$(curl -fsSL "https://go.dev/VERSION?m=text")"
  GO_VER="$(head -n 1 <<<"${GO_VER_RAW}" | tr -d '[:space:]')"
  [[ -n "${GO_VER}" ]] || { echo "ERROR: Failed to determine latest Go version." >&2; exit 1; }
  echo "    Installing ${GO_VER}..."
  curl -fsSL "https://go.dev/dl/${GO_VER}.linux-amd64.tar.gz" -o /tmp/go.tar.gz
  rm -rf /usr/local/go
  tar -C /usr/local -xzf /tmp/go.tar.gz
  rm -f /tmp/go.tar.gz
  ln -sf /usr/local/go/bin/go /usr/local/bin/go
  ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
fi

NODE_MAJOR=0
if command -v node >/dev/null 2>&1; then
  NODE_MAJOR="$(node -v | sed 's/^v//' | cut -d. -f1 || echo 0)"
fi
if (( NODE_MAJOR < 20 )); then
  NODE_SUMS="$(curl -fsSL "https://nodejs.org/dist/latest-v22.x/SHASUMS256.txt")"
  NODE_VER="$(head -n 1 <<<"${NODE_SUMS}" | awk '{print $2}' | sed -E 's/node-(v[0-9.]+)-.*/\1/')"
  [[ -n "${NODE_VER}" ]] || { echo "ERROR: Failed to determine latest Node.js 22 version." >&2; exit 1; }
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
TMP_SECRET="$(mktemp /tmp/stratos-pve-secret-XXXXXX)"
TMP_FILES+=("${TMP_SECRET}")
chmod 600 "${TMP_SECRET}"
bash "${REPO_DIR}/deploy/pve-bootstrap.sh" --token-name "${TOKEN_NAME}" --secret-file "${TMP_SECRET}" "${POOLS[@]}"

NEW_TOKEN_SECRET="$(cat "${TMP_SECRET}" 2>/dev/null || true)"
EXISTING_SECRET=""
if [[ -f "${REPO_DIR}/.env" ]]; then
  EXISTING_SECRET="$(grep -E '^PROXMOX_TOKEN_SECRET=' "${REPO_DIR}/.env" | head -n 1 | cut -d= -f2- || true)"
fi
PVE_SECRET="${NEW_TOKEN_SECRET:-${EXISTING_SECRET}}"

echo "==> [4/7] Configuring ${REPO_DIR}/.env..."
mkdir -p "${REPO_DIR}/data"
NODE_NAME="$(hostname -s)"
STORAGE_JSON="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json)"
NETWORK_JSON="$(pvesh get "/nodes/${NODE_NAME}/network" --output-format json)"
DEF_BRIDGE="$(jq -r '[.[] | select(.type=="bridge")][0].iface // "vmbr0"' <<<"${NETWORK_JSON}")"
HOST_IP="$(ip -4 -o addr show "${DEF_BRIDGE}" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1 || true)"
if [[ -z "${HOST_IP}" ]]; then
  HOST_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
fi
[[ -n "${HOST_IP}" ]] || HOST_IP="127.0.0.1"

if [[ ! -f "${REPO_DIR}/.env" || "${FORCE_ENV}" == true ]]; then
  if [[ -z "${PVE_SECRET}" ]]; then
    echo "ERROR: Token cloudplatform@pve!${TOKEN_NAME} already exists on PVE, but PROXMOX_TOKEN_SECRET is missing." >&2
    echo "       Either re-run with --token-name <new-name> or remove the old token with:" >&2
    echo "         pveum user token remove cloudplatform@pve ${TOKEN_NAME}" >&2
    echo "       and re-run this installer." >&2
    exit 1
  fi

  # Auto-detect active enabled storages, bridge, and existing guests to protect
  DEF_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("images")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("images")))][0].storage // "local-lvm"' <<<"${STORAGE_JSON}")"
  BKP_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("backup")) and .storage!="local")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("backup")))][0].storage // "local"' <<<"${STORAGE_JSON}")"
  DEF_SUBNET="10.10.0.0/24"
  if [[ "${HOST_IP}" =~ ^([0-9]+\.[0-9]+\.[0-9]+)\.[0-9]+$ ]]; then
    DEF_SUBNET="${BASH_REMATCH[1]}.0/24"
  fi
  PROTECTED_VMIDS=""
  if [[ "${PROTECT_EXISTING}" == true ]] && command -v qm >/dev/null 2>&1; then
    qm_list_out="$(qm list 2>/dev/null || true)"
    PROTECTED_VMIDS="$(awk 'NR>1 {print $1}' <<<"${qm_list_out}" | paste -sd, - || true)"
  fi

  SESSION_SECRET="$(openssl rand -hex 32)"
  MCP_READ="$(openssl rand -hex 24)"
  MCP_OP="$(openssl rand -hex 24)"
  MCP_ADMIN="$(openssl rand -hex 24)"

  (
    umask 077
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
PROXMOX_TOKEN_NAME=${TOKEN_NAME}
PROXMOX_TOKEN_ID=cloudplatform@pve!${TOKEN_NAME}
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
  )
  chmod 600 "${REPO_DIR}/.env"
  echo "    Wrote ${REPO_DIR}/.env (chmod 600, storage=${DEF_STORAGE}, backup=${BKP_STORAGE}, bridge=${DEF_BRIDGE}, subnet=${DEF_SUBNET}, protected=${PROTECTED_VMIDS:-none})"
else
  echo "    Keeping existing ${REPO_DIR}/.env (pass --force-env to regenerate)."
fi

echo "==> [5/7] Building Go backend, React/noVNC frontend, and MCP Python venv..."
if [[ ! -f "${REPO_DIR}/integrations/proxmox-mcp-server/pyproject.toml" ]]; then
  git -C "${REPO_DIR}" submodule update --init --recursive
fi
(cd "${REPO_DIR}/integrations/proxmox-mcp-server" && uv sync --locked --no-dev)
(cd "${REPO_DIR}/backend" && go build -o "${REPO_DIR}/stratos-api.new" . && mv -f "${REPO_DIR}/stratos-api.new" "${REPO_DIR}/stratos-api")
(cd "${REPO_DIR}/frontend" && npm ci --no-audit --no-fund && npm run build)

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
healthy=false
for _ in $(seq 1 25); do
  if curl -fsS "http://127.0.0.1:${MCP_PORT}/healthz" >/dev/null 2>&1 && \
     curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" >/dev/null 2>&1; then
    healthy=true
    break
  fi
  sleep 1
done

if [[ "${healthy}" != true ]]; then
  echo "ERROR: Services did not become healthy in time. Recent logs:" >&2
  journalctl -u proxmox-mcp-server -u stratos-cloud -n 30 --no-pager >&2 || true
  exit 1
fi

curl -fsS "http://127.0.0.1:${MCP_PORT}/healthz" | jq .
curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" | jq '{status, proxmoxMode, database, setupRequired, allowLocalLogin, allowLocalSignup}'

echo ""
echo "===================================================================="
echo "Stratos Cloud is live!"
echo "  Web Console : http://${HOST_IP}:${PORT}"
echo "  MCP Server  : http://127.0.0.1:${MCP_PORT}/mcp (loopback only)"
echo "  Config file : ${REPO_DIR}/.env (chmod 600)"
echo "  Logs        : journalctl -u stratos-cloud -u proxmox-mcp-server -f"
echo "===================================================================="
