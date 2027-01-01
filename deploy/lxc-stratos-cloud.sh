#!/usr/bin/env bash
# Stratos Cloud — Community-Scripts–Style LXC Installer & Updater for Proxmox VE 8/9
#
# Creates an unprivileged Debian 13 LXC container running BOTH:
#   - Stratos Cloud (Go API + React/Vite + embedded noVNC + SQLite WAL)
#   - Proxmox VE MCP Server (internal loopback Streamable HTTP, 374 tools)
# with least-privilege privsep=1 API token ACLs and verified TLS (/etc/pve/pve-root-ca.pem).
#
# One-liner (after pushing to GitHub):
#   bash -c "$(curl -fsSL https://raw.githubusercontent.com/ethanncyb/stratos-cloud/main/deploy/lxc-stratos-cloud.sh)"
#
# Usage:
#   bash deploy/lxc-stratos-cloud.sh [options]
#
# Options:
#   --update CTID          Update an existing Stratos Cloud LXC container in-place
#   --ctid ID              Container ID (default: next free ID from pvesh /cluster/nextid)
#   --hostname NAME        Container hostname (default: stratos-cloud)
#   --cores N              CPU cores (default: 2)
#   --memory MB            RAM in MiB (default: 2048)
#   --disk GB              Rootfs disk in GiB (default: 16)
#   --storage NAME         Rootfs storage (auto-detected if blank; also preferred for VM disks if it supports images)
#   --vm-storage NAME      Default Proxmox VM disk storage in .env (auto-detected if blank)
#   --backup-storage NAME  Default Proxmox backup storage in .env (auto-detected if blank)
#   --template-storage N   Template (vztmpl) storage (auto-detected if blank)
#   --bridge NAME          Network bridge (default: first bridge / vmbr0)
#   --pve-ip IP            Proxmox API host IPv4 reachable from CT (auto-detected if blank)
#   --subnet CIDR          Default VM IPv4 subnet in .env (auto-detected from host IP if blank)
#   --ip CIDR|dhcp         IPv4 config, e.g. dhcp or 10.10.0.50/24 (default: dhcp)
#   --gw IP                IPv4 gateway (required when --ip is static)
#   --port PORT            Stratos Web Console port (default: 8080)
#   --mcp-port PORT        Internal loopback MCP port (default: 8811)
#   --repo URL             Git repo URL (default: https://github.com/ethanncyb/stratos-cloud.git)
#   --branch NAME          Git branch (default: main)
#   --local-src DIR        Test from a local repo directory instead of cloning GitHub
#   --pools "p1 p2 ..."    Tenant resource pools (default: pool-prod-core pool-eng-platform pool-analytics-stage)
#   --token-secret SECRET  Reuse an existing cloudplatform@pve!<name> secret
#   --token-name NAME      Use/create a custom token name on cloudplatform@pve (default: api)
#   --no-protect-existing  Do not auto-protect existing VMs in MCP
#   -y, --yes              Non-interactive mode (use defaults/flags without prompts)
#   -h, --help             Show this help
#
# Inside the container, run `update-stratos` anytime to pull latest changes, rebuild, and restart.

set -euo pipefail

# ---------------- Colors & Logging ----------------
GN="\033[1;92m"; YW="\033[1;93m"; RD="\033[01;31m"; BL="\033[36m"; CL="\033[m"
info()  { echo -e "${BL}[INFO]${CL} $*"; }
ok()    { echo -e "${GN}[ OK ]${CL} $*"; }
warn()  { echo -e "${YW}[WARN]${CL} $*"; }
die()   { echo -e "${RD}[FAIL]${CL} $*" >&2; exit 1; }

TMP_FILES=()
cleanup() {
  for f in "${TMP_FILES[@]:-}"; do
    [[ -n "${f}" && -e "${f}" ]] && rm -f "${f}" || true
  done
}
trap cleanup EXIT

need_arg() {
  if [[ "$1" -lt 2 ]]; then
    die "Option $2 requires a value."
  fi
}

validate_pos_int() {
  local label="$1" val="$2"
  [[ "${val}" =~ ^[0-9]+$ ]] && (( val >= 1 )) || die "Invalid ${label} '${val}' (expected positive integer)."
}

validate_port() {
  local label="$1" val="$2"
  [[ "${val}" =~ ^[0-9]+$ ]] && (( val >= 1 && val <= 65535 )) || die "Invalid ${label} '${val}' (expected 1-65535)."
}

# ---------------- Defaults ----------------
MODE="create"
CTID="${CT_ID:-}"
CT_HOSTNAME="${CT_HOSTNAME:-stratos-cloud}"
CT_CORES="${CT_CORES:-2}"
CT_MEMORY="${CT_MEMORY:-2048}"
CT_DISK="${CT_DISK:-16}"
CT_STORAGE="${CT_STORAGE:-}"
VM_STORAGE="${PROXMOX_DEFAULT_STORAGE:-}"
BKP_STORAGE="${PROXMOX_BACKUP_STORAGE:-}"
CT_TEMPLATE_STORAGE="${CT_TEMPLATE_STORAGE:-}"
CT_BRIDGE="${CT_BRIDGE:-}"
PVE_HOST_IP="${PROXMOX_HOST:-}"
DEF_SUBNET="${PROXMOX_DEFAULT_SUBNET:-}"
CT_IP="${CT_IP:-dhcp}"
CT_GW="${CT_GW:-}"
PORT="${STRATOS_PORT:-8080}"
MCP_PORT="${STRATOS_MCP_PORT:-8811}"
REPO_URL="${STRATOS_REPO_URL:-https://github.com/ethanncyb/stratos-cloud.git}"
BRANCH="${STRATOS_BRANCH:-main}"
LOCAL_SRC="${STRATOS_LOCAL_SRC:-}"
POOLS_STR="${PROXMOX_POOLS:-pool-prod-core pool-eng-platform pool-analytics-stage}"
TOKEN_NAME="${PROXMOX_TOKEN_NAME:-api}"
TOKEN_SECRET="${PROXMOX_TOKEN_SECRET:-}"
PROTECT_EXISTING=true
ASSUME_YES="${NONINTERACTIVE:-0}"
OPT_DIR="/opt/stratos-cloud"
CLUSTER_NAME="$(hostname -s)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --update) need_arg "$#" "$1"; MODE="update"; CTID="$2"; shift 2 ;;
    --ctid) need_arg "$#" "$1"; CTID="$2"; shift 2 ;;
    --hostname) need_arg "$#" "$1"; CT_HOSTNAME="$2"; shift 2 ;;
    --cores) need_arg "$#" "$1"; CT_CORES="$2"; shift 2 ;;
    --memory) need_arg "$#" "$1"; CT_MEMORY="$2"; shift 2 ;;
    --disk) need_arg "$#" "$1"; CT_DISK="$2"; shift 2 ;;
    --storage) need_arg "$#" "$1"; CT_STORAGE="$2"; shift 2 ;;
    --vm-storage) need_arg "$#" "$1"; VM_STORAGE="$2"; shift 2 ;;
    --backup-storage) need_arg "$#" "$1"; BKP_STORAGE="$2"; shift 2 ;;
    --template-storage) need_arg "$#" "$1"; CT_TEMPLATE_STORAGE="$2"; shift 2 ;;
    --bridge) need_arg "$#" "$1"; CT_BRIDGE="$2"; shift 2 ;;
    --pve-ip) need_arg "$#" "$1"; PVE_HOST_IP="$2"; shift 2 ;;
    --subnet) need_arg "$#" "$1"; DEF_SUBNET="$2"; shift 2 ;;
    --ip) need_arg "$#" "$1"; CT_IP="$2"; shift 2 ;;
    --gw) need_arg "$#" "$1"; CT_GW="$2"; shift 2 ;;
    --port) need_arg "$#" "$1"; PORT="$2"; shift 2 ;;
    --mcp-port) need_arg "$#" "$1"; MCP_PORT="$2"; shift 2 ;;
    --repo) need_arg "$#" "$1"; REPO_URL="$2"; shift 2 ;;
    --branch) need_arg "$#" "$1"; BRANCH="$2"; shift 2 ;;
    --local-src) need_arg "$#" "$1"; LOCAL_SRC="$2"; shift 2 ;;
    --pools) need_arg "$#" "$1"; POOLS_STR="$2"; shift 2 ;;
    --token-secret) need_arg "$#" "$1"; TOKEN_SECRET="$2"; shift 2 ;;
    --token-name) need_arg "$#" "$1"; TOKEN_NAME="$2"; shift 2 ;;
    --no-protect-existing) PROTECT_EXISTING=false; shift ;;
    -y|--yes) ASSUME_YES=1; shift ;;
    -h|--help)
      sed -n '2,42p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *) die "Unknown argument: $1 (try --help)" ;;
  esac
done

# Validate inputs early
[[ -n "${CTID}" ]] && { [[ "${CTID}" =~ ^[0-9]+$ ]] && (( CTID >= 100 )) || die "Invalid --ctid '${CTID}' (expected numeric ID >= 100)."; }
validate_pos_int "--cores" "${CT_CORES}"
validate_pos_int "--memory" "${CT_MEMORY}"
validate_pos_int "--disk" "${CT_DISK}"
validate_port "--port" "${PORT}"
validate_port "--mcp-port" "${MCP_PORT}"
[[ "${TOKEN_NAME}" =~ ^[A-Za-z0-9._-]+$ ]] || die "Invalid --token-name '${TOKEN_NAME}'. Use letters, digits, '.', '_', or '-'."
[[ "${CT_HOSTNAME}" =~ ^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$ ]] || die "Invalid --hostname '${CT_HOSTNAME}'."
if [[ "${CT_IP}" != "dhcp" ]]; then
  [[ "${CT_IP}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/[0-9]{1,2}$ ]] || die "Invalid --ip '${CT_IP}'. Use 'dhcp' or IPv4 CIDR like 10.10.0.50/24."
  [[ -n "${CT_GW}" ]] || die "--gw is required when using static --ip ${CT_IP}."
fi

read -r -a POOLS <<< "${POOLS_STR}"

# ---------------- Pre-flight Checks ----------------
[[ "${EUID}" -eq 0 ]] || die "Run this script as root on a Proxmox VE 8/9 host."
command -v pct >/dev/null 2>&1 || die "pct not found. Run this script directly on a Proxmox VE host."
command -v pvesh >/dev/null 2>&1 || die "pvesh not found. Run this script directly on a Proxmox VE host."
command -v jq >/dev/null 2>&1 || {
  info "Installing jq on PVE host..."
  APT_OPTS=()
  [[ -f /etc/apt/sources.list.d/debian.sources ]] && APT_OPTS=(-o Dir::Etc::sourcelist=/etc/apt/sources.list.d/debian.sources -o Dir::Etc::sourceparts=-)
  DEBIAN_FRONTEND=noninteractive apt-get "${APT_OPTS[@]}" update -qq
  DEBIAN_FRONTEND=noninteractive apt-get "${APT_OPTS[@]}" install -y -qq jq
}

if [[ -n "${LOCAL_SRC}" ]]; then
  LOCAL_SRC="$(cd "${LOCAL_SRC}" && pwd)"
  [[ -f "${LOCAL_SRC}/backend/go.mod" && -f "${LOCAL_SRC}/frontend/package.json" ]] || die "--local-src does not look like stratos-cloud: ${LOCAL_SRC}"
fi

# ---------------- Helpers ----------------
push_source_into_ct() {
  local ctid="$1"
  local mode="$2" # fresh | update
  local q_opt q_repo q_branch q_mode
  q_opt="$(printf '%q' "${OPT_DIR}")"
  q_repo="$(printf '%q' "${REPO_URL}")"
  q_branch="$(printf '%q' "${BRANCH}")"
  q_mode="$(printf '%q' "${mode}")"

  if [[ -n "${LOCAL_SRC}" ]]; then
    info "Syncing local source (${LOCAL_SRC}) into CT ${ctid}:${OPT_DIR}..."
    local tmp_tar
    tmp_tar="$(mktemp /tmp/stratos-src-XXXXXX.tar.gz)"
    TMP_FILES+=("${tmp_tar}")
    tar -C "${LOCAL_SRC}" \
      --exclude='.env' \
      --exclude='*.env' \
      --exclude='*.db' \
      --exclude='*.db-wal' \
      --exclude='*.db-shm' \
      --exclude='data' \
      --exclude='stratos-api' \
      --exclude='stratos-api.new' \
      --exclude='frontend/node_modules' \
      --exclude='frontend/dist' \
      --exclude='integrations/proxmox-mcp-server/.venv' \
      -czf "${tmp_tar}" .
    pct push "${ctid}" "${tmp_tar}" /tmp/stratos-src.tar.gz
    rm -f "${tmp_tar}"
    pct exec "${ctid}" -- bash -euo pipefail -c "
      mkdir -p ${q_opt}
      tar -xzf /tmp/stratos-src.tar.gz -C ${q_opt}
      rm -f /tmp/stratos-src.tar.gz
    "
  else
    pct exec "${ctid}" -- bash -euo pipefail -c "
      export DEBIAN_FRONTEND=noninteractive
      if ! command -v git >/dev/null 2>&1; then
        apt-get update -qq && apt-get install -y -qq git ca-certificates
      fi
      OPT_DIR=${q_opt}
      REPO_URL=${q_repo}
      BRANCH=${q_branch}
      MODE=${q_mode}
      if [[ \"\${MODE}\" == 'fresh' || ! -d \"\${OPT_DIR}/.git\" ]]; then
        if systemctl is-active --quiet stratos-cloud.service 2>/dev/null; then
          systemctl stop stratos-cloud.service
        fi
        rm -rf \"\${OPT_DIR}.new\"
        git clone --recurse-submodules --branch \"\${BRANCH}\" \"\${REPO_URL}\" \"\${OPT_DIR}.new\"
        if [[ -f \"\${OPT_DIR}/.env\" ]]; then cp -a \"\${OPT_DIR}/.env\" \"\${OPT_DIR}.new/.env\"; fi
        if [[ -d \"\${OPT_DIR}/data\" ]]; then cp -a \"\${OPT_DIR}/data\" \"\${OPT_DIR}.new/data\"; fi
        rm -rf \"\${OPT_DIR}\"
        mv \"\${OPT_DIR}.new\" \"\${OPT_DIR}\"
      else
        cd \"\${OPT_DIR}\"
        git fetch origin \"\${BRANCH}\"
        git checkout \"\${BRANCH}\"
        git pull --ff-only origin \"\${BRANCH}\"
        git submodule sync --recursive
        git submodule update --init --recursive
      fi
    "
  fi
}

install_ct_runtimes_and_build() {
  local ctid="$1"
  local q_opt
  q_opt="$(printf '%q' "${OPT_DIR}")"
  info "Installing system packages & build runtimes inside CT ${ctid}..."
  pct exec "${ctid}" -- bash -euo pipefail -c '
    export DEBIAN_FRONTEND=noninteractive
    export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:$PATH
    apt-get update -qq
    apt-get install -y -qq git jq curl ca-certificates tar xz-utils python3-venv python3-pip openssl

    if ! command -v go >/dev/null 2>&1; then
      GO_VER_RAW="$(curl -fsSL "https://go.dev/VERSION?m=text")"
      GO_VER="$(head -n 1 <<<"${GO_VER_RAW}" | tr -d "[:space:]")"
      [[ -n "${GO_VER}" ]] || { echo "Failed to fetch Go version" >&2; exit 1; }
      curl -fsSL "https://go.dev/dl/${GO_VER}.linux-amd64.tar.gz" -o /tmp/go.tar.gz
      rm -rf /usr/local/go
      tar -C /usr/local -xzf /tmp/go.tar.gz
      rm -f /tmp/go.tar.gz
      ln -sf /usr/local/go/bin/go /usr/local/bin/go
      ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
    fi

    NODE_MAJOR=0
    if command -v node >/dev/null 2>&1; then
      NODE_MAJOR="$(node -v | sed "s/^v//" | cut -d. -f1 || echo 0)"
    fi
    if (( NODE_MAJOR < 20 )); then
      NODE_SUMS="$(curl -fsSL "https://nodejs.org/dist/latest-v22.x/SHASUMS256.txt")"
      NODE_VER="$(head -n 1 <<<"${NODE_SUMS}" | awk "{print \$2}" | sed -E "s/node-(v[0-9.]+)-.*/\1/")"
      [[ -n "${NODE_VER}" ]] || { echo "Failed to fetch Node.js 22 version" >&2; exit 1; }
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
      curl -LsSf https://astral.sh/uv/install.sh | env UV_INSTALL_DIR=/usr/local/bin sh
    fi
  '

  info "Building Go backend, React/noVNC frontend & MCP venv inside CT ${ctid}..."
  pct exec "${ctid}" -- bash -euo pipefail -c "
    export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:\$PATH
    OPT_DIR=${q_opt}
    cd \"\${OPT_DIR}/integrations/proxmox-mcp-server\"
    uv sync --locked --no-dev
    cd \"\${OPT_DIR}/backend\"
    go build -o \"\${OPT_DIR}/stratos-api.new\" .
    mv -f \"\${OPT_DIR}/stratos-api.new\" \"\${OPT_DIR}/stratos-api\"
    cd \"\${OPT_DIR}/frontend\"
    npm ci --no-audit --no-fund
    npm run build
  "
}

install_ct_update_helper() {
  local ctid="$1"
  local tmp_conf tmp_upd
  tmp_conf="$(mktemp /tmp/stratos-updconf-XXXXXX)"
  tmp_upd="$(mktemp /tmp/stratos-upd-XXXXXX)"
  TMP_FILES+=("${tmp_conf}" "${tmp_upd}")
  {
    printf 'STRATOS_REPO_URL=%q\n' "${REPO_URL}"
    printf 'STRATOS_BRANCH=%q\n' "${BRANCH}"
    printf 'OPT_DIR=%q\n' "${OPT_DIR}"
    printf 'PORT=%q\n' "${PORT}"
    printf 'MCP_PORT=%q\n' "${MCP_PORT}"
  } > "${tmp_conf}"
  cat > "${tmp_upd}" <<'UPD'
#!/usr/bin/env bash
set -euo pipefail
source /etc/stratos-cloud/update.conf
export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:$PATH
if [[ ! -d "${OPT_DIR}/.git" ]]; then
  echo "ERROR: ${OPT_DIR} is not a git checkout (was it installed with --local-src?)." >&2
  echo "       Update from the PVE host with: bash deploy/lxc-stratos-cloud.sh --update <CTID> --local-src <DIR>" >&2
  exit 1
fi
echo "==> Pulling latest Stratos Cloud (${STRATOS_BRANCH})..."
cd "${OPT_DIR}"
git fetch origin "${STRATOS_BRANCH}"
git checkout "${STRATOS_BRANCH}"
git pull --ff-only origin "${STRATOS_BRANCH}"
git submodule sync --recursive
git submodule update --init --recursive
echo "==> Rebuilding MCP venv, Go API & React/noVNC frontend..."
(cd "${OPT_DIR}/integrations/proxmox-mcp-server" && uv sync --locked --no-dev)
(cd "${OPT_DIR}/backend" && go build -o "${OPT_DIR}/stratos-api.new" . && mv -f "${OPT_DIR}/stratos-api.new" "${OPT_DIR}/stratos-api")
(cd "${OPT_DIR}/frontend" && npm ci --no-audit --no-fund && npm run build)
echo "==> Restarting services..."
systemctl restart proxmox-mcp-server.service stratos-cloud.service
healthy=false
for _ in $(seq 1 25); do
  if curl -fsS "http://127.0.0.1:${MCP_PORT:-8811}/healthz" >/dev/null 2>&1 && \
     curl -fsS "http://127.0.0.1:${PORT:-8080}/api/v1/health" >/dev/null 2>&1; then
    healthy=true
    break
  fi
  sleep 1
done
if [[ "${healthy}" != true ]]; then
  journalctl -u proxmox-mcp-server -u stratos-cloud -n 30 --no-pager >&2 || true
  echo "ERROR: Services did not become healthy after update." >&2
  exit 1
fi
curl -fsS "http://127.0.0.1:${MCP_PORT:-8811}/healthz" && echo ""
curl -fsS "http://127.0.0.1:${PORT:-8080}/api/v1/health" | jq '{status, proxmoxMode, database, setupRequired}' 2>/dev/null || \
  curl -fsS "http://127.0.0.1:${PORT:-8080}/api/v1/health" | head -c 400
echo ""
echo "==> Update complete!"
UPD
  pct exec "${ctid}" -- mkdir -p /etc/stratos-cloud
  pct push "${ctid}" "${tmp_conf}" /etc/stratos-cloud/update.conf
  pct push "${ctid}" "${tmp_upd}" /usr/local/bin/update-stratos
  pct exec "${ctid}" -- chmod +x /usr/local/bin/update-stratos
  rm -f "${tmp_conf}" "${tmp_upd}"
}

install_ct_systemd() {
  local ctid="$1"
  local tmp_mcp tmp_api
  tmp_mcp="$(mktemp /tmp/stratos-mcp-svc-XXXXXX)"
  tmp_api="$(mktemp /tmp/stratos-api-svc-XXXXXX)"
  TMP_FILES+=("${tmp_mcp}" "${tmp_api}")
  cat > "${tmp_mcp}" <<EOF
[Unit]
Description=Proxmox VE MCP Server (Streamable HTTP for Stratos Cloud Copilot)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${OPT_DIR}/integrations/proxmox-mcp-server
EnvironmentFile=${OPT_DIR}/.env
ExecStart=${OPT_DIR}/integrations/proxmox-mcp-server/.venv/bin/proxmox-mcp-server-http
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

  cat > "${tmp_api}" <<EOF
[Unit]
Description=Stratos Cloud Control Plane API & Web Console
After=network-online.target proxmox-mcp-server.service
Wants=proxmox-mcp-server.service

[Service]
Type=simple
WorkingDirectory=${OPT_DIR}
EnvironmentFile=${OPT_DIR}/.env
ExecStart=${OPT_DIR}/stratos-api
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

  pct push "${ctid}" "${tmp_mcp}" /etc/systemd/system/proxmox-mcp-server.service
  pct push "${ctid}" "${tmp_api}" /etc/systemd/system/stratos-cloud.service
  rm -f "${tmp_mcp}" "${tmp_api}"
  pct exec "${ctid}" -- bash -euo pipefail -c "
    systemctl daemon-reload
    systemctl enable proxmox-mcp-server.service stratos-cloud.service
    systemctl restart proxmox-mcp-server.service stratos-cloud.service
  "
}

verify_ct_health() {
  local ctid="$1"
  local ct_ip="$2"
  info "Waiting for services inside CT ${ctid} (${ct_ip}) to report healthy..."
  local healthy=false
  for _ in $(seq 1 25); do
    if pct exec "${ctid}" -- curl -fsS "http://127.0.0.1:${MCP_PORT}/healthz" >/dev/null 2>&1 && \
       pct exec "${ctid}" -- curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" >/dev/null 2>&1; then
      healthy=true
      break
    fi
    sleep 1
  done
  if [[ "${healthy}" != true ]]; then
    pct exec "${ctid}" -- journalctl -u proxmox-mcp-server -u stratos-cloud -n 30 --no-pager || true
    die "Services inside CT ${ctid} did not become healthy in time."
  fi
  pct exec "${ctid}" -- curl -fsS "http://127.0.0.1:${PORT}/api/v1/health" | jq '{status, proxmoxMode, database, setupRequired, allowLocalLogin, allowLocalSignup}'
  if curl -fsS --max-time 5 "http://${ct_ip}:${PORT}/api/v1/health" >/dev/null 2>&1; then
    ok "Verified Stratos Cloud API reachable from host at http://${ct_ip}:${PORT}"
  else
    warn "CT loopback health passed, but host could not reach http://${ct_ip}:${PORT} (check VLAN/firewall routing)."
  fi
}

# ---------------- UPDATE MODE ----------------
if [[ "${MODE}" == "update" ]]; then
  [[ -n "${CTID}" ]] || die "--update requires a CTID"
  pct status "${CTID}" >/dev/null 2>&1 || die "Container ${CTID} does not exist."
  if ! pct status "${CTID}" | grep -q "running"; then
    info "Starting CT ${CTID}..."
    pct start "${CTID}"
    sleep 3
  fi
  info "Updating Stratos Cloud inside CT ${CTID} (preserving .env & SQLite DB)..."
  push_source_into_ct "${CTID}" update
  install_ct_runtimes_and_build "${CTID}"
  install_ct_update_helper "${CTID}"
  pct exec "${CTID}" -- systemctl restart proxmox-mcp-server.service stratos-cloud.service
  CT_CURR_IP="$(pct exec "${CTID}" -- hostname -I | awk '{print $1}')"
  verify_ct_health "${CTID}" "${CT_CURR_IP}"
  ok "Updated Stratos Cloud LXC CT ${CTID} successfully!"
  exit 0
fi

# ---------------- CREATE MODE ----------------
NODE_NAME="$(hostname -s)"
STORAGE_JSON="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json)"
NETWORK_JSON="$(pvesh get "/nodes/${NODE_NAME}/network" --output-format json)"

# Auto-detect storages & bridge
if [[ -z "${CT_STORAGE}" ]]; then
  CT_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("rootdir")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("rootdir")))][0].storage // empty' <<<"${STORAGE_JSON}")"
fi
[[ -n "${CT_STORAGE}" ]] || die "No active rootdir storage found for LXC."

if [[ -z "${CT_TEMPLATE_STORAGE}" ]]; then
  CT_TEMPLATE_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("vztmpl")) and .storage=="local")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("vztmpl")))][0].storage // empty' <<<"${STORAGE_JSON}")"
fi
[[ -n "${CT_TEMPLATE_STORAGE}" ]] || die "No active vztmpl storage found for LXC templates."

if [[ -z "${CT_BRIDGE}" ]]; then
  CT_BRIDGE="$(jq -r '[.[] | select(.type=="bridge")][0].iface // "vmbr0"' <<<"${NETWORK_JSON}")"
fi

# Default VM disk storage: prefer --vm-storage, else --storage if it supports images, else first active lvmthin/images pool.
if [[ -z "${VM_STORAGE}" ]]; then
  if jq -e --arg s "${CT_STORAGE}" 'any(.[]; .storage==$s and .active==1 and (.enabled//1)==1 and (.content|contains("images")))' >/dev/null <<<"${STORAGE_JSON}"; then
    VM_STORAGE="${CT_STORAGE}"
  else
    VM_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("images")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("images")))][0].storage // "local-lvm"' <<<"${STORAGE_JSON}")"
  fi
fi

if [[ -z "${BKP_STORAGE}" ]]; then
  BKP_STORAGE="$(jq -r '[.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("backup")) and .storage!="local")][0].storage // [.[] | select(.active==1 and (.enabled//1)==1 and (.content|contains("backup")))][0].storage // "local"' <<<"${STORAGE_JSON}")"
fi

if [[ -z "${CTID}" ]]; then
  CTID="$(pvesh get /cluster/nextid)"
fi

if pct status "${CTID}" >/dev/null 2>&1; then
  die "CT ${CTID} already exists. Use --update ${CTID} to update it, or pick another --ctid."
fi

if [[ -z "${PVE_HOST_IP}" ]]; then
  PVE_HOST_IP="$(ip -4 -o addr show "${CT_BRIDGE}" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1 || true)"
  if [[ -z "${PVE_HOST_IP}" ]]; then
    PVE_HOST_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  fi
fi
[[ -n "${PVE_HOST_IP}" ]] || die "Could not detect Proxmox host IPv4 address. Pass --pve-ip <IP>."

if [[ -z "${DEF_SUBNET}" ]]; then
  DEF_SUBNET="10.10.0.0/24"
  if [[ "${PVE_HOST_IP}" =~ ^([0-9]+\.[0-9]+\.[0-9]+)\.[0-9]+$ ]]; then
    DEF_SUBNET="${BASH_REMATCH[1]}.0/24"
  fi
fi

if [[ "${ASSUME_YES}" != "1" && -t 0 ]]; then
  echo -e "\n${GN}=== Stratos Cloud LXC Installer ===${CL}"
  echo "  CTID             : ${CTID}"
  echo "  Hostname         : ${CT_HOSTNAME}"
  echo "  Resources        : ${CT_CORES} vCPU / ${CT_MEMORY} MiB RAM / ${CT_DISK} GiB (${CT_STORAGE})"
  echo "  VM Disk Storage  : ${VM_STORAGE} (backups: ${BKP_STORAGE})"
  echo "  Template Storage : ${CT_TEMPLATE_STORAGE}"
  echo "  Network          : ${CT_BRIDGE} (ip=${CT_IP}${CT_GW:+,gw=${CT_GW}})"
  echo "  Proxmox API Host : https://${PVE_HOST_IP}:8006"
  echo "  Default Subnet   : ${DEF_SUBNET}"
  echo "  Token Name       : cloudplatform@pve!${TOKEN_NAME}"
  echo "  Tenant Pools     : ${POOLS[*]}"
  echo "  Source           : ${LOCAL_SRC:-${REPO_URL} (${BRANCH})}"
  read -r -p "Proceed with installation? [Y/n] " ans
  [[ -z "${ans}" || "${ans}" =~ ^[Yy]$ ]] || die "Aborted by user."
fi

# 1. Ensure Debian 13 template downloaded
info "Checking Debian 13 LXC template on '${CT_TEMPLATE_STORAGE}'..."
TPL_LIST_OUT="$(pvesm list "${CT_TEMPLATE_STORAGE}" --content vztmpl 2>/dev/null || true)"
TEMPLATE_VOL="$(awk '/debian-13-standard/{print $1; exit}' <<<"${TPL_LIST_OUT}" || true)"
if [[ -z "${TEMPLATE_VOL}" ]]; then
  pveam update >/dev/null
  AVAIL_TPLS="$(pveam available --section system)"
  TPL_NAME="$(awk '/debian-13-standard.*amd64/{print $2}' <<<"${AVAIL_TPLS}" | sort -V | tail -n 1 || true)"
  [[ -n "${TPL_NAME}" ]] || TPL_NAME="$(awk '/debian-12-standard.*amd64/{print $2}' <<<"${AVAIL_TPLS}" | sort -V | tail -n 1 || true)"
  [[ -n "${TPL_NAME}" ]] || die "Could not find a Debian 12/13 amd64 template in pveam."
  info "Downloading ${TPL_NAME} to ${CT_TEMPLATE_STORAGE}..."
  pveam download "${CT_TEMPLATE_STORAGE}" "${TPL_NAME}"
  TEMPLATE_VOL="${CT_TEMPLATE_STORAGE}:vztmpl/${TPL_NAME}"
fi
ok "Using template: ${TEMPLATE_VOL}"

# 2. Create & start unprivileged LXC container
NET0="name=eth0,bridge=${CT_BRIDGE},ip=${CT_IP}"
[[ -n "${CT_GW}" && "${CT_IP}" != "dhcp" ]] && NET0="${NET0},gw=${CT_GW}"

info "Creating unprivileged LXC CT ${CTID} (${CT_HOSTNAME})..."
pct create "${CTID}" "${TEMPLATE_VOL}" \
  --hostname "${CT_HOSTNAME}" \
  --cores "${CT_CORES}" \
  --memory "${CT_MEMORY}" \
  --swap 512 \
  --rootfs "${CT_STORAGE}:${CT_DISK}" \
  --net0 "${NET0}" \
  --unprivileged 1 \
  --features nesting=1 \
  --onboot 1 \
  --start 1

info "Waiting for CT ${CTID} network..."
CT_CURR_IP=""
for _ in $(seq 1 30); do
  CT_CURR_IP="$(pct exec "${CTID}" -- hostname -I 2>/dev/null | awk '{print $1}' || true)"
  if [[ -n "${CT_CURR_IP}" ]]; then
    break
  fi
  sleep 1
done
[[ -n "${CT_CURR_IP}" ]] || die "CT ${CTID} did not acquire an IPv4 address."
ok "CT ${CTID} started with IP ${CT_CURR_IP}"

# 3. Push/clone repo & build inside CT
push_source_into_ct "${CTID}" fresh
install_ct_runtimes_and_build "${CTID}"

# 4. Bootstrap least-privilege Proxmox API token & pools on HOST (single clean call)
TMP_BOOT="$(mktemp /tmp/pve-bootstrap-XXXXXX.sh)"
TMP_SECRET="$(mktemp /tmp/stratos-pve-secret-XXXXXX)"
TMP_FILES+=("${TMP_BOOT}" "${TMP_SECRET}")
chmod 600 "${TMP_SECRET}"
pct pull "${CTID}" "${OPT_DIR}/deploy/pve-bootstrap.sh" "${TMP_BOOT}"
info "Bootstrapping least-privilege Proxmox roles, pools & token 'cloudplatform@pve!${TOKEN_NAME}'..."
bash "${TMP_BOOT}" --token-name "${TOKEN_NAME}" --secret-file "${TMP_SECRET}" "${POOLS[@]}"

NEW_TOKEN_SECRET="$(cat "${TMP_SECRET}" 2>/dev/null || true)"
if [[ -n "${NEW_TOKEN_SECRET}" ]]; then
  if [[ -n "${TOKEN_SECRET}" ]]; then
    warn "Token 'cloudplatform@pve!${TOKEN_NAME}' did not exist, so a new secret was generated (ignoring --token-secret)."
  fi
  TOKEN_SECRET="${NEW_TOKEN_SECRET}"
fi

if [[ -z "${TOKEN_SECRET}" ]]; then
  die "Token 'cloudplatform@pve!${TOKEN_NAME}' already exists, so its secret was not re-printed. Re-run with --token-name stratos-ct${CTID} (creates a fresh token) or pass --token-secret <secret>."
fi

# 5. Push cluster root CA into CT for verified TLS
pct exec "${CTID}" -- mkdir -p /etc/stratos-cloud "${OPT_DIR}/data"
pct push "${CTID}" /etc/pve/pve-root-ca.pem /etc/stratos-cloud/pve-root-ca.pem
pct exec "${CTID}" -- chmod 644 /etc/stratos-cloud/pve-root-ca.pem

# 6. Generate .env inside CT (never printing secrets)
PROTECTED_VMIDS=""
if [[ "${PROTECT_EXISTING}" == true ]] && command -v qm >/dev/null 2>&1; then
  qm_list_out="$(qm list 2>/dev/null || true)"
  PROTECTED_VMIDS="$(awk 'NR>1 {print $1}' <<<"${qm_list_out}" | paste -sd, - || true)"
fi

SESSION_SECRET="$(openssl rand -hex 32)"
MCP_READ="$(openssl rand -hex 24)"
MCP_OP="$(openssl rand -hex 24)"
MCP_ADMIN="$(openssl rand -hex 24)"

TMP_ENV="$(mktemp /tmp/stratos-env-XXXXXX)"
TMP_FILES+=("${TMP_ENV}")
chmod 600 "${TMP_ENV}"
(
  umask 077
  cat > "${TMP_ENV}" <<EOF
# Platform Runtime
PORT=${PORT}
STATIC_DIR=${OPT_DIR}/frontend/dist
DB_DRIVER=sqlite
DATABASE_URL=${OPT_DIR}/data/platform.db
COOKIE_SECURE=false
ALLOWED_ORIGIN=
SESSION_SECRET=${SESSION_SECRET}

# Live Proxmox VE (Verified TLS via PVE cluster root CA)
PROXMOX_MODE=live
PROXMOX_URL=https://${PVE_HOST_IP}:8006
PROXMOX_HOST=${PVE_HOST_IP}
PROXMOX_PORT=8006
PROXMOX_USER=cloudplatform@pve
PROXMOX_TOKEN_NAME=${TOKEN_NAME}
PROXMOX_TOKEN_ID=cloudplatform@pve!${TOKEN_NAME}
PROXMOX_TOKEN_SECRET=${TOKEN_SECRET}
PROXMOX_TOKEN_VALUE=${TOKEN_SECRET}
PROXMOX_CA_BUNDLE=/etc/stratos-cloud/pve-root-ca.pem
PROXMOX_TLS_SKIP_VERIFY=false
PROXMOX_INSECURE_TLS=false
PROXMOX_CLUSTER_NAME=${CLUSTER_NAME}
PROXMOX_DEFAULT_STORAGE=${VM_STORAGE}
PROXMOX_BACKUP_STORAGE=${BKP_STORAGE}
PROXMOX_DEFAULT_BRIDGE=${CT_BRIDGE}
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
AUTHENTIK_REDIRECT_URI=http://${CT_CURR_IP}:${PORT}/api/v1/auth/oidc/callback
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
pct push "${CTID}" "${TMP_ENV}" "${OPT_DIR}/.env"
pct exec "${CTID}" -- chmod 600 "${OPT_DIR}/.env"
rm -f "${TMP_ENV}"

# 7. Install update helper & systemd units, then verify health
install_ct_update_helper "${CTID}"
install_ct_systemd "${CTID}"
verify_ct_health "${CTID}" "${CT_CURR_IP}"

echo ""
echo -e "${GN}====================================================================${CL}"
echo -e "${GN}Stratos Cloud LXC CT ${CTID} is live!${CL}"
echo "  Web Console    : http://${CT_CURR_IP}:${PORT}"
echo "  MCP Server     : http://127.0.0.1:${MCP_PORT}/mcp (inside CT, loopback only)"
echo "  Proxmox Token  : cloudplatform@pve!${TOKEN_NAME} (privsep=1, verified TLS)"
echo "  VM Storage     : ${VM_STORAGE} (backups: ${BKP_STORAGE}, subnet: ${DEF_SUBNET})"
echo "  Update (CT)    : pct exec ${CTID} -- update-stratos"
echo "  Update (Host)  : bash deploy/lxc-stratos-cloud.sh --update ${CTID}"
echo -e "${GN}====================================================================${CL}"
