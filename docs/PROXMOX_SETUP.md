# Proxmox VE Least-Privilege Setup

Stratos Cloud **never requires `root@pam` credentials**. Follow the principle of least privilege by creating a dedicated role, service user, privilege-separated API token (`--privsep 1`), and per-project resource pools on your Proxmox VE 8.x or 9.x cluster.

## 1. Create the CloudPlatform Role

Run on a Proxmox node:

```bash
pveum role add CloudPlatform -privs "\
  Sys.Audit Pool.Audit VM.Audit VM.Allocate VM.Clone VM.Config.CPU \
  VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Cloudinit \
  VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback \
  VM.Console VM.GuestAgent.Audit Datastore.AllocateSpace \
  Datastore.Audit SDN.Audit SDN.Use"
```

> **Note (PVE 9+):** Proxmox VE 9 replaced `VM.Monitor` with `VM.GuestAgent.Audit` for guest-agent reads.

## 2. Create Service User & Privilege-Separated Token

```bash
pveum user add cloudplatform@pve --comment "Stratos Cloud Multi-Tenant Wrapper"
pveum user token add cloudplatform@pve api --privsep 1
# Save the printed token secret into PROXMOX_TOKEN_SECRET in .env
```

## 3. Create Per-Project Resource Pools & Bind ACLs

Because `--privsep 1` computes the **intersection** of user and token ACLs, grant each ACL to **both** the user and the token:

```bash
pveum pool add pool-prod-core
pveum pool add pool-eng-platform
pveum pool add pool-analytics-stage

# Cluster read visibility
pveum acl modify / -user cloudplatform@pve -role PVEAuditor
pveum acl modify / -token cloudplatform@pve!api -role PVEAuditor

# Per-project pool write isolation
for POOL in pool-prod-core pool-eng-platform pool-analytics-stage; do
  pveum acl modify "/pool/${POOL}" -user cloudplatform@pve -role CloudPlatform
  pveum acl modify "/pool/${POOL}" -token cloudplatform@pve!api -role CloudPlatform
done
```

## 4. Verify in Stratos Cloud

Set in `.env`:

```env
PROXMOX_MODE=live
PROXMOX_URL=https://pve-usw.cloud.internal:8006
PROXMOX_TOKEN_ID=cloudplatform@pve!api
PROXMOX_TOKEN_SECRET=<secret>
```

Open **Administration → Hypervisor Clusters → Audit Token ACL** to execute `GET /api2/json/access/permissions` live and confirm every required privilege is green.
