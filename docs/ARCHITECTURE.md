# Stratos Cloud Architecture & Open-Source Evaluation

## Existing GitHub Projects Evaluated (December 2026)

| Project | Stars | License | Stack | Strengths | Why Stratos Cloud Was Built Separately |
|---|---:|---|---|---|---|
| [`mutex-solutions/proxcloud`](https://github.com/mutex-solutions/proxcloud) | 503 | Apache-2.0 | Go + React 19 + Keycloak | Rich self-service cloud, K8s, DBaaS, billing, least-privilege PVE ACL docs | Heavy billing/Stripe/Airwallex/gVisor footprint and Keycloak-first defaults; Stratos Cloud borrows its `privsep=1` pool-scoping security design in a lean Authentik-native package |
| [`adminsyspro/proxcenter-ui`](https://github.com/adminsyspro/proxcenter-ui) | 1,856 | AGPL-3.0 | TypeScript + Orchestrator + PostgreSQL | Very polished vCenter alternative, multi-cluster, per-tenant OIDC (recent PR) | Built as an operator-first vCenter replacement under AGPL-3.0; Stratos Cloud focuses on a crisp AWS/GCP/OCI-style multi-tenant portal |
| [`chloepriceless/proxmox-gui`](https://github.com/chloepriceless/proxmox-gui) | 6 | MIT | Python + Svelte | Hetzner-Cloud-style portal, LXC installer, SDN + noVNC | Early-stage, smaller ecosystem |
| [`proxmox-cloudportal/cloud-platform`](https://github.com/proxmox-cloudportal/cloud-platform) | 30 | Unspecified | FastAPI + React + RabbitMQ + Postgres | vCloud Director-style quotas & ISO upload | No license specified and requires Celery/RabbitMQ/Postgres stack for basic operation |

## Stratos Cloud Design Decisions

1. **Compact Single-Binary Go Control Plane (`backend/`)**:
   - Pure-Go embedded **SQLite (WAL mode)** via `modernc.org/sqlite` (zero CGO, zero external DB containers) with a portable **PostgreSQL 16** schema in [`db/schema.sql`](../db/schema.sql).
   - Native **Authentik OIDC Authorization Code + PKCE (`S256`)** with **JWKS RS256/ES256** signature verification, key rotation retry, and strict `exp`/`iss`/`aud`/`sub`/`nonce` claim validation.
   - Native **Proxmox VE REST API v2** client using privilege-separated API tokens (`PVEAPIToken=<user>@<realm>!<token>=<secret>`).
2. **Strict Multi-Tenant Isolation**:
   - Every project maps 1:1 to a Proxmox **Resource Pool** (`/pool/pool-<slug>`) and an **Authentik Group** (`cloud-<slug>-admins`).
   - Every backend endpoint verifies both the signed session and project ownership, and enforces resource quotas on VM creation, cloning, hardware resize, disk addition, and VPC creation.
3. **Simulation Mode + Live Mode**:
   - `PROXMOX_MODE=mock` and `AUTH_MODE=demo` allow immediate UI exploration, quota testing, power transitions, snapshots, backups, screen console preview, and RBAC validation without risking a live cluster.
   - Flipping `PROXMOX_MODE=live` and `AUTH_MODE=oidc` connects directly to production Proxmox VE 8/9 and Authentik.
4. **Hardened Security Defaults**:
   - Same-origin CORS by default (`ALLOWED_ORIGIN` allowlist), `HttpOnly` `SameSite=Lax` signed session cookies (`stratos_session`), strict raster-only logo upload validation (blocks SVG XSS), security response headers (`nosniff`, `X-Frame-Options: DENY`), HTTP timeouts, and graceful shutdown.
5. **Dual Theme Design System**:
   - Obsidian dark mode (SpaceX Mission Control–inspired) + crisp daylight light mode, persisted in `localStorage` with zero-dependency Vanilla CSS custom properties.
6. **Tenant-Isolated Console Relay & AI Copilot**:
   - Embedded `@novnc/novnc` client connects to `/api/v1/vms/{id}/vncws`, which enforces 5 security gates and completes Proxmox's RFB VNCAuth handshake server-side.
   - Optional live AI Copilot connects to the [`integrations/proxmox-mcp-server`](../integrations/proxmox-mcp-server) submodule over Streamable HTTP with per-role bearer tokens, `PROXMOX_PROTECTED_VMIDS` guards, and single-use confirmation tokens for destructive actions.
