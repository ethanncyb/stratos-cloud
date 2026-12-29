# Stratos Cloud — Complete Setup & Deployment Guide

This guide covers deploying **Stratos Cloud** (a multi-tenant AWS/GCP/OCI-style wrapper for **Proxmox VE 8/9** with **Authentik OIDC SSO** and **SQLite / PostgreSQL** storage) from zero to production.

---

## 1. Prerequisites

- **Docker Engine 24+** and **Docker Compose v2** (or Go 1.26+ & Node.js 22+ for local dev)
- **Proxmox VE 8.x or 9.x** cluster reachable over HTTPS (`:8006`)
- **Authentik** instance (optional for demo/sandbox mode; required for production SSO)
- Reverse proxy (Caddy, Nginx, or Traefik) terminating TLS with WebSocket upgrade support for noVNC consoles

---

## 2. Quick Start with Docker Compose (Recommended)

```bash
# 1. Copy environment template
cp .env.example .env

# 2. Generate a strong session secret
openssl rand -hex 32
# Paste into SESSION_SECRET in .env

# 3. Build and launch (uses embedded SQLite WAL database automatically)
docker compose up --build -d

# 4. Check health endpoint
curl http://localhost:8080/api/v1/health
```

Open `http://localhost:8080`. All data (including **Super Admin branding, uploaded logo, projects, quotas, VMs, snapshots, backups, and audit logs**) is persisted in the Docker volume `stratos_data` (`/app/data/platform.db`).

---

## 3. Configure Proxmox VE (Least-Privilege Wrapper)

Stratos Cloud **never uses `root@pam`** and requires **no custom daemon** on your Proxmox hosts (see [`docs/PROXMOX_CONTROL_RESEARCH.md`](docs/PROXMOX_CONTROL_RESEARCH.md)). You can either run the idempotent one-shot bootstrap script [`deploy/pve-bootstrap.sh`](deploy/pve-bootstrap.sh) on one Proxmox node:

```bash
scp deploy/pve-bootstrap.sh root@pve-node-01:/tmp/
ssh root@pve-node-01 "bash /tmp/pve-bootstrap.sh pool-prod-core pool-eng-platform pool-analytics-stage"
```

Or run the equivalent `pveum` commands manually:

```bash
# Create least-privilege role (PVE 9 replaces VM.Monitor with VM.GuestAgent.Audit)
pveum role add CloudPlatform -privs "\
  Sys.Audit Pool.Audit VM.Audit VM.Allocate VM.Clone VM.Config.CPU \
  VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Cloudinit \
  VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback \
  VM.Console VM.GuestAgent.Audit Datastore.AllocateSpace \
  Datastore.Audit SDN.Audit SDN.Use"

# Create service user and privilege-separated token
pveum user add cloudplatform@pve --comment "Stratos Cloud Multi-Tenant Wrapper"
pveum user token add cloudplatform@pve api --privsep 1
# Copy the returned secret into PROXMOX_TOKEN_SECRET in .env

# Create one Proxmox Resource Pool per project (tenant)
pveum pool add pool-prod-core
pveum pool add pool-eng-platform
pveum pool add pool-analytics-stage

# Grant read visibility at cluster root to BOTH user and token (privsep=1 intersection)
pveum acl modify / -user cloudplatform@pve -role PVEAuditor
pveum acl modify / -token cloudplatform@pve!api -role PVEAuditor

# Grant full VM management ONLY inside each tenant pool
for POOL in pool-prod-core pool-eng-platform pool-analytics-stage; do
  pveum acl modify "/pool/${POOL}" -user cloudplatform@pve -role CloudPlatform
  pveum acl modify "/pool/${POOL}" -token cloudplatform@pve!api -role CloudPlatform
done
```

Update `.env`:
```env
PROXMOX_MODE=live
PROXMOX_URL=https://pve-usw.your-domain:8006
PROXMOX_TOKEN_ID=cloudplatform@pve!api
PROXMOX_TOKEN_SECRET=<your-token-secret>
```

---

## 4. Connect Authentik OIDC SSO

1. In **Authentik Admin → Applications → Providers**, create an **OAuth2/OpenID Provider**:
   - Client Type: `Confidential`
   - Client ID: `stratos-cloud-console`
   - Redirect URI (strict): `https://cloud.your-domain/api/v1/auth/oidc/callback`
   - Signing Key: **RSA** (recommended for full compatibility with Proxmox VE and OIDC clients)
   - Scopes: `openid`, `profile`, `email`, and `groups`
2. Create an **Application** named `Stratos Cloud` (slug `stratos-cloud`) linked to that provider.
3. Create Authentik **Groups** matching your projects:
   - `cloud-superadmins` → Global Super Admin (all projects + Platform Settings + Cluster ACLs)
   - `cloud-prod-admins` → Project Admin on `pool-prod-core`
   - `cloud-eng-ops` → Operator on `pool-eng-platform`
   - `cloud-analytics-viewers` → Read-only Viewer on `pool-analytics-stage`
4. Update `.env` and restart:
```env
AUTH_MODE=oidc
AUTH_ALLOW_DEMO_FALLBACK=false
COOKIE_SECURE=true
AUTHENTIK_ISSUER_URL=https://sso.your-domain/application/o/stratos-cloud
AUTHENTIK_CLIENT_ID=stratos-cloud-console
AUTHENTIK_CLIENT_SECRET=<your-client-secret>
AUTHENTIK_REDIRECT_URI=https://cloud.your-domain/api/v1/auth/oidc/callback
AUTHENTIK_GROUPS_CLAIM=groups
AUTHENTIK_SUPERADMIN_GROUP=cloud-superadmins
```

> Tip: You can also copy a ready-to-import **Authentik Blueprint YAML** directly inside the console under **Administration → Identity Provider (SSO)**.
>
> **Hybrid Mode (Local Signup + Authentik SSO)**: Set `AUTH_ALLOW_LOCAL_LOGIN=true` and `AUTH_ALLOW_SIGNUP=true` in `.env` (default) to let users register with email/password (bcrypt cost 12) alongside Authentik SSO. Each self-service signup automatically creates an isolated starter project & VPC. Set them to `false` (or toggle them live in **Platform Settings**) to enforce Authentik SSO only.

---

## 5. Customize Logo, Title & Auth Options (Super Admin)

1. Sign in as a **Super Admin** (`cloud-superadmins`).
2. Navigate to **Administration → Platform Settings**.
3. Upload your custom logo (`PNG`, `JPEG`, `WebP`, or `GIF` up to 1.5 MB — SVG data URLs are blocked for XSS safety) or paste an HTTPS URL, set your **Platform Title**, **Subtitle**, **Login Headline**, **Support Email**, **Session TTL**, **Authentication & Registration Options**, and optional **Maintenance Banner**.
4. Click **Save Platform Settings** — updates apply instantly to the topbar, browser tab title, and login screen and persist in the database.

---

## 6. Reverse Proxy (Nginx Example with WebSocket Console Relay)

The tenant-isolated noVNC WebSocket relay lives at `/api/v1/vms/{id}/vncws`. It validates session cookies, Origin header (CSWSH guard), tenant RBAC, a single-use 45-second ticket, and live Proxmox pool membership — browsers never receive raw Proxmox API tokens. Ensure your reverse proxy forwards WebSocket upgrades:

```nginx
server {
    listen 443 ssl http2;
    server_name cloud.your-domain;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}
```

---

## 7. Database Backup & Restore

- **SQLite (default)**:
  ```bash
  # Safe online backup using SQLite WAL checkpoint
  docker compose exec stratos-cloud sh -c "cp /app/data/platform.db /app/data/backup-$(date +%F).db"
  ```
- **PostgreSQL HA Profile**:
  See [docs/DATABASE.md](docs/DATABASE.md) for scaling guidance and `docker compose --profile postgres up -d`.

---

## 8. Enable AI Copilot with `proxmox-mcp-server` (Optional Live MCP Mode)

Stratos Cloud includes [`ethanncyb/proxmox-mcp-server`](https://github.com/ethanncyb/proxmox-mcp-server) as a git submodule at `integrations/proxmox-mcp-server` (clone with `git clone --recurse-submodules`, or run `git submodule update --init --recursive`).

Out of the box, **Stratos Copilot** works with **zero external services or API keys** using its built-in tenant-scoped NLP command router. To connect the live 374-tool MCP Streamable HTTP server:

```bash
# 1. Generate 3 distinct per-role tokens (>= 16 chars each) in .env
MCP_AUTH_TOKEN_READ=$(openssl rand -hex 24)
MCP_AUTH_TOKEN_OPERATOR=$(openssl rand -hex 24)
MCP_AUTH_TOKEN_ADMIN=$(openssl rand -hex 24)
MCP_SERVER_URL=http://proxmox-mcp-server:8811/mcp

# 2. Start the optional internal MCP container (never exposed publicly)
docker compose --profile mcp up --build -d
```

Optional: set `CHAT_LLM_BASE_URL`, `CHAT_LLM_API_KEY`, and `CHAT_LLM_MODEL` to plug in any OpenAI-compatible LLM (OpenAI, OpenRouter, Ollama, vLLM, LiteLLM) for freeform natural-language intent routing. All LLM-chosen intents still pass through Stratos Cloud's strict tenant isolation, RBAC, and destructive-action confirmation gates.
