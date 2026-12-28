-- Stratos Cloud Relational Schema (SQLite WAL default / PostgreSQL 16+ HA reference)
-- Normalized multi-tenant wrapper tables for Proxmox VE + Authentik OIDC

CREATE TABLE IF NOT EXISTS platform_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    platform_title TEXT NOT NULL,
    platform_subtitle TEXT NOT NULL,
    logo_data_url TEXT NOT NULL DEFAULT '',
    login_headline TEXT NOT NULL,
    login_description TEXT NOT NULL,
    primary_domain TEXT NOT NULL DEFAULT '',
    support_email TEXT NOT NULL DEFAULT '',
    maintenance_banner TEXT NOT NULL DEFAULT '',
    session_timeout_hours INTEGER NOT NULL DEFAULT 12,
    allow_local_login INTEGER NOT NULL DEFAULT 1,
    allow_local_signup INTEGER NOT NULL DEFAULT 1,
    authentik_enabled INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    password_hash TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'tenant_admin',
    tenant_ids_json TEXT NOT NULL DEFAULT '[]',
    auth_provider TEXT NOT NULL DEFAULT 'local',
    status TEXT NOT NULL DEFAULT 'active',
    created_at TEXT NOT NULL,
    last_login_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS tenants (
    id TEXT PRIMARY KEY,
    slug TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    proxmox_pool TEXT UNIQUE NOT NULL,
    authentik_group TEXT NOT NULL,
    region TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    quota_json TEXT NOT NULL,
    members_json TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS clusters (
    id TEXT PRIMARY KEY,
    name TEXT UNIQUE NOT NULL,
    region TEXT NOT NULL,
    zone TEXT NOT NULL,
    endpoint TEXT NOT NULL,
    version TEXT NOT NULL,
    status TEXT NOT NULL,
    mode TEXT NOT NULL,
    quorum INTEGER NOT NULL DEFAULT 1,
    payload_json TEXT NOT NULL,
    last_sync_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS vms (
    id TEXT PRIMARY KEY,
    vmid INTEGER UNIQUE NOT NULL,
    tenant_id TEXT NOT NULL,
    cluster_id TEXT NOT NULL,
    node TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    created_at TEXT NOT NULL,
    FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE,
    FOREIGN KEY (cluster_id) REFERENCES clusters(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS idx_vms_tenant ON vms(tenant_id);
CREATE INDEX IF NOT EXISTS idx_vms_cluster ON vms(cluster_id);

CREATE TABLE IF NOT EXISTS vpc_networks (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    vnet TEXT NOT NULL,
    cidr TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    created_at TEXT NOT NULL,
    FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS firewall_rules (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    group_name TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS ssh_keys (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    public_key TEXT NOT NULL,
    created_at TEXT NOT NULL,
    FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS os_images (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    visibility TEXT NOT NULL DEFAULT 'public',
    tenant_id TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    vm_id TEXT NOT NULL,
    action TEXT NOT NULL,
    status TEXT NOT NULL,
    upid TEXT NOT NULL,
    started_at TEXT NOT NULL,
    payload_json TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_tasks_tenant ON tasks(tenant_id, started_at DESC);

CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    actor_email TEXT NOT NULL,
    action TEXT NOT NULL,
    result TEXT NOT NULL,
    timestamp TEXT NOT NULL,
    payload_json TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_tenant ON audit_logs(tenant_id, timestamp DESC);

CREATE TABLE IF NOT EXISTS meta_kv (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
