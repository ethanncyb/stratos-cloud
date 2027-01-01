# Proxmox VE Least-Privilege Setup

Stratos Cloud **never requires `root@pam` credentials**. Follow the principle of least privilege by creating dedicated roles, a service user, a privilege-separated API token (`--privsep 1`), and per-project resource pools on your Proxmox VE 8.x or 9.x cluster.

## Quick Automated Setup

Run either turnkey installer directly on a Proxmox VE node (installs runtimes, runs `pve-bootstrap.sh`, builds backend/frontend/MCP venv, creates `.env` with `PROXMOX_DEFAULT_SUBNET`, and enables systemd services):

```bash
# Option A: Isolated unprivileged Debian 13 LXC container
bash -c "$(curl -fsSL https://raw.githubusercontent.com/ethanncyb/stratos-cloud/main/deploy/lxc-stratos-cloud.sh)"

# Option B: Bare-metal Proxmox VE host
sudo bash deploy/install-on-pve.sh pool-prod-core pool-eng-platform pool-analytics-stage
```

Or run only the Proxmox ACL bootstrap (idempotent, leaves zero resident daemon; supports `--token-name NAME` and `--secret-file PATH`):

```bash
sudo bash deploy/pve-bootstrap.sh pool-prod-core pool-eng-platform pool-analytics-stage
```

## Manual Equivalent

### 1. Create Least-Privilege Roles

```bash
# Full guest management inside tenant pools (PVE 9 uses VM.GuestAgent.Audit)
pveum role add CloudPlatform -privs "\
  Sys.Audit Pool.Audit VM.Audit VM.Allocate VM.Backup VM.Clone \
  VM.Config.CDROM VM.Config.CPU VM.Config.Memory VM.Config.Disk \
  VM.Config.HWType VM.Config.Network VM.Config.Cloudinit VM.Config.Options \
  VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Console \
  VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Audit SDN.Use"

# Storage allocation & backup reads/writes
pveum role add CloudStorage -privs "Datastore.Audit Datastore.AllocateSpace"

# Dynamic project pool creation on signup / project create
pveum role add CloudPoolManager -privs "Pool.Audit Pool.Allocate"

# Bridge & SDN VNet attachment (required for vmbr0 / localnetwork on PVE 8/9)
pveum role add CloudNetworkUser -privs "SDN.Audit SDN.Use"

# Clone-only access on QEMU templates (e.g. template VMID 9001)
pveum role add CloudTemplateUser -privs "VM.Audit VM.Clone"
```

### 2. Create Service User & Privilege-Separated Token

```bash
pveum user add cloudplatform@pve --comment "Stratos Cloud Multi-Tenant Wrapper"
pveum user token add cloudplatform@pve api --privsep 1
# Save the printed token secret into PROXMOX_TOKEN_SECRET in .env
```

### 3. Bind ACLs to Both User and Token (`privsep=1` Intersection)

```bash
# Read-only cluster visibility
pveum acl modify / -user cloudplatform@pve -role PVEAuditor
pveum acl modify / -token cloudplatform@pve!api -role PVEAuditor

# Storage, dynamic pool creation, and bridge/SDN attachment
pveum acl modify /storage -user cloudplatform@pve -role CloudStorage
pveum acl modify /storage -token cloudplatform@pve!api -role CloudStorage
pveum acl modify /pool -user cloudplatform@pve -role CloudPoolManager
pveum acl modify /pool -token cloudplatform@pve!api -role CloudPoolManager
pveum acl modify /sdn -user cloudplatform@pve -role CloudNetworkUser
pveum acl modify /sdn -token cloudplatform@pve!api -role CloudNetworkUser

# Per-project pool write isolation
for POOL in pool-prod-core pool-eng-platform pool-analytics-stage; do
  pveum pool add "${POOL}" --comment "Stratos Cloud tenant pool"
  pveum acl modify "/pool/${POOL}" -user cloudplatform@pve -role CloudPlatform
  pveum acl modify "/pool/${POOL}" -token cloudplatform@pve!api -role CloudPlatform
done

# Grant clone-only access on your golden template VMID(s)
pveum acl modify /vms/9001 -user cloudplatform@pve -role CloudTemplateUser
pveum acl modify /vms/9001 -token cloudplatform@pve!api -role CloudTemplateUser
```

> **Note:** Existing non-template VMs outside tenant pools remain strictly read-only (`PVEAuditor`) to the API token and are visible only to `super_admin` under **Host VMs (Unassigned)**.

## 4. Verify TLS & Permissions in Stratos Cloud

Set in `.env` (prefer `PROXMOX_CA_BUNDLE` over `PROXMOX_TLS_SKIP_VERIFY=true` when running on or trusting the PVE cluster CA):

```env
PROXMOX_MODE=live
PROXMOX_URL=https://127.0.0.1:8006
PROXMOX_TOKEN_ID=cloudplatform@pve!api
PROXMOX_TOKEN_SECRET=<secret>
PROXMOX_CA_BUNDLE=/etc/pve/pve-root-ca.pem
PROXMOX_TLS_SKIP_VERIFY=false
PROXMOX_DEFAULT_STORAGE=fast-nvme
PROXMOX_BACKUP_STORAGE=hdd-ext4-5tb
PROXMOX_DEFAULT_BRIDGE=vmbr0
PROXMOX_DEFAULT_SUBNET=10.10.0.0/24
```

Open **Administration → Hypervisor Clusters → Audit Token ACL** to execute `GET /api2/json/access/permissions` live and confirm all **13/13** checks report `OK`.

## 5. Safe Token Cleanup (Shared ACL Lines)

> [!WARNING]
> Proxmox VE stores multiple subjects with the same role on a **single comma-separated line** in `/etc/pve/user.cfg` (for example: `acl:1:/pool/pool-prod-core:cloudplatform@pve,cloudplatform@pve!api,cloudplatform@pve!stratos-ct999:CloudPlatform:`), and `pveum user token remove` does not remove the token from those lines.
> Never run `grep -v` on `/etc/pve/user.cfg` or you will remove ACLs for `cloudplatform@pve` and other active tokens!

To remove a retired token cleanly, delete it with `pveum user token remove cloudplatform@pve <token>` and remove **only** `,cloudplatform@pve!<token>` from the comma-separated subject field of each `acl:` line (or re-run `sudo bash deploy/pve-bootstrap.sh --token-name api` to reconcile active token ACLs).
