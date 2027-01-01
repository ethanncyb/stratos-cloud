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
#   --storage NAME         Rootfs storage (auto-detected if blank)
#   --template-storage N   Template (vztmpl) storage (auto-detected if blank)
#   --bridge NAME          Network bridge (default: first bridge / vmbr0)
#   --ip CIDR|dhcp         IPv4 config, e.g. dhcp or 10.10.0.50/24 (default: dhcp)
#   --gw IP                IPv4 gateway (required when --ip is static)
#   --port PORT            Stratos Web Console port (default: 8080)
#   --mcp-port PORT        Internal loopback MCP port (default: 8811)
#   --repo URL             Git repo URL (default: https://github.com/ethanncyb/stratos-cloud.git)
#   --branch NAME          Git branch (default: main)
#   --local-src DIR        Test from a local repo directory instead of cloning GitHub
#   --pools "p1 p2 ..."    Tenant resource pools (default: pool-prod-core pool-eng-platform pool-analytics-stage)
#   --token-secret SECRET  Reuse an existing cloudplatform@pve!api secret
#   --token-name NAME      Use/create a custom token name on cloudplatform@pve (default: api)
#   --no-protect-existing  Do not auto-protect existing non-template VMs in MCP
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

# ---------------- Defaults ----------------
MODE="create"
CTID="${CT_ID:-}"
CT_HOSTNAME="${CT_HOSTNAME:-stratos-cloud}"
CT_CORES="${CT_CORES:-2}"
CT_MEMORY="${CT_MEMORY:-2048}"
CT_DISK="${CT_DISK:-16}"
CT_STORAGE="${CT_STORAGE:-}"
CT_TEMPLATE_STORAGE="${CT_TEMPLATE_STORAGE:-}"
CT_BRIDGE="${CT_BRIDGE:-}"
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
    --update) MODE="update"; CTID="$2"; shift 2 ;;
    --ctid) CTID="$2"; shift 2 ;;
    --hostname) CT_HOSTNAME="$2"; shift 2 ;;
    --cores) CT_CORES="$2"; shift 2 ;;
    --memory) CT_MEMORY="$2"; shift 2 ;;
    --disk) CT_DISK="$2"; shift 2 ;;
    --storage) CT_STORAGE="$2"; shift 2 ;;
    --template-storage) CT_TEMPLATE_STORAGE="$2"; shift 2 ;;
    --bridge) CT_BRIDGE="$2"; shift 2 ;;
    --ip) CT_IP="$2"; shift 2 ;;
    --gw) CT_GW="$2"; shift 2 ;;
    --port) PORT="$2"; shift 2 ;;
    --mcp-port) MCP_PORT="$2"; shift 2 ;;
    --repo) REPO_URL="$2"; shift 2 ;;
    --branch) BRANCH="$2"; shift 2 ;;
    --local-src) LOCAL_SRC="$2"; shift 2 ;;
    --pools) POOLS_STR="$2"; shift 2 ;;
    --token-secret) TOKEN_SECRET="$2"; shift 2 ;;
    --token-name) TOKEN_NAME="$2"; shift 2 ;;
    --no-protect-existing) PROTECT_EXISTING=false; shift ;;
    -y|--yes) ASSUME_YES=1; shift ;;
    -h|--help)
      sed -n '2,37p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *) die "Unknown argument: $1 (try --help)" ;;
  esac
done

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
  if [[ -n "${LOCAL_SRC}" ]]; then
    info "Syncing local source (${LOCAL_SRC}) into CT ${ctid}:${OPT_DIR}..."
    local tmp_tar
    tmp_tar="$(mktemp /tmp/stratos-src-XXXXXX.tar.gz)"
    tar -C "${LOCAL_SRC}" \
      --exclude='.env' \
      --exclude='data' \
      --exclude='stratos-api' \
      --exclude='frontend/node_modules' \
      --exclude='frontend/dist' \
      --exclude='integrations/proxmox-mcp-server/.venv' \
      --exclude='pve_machine.env' \
      -czf "${tmp_tar}" .
    pct push "${ctid}" "${tmp_tar}" /tmp/stratos-src.tar.gz
    rm -f "${tmp_tar}"
    pct exec "${ctid}" -- bash -euo pipefail -c "
      mkdir -p '${OPT_DIR}'
      tar -xzf /tmp/stratos-src.tar.gz -C '${OPT_DIR}'
      rm -f /tmp/stratos-src.tar.gz
    "
  else
    pct exec "${ctid}" -- bash -euo pipefail -c "
      if ! command -v git >/dev/null 2>&1; then
        export DEBIAN_FRONTEND=noninteractive
        apt-get update -qq && apt-get install -y -qq git ca-certificates
      fi
      if [[ '${mode}' == 'fresh' || ! -d '${OPT_DIR}/.git' ]]; then
        rm -rf '${OPT_DIR}.new'
        git clone --recurse-submodules --branch '${BRANCH}' '${REPO_URL}' '${OPT_DIR}.new'
        if [[ -f '${OPT_DIR}/.env' ]]; then cp -a '${OPT_DIR}/.env' '${OPT_DIR}.new/.env'; fi
        if [[ -d '${OPT_DIR}/data' ]]; then cp -a '${OPT_DIR}/data' '${OPT_DIR}.new/data'; fi
        rm -rf '${OPT_DIR}'
        mv '${OPT_DIR}.new' '${OPT_DIR}'
      else
        cd '${OPT_DIR}'
        git fetch origin '${BRANCH}'
        git checkout '${BRANCH}'
        git pull --ff-only origin '${BRANCH}'
        git submodule update --init --recursive
      fi
    "
  fi
}

install_ct_runtimes_and_build() {
  local ctid="$1"
  info "Installing system packages & build runtimes inside CT ${ctid}..."
  pct exec "${ctid}" -- bash -euo pipefail -c '
    export DEBIAN_FRONTEND=noninteractive
    export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:$PATH
    apt-get update -qq
    apt-get install -y -qq git jq curl ca-certificates tar xz-utils python3-venv python3-pip openssl

    if ! command -v go >/dev/null 2>&1; then
      GO_VER="$(curl -fsSL "https://go.dev/VERSION?m=text" | head -n 1)"
      curl -fsSL "https://go.dev/dl/${GO_VER}.linux-amd64.tar.gz" -o /tmp/go.tar.gz
      rm -rf /usr/local/go
      tar -C /usr/local -xzf /tmp/go.tar.gz
      rm -f /tmp/go.tar.gz
      ln -sf /usr/local/go/bin/go /usr/local/bin/go
      ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
    fi

    if ! command -v node >/dev/null 2>&1 || [[ "$(node -v | sed "s/v//" | cut -d. -f1)" -lt 20 ]]; then
      NODE_VER="$(curl -fsSL "https://nodejs.org/dist/latest-v22.x/SHASUMS256.txt" | head -n 1 | awk "{print \$2}" | sed -E "s/node-(v[0-9.]+)-.*/\1/")"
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
    cd '${OPT_DIR}/integrations/proxmox-mcp-server'
    uv sync --locked --no-dev
    cd '${OPT_DIR}/backend'
    go build -o '${OPT_DIR}/stratos-api' .
    cd '${OPT_DIR}/frontend'
    npm ci --no-audit --no-fund
    npm run build
  "
}

install_ct_update_helper() {
  local ctid="$1"
  local tmp_conf tmp_upd
  tmp_conf="$(mktemp /tmp/stratos-updconf-XXXXXX)"
  tmp_upd="$(mktemp /tmp/stratos-upd-XXXXXX)"
  cat > "${tmp_conf}" <<CONF
STRATOS_REPO_URL=${REPO_URL}
STRATOS_BRANCH=${BRANCH}
OPT_DIR=${OPT_DIR}
PORT=${PORT}
MCP_PORT=${MCP_PORT}
CONF
  cat > "${tmp_upd}" <<'UPD'
#!/usr/bin/env bash
set -euo pipefail
source /etc/stratos-cloud/update.conf
export PATH=/usr/local/go/bin:/usr/local/node/bin:/usr/local/bin:$PATH
echo "==> Pulling latest Stratos Cloud (${STRATOS_BRANCH})..."
cd "${OPT_DIR}"
git fetch origin "${STRATOS_BRANCH}"
git checkout "${STRATOS_BRANCH}"
git pull --ff-only origin "${STRATOS_BRANCH}"
git submodule update --init --recursive
echo "==> Rebuilding MCP venv, Go API & React/noVNC frontend..."
(cd "${OPT_DIR}/integrations/proxmox-mcp-server" && uv sync --locked --no-dev)
(cd "${OPT_DIR}/backend" && go build -o "${OPT_DIR}/stratos-api" .)
(cd "${OPT_DIR}/frontend" && npm ci --no-audit --no-fund && npm run build)
echo "==> Restarting services..."
systemctl restart proxmox-mcp-server.service stratos-cloud.service
sleep 2
curl -fsS "http://127.0.0.1:${MCP_PORT:-8811}/healthz" && echo ""
curl -fsS "http://127.0.0.1:${PORT:-8080}/api/v1/health" | head -c 400 && echo ""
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
  pct exec "${ctid}" -- bash -euo pipefail -c "
    cat > /etc/systemd/system/proxmox-mcp-server.service <<EOF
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

    cat > /etc/systemd/system/stratos-cloud.service <<EOF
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
  curl -fsS "http://${ct_ip}:${PORT}/api/v1/health" | jq '{status, proxmoxMode, database, allowLocalLogin, allowLocalSignup}'
  ok "Verified Stratos Cloud API reachable from host at http://${ct_ip}:${PORT}"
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

# Auto-detect storages & bridge
if [[ -z "${CT_STORAGE}" ]]; then
  CT_STORAGE="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("rootdir")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.content|contains("rootdir")))][0].storage // empty')"
fi
[[ -n "${CT_STORAGE}" ]] || die "No active rootdir storage found for LXC."

if [[ -z "${CT_TEMPLATE_STORAGE}" ]]; then
  CT_TEMPLATE_STORAGE="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("vztmpl")) and .storage=="local")][0].storage // [.[] | select(.active==1 and (.content|contains("vztmpl")))][0].storage // empty')"
fi
[[ -n "${CT_TEMPLATE_STORAGE}" ]] || die "No active vztmpl storage found for LXC templates."

if [[ -z "${CT_BRIDGE}" ]]; then
  CT_BRIDGE="$(pvesh get "/nodes/${NODE_NAME}/network" --output-format json | jq -r '[.[] | select(.type=="bridge")][0].iface // "vmbr0"')"
fi

if [[ -z "${CTID}" ]]; then
  CTID="$(pvesh get /cluster/nextid)"
fi

if pct status "${CTID}" >/dev/null 2>&1; then
  die "CT ${CTID} already exists. Use --update ${CTID} to update it, or pick another --ctid."
fi

PVE_HOST_IP="$(ip -4 -o addr show "${CT_BRIDGE}" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -n 1 || hostname -I | awk '{print $1}')"

if [[ "${ASSUME_YES}" != "1" && -t 0 ]]; then
  echo -e "\n${GN}=== Stratos Cloud LXC Installer ===${CL}"
  echo "  CTID             : ${CTID}"
  echo "  Hostname         : ${CT_HOSTNAME}"
  echo "  Resources        : ${CT_CORES} vCPU / ${CT_MEMORY} MiB RAM / ${CT_DISK} GiB (${CT_STORAGE})"
  echo "  Template Storage : ${CT_TEMPLATE_STORAGE}"
  echo "  Network          : ${CT_BRIDGE} (ip=${CT_IP}${CT_GW:+,gw=${CT_GW}})"
  echo "  Proxmox API Host : https://${PVE_HOST_IP}:8006"
  echo "  Tenant Pools     : ${POOLS[*]}"
  echo "  Source           : ${LOCAL_SRC:-${REPO_URL} (${BRANCH})}"
  read -r -p "Proceed with installation? [Y/n] " ans
  [[ -z "${ans}" || "${ans}" =~ ^[Yy]$ ]] || die "Aborted by user."
fi

# 1. Ensure Debian 13 template downloaded
info "Checking Debian 13 LXC template on '${CT_TEMPLATE_STORAGE}'..."
TEMPLATE_VOL="$(pvesm list "${CT_TEMPLATE_STORAGE}" --content vztmpl | awk '/debian-13-standard/{print $1; exit}' || true)"
if [[ -z "${TEMPLATE_VOL}" ]]; then
  pveam update >/dev/null
  TPL_NAME="$(pveam available --section system | awk '/debian-13-standard.*amd64/{print $2}' | sort -V | tail -n 1)"
  [[ -n "${TPL_NAME}" ]] || TPL_NAME="$(pveam available --section system | awk '/debian-12-standard.*amd64/{print $2}' | sort -V | tail -n 1)"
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

# 4. Bootstrap least-privilege Proxmox API token & pools on HOST (pulling pve-bootstrap.sh from CT)
TMP_BOOT="$(mktemp /tmp/pve-bootstrap-XXXXXX.sh)"
trap 'rm -f "${TMP_BOOT}"' EXIT
pct pull "${CTID}" "${OPT_DIR}/deploy/pve-bootstrap.sh" "${TMP_BOOT}"
info "Bootstrapping least-privilege Proxmox roles, pools & token 'cloudplatform@pve!${TOKEN_NAME}'..."
BOOTSTRAP_OUT="$(TOKEN_NAME="${TOKEN_NAME}" bash "${TMP_BOOT}" "${POOLS[@]}" 2>&1 || true)"
# Note: pve-bootstrap.sh uses TOKEN_NAME="api"; if custom --token-name was requested, ensure ACLs for it cleanly.
if [[ "${TOKEN_NAME}" != "api" ]]; then
  bash "${TMP_BOOT}" "${POOLS[@]}" >/dev/null
  if ! pvesh get /access/users/cloudplatform@pve/token --output-format json | grep -qE "\"tokenid\" *: *\"${TOKEN_NAME}\""; then
    TOKEN_SECRET="$(pvesh create /access/users/cloudplatform@pve/token/"${TOKEN_NAME}" --privsep 1 --output-format json | jq -r '.value')"
  fi
  pveum acl modify / -token "cloudplatform@pve!${TOKEN_NAME}" -role PVEAuditor
  pveum acl modify /storage -token "cloudplatform@pve!${TOKEN_NAME}" -role CloudStorage
  pveum acl modify /pool -token "cloudplatform@pve!${TOKEN_NAME}" -role CloudPoolManager
  pveum acl modify /sdn -token "cloudplatform@pve!${TOKEN_NAME}" -role CloudNetworkUser
  for P in "${POOLS[@]}"; do
    pveum acl modify "/pool/${P}" -token "cloudplatform@pve!${TOKEN_NAME}" -role CloudPlatform
  done
  for VMID in $(qm list | awk 'NR>1 {print $1}'); do
    if qm config "${VMID}" 2>/dev/null | grep -q '^template: *1'; then
      pveum acl modify "/vms/${VMID}" -token "cloudplatform@pve!${TOKEN_NAME}" -role CloudTemplateUser
    fi
  done
else
  echo "${BOOTSTRAP_OUT}"
  if [[ -z "${TOKEN_SECRET}" ]]; then
    TOKEN_SECRET="$(printf '%s\n' "${BOOTSTRAP_OUT}" | awk -F'│' '/value/{gsub(/[[:space:]]/,"",$3); print $3}' | tail -n 1 || true)"
  fi
fi

if [[ -z "${TOKEN_SECRET}" ]]; then
  die "Token 'cloudplatform@pve!${TOKEN_NAME}' already exists, so its secret was not re-printed. Re-run with --token-name stratos-ct${CTID} (creates a fresh token) or pass --token-secret <secret>."
fi

# 5. Push cluster root CA into CT for verified TLS
pct exec "${CTID}" -- mkdir -p /etc/stratos-cloud "${OPT_DIR}/data"
pct push "${CTID}" /etc/pve/pve-root-ca.pem /etc/stratos-cloud/pve-root-ca.pem
pct exec "${CTID}" -- chmod 644 /etc/stratos-cloud/pve-root-ca.pem

# 6. Generate .env inside CT (never printing secrets)
DEF_STORAGE="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("images")) and .type=="lvmthin")][0].storage // [.[] | select(.active==1 and (.content|contains("images")))][0].storage // "local-lvm"')"
BKP_STORAGE="$(pvesh get "/nodes/${NODE_NAME}/storage" --output-format json | jq -r '[.[] | select(.active==1 and (.content|contains("backup")) and .storage!="local")][0].storage // [.[] | select(.active==1 and (.content|contains("backup")))][0].storage // "local"')"
DEF_SUBNET="10.10.0.0/24"
if [[ "${PVE_HOST_IP}" =~ ^([0-9]+\.[0-9]+\.[0-9]+)\.[0-9]+$ ]]; then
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

TMP_ENV="$(mktemp /tmp/stratos-env-XXXXXX)"
trap 'rm -f "${TMP_BOOT}" "${TMP_ENV}"' EXIT
chmod 600 "${TMP_ENV}"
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
PROXMOX_DEFAULT_STORAGE=${DEF_STORAGE}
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
echo "  Update (CT)    : pct exec ${CTID} -- update-stratos"
echo "  Update (Host)  : bash deploy/lxc-stratos-cloud.sh --update ${CTID}"
echo -e "${GN}====================================================================${CL}"
