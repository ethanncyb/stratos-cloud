# Database Selection & Schema Guide

## Why SQLite (WAL) Default + PostgreSQL HA Reference?

| Criteria | **SQLite (WAL Mode — Active Default)** | **PostgreSQL 16+ (HA Profile)** |
|---|---|---|
| **Best Fit** | Single-node Docker / Proxmox LXC / teams up to ~300 users & ~1,000 VMs | Multi-replica Kubernetes / active-active HA / 500+ users & 5,000+ VMs |
| **Operational Overhead** | Zero (embedded CGO-free `modernc.org/sqlite`, single `/app/data/platform.db` file) | Requires managed or dedicated Postgres container + backups |
| **Transactions & Integrity** | Full ACID + `foreign_keys=ON` + Write-Ahead Logging (concurrent reads while writing) | Full MVCC + Row-Level Security (RLS) + streaming replication |
| **Backup / Restore** | Copy single `.db` file (or Litestream to S3) | `pg_dump` / WAL-G / Patroni |
| **Startup Latency** | < 10 ms | ~1–3 s |

### Recommendation
- **Start with SQLite (WAL)** — it is already compiled directly into the Go backend with **zero CGO and zero external container overhead**, stores all platform branding, projects, quotas, VMs, snapshots, backups, tasks, and audit logs durably in `/app/data/platform.db`.
- **Switch to PostgreSQL 16** when you need multiple stateless backend replicas behind a load balancer. The normalized schema in [`db/schema.sql`](../db/schema.sql) is already portable to PostgreSQL (`docker compose --profile postgres up -d`).

## Schema Overview

```mermaid
erDiagram
    platform_settings ||--|| meta_kv : config
    users }o--|| tenants : default_tenant
    tenants ||--o{ vms : owns
    tenants ||--o{ vpc_networks : owns
    tenants ||--o{ firewall_rules : owns
    tenants ||--o{ ssh_keys : owns
    clusters ||--o{ vms : hosts
    vms ||--o{ tasks : executes
    tenants ||--o{ audit_logs : records
```

## Key Tables (`db/schema.sql`)
- `platform_settings` — Super Admin white-label config (logo data URL/HTTPS URL, title, subtitle, login headline, maintenance banner, and live auth/signup toggles).
- `users` — Local user accounts (bcrypt cost 12 password hashes, role, default tenant) for self-service signup and local login.
- `tenants` — Project/org definitions, Proxmox pool mapping (`proxmox_pool`), Authentik SSO group (`authentik_group`), quotas, members.
- `clusters` — Registered Proxmox VE clusters, nodes, storage pools, and token ACL audit results.
- `vms` — Cached/managed QEMU virtual machines with disks, NICs, snapshots, backups, Cloud-Init, hardware config, and RRD telemetry.
- `vpc_networks`, `firewall_rules`, `ssh_keys`, `os_images` — Project-scoped networking, security, and template catalog.
- `tasks` — Proxmox UPID task execution history and logs.
- `audit_logs` — Immutable event history across all projects.
- `meta_kv` — Internal key/value state (e.g. next VMID sequence counter).
