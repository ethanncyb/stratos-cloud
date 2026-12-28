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

PRIVS="Sys.Audit Pool.Audit VM.Audit VM.Allocate VM.Clone VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Cloudinit VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Console VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Audit SDN.Use"

echo "==> Ensuring role ${ROLE}..."
if pveum role list | grep -qE "^│? *${ROLE} "; then
  pveum role modify "${ROLE}" -privs "${PRIVS}"
else
  pveum role add "${ROLE}" -privs "${PRIVS}"
fi

echo "==> Ensuring user ${USER}..."
if ! pveum user list | grep -q "${USER}"; then
  pveum user add "${USER}" --comment "Stratos Cloud Multi-Tenant Wrapper (managed)"
fi

echo "==> Granting read-only PVEAuditor on / to user..."
pveum acl modify / -user "${USER}" -role PVEAuditor

echo "==> Creating privilege-separated API token ${USER}!${TOKEN_NAME} (if absent)..."
if pveum user token list "${USER}" | grep -q "${TOKEN_NAME}"; then
  echo "    Token ${USER}!${TOKEN_NAME} already exists (secret not re-printed)."
else
  echo "--------------------------------------------------------------------"
  echo "SAVE THIS SECRET INTO PROXMOX_TOKEN_SECRET IN YOUR .env FILE:"
  pveum user token add "${USER}" "${TOKEN_NAME}" --privsep 1
  echo "--------------------------------------------------------------------"
fi

echo "==> Granting PVEAuditor on / to token (privsep=1 intersection)..."
pveum acl modify / -token "${USER}!${TOKEN_NAME}" -role PVEAuditor

for POOL in "${POOLS[@]}"; do
  echo "==> Ensuring isolated resource pool ${POOL}..."
  if ! pveum pool list | grep -q "${POOL}"; then
    pveum pool add "${POOL}" --comment "Stratos Cloud tenant pool"
  fi
  pveum acl modify "/pool/${POOL}" -user "${USER}" -role "${ROLE}"
  pveum acl modify "/pool/${POOL}" -token "${USER}!${TOKEN_NAME}" -role "${ROLE}"
done

echo ""
echo "DONE! Set these variables in your Stratos Cloud .env:"
echo "  PROXMOX_MODE=live"
echo "  PROXMOX_URL=https://$(hostname -f):8006"
echo "  PROXMOX_TOKEN_ID=${USER}!${TOKEN_NAME}"
echo "  PROXMOX_TOKEN_SECRET=<secret-printed-above>"
