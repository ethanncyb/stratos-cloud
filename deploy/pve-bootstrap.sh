#!/usr/bin/env bash
# Stratos Cloud — One-Shot Proxmox VE Bootstrap Script (Zero Resident Daemon)
# Usage: sudo bash deploy/pve-bootstrap.sh [pool-name-1 pool-name-2 ...]
#
# Creates:
#   1. Least-privilege role `CloudPlatform` (PVE 8.x & 9.x safe — uses VM.GuestAgent.Audit)
#   2. Service user `cloudplatform@pve` and privilege-separated API token `cloudplatform@pve!api`
#   3. Optional tenant resource pools with strict per-pool ACL isolation
#
# Safe to re-run (idempotent). Leaves NO custom daemon or listening port on the host.

set -euo pipefail

ROLE="CloudPlatform"
USER="cloudplatform@pve"
TOKEN_NAME="api"
DEFAULT_POOLS=("pool-prod-core" "pool-eng-platform" "pool-analytics-stage")

if [[ $# -gt 0 ]]; then
  POOLS=("$@")
else
  POOLS=("${DEFAULT_POOLS[@]}")
fi

if ! command -v pveum >/dev/null 2>&1; then
  echo "ERROR: pveum not found. Run this script on a Proxmox VE node as root." >&2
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

ensure_role() {
  local role_name="$1"
  local role_privs="$2"
  echo "==> Ensuring role ${role_name}..."
  if pvesh get /access/roles --output-format json | grep -qE "\"roleid\" *: *\"${role_name}\""; then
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
if ! pvesh get /access/users --output-format json | grep -qE "\"userid\" *: *\"${USER}\""; then
  pveum user add "${USER}" --comment "Stratos Cloud Multi-Tenant Wrapper (managed)"
fi

echo "==> Granting read-only PVEAuditor on / to user..."
pveum acl modify / -user "${USER}" -role PVEAuditor

echo "==> Creating privilege-separated API token ${USER}!${TOKEN_NAME} (if absent)..."
if pvesh get "/access/users/${USER}/token" --output-format json | grep -qE "\"tokenid\" *: *\"${TOKEN_NAME}\""; then
  echo "    Token ${USER}!${TOKEN_NAME} already exists (secret not re-printed)."
else
  echo "--------------------------------------------------------------------"
  echo "SAVE THIS SECRET INTO PROXMOX_TOKEN_SECRET IN YOUR .env FILE:"
  pveum user token add "${USER}" "${TOKEN_NAME}" --privsep 1
  echo "--------------------------------------------------------------------"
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

for POOL in "${POOLS[@]}"; do
  echo "==> Ensuring isolated resource pool ${POOL}..."
  if ! pvesh get /pools --output-format json | grep -qE "\"poolid\" *: *\"${POOL}\""; then
    pveum pool add "${POOL}" --comment "Stratos Cloud tenant pool"
  fi
  pveum acl modify "/pool/${POOL}" -user "${USER}" -role "${ROLE}"
  pveum acl modify "/pool/${POOL}" -token "${USER}!${TOKEN_NAME}" -role "${ROLE}"
done

# Grant read+clone only on QEMU templates so tenants can launch from templates safely.
if command -v qm >/dev/null 2>&1; then
  for VMID in $(qm list | awk 'NR>1 {print $1}'); do
    if qm config "${VMID}" 2>/dev/null | grep -q '^template: *1'; then
      echo "==> Granting clone-only access on template VMID ${VMID}..."
      pveum acl modify "/vms/${VMID}" -user "${USER}" -role "${TEMPLATE_ROLE}"
      pveum acl modify "/vms/${VMID}" -token "${USER}!${TOKEN_NAME}" -role "${TEMPLATE_ROLE}"
    fi
  done
fi

echo ""
echo "DONE! Set these variables in your Stratos Cloud .env:"
echo "  PROXMOX_MODE=live"
echo "  PROXMOX_URL=https://$(hostname -f):8006"
echo "  PROXMOX_TOKEN_ID=${USER}!${TOKEN_NAME}"
echo "  PROXMOX_TOKEN_SECRET=<secret-printed-above>"
