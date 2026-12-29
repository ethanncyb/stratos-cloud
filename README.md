# Stratos Cloud

A **multi-tenant cloud console wrapper for Proxmox VE 8/9** inspired by **AWS, GCP, and Oracle Cloud** UX, styled with a SpaceX-inspired obsidian dark theme **plus a crisp Light Mode switcher**, featuring **Authentik OIDC SSO**, **Super Admin white-label branding**, an **embedded SQLite (WAL) database**, and **Proxmox-grade VM screen and lifecycle controls**.

**License:** [MIT](LICENSE)

---

## Key Features

- **Standard Cloud Console UX**: Project/Tenant switcher, Dashboard with dual Y-axis CPU/Network metrics, Virtual Machines inventory with search/filters/bulk power controls, Create Instance wizard with live quota checks, Images & ISOs, Snapshots & Backups, Virtual Networks (VPC/SDN), Firewall / Security Groups, SSH Keys, Hypervisor Clusters, Audit Logs, and `⌘K` Command Palette.
- **Full Proxmox VE VM Control Page**: Live VM screen preview on Summary, dual-mode **noVNC Screen** + interactive **Serial Terminal**, `Ctrl+Alt+Del` / key combos, Fullscreen, `vncproxy` ticket request, Start / Resume / Shutdown / Stop / Reboot / Reset / Pause / Clone / Migrate / Delete, Hardware & ISO mounting, Cloud-Init YAML editor, Snapshot create/rollback/delete, and `vzdump` Backup/Restore.
- **Super Admin Platform Settings**: Upload a custom brand logo (`PNG`, `JPEG`, `WebP`, `GIF` ≤ 1.5 MB) or paste an HTTPS URL, customize **Platform Title**, **Subtitle**, **Login Headline**, **Domain**, **Support Email**, **Session TTL**, and optional **Maintenance Banner** with live preview — persisted in SQLite.
- **Light / Dark Theme Switcher**: Available on both the login screen and top navigation bar, persisted in `localStorage`.
- **Hybrid Auth: Local Signup + Authentik SSO**: Supports self-service email/password registration (bcrypt cost 12, auto-provisioning an isolated starter project & VPC) alongside **Authentik OIDC Authorization Code + PKCE (`S256`)** SSO. Super Admins can toggle each method live in Platform Settings or via `.env`.
- **Tenant-Isolated WebSocket Console Relay**: `/api/v1/vms/{id}/vncws` enforces 5 security gates (valid signed session, CSWSH Origin check, tenant RBAC, single-use 45s ticket bound to user/session/VM, and live Proxmox pool verification) — browsers never see `PVEAPIToken` or raw Proxmox credentials.
- **AI Copilot Chatbot (`ethanncyb/proxmox-mcp-server` Submodule)**: Built-in **Stratos Copilot** slide-over drawer (`Copilot (MCP)` button) integrated with [`integrations/proxmox-mcp-server`](integrations/proxmox-mcp-server) (374 Proxmox MCP tools over Streamable HTTP with per-role tokens `read`/`operator`/`admin`). Works out-of-the-box via a zero-key NLP command router or optional OpenAI-compatible LLM (`CHAT_LLM_BASE_URL`), with strict tenant isolation, RBAC enforcement, audit logging, and confirmation cards for destructive actions.
- **Zero-Ops Proxmox Integration**: Uses Proxmox VE REST API v2 directly (no custom root host daemon required) plus an idempotent one-shot bootstrap script [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh).
- **Zero-Ops Database**: Pure-Go, CGO-free **SQLite (WAL mode)** by default (`data/platform.db`), plus a portable **PostgreSQL 16** schema and Docker Compose HA profile.
- **Security Hardened**: Same-origin CORS default (`ALLOWED_ORIGIN` allowlist), `HttpOnly` `SameSite=Lax` signed cookies, anti-SVG-XSS logo validation, security response headers (`nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`), HTTP timeouts, and graceful shutdown.

---

## Quick Start

### Docker Compose (Recommended)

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

- **Ready Today**: Complete multi-tenant UI, RBAC & quota enforcement, SQLite persistence (`users`, `platform_settings`, tenants, VMs, audit logs), Super Admin branding & auth toggles, Light/Dark themes, **self-service Signup + Local Login + Authentik OIDC PKCE/JWKS SSO**, **tenant-isolated WebSocket noVNC relay (`/api/v1/vms/{id}/vncws`)**, **live `ProxmoxClient` lifecycle wiring** (`CreateVM`, `CloneVM`, `MigrateVM`, `DeleteVM`, power actions, snapshot create/rollback/delete, `vzdump` backup, UPID task status, `EnsurePool`, `VerifyPoolContainsVM`), and **`deploy/pve-bootstrap.sh`** host onboarding script.
- **Planned Next (Scale / HA)**: Embed `@novnc/novnc` binary framebuffer canvas on top of the live WS relay, move sessions from memory to DB/Redis for multi-replica HA, wire remaining config endpoints (`UpdateHardware`, `UpdateCloudInit`, `UpdateVMNetwork`, SDN/firewall sync), add a runtime `pgx` PostgreSQL driver, and add route-level frontend code splitting. See [`AGENTS.md`](AGENTS.md#5-known-limitations--next-engineering-milestones) for details.

---

## Documentation

| Document | Audience | Purpose |
|---|---|---|
| **[SETUP.md](SETUP.md)** | Users / Operators | Step-by-step Docker, Proxmox VE, Authentik SSO, Nginx WebSocket & backup guide |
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
