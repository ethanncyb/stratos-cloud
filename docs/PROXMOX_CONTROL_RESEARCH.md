# Proxmox VE Control Architecture Research (PVE 8.x / 9.x)

This document answers a key production design question for **Stratos Cloud**:

> *Should we control Proxmox via its native REST API, an existing Go SDK, Terraform/Ansible, or build a custom host-side agent/extension installed on each Proxmox VE node?*

---

## Executive Recommendation

**Do NOT install a custom root daemon/extension on Proxmox VE hypervisor hosts.**
Use **Proxmox VE REST API v2 (`/api2/json`) directly over HTTPS (`:8006`)** with a **privilege-separated API token (`--privsep 1`)**, combined with:

1. **QEMU Guest Agent (`qemu-guest-agent`) inside guest VMs** (not on the host!) for IP reporting, filesystem freeze during backups, and clean ACPI shutdown.
2. **A one-shot, zero-daemon setup script** ([`deploy/pve-bootstrap.sh`](../deploy/pve-bootstrap.sh)) run once on the PVE node to create the least-privilege role, user, token, and tenant resource pools cleanly.
3. **Server-side WebSocket relay** (`/api/v1/vms/{id}/vncws`) that verifies session + tenant pool membership before dialing Proxmox's `vncwebsocket`.

---

## Detailed Comparison of Control Options

| Option | Host Modification | PVE 8/9 Compatibility | Multi-Tenant Security | Latency / Reliability | Verdict |
|---|---|---|---|---|---|
| **Direct Proxmox REST API v2** (Stratos `ProxmoxClient`) | **None** | **Excellent** — official versioned API | **Best** — `PVEAPIToken` + `--privsep 1` + `/pool/<tenant>` ACLs | Very low (<20ms local); zero SDK schema panics | **Recommended (Implemented)** |
| **`luthermonson/go-proxmox`** (Go SDK) | None | Good (active releases, occasional field rename breaks) | Good | Low | Strong alternative reference |
| **`Telmate/proxmox-api-go`** (Go SDK) | None | Risky on PVE 9 (e.g., type-conversion panics reported on 9.2) | Good | Medium | Avoid for new PVE 9 control planes |
| **Custom host-side daemon/extension on PVE** | **High** (root agent, systemd unit, open port) | **Fragile** — breaks on PVE upgrades & Debian dist-upgrades | **Weak** — expands root attack surface on every hypervisor | Extra hop & agent drift risk | **Not recommended** |
| **Terraform / OpenTofu runner** | None | Good for declarative IaC | Good | Slow (state locks, unsuitable for interactive start/stop/console/snapshots) | Great *complement* for tenant CI, not core API |
| **Ansible (`community.proxmox`)** | None | Good (including PVE 9 guest-agent module) | Good | Slow (playbook startup overhead) | Great for host provisioning & image builds |
| **Host CLI over SSH (`qm` / `pvesh`)** | SSH root key on host | Good | **Very weak** — hard to restrict per-pool safely | High overhead, brittle parsing | Avoid |

---

## When *Would* a Tiny Host Helper Make Sense?

Only **one** case justifies touching the Proxmox host: **one-time bootstrap & pool provisioning**, which does **not** need a resident daemon:
- [`deploy/pve-bootstrap.sh`](../deploy/pve-bootstrap.sh) runs once (or via Ansible) to create the `CloudPlatform` role, `cloudplatform@pve!api` token, and initial tenant pools, then exits cleanly leaving zero running processes or extra listening ports on the hypervisor.

---

## Proxmox VE 9+ Breaking Permission Note

Proxmox VE 9 replaced the broad `VM.Monitor` privilege with granular guest-agent privileges:
- `VM.GuestAgent.Audit` — read IP addresses, OS info, and guest health (included in Stratos `CloudPlatform` role).
- `VM.GuestAgent.FileRead` / `VM.GuestAgent.FileWrite` / `VM.GuestAgent.Unrestricted` — **intentionally excluded** by default so the portal token cannot run arbitrary commands inside tenant VMs.

---

## Complete Proxmox API v2 Endpoint Coverage in `backend/proxmox.go`

| Operation | Proxmox Endpoint | Method |
|---|---|---|
| Reachability / version | `/version` | `GET` |
| Token ACL audit | `/access/permissions` | `GET` |
| Next free VMID | `/cluster/nextid` | `GET` |
| Pool creation / membership verification | `/pools` & `/pools/{pool}` | `POST` / `GET` |
| List cluster guests | `/cluster/resources?type=vm` | `GET` |
| Node storage pools, content & volume delete | `/nodes/{node}/storage[/{storage}/content[/{volid}]]` | `GET` / `DELETE` |
| Node bridges & SDN zones/VNets | `/nodes/{node}/network`, `/cluster/sdn/zones`, `/cluster/sdn/vnets` | `GET` |
| Create VM | `/nodes/{node}/qemu` | `POST` |
| Clone VM | `/nodes/{node}/qemu/{vmid}/clone` | `POST` |
| Migrate VM | `/nodes/{node}/qemu/{vmid}/migrate` | `POST` |
| Delete VM | `/nodes/{node}/qemu/{vmid}` | `DELETE` |
| Update hardware / Cloud-Init / ISO / NIC | `/nodes/{node}/qemu/{vmid}/config` | `POST` |
| Resize disk | `/nodes/{node}/qemu/{vmid}/resize` | `PUT` |
| Regenerate Cloud-Init drive | `/nodes/{node}/qemu/{vmid}/cloudinit` | `PUT` |
| Send console key (`Ctrl+Alt+Del`, etc.) | `/nodes/{node}/qemu/{vmid}/sendkey` | `PUT` |
| VM RRD telemetry & guest-agent NICs | `/nodes/{node}/qemu/{vmid}/rrddata` & `agent/network-get-interfaces` | `GET` |
| Power actions (`start`/`shutdown`/`stop`/`reboot`/`reset`/`suspend`/`resume`) | `/nodes/{node}/qemu/{vmid}/status/{action}` | `POST` |
| Snapshots (list / create / rollback / delete) | `/nodes/{node}/qemu/{vmid}/snapshot[/{snap}/rollback]` | `GET` / `POST` / `DELETE` |
| Backups (`vzdump` / restore) | `/nodes/{node}/vzdump` & `/nodes/{node}/qemu` (`archive`) | `POST` |
| Console ticket + WebSocket | `/nodes/{node}/qemu/{vmid}/vncproxy` & `vncwebsocket` | `POST` / `WSS` |
| Node tasks, UPID status & log tail | `/nodes/{node}/tasks[/{upid}/status\|log]` | `GET` |
