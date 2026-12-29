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
│   ├── chatbot.go         # Multi-tenant MCP Streamable HTTP client, NLP/LLM intent router, confirmation store
│   ├── chatbot_test.go    # Tests: chat RBAC, cross-tenant denial, single-use confirm tokens, mock MCP HTTP/SSE
│   ├── config.go          # Env-driven config loader (defaults: demo auth, local signup on, mock Proxmox, SQLite, MCP on)
│   ├── console_relay.go   # 5-gate tenant-isolated WebSocket noVNC relay (/api/v1/vms/{id}/vncws) + single-use tickets
│   ├── main.go            # HTTP router, security/CORS middleware, hybrid auth, RBAC, quotas, live Proxmox wiring
│   ├── models.go          # Shared domain structs (Settings, LocalUser, Tenant, Cluster, VM, VPC, Audit, Task)
│   ├── proxmox.go         # Proxmox VE REST API v2 client (pool verify, CRUD, snapshot, vzdump, WS dialer)
│   ├── store.go           # SQLite WAL schema + migrations, atomic saveLocked(), telemetry ticker, seed data
│   ├── security_test.go   # Tests: JWT claims, SVG XSS, CORS, RBAC, SQLite, signup/login toggles, WS relay isolation
│   ├── go.mod / go.sum    # Module: github.com/ethanncyb/stratos-cloud/backend (Go 1.26)
├── db/
│   └── schema.sql         # Reference SQL schema compatible with SQLite WAL and PostgreSQL 16+
├── deploy/
│   └── pve-bootstrap.sh   # Idempotent one-shot Proxmox VE host bootstrap (zero resident daemon)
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
│   │   ├── favicon.svg           # Brand geometric icon
│   │   └── orbital-horizon.jpg   # Login hero background image
│   ├── src/
│   │   ├── api.ts                # Typed REST client (credentials: include, X-Tenant-Id header)
│   │   ├── types.ts              # Frontend TS domain interfaces (keep in sync with backend/models.go)
│   │   ├── main.tsx              # Entry point wrapped in ErrorBoundary
│   │   ├── App.tsx               # Shell, topbar, tenant switcher, theme toggle, polling race guard, Cmd+K, Tasks drawer
│   │   ├── styles/
│   │   │   ├── tokens.css        # Complete Dark ([data-theme='dark']) and Light ([data-theme='light']) CSS variables
│   │   │   └── app.css           # Layout, tables, VM screen framebuffer, responsive rules
│   │   └── components/
│   │       ├── ErrorBoundary.tsx     # Crash recovery boundary
│   │       ├── Icons.tsx             # BrandLogo (custom URL/data URL or geometric SVG) + StatusBadge
│   │       ├── LoginView.tsx         # Authentik SSO button + demo personas + theme toggle
│   │       ├── OverviewView.tsx      # Project dashboard, quotas, dual Y-axis Recharts RRD graph
│   │       ├── InstancesView.tsx     # Searchable/filterable VM table + bulk actions
│   │       ├── LaunchWizardView.tsx  # Create VM wizard with live quota validation
│   │       ├── VMDetailView.tsx      # Full PVE control page (screen preview, noVNC/serial, Ctrl+Alt+Del, clone, migrate, hardware, Cloud-Init, snapshots, backups, network, metrics, UPID tasks)
│   │       ├── NetworkViews.tsx      # Images, Snapshots, VPC Networks, Firewall Rules, SSH Keys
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
- ✅ **Proxmox control research & zero-daemon host bootstrap**: [`docs/PROXMOX_CONTROL_RESEARCH.md`](docs/PROXMOX_CONTROL_RESEARCH.md) and [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh).
- ✅ **Live Proxmox lifecycle wiring**: `CreateVM`, `CloneVM`, `MigrateVM`, `DeleteVM`, `VMPowerAction`, `CreateSnapshot`, `RollbackSnapshot`, `DeleteSnapshot`, `CreateBackup`, `GetTaskStatus`, `EnsurePool`, and `VerifyPoolContainsVM` defense-in-depth guards.
- ✅ **Tenant-isolated WebSocket console relay**: `/api/v1/vms/{id}/vncws` with 5-gate verification (session, CSWSH origin, tenant RBAC, single-use 45s ticket, live pool membership check).
- ✅ **Hybrid Authentication**: Self-service Signup + Local Login (bcrypt cost 12 in SQLite `users` table) + Authentik OIDC SSO, with Super Admin live toggles in Platform Settings.

Remaining HA/scale milestones:
1. **In-Memory Session Store**: `AuthManager.sessions` is held in process memory (restarting the API logs out active users). For multi-replica HA, persist sessions in SQLite/PostgreSQL or Redis.
2. **Remaining Live Proxmox Config Calls**: Wire `RestoreBackup`, `UpdateHardware`, `UpdateCloudInit`, `UpdateVMNetwork`, `CreateNetwork`, and `CreateFirewallRule` to `ProxmoxClient` calls, and add UI polling of `GET /api/v1/tasks/{node}/{upid}`.
3. **Embedded `@novnc/novnc` Canvas**: Attach `@novnc/novnc` directly to the binary WebSocket stream at `/api/v1/vms/{id}/vncws` when `PROXMOX_MODE=live`.
4. **PostgreSQL Runtime Driver**: SQLite WAL is active today. `db/schema.sql` and the Docker Compose `postgres` profile are ready; add a `pgx` `Store` backend selected by `DB_DRIVER=postgres` for horizontal scaling.
5. **Incremental SQLite Writes**: `Store.saveLocked()` currently replaces state tables inside a single atomic SQLite transaction (simple and fast for ≤ ~1,000 VMs). Convert hot paths (e.g. `audit_logs`, `tasks`, `vms`) to targeted `INSERT`/`UPDATE`/`DELETE` statements at higher scale.
6. **Frontend Bundle Splitting**: Vite warns the main chunk is ~800 kB (mainly Recharts). Introduce route-level `React.lazy()` code-splitting and manual chunking in `vite.config.ts`.
7. **Live Cluster & Tenant CRUD**: Add UI/API endpoints for editing/deleting tenants, inviting/removing members, editing/deleting firewall rules & SSH keys, and registering multiple live Proxmox cluster endpoints from the UI (encrypted token storage).

---

## 6. Testing Checklist Before Any PR/Push

- `cd backend && go vet ./... && go test -v ./... && go build -o ../stratos-api .`
- `cd frontend && npx tsc --noEmit && npm run build`
- Smoke-test both **Dark** and **Light** themes, login screen (`0` console errors), project switching, VM console/screen tab, and Super Admin Settings persistence.
- Confirm `.env`, `data/`, `*.db*`, `node_modules/`, `dist/`, and compiled binaries are NOT staged in git.
