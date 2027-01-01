# AGENTS.md — Maintainer & AI Agent Handoff Guide

This file is the single source of truth for any AI coding agent or engineer taking over **Stratos Cloud** (`ethanncyb/stratos-cloud`).

---

## 1. Project Overview

**Stratos Cloud** is a multi-tenant, AWS/GCP/Oracle Cloud–style web wrapper for **Proxmox VE 8/9** with **Authentik OIDC SSO**, **Super Admin white-label branding**, **Light / Dark themes**, and **Proxmox-grade VM screen and lifecycle controls**.

- **License**: MIT ([`LICENSE`](LICENSE))
- **Backend**: Go 1.26 (`backend/`), standard library `net/http` + CGO-free SQLite (`modernc.org/sqlite`) in WAL mode
- **Frontend**: React 19 + TypeScript + Vite 6 (`frontend/`), Vanilla CSS design tokens (`Space Grotesk` + `Inter` + `JetBrains Mono`), `lucide-react`, `recharts`
- **Database**: Embedded SQLite (`data/platform.db`) by default; portable schema for PostgreSQL 16 HA in [`db/schema.sql`](db/schema.sql)
- **Deployment**: Multi-stage [`Dockerfile`](Dockerfile) (non-root Alpine 3.21 + healthcheck) and [`docker-compose.yml`](docker-compose.yml)

---

## 2. Repository Map

```text
.
├── backend/
│   ├── auth.go            # Authentik OIDC (PKCE S256), JWKS RS256/ES256 verification, bcrypt hashing, signed cookies
│   ├── chatbot.go         # Multi-tenant MCP Streamable HTTP client (with DELETE /mcp cleanup), live result parsing, confirm store
│   ├── chatbot_test.go    # Tests: chat RBAC, cross-tenant denial, single-use confirm tokens, mock MCP HTTP/SSE
│   ├── config.go          # Env-driven config loader (CA bundle, default/backup storage, bridge, default subnet, auth, MCP)
│   ├── console_relay.go   # 5-gate tenant-isolated WS noVNC relay + server-side RFB VNCAuth DES handshake
│   ├── live_sync.go       # Live Proxmox VE 8/9 cluster/node/storage/template/ISO/bridge/VM/snapshot/backup/RRD/task sync
│   ├── main.go            # HTTP router, security/CORS middleware, hybrid auth, RBAC, quotas, live Proxmox wiring
│   ├── models.go          # Shared domain structs (Settings, LocalUser, Tenant, Cluster, VM, VPC, Audit, Task)
│   ├── proxmox.go         # Proxmox VE REST API v2 client (CA bundle TLS, full CRUD, snapshots, vzdump/restore, resize, sendkey, task logs)
│   ├── setup.go           # First-Time Setup Wizard API (/api/v1/setup/status, /complete with 409 lock, non-secret env persistence)
│   ├── setup_test.go      # Tests: setup status secret-redaction, validation, completion, 409 lockdown, admin login, env reload
│   ├── store.go           # SQLite WAL schema + migrations, atomic saveLocked(), telemetry ticker, mock/live seed data
│   ├── vm_ops.go          # Bulk create/delete VMs + multi-NIC add/remove & per-NIC VLAN tagging
│   ├── vm_ops_test.go     # Tests: bulk create, multi-NIC/VLAN add/update/delete, invalid VLAN, bulk delete & cross-tenant block
│   ├── security_test.go   # Tests: JWT claims, SVG XSS, CORS, RBAC, SQLite, signup/login toggles, WS relay isolation
│   ├── go.mod / go.sum    # Module: github.com/ethanncyb/stratos-cloud/backend (Go 1.26)
├── db/
│   └── schema.sql         # Reference SQL schema compatible with SQLite WAL and PostgreSQL 16+
├── deploy/
│   ├── install-on-pve.sh      # Idempotent turnkey bare-metal Proxmox VE 8/9 installer (systemd + live MCP + verified TLS)
│   ├── lxc-stratos-cloud.sh   # Community-scripts-style unprivileged Debian 13 LXC installer & updater (update-stratos)
│   └── pve-bootstrap.sh       # Idempotent one-shot Proxmox VE least-privilege roles/token/pools bootstrap
├── integrations/
│   └── proxmox-mcp-server/ # Git submodule: ethanncyb/proxmox-mcp-server (374-tool Proxmox MCP server)
├── docs/
│   ├── ARCHITECTURE.md            # Open-source Proxmox comparison & architectural decisions
│   ├── AUTHENTICATION.md          # Authentik OIDC provider/groups/blueprint setup
│   ├── DATABASE.md                # SQLite vs PostgreSQL tradeoffs & ER diagram
│   ├── PROXMOX_CONTROL_RESEARCH.md # Evaluation of PVE API v2 vs Go SDKs vs host agents & PVE 9 notes
│   └── PROXMOX_SETUP.md           # Least-privilege pveum role, privsep=1 token, per-project pool ACLs
├── frontend/
│   ├── public/
│   │   ├── favicon.svg                # Symmetrical Stratos twin-chevron orbital SVG favicon
│   │   ├── stratos-icon.jpg           # 512px app / Apple touch icon
│   │   ├── orbital-horizon.jpg        # Login hero Earth horizon & orbital trajectory backdrop
│   │   ├── dashboard-banner-dark.jpg  # Dark-mode Dashboard hero banner
│   │   ├── dashboard-banner-light.jpg # Light-mode Dashboard hero banner
│   │   └── cluster-banner.jpg         # Hypervisor Clusters architectural rack banner
│   ├── src/
│   │   ├── api.ts                # Typed REST client (credentials: include, X-Tenant-Id header)
│   │   ├── types.ts              # Frontend TS domain interfaces (keep in sync with backend/models.go)
│   │   ├── main.tsx              # Entry point wrapped in ErrorBoundary
│   │   ├── novnc.d.ts            # TypeScript declarations for @novnc/novnc
│   │   ├── App.tsx               # Shell, topbar, tenant switcher, theme toggle, polling race guard, Cmd+K, Tasks drawer
│   │   ├── styles/
│   │   │   ├── tokens.css        # Complete Dark ([data-theme='dark']) and Light ([data-theme='light']) CSS variables
│   │   │   └── app.css           # Layout, tables, VM screen framebuffer, responsive rules
│   │   └── components/
│   │       ├── ErrorBoundary.tsx     # Crash recovery boundary
│   │       ├── Icons.tsx             # BrandLogo (custom URL/data URL or geometric SVG) + StatusBadge
│   │       ├── LoginView.tsx         # Authentik SSO, local login/signup, demo personas, First-Time Setup banner & theme toggle
│   │       ├── SetupWizardView.tsx   # Guided 4-step First-Time Setup Wizard (admin, branding, PVE env defaults, auth & review)
│   │       ├── OverviewView.tsx      # Project dashboard, quotas, dual Y-axis Recharts RRD graph
│   │       ├── InstancesView.tsx     # Searchable/filterable VM table + bulk actions
│   │       ├── LaunchWizardView.tsx  # Create VM wizard with live quota validation
│   │       ├── VMDetailView.tsx      # Full PVE control page (screen preview, noVNC/serial, Ctrl+Alt+Del, clone, migrate, hardware, Cloud-Init, snapshots, backups, network, metrics, UPID tasks)
│   │       ├── NetworkViews.tsx      # Images, Snapshots, VPC Networks, Firewall Rules, SSH Keys
│   │       ├── NoVNCViewer.tsx       # Embedded @novnc/novnc RFB framebuffer client
│   │       ├── PlatformViews.tsx     # Projects & Quotas, Identity Provider (SSO), Hypervisor Clusters, Audit Logs
│   │       ├── ChatBotPanel.tsx      # Stratos Copilot slide-over drawer (MCP tool pills, confirm cards, NLP/LLM)
│   │       └── SettingsView.tsx      # Super Admin logo upload (raster-only) & branding editor + live preview
│   ├── index.html
│   ├── package.json
│   └── vite.config.ts     # Dev proxy /api -> http://127.0.0.1:8080
├── .env.example
├── docker-compose.yml     # SQLite default + optional --profile postgres HA service
├── Dockerfile             # Multi-stage Node 22 + Go 1.26 + Alpine 3.21
├── LICENSE                # MIT
├── README.md              # User-facing overview & quickstart
└── SETUP.md               # End-to-end production setup guide
```

---

## 3. Essential Commands

### Backend
```bash
cd backend
go vet ./...
go test -v ./...
go build -o ../stratos-api .
```

### Frontend
```bash
cd frontend
npm ci
npx tsc --noEmit
npm run build
```

### Run Unified Server Locally (Dev/Simulation)
```bash
PORT=8080 \
STATIC_DIR=./frontend/dist \
DATABASE_URL=./data/platform.db \
./stratos-api
```
Then open `http://localhost:8080`. Health check: `GET /api/v1/health`.

### Run via Docker Compose
```bash
cp .env.example .env
docker compose up --build -d
# Optional PostgreSQL 16 container:
docker compose --profile postgres up -d
```

---

## 4. Non-Negotiable Security & Design Invariants

Preserve these invariants on every future change:

1. **Multi-Tenant Pool Isolation**: Every mutating or read handler operating on a VM/network/resource MUST check `s.canAccessTenant(sess, resource.TenantID)` plus role permission (`canWrite`, `canAdminTenant`, or `sess.Role == "super_admin"`).
2. **Quota Enforcement**: Any operation that adds or expands compute/storage/network resources (`handleCreateVM`, `handleCloneVM`, `handleUpdateHardware`, `handleCreateNetwork`) MUST call `checkQuotaLocked` or check VPC quota before persisting.
3. **OIDC Validation (`backend/auth.go`)**: `VerifyIDToken` MUST require and validate `exp`, `iss`, `aud` (matching `AUTHENTIK_CLIENT_ID`), `sub`, and `nonce`, with RS256/ES256 signature verification and JWKS key-rotation retry.
4. **No Stored XSS in Branding**: `isSafeLogoURL` MUST continue rejecting `data:image/svg+xml` and `javascript:` URLs. Only raster uploads (`png`, `jpeg`, `webp`, `gif` ≤ 1.5 MB) and `http(s)` / single-slash relative URLs are allowed.
5. **Strict CORS & Signed Cookies**: Never reflect arbitrary `Origin` headers with `Access-Control-Allow-Credentials: true`. Never accept unsigned Bearer tokens. Keep `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, and `Referrer-Policy: strict-origin-when-cross-origin`.
6. **Least-Privilege Proxmox**: Never require `root@pam`. Keep `privsep=1` token intersection documentation and ACL auditing accurate for Proxmox VE 8/9 (`VM.GuestAgent.Audit` on PVE 9+).
7. **Dual Theme Support**: Never introduce hardcoded `#fff`/`#000` text/background colors outside explicitly dark-surface widgets (VM framebuffer console, code blocks, dark preview boxes). Use CSS custom properties from `frontend/src/styles/tokens.css`.
8. **Zero Unhandled Rejections**: Wrap every frontend API mutation in `try/catch` (use `runAction` in `VMDetailView.tsx`) and surface failures via toasts or inline messages.
9. **Sync Models**: Whenever changing structs in `backend/models.go`, update `frontend/src/types.ts` and `db/schema.sql` (+ `sqliteSchema` in `backend/store.go`) together.
10. **Avoid Initial 401 Console Errors**: Keep `GET /api/v1/health` returning `authenticated: bool` so `App.tsx` skips calling `/api/v1/bootstrap` when logged out.

---

## 5. Known Limitations & Next Engineering Milestones

Completed in this cycle:
- ✅ **Proxmox control research & turnkey installers**: [`docs/PROXMOX_CONTROL_RESEARCH.md`](docs/PROXMOX_CONTROL_RESEARCH.md), [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh) (5 least-privilege roles including `SDN.Use`, `VM.Backup`, `CloudTemplateUser`), [`deploy/install-on-pve.sh`](deploy/install-on-pve.sh), and [`deploy/lxc-stratos-cloud.sh`](deploy/lxc-stratos-cloud.sh) (unprivileged Debian 13 LXC installer + `update-stratos`).
- ✅ **Live Proxmox VE 8/9 sync & full lifecycle wiring**: `live_sync.go` (zero mock data in live mode), configurable `PROXMOX_DEFAULT_SUBNET` (accepts CIDR, host IP, or `/24` prefix), `CreateVM` (template clone + async post-clone config/resize/start), `CloneVM`, `MigrateVM`, `DeleteVM`, `BulkCreateVMs`, `BulkDeleteVMs`, `AddVMNIC`/`DeleteVMNIC`/per-NIC VLAN tagging (`0`–`4094`), `UpdateHardware` (CPU/RAM/ISO/extra disk/notes), `UpdateCloudInit`, `SendConsoleKey`, `CreateSnapshot`/`RollbackSnapshot`/`DeleteSnapshot`, `CreateBackup`/`RestoreBackup`/`DeleteBackup`, `GetTaskStatus`/`GetTaskLog`, and 13-check `AuditTokenPermissions`.
- ✅ **Embedded `@novnc/novnc` + server-side RFB VNCAuth**: `/api/v1/vms/{id}/vncws` with 5-gate verification and server-side DES VNCAuth handshake so browsers never see `PVEAPIToken` or `PVEVNC` tickets.
- ✅ **Live `proxmox-mcp-server` integration**: `DELETE /mcp` session cleanup, real live JSON result parsing, `PROXMOX_PROTECTED_VMIDS`, and per-role verification (`161` read / `295` operator / `374` admin tools).
- ✅ **Frontend code-splitting**: Split into `index`, `novnc`, and `recharts` chunks in `vite.config.ts`.
- ✅ **Hybrid Authentication & First-Time Setup Wizard**: Self-service Signup (auto-creating isolated Proxmox pool + starter VPC) + Local Login (bcrypt cost 12) + Authentik OIDC SSO + guided 4-step First-Time Setup Wizard (`setup.go`, `SetupWizardView.tsx`, Login/topbar reminder button when skipped, `409` lockdown once created).
- ✅ **Hardened deploy scripts**: [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh) (`--token-name`, `--secret-file`, `jq -e` JSON checks), [`deploy/install-on-pve.sh`](deploy/install-on-pve.sh), and [`deploy/lxc-stratos-cloud.sh`](deploy/lxc-stratos-cloud.sh) (pre-clone `git`/`ca-certificates`, atomic binary rebuilds, `umask 077` `.env`, `--vm-storage`/`--backup-storage`/`--subnet`/`--pve-ip`, `update-stratos` non-git guard & health retry loop).

Remaining HA/scale milestones:
1. **In-Memory Session Store**: `AuthManager.sessions` is held in process memory (restarting the API logs out active users). For multi-replica HA, persist sessions in SQLite/PostgreSQL or Redis.
2. **Live SDN / Firewall Write APIs**: Wire `CreateNetwork` and `CreateFirewallRule` to Proxmox SDN/firewall APIs.
3. **PostgreSQL Runtime Driver**: SQLite WAL is active today. `db/schema.sql` and the Docker Compose `postgres` profile are ready; add a `pgx` `Store` backend selected by `DB_DRIVER=postgres` for horizontal scaling.
4. **Incremental SQLite Writes**: `Store.saveLocked()` currently replaces state tables inside a single atomic SQLite transaction (simple and fast for ≤ ~1,000 VMs). Convert hot paths (e.g. `audit_logs`, `tasks`, `vms`) to targeted `INSERT`/`UPDATE`/`DELETE` statements at higher scale.
5. **Live Cluster & Tenant CRUD**: Add UI/API endpoints for editing/deleting tenants, inviting/removing members, editing/deleting firewall rules & SSH keys, and registering multiple live Proxmox cluster endpoints from the UI (encrypted token storage).

---

## 6. Testing Checklist Before Any PR/Push

- `cd backend && go vet ./... && go test -v ./... && go build -o ../stratos-api .`
- `cd frontend && npx tsc --noEmit && npm run build`
- Smoke-test both **Dark** and **Light** themes, login screen (`0` console errors), project switching, VM console/screen tab, and Super Admin Settings persistence.
- Confirm `.env`, `data/`, `*.db*`, `node_modules/`, `dist/`, and compiled binaries are NOT staged in git.
