#!/usr/bin/env bash
# Stratos Cloud — One-Shot Proxmox VE Bootstrap Script (Zero Resident Daemon)
# Usage: sudo bash deploy/pve-bootstrap.sh [options] [pool-name-1 pool-name-2 ...]
#
# Options:
#   --token-name NAME    API token name on cloudplatform@pve (default: api, or TOKEN_NAME env)
#   --secret-file PATH   Write newly created token secret to PATH (chmod 600) instead of stdout
#   -h, --help           Show this help
#
# Creates:
#   1. Least-privilege role `CloudPlatform` (PVE 8.x & 9.x safe — uses VM.GuestAgent.Audit)
#   2. Service user `cloudplatform@pve` and privilege-separated API token `cloudplatform@pve!<name>`
#   3. Optional tenant resource pools with strict per-pool ACL isolation
#
# Safe to re-run (idempotent). Leaves NO custom daemon or listening port on the host.

set -euo pipefail

ROLE="CloudPlatform"
USER="cloudplatform@pve"
TOKEN_NAME="${TOKEN_NAME:-api}"
SECRET_FILE=""
DEFAULT_POOLS=("pool-prod-core" "pool-eng-platform" "pool-analytics-stage")
POOLS=()

need_arg() {
  if [[ "$1" -lt 2 ]]; then
    echo "ERROR: Option $2 requires a value." >&2
    exit 1
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --token-name)
      need_arg "$#" "$1"
      TOKEN_NAME="$2"
      shift 2
      ;;
    --secret-file)
      need_arg "$#" "$1"
      SECRET_FILE="$2"
      shift 2
      ;;
    -h|--help)
      sed -n '2,15p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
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

if [[ ${#POOLS[@]} -eq 0 ]]; then
  POOLS=("${DEFAULT_POOLS[@]}")
fi

if [[ ! "${TOKEN_NAME}" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "ERROR: Invalid token name '${TOKEN_NAME}'. Use letters, digits, '.', '_', or '-'." >&2
  exit 1
fi

if ! command -v pveum >/dev/null 2>&1 || ! command -v pvesh >/dev/null 2>&1; then
  echo "ERROR: pveum/pvesh not found. Run this script on a Proxmox VE node as root." >&2
  exit 1
fi

if [[ -n "${SECRET_FILE}" ]] && ! command -v jq >/dev/null 2>&1; then
  echo "ERROR: jq is required when using --secret-file." >&2
  exit 1
fi

PRIVS="Sys.Audit Pool.Audit VM.Audit VM.Allocate VM.Backup VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.HWType VM.Config.Network VM.Config.Cloudinit VM.Config.Options VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Console VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Audit SDN.Use"
STORAGE_ROLE="CloudStorage"
STORAGE_PRIVS="Datastore.Audit Datastore.AllocateSpace"
POOL_ROLE="CloudPoolManager"
POOL_PRIVS="Pool.Audit Pool.Allocate"
TEMPLATE_ROLE="CloudTemplateUser"
TEMPLATE_PRIVS="VM.Audit VM.Clone"
NET_ROLE="CloudNetworkUser"
NET_PRIVS="SDN.Audit SDN.Use"

# Checks whether an array JSON response from `pvesh` contains an item where .[key] == val.
# Avoids piping pvesh directly into `grep -q` (which can trigger SIGPIPE under pipefail).
json_has_value() {
  local json="$1"
  local key="$2"
  local val="$3"
  if command -v jq >/dev/null 2>&1; then
    jq -e --arg k "${key}" --arg v "${val}" 'any(.[]; .[$k] == $v)' >/dev/null <<<"${json}"
  else
    python3 - "${key}" "${val}" <<<"${json}" <<'PY'
import json, sys
key, val = sys.argv[1], sys.argv[2]
data = json.load(sys.stdin)
sys.exit(0 if any(isinstance(item, dict) and str(item.get(key, "")) == val for item in data) else 1)
PY
  fi
}

ensure_role() {
  local role_name="$1"
  local role_privs="$2"
  local roles_json
  echo "==> Ensuring role ${role_name}..."
  roles_json="$(pvesh get /access/roles --output-format json)"
  if json_has_value "${roles_json}" "roleid" "${role_name}"; then
    pveum role modify "${role_name}" -privs "${role_privs}"
  else
    pveum role add "${role_name}" -privs "${role_privs}"
  fi
}

ensure_role "${ROLE}" "${PRIVS}"
ensure_role "${STORAGE_ROLE}" "${STORAGE_PRIVS}"
ensure_role "${POOL_ROLE}" "${POOL_PRIVS}"
ensure_role "${TEMPLATE_ROLE}" "${TEMPLATE_PRIVS}"
ensure_role "${NET_ROLE}" "${NET_PRIVS}"

echo "==> Ensuring user ${USER}..."
users_json="$(pvesh get /access/users --output-format json)"
if ! json_has_value "${users_json}" "userid" "${USER}"; then
  pveum user add "${USER}" --comment "Stratos Cloud Multi-Tenant Wrapper (managed)"
fi

echo "==> Granting read-only PVEAuditor on / to user..."
pveum acl modify / -user "${USER}" -role PVEAuditor

echo "==> Creating privilege-separated API token ${USER}!${TOKEN_NAME} (if absent)..."
tokens_json="$(pvesh get "/access/users/${USER}/token" --output-format json)"
if json_has_value "${tokens_json}" "tokenid" "${TOKEN_NAME}"; then
  echo "    Token ${USER}!${TOKEN_NAME} already exists (secret not re-printed)."
else
  if [[ -n "${SECRET_FILE}" ]]; then
    token_json="$(pvesh create "/access/users/${USER}/token/${TOKEN_NAME}" --privsep 1 --output-format json)"
    secret_val="$(jq -r '.value // empty' <<<"${token_json}")"
    if [[ -z "${secret_val}" ]]; then
      echo "ERROR: Proxmox did not return a secret for new token ${USER}!${TOKEN_NAME}." >&2
      exit 1
    fi
    (
      umask 077
      printf '%s' "${secret_val}" > "${SECRET_FILE}"
    )
    chmod 600 "${SECRET_FILE}"
    unset secret_val token_json
    echo "    Created token ${USER}!${TOKEN_NAME} (secret written to ${SECRET_FILE}, mode 600)."
  else
    echo "--------------------------------------------------------------------"
    echo "SAVE THIS SECRET INTO PROXMOX_TOKEN_SECRET IN YOUR .env FILE:"
    pveum user token add "${USER}" "${TOKEN_NAME}" --privsep 1
    echo "--------------------------------------------------------------------"
  fi
fi

echo "==> Granting PVEAuditor on / to token (privsep=1 intersection)..."
pveum acl modify / -token "${USER}!${TOKEN_NAME}" -role PVEAuditor

echo "==> Granting datastore allocation on /storage (for disks/backups in tenant pools)..."
pveum acl modify /storage -user "${USER}" -role "${STORAGE_ROLE}"
pveum acl modify /storage -token "${USER}!${TOKEN_NAME}" -role "${STORAGE_ROLE}"

echo "==> Granting pool creation/audit on /pool..."
pveum acl modify /pool -user "${USER}" -role "${POOL_ROLE}"
pveum acl modify /pool -token "${USER}!${TOKEN_NAME}" -role "${POOL_ROLE}"

echo "==> Granting bridge/SDN attachment (SDN.Use) on /sdn..."
pveum acl modify /sdn -user "${USER}" -role "${NET_ROLE}"
pveum acl modify /sdn -token "${USER}!${TOKEN_NAME}" -role "${NET_ROLE}"

pools_json="$(pvesh get /pools --output-format json)"
for POOL in "${POOLS[@]}"; do
  if [[ -z "${POOL}" ]]; then
    continue
  fi
  echo "==> Ensuring isolated resource pool ${POOL}..."
  if ! json_has_value "${pools_json}" "poolid" "${POOL}"; then
    pveum pool add "${POOL}" --comment "Stratos Cloud tenant pool"
    pools_json="$(pvesh get /pools --output-format json)"
  fi
  pveum acl modify "/pool/${POOL}" -user "${USER}" -role "${ROLE}"
  pveum acl modify "/pool/${POOL}" -token "${USER}!${TOKEN_NAME}" -role "${ROLE}"
done

# Grant read+clone only on QEMU templates so tenants can launch from templates safely.
if command -v qm >/dev/null 2>&1; then
  qm_out="$(qm list 2>/dev/null || true)"
  while read -r VMID; do
    [[ "${VMID}" =~ ^[0-9]+$ ]] || continue
    if qm config "${VMID}" 2>/dev/null | grep -q '^template: *1'; then
      echo "==> Granting clone-only access on template VMID ${VMID}..."
      pveum acl modify "/vms/${VMID}" -user "${USER}" -role "${TEMPLATE_ROLE}"
      pveum acl modify "/vms/${VMID}" -token "${USER}!${TOKEN_NAME}" -role "${TEMPLATE_ROLE}"
    fi
  done < <(awk 'NR>1 {print $1}' <<<"${qm_out}")
fi

echo ""
echo "DONE! Set these variables in your Stratos Cloud .env:"
echo "  PROXMOX_MODE=live"
echo "  PROXMOX_URL=https://$(hostname -f):8006"
echo "  PROXMOX_TOKEN_ID=${USER}!${TOKEN_NAME}"
if [[ -n "${SECRET_FILE}" ]]; then
  echo "  PROXMOX_TOKEN_SECRET=<written-to-secret-file>"
else
  echo "  PROXMOX_TOKEN_SECRET=<secret-printed-above>"
fi
