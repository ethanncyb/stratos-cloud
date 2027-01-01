# Stratos Cloud

A **multi-tenant cloud console wrapper for Proxmox VE 8/9** inspired by **AWS, GCP, and Oracle Cloud** UX, styled with a SpaceX-inspired obsidian dark theme **plus a crisp Light Mode switcher**, featuring **Authentik OIDC SSO**, **Super Admin white-label branding**, an **embedded SQLite (WAL) database**, and **Proxmox-grade VM screen and lifecycle controls**.

**License:** [MIT](LICENSE)

---

## Key Features

- **Standard Cloud Console UX**: Project/Tenant switcher, Dashboard with dual Y-axis CPU/Network metrics, Virtual Machines inventory with search/filters/bulk power & **bulk delete** controls, Create Instance wizard with **bulk template cloning (1–10 VMs)**, **VLAN tagging**, and live quota checks, Images & ISOs (live PVE templates & ISOs), Snapshots & Backups, Virtual Networks (bridges & SDN), Firewall / Security Groups, SSH Keys, Hypervisor Clusters (with storage pools & 13-check ACL audit), Audit Logs, and `⌘K` Command Palette.
- **Full Proxmox VE VM Control Page**: Live VM screen preview, **embedded `@novnc/novnc` framebuffer** over server-side RFB VNCAuth handshake (`GET /api/v1/vms/{id}/vncws`), `Ctrl+Alt+Del` / `sendkey` combos, Fullscreen, Start / Resume / Shutdown / Stop / Reboot / Reset / Pause / Clone / Migrate / Delete, Hardware & ISO mounting & extra disk attach, Cloud-Init regeneration, **multi-NIC add/edit/remove & per-NIC VLAN tagging (`0`–`4094`)**, Snapshot create/rollback/delete, `vzdump` Backup/Restore/Delete, and live UPID task log viewer.
- **Live Proxmox VE 8/9 Sync**: In `PROXMOX_MODE=live`, [`backend/live_sync.go`](backend/live_sync.go) continuously syncs real clusters, nodes, storage pools, bridges, SDN VNets, QEMU templates, ISOs, VMs, snapshots, backups, RRD telemetry, guest-agent IPs, and UPID tasks without seeding mock infrastructure. Unassigned host VMs remain read-only under `Host VMs (Unassigned)` (visible only to `super_admin`).
- **First-Time Setup Wizard**: On a fresh install with no local `super_admin` account, Stratos Cloud automatically opens a guided **4-step setup wizard** (Admin Account → Platform Branding → Proxmox Environment Defaults → Auth Policy & Review). If skipped or missed, a prominent **Run First-Time Setup** button stays visible on the Login screen and in the topbar (when signed in via a demo account). Once completed, `/api/v1/setup/complete` locks permanently (`409 Conflict`).
- **Super Admin Platform Settings**: Upload a custom brand logo (`PNG`, `JPEG`, `WebP`, `GIF` ≤ 1.5 MB) or paste an HTTPS URL, customize **Platform Title**, **Subtitle**, **Login Headline**, **Domain**, **Support Email**, **Session TTL**, and optional **Maintenance Banner** with live preview — persisted in SQLite.
- **Light / Dark Theme Switcher**: Available on both the login screen and top navigation bar, persisted in `localStorage`.
- **Hybrid Auth: Local Signup + Authentik SSO**: Supports self-service email/password registration (bcrypt cost 12, auto-provisioning an isolated starter project, Proxmox resource pool, and starter VPC) alongside **Authentik OIDC Authorization Code + PKCE (`S256`)** SSO. Super Admins can toggle each method live in Platform Settings or via `.env`.
- **Tenant-Isolated WebSocket Console Relay**: `/api/v1/vms/{id}/vncws` enforces 5 security gates (valid signed session, CSWSH Origin check, tenant RBAC, single-use 45s ticket bound to user/session/VM, and live Proxmox pool verification) and performs Proxmox's DES VNCAuth handshake server-side — browsers never see `PVEAPIToken` or `PVEVNC` tickets.
- **AI Copilot Chatbot (`ethanncyb/proxmox-mcp-server` Submodule)**: Built-in **Stratos Copilot** slide-over drawer integrated with [`integrations/proxmox-mcp-server`](integrations/proxmox-mcp-server) (`161` read / `295` operator / `374` admin tools over Streamable HTTP with `DELETE /mcp` session cleanup and `PROXMOX_PROTECTED_VMIDS` guards). Returns live MCP responses with strict tenant isolation, RBAC enforcement, audit logging, and single-use confirmation cards for destructive actions.
- **Turnkey Proxmox Host & LXC Installers & Zero-Ops DB**: Install in an isolated unprivileged Debian 13 LXC container via [`deploy/lxc-stratos-cloud.sh`](deploy/lxc-stratos-cloud.sh), natively on any Proxmox VE 8/9 host via [`deploy/install-on-pve.sh`](deploy/install-on-pve.sh) (systemd services + verified TLS via `pve-root-ca.pem`), or via Docker Compose with embedded **SQLite (WAL mode)**.
- **Security Hardened**: Same-origin CORS default (`ALLOWED_ORIGIN` allowlist), `HttpOnly` `SameSite=Lax` signed cookies, anti-SVG-XSS logo validation, security response headers (`nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`), HTTP timeouts, and graceful shutdown.

---

## Quick Start

### Proxmox VE LXC One-Liner (Recommended — Community-Scripts Style)

Run directly on a Proxmox VE 8/9 host as `root` to create an isolated, unprivileged Debian 13 LXC container running Stratos Cloud + the internal Proxmox MCP Server with verified TLS:

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/ethanncyb/stratos-cloud/main/deploy/lxc-stratos-cloud.sh)"
```

Update anytime from inside the container (`update-stratos`) or from the Proxmox host:

```bash
bash deploy/lxc-stratos-cloud.sh --update <CTID>
```

### Bare-Metal Proxmox VE 8/9 Host (Turnkey Installer)

Run directly on a Proxmox VE node as root:

```bash
git clone --recurse-submodules https://github.com/ethanncyb/stratos-cloud.git
cd stratos-cloud
sudo bash deploy/install-on-pve.sh pool-prod-core pool-eng-platform pool-analytics-stage
# Open http://<pve-host-ip>:8080
```

This idempotently installs build runtimes if missing, creates least-privilege PVE roles and a `privsep=1` API token via [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh), protects existing non-template VMIDs in `PROXMOX_PROTECTED_VMIDS`, builds the Go API, React/noVNC frontend, and MCP Python venv, generates `.env` (`chmod 600`), and enables `stratos-cloud.service` and `proxmox-mcp-server.service`.

### Docker Compose

```bash
cp .env.example .env
# Generate a strong secret and paste into SESSION_SECRET in .env:
openssl rand -hex 32

docker compose up --build -d
# Open http://localhost:8080
```

### Local Development

```bash
# Terminal 1 — Go backend (simulation + SQLite WAL by default)
cd backend
go run .

# Terminal 2 — Vite + React frontend (proxies /api -> localhost:8080)
cd frontend
npm ci
npm run dev
# Open http://localhost:5173
```

Demo mode provides 4 one-click personas (`Super Admin`, `Project Admin`, `Operator`, `Viewer`) so you can test multi-tenant isolation and RBAC before connecting live Proxmox VE and Authentik.

---

## Status & Production Roadmap

- **Ready Today**: Complete multi-tenant UI, **guided First-Time Setup Wizard** (with skip & Login/topbar reminder button + `409` lockdown), RBAC & quota enforcement, SQLite persistence, Super Admin branding & auth toggles, Light/Dark themes, **Hybrid Signup + Local Login + Authentik OIDC PKCE/JWKS SSO**, **live Proxmox VE 8/9 sync** (`clusters`, `nodes`, `storage`, `templates`, `ISOs`, `bridges`, `SDN`, `VMs`, `snapshots`, `backups`, `RRD`, `guest-agent IPs`, `UPID task logs`), **bulk template cloning & bulk removal**, **multi-NIC add/edit/remove & per-NIC VLAN tagging (`0`–`4094`)**, configurable `PROXMOX_DEFAULT_SUBNET`, **live `@novnc/novnc` framebuffer over server-side RFB VNCAuth WebSocket relay**, **live 374-tool `proxmox-mcp-server` Copilot integration**, and hardened turnkey installers ([`deploy/lxc-stratos-cloud.sh`](deploy/lxc-stratos-cloud.sh), [`deploy/install-on-pve.sh`](deploy/install-on-pve.sh), & [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh)).
- **Planned Next (Scale / HA)**: Move sessions from memory to DB/Redis for multi-replica HA, wire live `CreateNetwork`/`CreateFirewallRule` to Proxmox SDN/firewall APIs, add a runtime `pgx` PostgreSQL driver, and add UI CRUD for editing/deleting tenants & cluster endpoints. See [`AGENTS.md`](AGENTS.md#5-known-limitations--next-engineering-milestones) for details.

---

## Documentation

| Document | Audience | Purpose |
|---|---|---|
| **[SETUP.md](SETUP.md)** | Users / Operators | Step-by-step LXC, bare-metal, Docker, Proxmox VE, Authentik SSO, Nginx WebSocket & backup guide |
| **[AGENTS.md](AGENTS.md)** | AI Agents & Maintainers | Architecture map, commands, security invariants, testing checklist & roadmap |
| **[docs/PROXMOX_CONTROL_RESEARCH.md](docs/PROXMOX_CONTROL_RESEARCH.md)** | Architects / Ops | Research comparing REST API v2, Go SDKs (`go-proxmox` vs `Telmate`), host agents, PVE 9 changes |
| **[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)** | Architects | Evaluation of existing GitHub Proxmox projects & design decisions |
| **[docs/DATABASE.md](docs/DATABASE.md)** | Operators / DBAs | SQLite vs PostgreSQL 16 comparison & ER diagram |
| **[docs/PROXMOX_SETUP.md](docs/PROXMOX_SETUP.md)** | Sysadmins | Least-privilege `pveum` role, `privsep=1` token & pool ACLs (+ `deploy/pve-bootstrap.sh`) |
| **[docs/AUTHENTICATION.md](docs/AUTHENTICATION.md)** | Sysadmins | Authentik OIDC Provider, RSA signing key & group mapping guide |

---

## Tests

```bash
cd backend && go vet ./... && go test -v ./...
cd frontend && npx tsc --noEmit && npm run build
```

---

## License

Released under the [MIT License](LICENSE).
