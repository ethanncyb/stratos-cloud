package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	mu   sync.RWMutex
	db   *sql.DB
	data StateData
}

const sqliteSchema = `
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
    FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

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

CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    actor_email TEXT NOT NULL,
    action TEXT NOT NULL,
    result TEXT NOT NULL,
    timestamp TEXT NOT NULL,
    payload_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS meta_kv (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_vms_tenant ON vms(tenant_id);
CREATE INDEX IF NOT EXISTS idx_vms_cluster ON vms(cluster_id);
CREATE INDEX IF NOT EXISTS idx_tasks_tenant ON tasks(tenant_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_tenant ON audit_logs(tenant_id, timestamp DESC);
`

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) GetMetaKV(key string) (string, bool) {
	if s.db == nil {
		return "", false
	}
	var val string
	if err := s.db.QueryRow("SELECT value FROM meta_kv WHERE key = ?", key).Scan(&val); err != nil {
		return "", false
	}
	return val, true
}

func (s *Store) SetMetaKV(key, value string) error {
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec(
		"INSERT INTO meta_kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
		key, value,
	)
	return err
}

func hasSQLiteColumn(db *sql.DB, table, column string) bool {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == column {
			return true
		}
	}
	return false
}

func NewStore(dbPath string, cfg Config) *Store {
	if dbPath == "" {
		dbPath = "data/platform.db"
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatalf("create db dir: %v", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		log.Fatalf("open sqlite database: %v", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(sqliteSchema); err != nil {
		log.Fatalf("init sqlite schema: %v", err)
	}
	// Idempotent schema upgrades for pre-existing SQLite databases
	for _, mig := range []struct {
		col string
		ddl string
	}{
		{"allow_local_login", "ALTER TABLE platform_settings ADD COLUMN allow_local_login INTEGER NOT NULL DEFAULT 1"},
		{"allow_local_signup", "ALTER TABLE platform_settings ADD COLUMN allow_local_signup INTEGER NOT NULL DEFAULT 1"},
		{"authentik_enabled", "ALTER TABLE platform_settings ADD COLUMN authentik_enabled INTEGER NOT NULL DEFAULT 1"},
	} {
		if !hasSQLiteColumn(db, "platform_settings", mig.col) {
			if _, err := db.Exec(mig.ddl); err != nil {
				log.Fatalf("migrate platform_settings.%s: %v", mig.col, err)
			}
			log.Printf("Migrated SQLite schema: added platform_settings.%s", mig.col)
		}
	}

	s := &Store{db: db}
	if loaded, ok := s.loadFromDB(); ok {
		s.data = loaded
		log.Printf("Loaded state from SQLite database %s (%d tenants, %d VMs)", dbPath, len(s.data.Tenants), len(s.data.VMs))
		return s
	}

	s.data = seedState(cfg)
	if err := s.saveLocked(); err != nil {
		log.Printf("initial sqlite seed error: %v", err)
	} else {
		log.Printf("Seeded new SQLite database at %s (%d tenants, %d VMs)", dbPath, len(s.data.Tenants), len(s.data.VMs))
	}
	return s
}

func (s *Store) loadFromDB() (StateData, bool) {
	var out StateData
	var cnt int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM tenants").Scan(&cnt); err != nil || cnt == 0 {
		return out, false
	}

	// Settings
	var allowLocal, allowSignup, akEnabled int
	err := s.db.QueryRow(`
		SELECT platform_title, platform_subtitle, logo_data_url, login_headline, login_description,
		       primary_domain, support_email, maintenance_banner, session_timeout_hours,
		       allow_local_login, allow_local_signup, authentik_enabled, updated_at, updated_by
		FROM platform_settings WHERE id = 1
	`).Scan(
		&out.Settings.PlatformTitle, &out.Settings.PlatformSubtitle, &out.Settings.LogoDataURL,
		&out.Settings.LoginHeadline, &out.Settings.LoginDescription, &out.Settings.PrimaryDomain,
		&out.Settings.SupportEmail, &out.Settings.MaintenanceBanner, &out.Settings.SessionTimeoutHours,
		&allowLocal, &allowSignup, &akEnabled,
		&out.Settings.UpdatedAt, &out.Settings.UpdatedBy,
	)
	if err != nil {
		out.Settings = defaultSettings()
	} else {
		out.Settings.AllowLocalLogin = allowLocal == 1
		out.Settings.AllowLocalSignup = allowSignup == 1
		out.Settings.AuthentikEnabled = akEnabled == 1
	}

	// Users
	if rows, err := s.db.Query("SELECT id, email, name, password_hash, role, tenant_ids_json, auth_provider, status, created_at, last_login_at FROM users ORDER BY created_at ASC"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var u LocalUser
			var tids string
			if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &tids, &u.AuthProvider, &u.Status, &u.CreatedAt, &u.LastLoginAt); err == nil {
				_ = json.Unmarshal([]byte(tids), &u.TenantIDs)
				out.Users = append(out.Users, u)
			}
		}
	}

	// Tenants
	if rows, err := s.db.Query("SELECT id, slug, name, description, proxmox_pool, authentik_group, region, status, quota_json, members_json, created_at FROM tenants ORDER BY created_at ASC"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var t Tenant
			var qJSON, mJSON string
			if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Description, &t.ProxmoxPool, &t.AuthentikGroup, &t.Region, &t.Status, &qJSON, &mJSON, &t.CreatedAt); err == nil {
				_ = json.Unmarshal([]byte(qJSON), &t.Quota)
				_ = json.Unmarshal([]byte(mJSON), &t.Members)
				out.Tenants = append(out.Tenants, t)
			}
		}
	}

	loadJSON := func(query string, dest func(string)) {
		rows, err := s.db.Query(query)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err == nil {
				dest(raw)
			}
		}
	}

	loadJSON("SELECT payload_json FROM clusters", func(raw string) {
		var v Cluster
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.Clusters = append(out.Clusters, v)
		}
	})
	loadJSON("SELECT payload_json FROM vms ORDER BY created_at DESC", func(raw string) {
		var v VM
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.VMs = append(out.VMs, v)
		}
	})
	loadJSON("SELECT payload_json FROM vpc_networks ORDER BY created_at DESC", func(raw string) {
		var v VPCNetwork
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.Networks = append(out.Networks, v)
		}
	})
	loadJSON("SELECT payload_json FROM firewall_rules", func(raw string) {
		var v FirewallRule
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.FirewallRules = append(out.FirewallRules, v)
		}
	})
	if rows, err := s.db.Query("SELECT id, tenant_id, name, fingerprint, public_key, created_at FROM ssh_keys ORDER BY created_at DESC"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k SSHKey
			if rows.Scan(&k.ID, &k.TenantID, &k.Name, &k.Fingerprint, &k.PublicKey, &k.CreatedAt) == nil {
				out.SSHKeys = append(out.SSHKeys, k)
			}
		}
	}
	loadJSON("SELECT payload_json FROM os_images", func(raw string) {
		var v OSImage
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.Images = append(out.Images, v)
		}
	})
	loadJSON("SELECT payload_json FROM tasks ORDER BY started_at DESC LIMIT 120", func(raw string) {
		var v TaskRecord
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.Tasks = append(out.Tasks, v)
		}
	})
	loadJSON("SELECT payload_json FROM audit_logs ORDER BY timestamp DESC LIMIT 250", func(raw string) {
		var v AuditEvent
		if json.Unmarshal([]byte(raw), &v) == nil {
			out.AuditLogs = append(out.AuditLogs, v)
		}
	})

	var nextStr string
	if err := s.db.QueryRow("SELECT value FROM meta_kv WHERE key = 'next_vmid'").Scan(&nextStr); err == nil {
		if n, err := strconv.Atoi(nextStr); err == nil {
			out.NextVMID = n
		}
	}
	if out.NextVMID < 400 {
		out.NextVMID = 400
	}
	return out, true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) saveLocked() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Settings
	st := s.data.Settings
	if _, err = tx.Exec(`
		INSERT INTO platform_settings (id, platform_title, platform_subtitle, logo_data_url, login_headline, login_description, primary_domain, support_email, maintenance_banner, session_timeout_hours, allow_local_login, allow_local_signup, authentik_enabled, updated_at, updated_by)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			platform_title=excluded.platform_title,
			platform_subtitle=excluded.platform_subtitle,
			logo_data_url=excluded.logo_data_url,
			login_headline=excluded.login_headline,
			login_description=excluded.login_description,
			primary_domain=excluded.primary_domain,
			support_email=excluded.support_email,
			maintenance_banner=excluded.maintenance_banner,
			session_timeout_hours=excluded.session_timeout_hours,
			allow_local_login=excluded.allow_local_login,
			allow_local_signup=excluded.allow_local_signup,
			authentik_enabled=excluded.authentik_enabled,
			updated_at=excluded.updated_at,
			updated_by=excluded.updated_by
	`, st.PlatformTitle, st.PlatformSubtitle, st.LogoDataURL, st.LoginHeadline, st.LoginDescription, st.PrimaryDomain, st.SupportEmail, st.MaintenanceBanner, st.SessionTimeoutHours, boolInt(st.AllowLocalLogin), boolInt(st.AllowLocalSignup), boolInt(st.AuthentikEnabled), st.UpdatedAt, st.UpdatedBy); err != nil {
		return err
	}

	// Replace normalized state tables atomically inside transaction
	for _, tbl := range []string{"audit_logs", "tasks", "os_images", "ssh_keys", "firewall_rules", "vpc_networks", "vms", "clusters", "users", "tenants"} {
		if _, err = tx.Exec("DELETE FROM " + tbl); err != nil {
			return err
		}
	}

	for _, u := range s.data.Users {
		tids, _ := json.Marshal(u.TenantIDs)
		if _, err = tx.Exec("INSERT INTO users (id, email, name, password_hash, role, tenant_ids_json, auth_provider, status, created_at, last_login_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			u.ID, u.Email, u.Name, u.PasswordHash, u.Role, string(tids), u.AuthProvider, u.Status, u.CreatedAt, u.LastLoginAt); err != nil {
			return err
		}
	}

	for _, t := range s.data.Tenants {
		qj, _ := json.Marshal(t.Quota)
		mj, _ := json.Marshal(t.Members)
		if _, err = tx.Exec("INSERT INTO tenants (id, slug, name, description, proxmox_pool, authentik_group, region, status, quota_json, members_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			t.ID, t.Slug, t.Name, t.Description, t.ProxmoxPool, t.AuthentikGroup, t.Region, t.Status, string(qj), string(mj), t.CreatedAt); err != nil {
			return err
		}
	}
	for _, c := range s.data.Clusters {
		raw, _ := json.Marshal(c)
		q := 0
		if c.Quorum {
			q = 1
		}
		if _, err = tx.Exec("INSERT INTO clusters (id, name, region, zone, endpoint, version, status, mode, quorum, payload_json, last_sync_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			c.ID, c.Name, c.Region, c.Zone, c.Endpoint, c.Version, c.Status, c.Mode, q, string(raw), c.LastSyncAt); err != nil {
			return err
		}
	}
	for _, vm := range s.data.VMs {
		raw, _ := json.Marshal(vm)
		if _, err = tx.Exec("INSERT INTO vms (id, vmid, tenant_id, cluster_id, node, name, status, payload_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			vm.ID, vm.VMID, vm.TenantID, vm.ClusterID, vm.Node, vm.Name, vm.Status, string(raw), vm.CreatedAt); err != nil {
			return err
		}
	}
	for _, n := range s.data.Networks {
		raw, _ := json.Marshal(n)
		if _, err = tx.Exec("INSERT INTO vpc_networks (id, tenant_id, name, vnet, cidr, payload_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			n.ID, n.TenantID, n.Name, n.VNet, n.CIDR, string(raw), n.CreatedAt); err != nil {
			return err
		}
	}
	for _, fw := range s.data.FirewallRules {
		raw, _ := json.Marshal(fw)
		if _, err = tx.Exec("INSERT INTO firewall_rules (id, tenant_id, group_name, payload_json) VALUES (?, ?, ?, ?)",
			fw.ID, fw.TenantID, fw.GroupName, string(raw)); err != nil {
			return err
		}
	}
	for _, k := range s.data.SSHKeys {
		if _, err = tx.Exec("INSERT INTO ssh_keys (id, tenant_id, name, fingerprint, public_key, created_at) VALUES (?, ?, ?, ?, ?, ?)",
			k.ID, k.TenantID, k.Name, k.Fingerprint, k.PublicKey, k.CreatedAt); err != nil {
			return err
		}
	}
	for _, img := range s.data.Images {
		raw, _ := json.Marshal(img)
		if _, err = tx.Exec("INSERT INTO os_images (id, name, visibility, tenant_id, payload_json) VALUES (?, ?, ?, ?, ?)",
			img.ID, img.Name, img.Visibility, img.TenantID, string(raw)); err != nil {
			return err
		}
	}
	for _, t := range s.data.Tasks {
		raw, _ := json.Marshal(t)
		if _, err = tx.Exec("INSERT INTO tasks (id, tenant_id, vm_id, action, status, upid, started_at, payload_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			t.ID, t.TenantID, t.VMID, t.Action, t.Status, t.UPID, t.StartedAt, string(raw)); err != nil {
			return err
		}
	}
	for _, a := range s.data.AuditLogs {
		raw, _ := json.Marshal(a)
		if _, err = tx.Exec("INSERT INTO audit_logs (id, tenant_id, actor_email, action, result, timestamp, payload_json) VALUES (?, ?, ?, ?, ?, ?, ?)",
			a.ID, a.TenantID, a.ActorEmail, a.Action, a.Result, a.Timestamp, string(raw)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT INTO meta_kv (key, value) VALUES ('next_vmid', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", strconv.Itoa(s.data.NextVMID)); err != nil {
		return err
	}

	return tx.Commit()
}

func makeSeries(baseCPU, baseMem, baseRx, baseTx float64, baseIOPS int, active bool) []TelemetryPoint {
	now := time.Now().UTC()
	pts := make([]TelemetryPoint, 20)
	for i := 0; i < 20; i++ {
		t := now.Add(time.Duration(i-19) * 3 * time.Minute).Format("15:04")
		if !active {
			pts[i] = TelemetryPoint{Time: t}
			continue
		}
		wave := math.Sin(float64(i)*0.6) * 4.5
		pts[i] = TelemetryPoint{
			Time:      t,
			CPU:       round1(clampFloat(baseCPU+wave+(rand.Float64()-0.5)*5, 1.2, 98.5)),
			Memory:    round1(clampFloat(baseMem+math.Cos(float64(i)*0.35)*2.1+(rand.Float64()-0.5)*1.5, 5.0, 96.0)),
			NetRxMbps: round1(clampFloat(baseRx+math.Sin(float64(i)*0.5)*(baseRx*0.18), 0.1, 9500)),
			NetTxMbps: round1(clampFloat(baseTx+math.Cos(float64(i)*0.45)*(baseTx*0.2), 0.1, 9500)),
			DiskIOPS:  int(math.Max(10, float64(baseIOPS)+math.Sin(float64(i)*0.8)*float64(baseIOPS)*0.22)),
		}
	}
	return pts
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func (s *Store) TickTelemetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := time.Now().UTC().Format("15:04")
	for i := range s.data.VMs {
		vm := &s.data.VMs[i]
		if vm.Status != "running" {
			vm.CPUUsagePct = 0
			vm.MemUsagePct = 0
			vm.NetRxMbps = 0
			vm.NetTxMbps = 0
			vm.DiskReadIOPS = 0
			vm.DiskWriteIOPS = 0
			continue
		}
		vm.UptimeSec += 4
		vm.CPUUsagePct = round1(clampFloat(vm.CPUUsagePct+(rand.Float64()-0.48)*3.8, 2.0, 94.0))
		vm.MemUsagePct = round1(clampFloat(vm.MemUsagePct+(rand.Float64()-0.5)*1.1, 14.0, 92.0))
		vm.NetRxMbps = round1(clampFloat(vm.NetRxMbps+(rand.Float64()-0.48)*14, 0.8, 1200))
		vm.NetTxMbps = round1(clampFloat(vm.NetTxMbps+(rand.Float64()-0.48)*11, 0.5, 950))
		vm.DiskReadIOPS = int(clampFloat(float64(vm.DiskReadIOPS)+(rand.Float64()-0.5)*90, 20, 4800))
		vm.DiskWriteIOPS = int(clampFloat(float64(vm.DiskWriteIOPS)+(rand.Float64()-0.5)*65, 10, 3200))
		pt := TelemetryPoint{
			Time:      ts,
			CPU:       vm.CPUUsagePct,
			Memory:    vm.MemUsagePct,
			NetRxMbps: vm.NetRxMbps,
			NetTxMbps: vm.NetTxMbps,
			DiskIOPS:  vm.DiskReadIOPS + vm.DiskWriteIOPS,
		}
		vm.RRDSeries = append(vm.RRDSeries, pt)
		if len(vm.RRDSeries) > 24 {
			vm.RRDSeries = vm.RRDSeries[len(vm.RRDSeries)-24:]
		}
	}
	for i := range s.data.Clusters {
		for j := range s.data.Clusters[i].Nodes {
			n := &s.data.Clusters[i].Nodes[j]
			if n.Status == "online" {
				n.CPUUsage = round1(clampFloat(n.CPUUsage+(rand.Float64()-0.48)*2.4, 8, 89))
				n.UptimeSec += 4
			}
		}
	}
}

func (s *Store) ComputeUsage(tenantID string) UsageSummary {
	var u UsageSummary
	for _, vm := range s.data.VMs {
		if vm.TenantID != tenantID {
			continue
		}
		u.VMs++
		if vm.Status == "running" {
			u.RunningVMs++
		}
		u.VCPU += vm.VCPU
		u.MemoryGiB += vm.MemoryGiB
		for _, d := range vm.Disks {
			u.StorageGiB += d.SizeGiB
		}
	}
	for _, net := range s.data.Networks {
		if net.TenantID == tenantID {
			u.VPCs++
		}
	}
	return u
}

func (s *Store) AddAudit(e AuditEvent) {
	if e.ID == "" {
		e.ID = fmt.Sprintf("aud-%d", time.Now().UnixNano())
	}
	if e.Timestamp == "" {
		e.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	s.data.AuditLogs = append([]AuditEvent{e}, s.data.AuditLogs...)
	if len(s.data.AuditLogs) > 250 {
		s.data.AuditLogs = s.data.AuditLogs[:250]
	}
}

func (s *Store) AddTask(t TaskRecord) {
	if t.ID == "" {
		t.ID = fmt.Sprintf("tsk-%d", time.Now().UnixNano())
	}
	s.data.Tasks = append([]TaskRecord{t}, s.data.Tasks...)
	if len(s.data.Tasks) > 100 {
		s.data.Tasks = s.data.Tasks[:100]
	}
}

func defaultSettings() PlatformSettings {
	return PlatformSettings{
		PlatformTitle:       "Stratos Cloud",
		PlatformSubtitle:    "Multi-Tenant Proxmox VE Console",
		LogoDataURL:         "",
		LoginHeadline:       "Multi-Tenant Cloud Infrastructure, Built on Proxmox VE.",
		LoginDescription:    "A unified cloud control plane providing AWS, GCP, and Oracle Cloud–style self-service compute, virtual networking, snapshots, backups, and Authentik SSO over isolated Proxmox resource pools.",
		PrimaryDomain:       "console.cloud.internal",
		SupportEmail:        "cloud-ops@company.internal",
		MaintenanceBanner:   "",
		SessionTimeoutHours: 12,
		AllowLocalLogin:     true,
		AllowLocalSignup:    true,
		AuthentikEnabled:    true,
		UpdatedAt:           time.Now().UTC().Format(time.RFC3339),
		UpdatedBy:           "system",
	}
}

func seedState(cfg Config) StateData {
	now := time.Now().UTC()
	ts := func(minsAgo int) string {
		return now.Add(-time.Duration(minsAgo) * time.Minute).Format(time.RFC3339)
	}

	if cfg.ProxmoxMode == "live" {
		return StateData{
			Settings: defaultSettings(),
			Tenants: []Tenant{
				{
					ID: "ten-prod-core", Name: "Production Core", Slug: "prod-core",
					Description: "Isolated Proxmox resource pool for production workloads.",
					ProxmoxPool: "pool-prod-core", AuthentikGroup: "cloud-prod-admins",
					Region: cfg.ProxmoxClusterName, Status: "active",
					Quota:     ResourceQuota{VCPU: 64, MemoryGiB: 128, StorageGiB: 2000, VMs: 16, VPCs: 4},
					CreatedAt: ts(0),
				},
				{
					ID: "ten-eng-platform", Name: "Engineering Platform", Slug: "eng-platform",
					Description: "Isolated Proxmox resource pool for engineering and CI/CD workloads.",
					ProxmoxPool: "pool-eng-platform", AuthentikGroup: "cloud-eng-ops",
					Region: cfg.ProxmoxClusterName, Status: "active",
					Quota:     ResourceQuota{VCPU: 32, MemoryGiB: 64, StorageGiB: 1000, VMs: 12, VPCs: 4},
					CreatedAt: ts(0),
				},
				{
					ID: "ten-analytics", Name: "Analytics & Staging", Slug: "analytics-stage",
					Description: "Isolated Proxmox resource pool for analytics and staging workloads.",
					ProxmoxPool: "pool-analytics-stage", AuthentikGroup: "cloud-analytics-viewers",
					Region: cfg.ProxmoxClusterName, Status: "active",
					Quota:     ResourceQuota{VCPU: 32, MemoryGiB: 64, StorageGiB: 2000, VMs: 10, VPCs: 4},
					CreatedAt: ts(0),
				},
			},
			Clusters:      []Cluster{},
			VMs:           []VM{},
			Networks:      []VPCNetwork{},
			FirewallRules: []FirewallRule{},
			SSHKeys:       []SSHKey{},
			Images:        []OSImage{},
			Tasks:         []TaskRecord{},
			AuditLogs:     []AuditEvent{},
			NextVMID:      400,
		}
	}

	tenants := []Tenant{
		{
			ID:             "ten-prod-core",
			Name:           "Production Core",
			Slug:           "prod-core",
			Description:    "Customer-facing web services, API gateways, and GPU inference workloads.",
			ProxmoxPool:    "pool-prod-core",
			AuthentikGroup: "cloud-prod-admins",
			Region:         "us-west-1",
			Status:         "active",
			Quota:          ResourceQuota{VCPU: 128, MemoryGiB: 512, StorageGiB: 8000, VMs: 24, VPCs: 6},
			Members: []TenantMember{
				{Email: "elena.vance@company.internal", Name: "Elena Vance", Role: "tenant_admin", Source: "authentik", LastLoginAt: ts(14)},
				{Email: "marcus.chen@company.internal", Name: "Marcus Chen", Role: "operator", Source: "authentik", LastLoginAt: ts(68)},
				{Email: "devon.patel@company.internal", Name: "Devon Patel", Role: "viewer", Source: "authentik", LastLoginAt: ts(420)},
			},
			CreatedAt: ts(60 * 24 * 90),
		},
		{
			ID:             "ten-eng-platform",
			Name:           "Engineering Platform",
			Slug:           "eng-platform",
			Description:    "Shared CI/CD runners, observability stack, staging APIs, and internal routing.",
			ProxmoxPool:    "pool-eng-platform",
			AuthentikGroup: "cloud-eng-ops",
			Region:         "us-east-1",
			Status:         "active",
			Quota:          ResourceQuota{VCPU: 96, MemoryGiB: 384, StorageGiB: 6000, VMs: 20, VPCs: 5},
			Members: []TenantMember{
				{Email: "priya.nair@company.internal", Name: "Priya Nair", Role: "tenant_admin", Source: "authentik", LastLoginAt: ts(22)},
				{Email: "lucas.meyer@company.internal", Name: "Lucas Meyer", Role: "operator", Source: "authentik", LastLoginAt: ts(180)},
			},
			CreatedAt: ts(60 * 24 * 72),
		},
		{
			ID:             "ten-analytics",
			Name:           "Analytics & Staging",
			Slug:           "analytics-stage",
			Description:    "Isolated data warehouse, compliance archives, and read-only auditing environment.",
			ProxmoxPool:    "pool-analytics-stage",
			AuthentikGroup: "cloud-analytics-viewers",
			Region:         "eu-central-1",
			Status:         "active",
			Quota:          ResourceQuota{VCPU: 64, MemoryGiB: 256, StorageGiB: 10000, VMs: 12, VPCs: 4},
			Members: []TenantMember{
				{Email: "soren.lind@company.internal", Name: "Soren Lind", Role: "viewer", Source: "authentik", LastLoginAt: ts(95)},
				{Email: "hana.sato@company.internal", Name: "Hana Sato", Role: "tenant_admin", Source: "authentik", LastLoginAt: ts(300)},
			},
			CreatedAt: ts(60 * 24 * 45),
		},
	}

	baseChecks := []PermissionCheck{
		{Path: "/", Priv: "Sys.Audit", Granted: true, Note: "Cluster version and health summary"},
		{Path: "/nodes", Priv: "Sys.Audit", Granted: true, Note: "Node CPU/RAM/RRD metrics"},
		{Path: "/pool/*", Priv: "Pool.Audit", Granted: true, Note: "Project resource pool isolation"},
		{Path: "/pool/*", Priv: "VM.Allocate", Granted: true, Note: "Provisioning scoped to project pool"},
		{Path: "/pool/*", Priv: "VM.PowerMgmt", Granted: true, Note: "Start / Shutdown / Stop / Reboot / Reset"},
		{Path: "/pool/*", Priv: "VM.Snapshot", Granted: true, Note: "Snapshots, rollback, and deletion"},
		{Path: "/pool/*", Priv: "VM.Console", Granted: true, Note: "Short-lived noVNC proxy tickets"},
		{Path: "/storage", Priv: "Datastore.AllocateSpace", Granted: true, Note: "Ceph RBD / ZFS disk provisioning"},
		{Path: "/sdn/zones", Priv: "SDN.Audit", Granted: true, Note: "EVPN/VXLAN/VLAN VNet visibility"},
	}

	clusters := []Cluster{
		{
			ID: "cls-usw1", Name: "us-west-1", Region: "us-west-1", Zone: "us-west-1a",
			Endpoint: cfg.ProxmoxURL, Version: "Proxmox VE 9.1.4", Status: "online", Mode: cfg.ProxmoxMode, Quorum: true,
			Nodes: []ClusterNode{
				{Name: "pve-usw-01", Status: "online", Role: "Primary / Quorum", CPUCores: 96, CPUUsage: 42.6, MemTotalGB: 512, MemUsedGB: 294, UptimeSec: 4920410, LoadAvg: "3.14 / 2.98 / 2.71", Kernel: "6.14.8-2-pve", IPAddress: "10.20.0.11", VMCount: 4},
				{Name: "pve-usw-02", Status: "online", Role: "Compute / Ceph OSD", CPUCores: 96, CPUUsage: 38.2, MemTotalGB: 512, MemUsedGB: 251, UptimeSec: 4918820, LoadAvg: "2.62 / 2.41 / 2.38", Kernel: "6.14.8-2-pve", IPAddress: "10.20.0.12", VMCount: 3},
				{Name: "pve-usw-03", Status: "online", Role: "GPU / High-Memory", CPUCores: 128, CPUUsage: 54.9, MemTotalGB: 1024, MemUsedGB: 618, UptimeSec: 3180200, LoadAvg: "6.84 / 6.12 / 5.95", Kernel: "6.14.8-2-pve", IPAddress: "10.20.0.13", VMCount: 2},
			},
			StoragePools: []StoragePool{
				{Name: "ceph-nvme-01", Type: "ceph-rbd", TotalGiB: 48000, UsedGiB: 16420, Content: "images,rootdir", Shared: true, Available: true},
				{Name: "zfs-local-01", Type: "zfspool", TotalGiB: 12000, UsedGiB: 3840, Content: "images,rootdir", Shared: false, Available: true},
				{Name: "pbs-backup-01", Type: "dir", TotalGiB: 96000, UsedGiB: 28100, Content: "backup,iso,vztmpl", Shared: true, Available: true},
			},
			TokenAudit: TokenAudit{TokenID: cfg.ProxmoxTokenID, PrivSep: true, IsRoot: false, OverallStatus: "pass", CheckedAt: ts(5), Checks: baseChecks},
			LastSyncAt: ts(1),
		},
		{
			ID: "cls-use1", Name: "us-east-1", Region: "us-east-1", Zone: "us-east-1a",
			Endpoint: "https://pve-use.cloud.internal:8006", Version: "Proxmox VE 9.1.4", Status: "online", Mode: cfg.ProxmoxMode, Quorum: true,
			Nodes: []ClusterNode{
				{Name: "pve-use-01", Status: "online", Role: "Primary / Quorum", CPUCores: 64, CPUUsage: 31.4, MemTotalGB: 384, MemUsedGB: 176, UptimeSec: 2849200, LoadAvg: "1.94 / 2.08 / 1.99", Kernel: "6.14.8-2-pve", IPAddress: "10.30.0.11", VMCount: 2},
				{Name: "pve-use-02", Status: "online", Role: "Compute / Edge", CPUCores: 64, CPUUsage: 27.8, MemTotalGB: 384, MemUsedGB: 142, UptimeSec: 2848900, LoadAvg: "1.62 / 1.54 / 1.48", Kernel: "6.14.8-2-pve", IPAddress: "10.30.0.12", VMCount: 1},
			},
			StoragePools: []StoragePool{
				{Name: "ceph-ssd-east", Type: "ceph-rbd", TotalGiB: 24000, UsedGiB: 7920, Content: "images,rootdir", Shared: true, Available: true},
				{Name: "pbs-east-01", Type: "dir", TotalGiB: 48000, UsedGiB: 11200, Content: "backup,iso", Shared: true, Available: true},
			},
			TokenAudit: TokenAudit{TokenID: "cloudplatform@pve!east", PrivSep: true, IsRoot: false, OverallStatus: "pass", CheckedAt: ts(12), Checks: baseChecks},
			LastSyncAt: ts(2),
		},
		{
			ID: "cls-euc1", Name: "eu-central-1", Region: "eu-central-1", Zone: "eu-central-1a",
			Endpoint: "https://pve-euc.cloud.internal:8006", Version: "Proxmox VE 8.4.1", Status: "online", Mode: cfg.ProxmoxMode, Quorum: true,
			Nodes: []ClusterNode{
				{Name: "pve-euc-01", Status: "online", Role: "Primary / Archive", CPUCores: 64, CPUUsage: 22.1, MemTotalGB: 256, MemUsedGB: 98, UptimeSec: 6120400, LoadAvg: "1.12 / 1.18 / 1.09", Kernel: "6.8.12-8-pve", IPAddress: "10.40.0.11", VMCount: 2},
				{Name: "pve-euc-02", Status: "maintenance", Role: "Standby / Patching", CPUCores: 64, CPUUsage: 4.5, MemTotalGB: 256, MemUsedGB: 24, UptimeSec: 18420, LoadAvg: "0.24 / 0.31 / 0.44", Kernel: "6.8.12-8-pve", IPAddress: "10.40.0.12", VMCount: 1},
			},
			StoragePools: []StoragePool{
				{Name: "ceph-eu-01", Type: "ceph-rbd", TotalGiB: 64000, UsedGiB: 21400, Content: "images,rootdir", Shared: true, Available: true},
				{Name: "nfs-eu-iso", Type: "nfs", TotalGiB: 16000, UsedGiB: 2300, Content: "iso,vztmpl", Shared: true, Available: true},
			},
			TokenAudit: TokenAudit{
				TokenID: "cloudplatform@pve!eu", PrivSep: true, IsRoot: false, OverallStatus: "warn", CheckedAt: ts(18),
				Checks: []PermissionCheck{
					{Path: "/", Priv: "Sys.Audit", Granted: true, Note: "Cluster health reads"},
					{Path: "/nodes", Priv: "Sys.Audit", Granted: true, Note: "Node telemetry"},
					{Path: "/pool/*", Priv: "Pool.Audit", Granted: true, Note: "Project pool isolation"},
					{Path: "/pool/*", Priv: "VM.Allocate", Granted: true, Note: "VM provisioning"},
					{Path: "/pool/*", Priv: "VM.PowerMgmt", Granted: true, Note: "Power controls"},
					{Path: "/pool/*", Priv: "VM.Snapshot", Granted: true, Note: "Snapshot management"},
					{Path: "/pool/*", Priv: "VM.Console", Granted: true, Note: "noVNC proxy tickets"},
					{Path: "/storage", Priv: "Datastore.AllocateSpace", Granted: true, Note: "Disk allocation"},
					{Path: "/sdn/zones", Priv: "SDN.Audit", Granted: false, Note: "Missing SDN.Audit on /sdn/zones"},
				},
			},
			LastSyncAt: ts(3),
		},
	}

	networks := []VPCNetwork{
		{ID: "vpc-prod-core", Name: "prod-default-vpc", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Zone: "evpn-prod", VNet: "vnprod01", Type: "evpn", CIDR: "10.110.0.0/20", Gateway: "10.110.0.1", VLANTag: 110, DHCPEnabled: true, DNSServers: []string{"10.110.0.2", "1.1.1.1"}, Status: "active", CreatedAt: ts(60 * 24 * 80)},
		{ID: "vpc-prod-priv", Name: "prod-private-subnet", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Zone: "vxlan-priv", VNet: "vnprod02", Type: "vxlan", CIDR: "10.112.0.0/24", Gateway: "10.112.0.1", VLANTag: 112, DHCPEnabled: true, DNSServers: []string{"10.112.0.2"}, Status: "active", CreatedAt: ts(60 * 24 * 45)},
		{ID: "vpc-eng-core", Name: "eng-platform-vpc", TenantID: "ten-eng-platform", ClusterID: "cls-use1", Zone: "evpn-prod", VNet: "vneng01", Type: "evpn", CIDR: "10.120.0.0/20", Gateway: "10.120.0.1", VLANTag: 120, DHCPEnabled: true, DNSServers: []string{"10.120.0.2", "1.1.1.1"}, Status: "active", CreatedAt: ts(60 * 24 * 60)},
		{ID: "vpc-eng-mgmt", Name: "eng-observability-net", TenantID: "ten-eng-platform", ClusterID: "cls-usw1", Zone: "vlan-core", VNet: "vneng02", Type: "vlan", CIDR: "10.122.0.0/24", Gateway: "10.122.0.1", VLANTag: 122, DHCPEnabled: false, DNSServers: []string{"10.122.0.2"}, Status: "active", CreatedAt: ts(60 * 24 * 32)},
		{ID: "vpc-analytics", Name: "analytics-isolated-vpc", TenantID: "ten-analytics", ClusterID: "cls-euc1", Zone: "evpn-prod", VNet: "vnanly01", Type: "evpn", CIDR: "10.130.0.0/22", Gateway: "10.130.0.1", VLANTag: 130, DHCPEnabled: true, DNSServers: []string{"10.130.0.2"}, Status: "active", CreatedAt: ts(60 * 24 * 40)},
	}

	firewallRules := []FirewallRule{
		{ID: "fw-1", TenantID: "ten-prod-core", GroupName: "sg-web-ingress", Direction: "ingress", Action: "ACCEPT", Protocol: "tcp", PortRange: "443", SourceCIDR: "0.0.0.0/0", Description: "HTTPS production traffic", Enabled: true},
		{ID: "fw-2", TenantID: "ten-prod-core", GroupName: "sg-web-ingress", Direction: "ingress", Action: "ACCEPT", Protocol: "tcp", PortRange: "22", SourceCIDR: "10.110.0.0/16", Description: "Internal bastion SSH", Enabled: true},
		{ID: "fw-3", TenantID: "ten-prod-core", GroupName: "sg-web-ingress", Direction: "ingress", Action: "DROP", Protocol: "any", PortRange: "*", SourceCIDR: "0.0.0.0/0", Description: "Default deny inbound", Enabled: true},
		{ID: "fw-4", TenantID: "ten-prod-core", GroupName: "sg-internal-app", Direction: "ingress", Action: "ACCEPT", Protocol: "tcp", PortRange: "8080-8090", SourceCIDR: "10.110.0.0/20", Description: "Application cluster mesh", Enabled: true},
		{ID: "fw-5", TenantID: "ten-eng-platform", GroupName: "sg-eng-shared", Direction: "ingress", Action: "ACCEPT", Protocol: "udp", PortRange: "51820", SourceCIDR: "0.0.0.0/0", Description: "WireGuard VPN tunnel", Enabled: true},
		{ID: "fw-6", TenantID: "ten-eng-platform", GroupName: "sg-eng-shared", Direction: "ingress", Action: "ACCEPT", Protocol: "tcp", PortRange: "9090", SourceCIDR: "10.120.0.0/20", Description: "Prometheus metrics scrape", Enabled: true},
		{ID: "fw-7", TenantID: "ten-analytics", GroupName: "sg-analytics-ro", Direction: "ingress", Action: "ACCEPT", Protocol: "tcp", PortRange: "443", SourceCIDR: "10.130.0.0/22", Description: "Read-only BI query endpoint", Enabled: true},
		{ID: "fw-8", TenantID: "ten-analytics", GroupName: "sg-analytics-ro", Direction: "egress", Action: "DROP", Protocol: "any", PortRange: "*", SourceCIDR: "0.0.0.0/0", Description: "Restricted outbound egress", Enabled: true},
	}

	sshKeys := []SSHKey{
		{ID: "key-prod-1", TenantID: "ten-prod-core", Name: "prod-ops-ed25519", Fingerprint: "SHA256:9xR4mK2pL7vQ1nW8zB5tF0cY3hJ6dS2aE4gU9iP1oM", PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIProdOpsKey2026 elena@company.internal", CreatedAt: ts(60 * 24 * 60)},
		{ID: "key-prod-2", TenantID: "ten-prod-core", Name: "ci-deploy-ed25519", Fingerprint: "SHA256:4kL8vP2xN9qR5mT1wZ7cB3fH6jK0sD2aE8gU4iM7oP", PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICIDeployKey2026 ci@company.internal", CreatedAt: ts(60 * 24 * 25)},
		{ID: "key-eng-1", TenantID: "ten-eng-platform", Name: "eng-platform-key", Fingerprint: "SHA256:7pM2kR9xV4nL1qW8zT5cB0fY3hJ6dS9aE2gU4iP8oK", PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEngPlatformKey2026 priya@company.internal", CreatedAt: ts(60 * 24 * 40)},
		{ID: "key-anly-1", TenantID: "ten-analytics", Name: "analytics-audit-key", Fingerprint: "SHA256:2tN6mK1xP8vQ4nR9zW5cB3fH0jL7dS2aE6gU1iM9oV", PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAnalyticsKey2026 hana@company.internal", CreatedAt: ts(60 * 24 * 30)},
	}

	images := []OSImage{
		{ID: "img-ubuntu-2404", Name: "Ubuntu 24.04 LTS (Noble)", OSFamily: "ubuntu", Version: "24.04.2", Arch: "amd64", Format: "template", SizeGiB: 2.4, Storage: "ceph-nvme-01", TemplateVMID: 9001, Visibility: "public", CloudInitReady: true, MinVCPU: 1, MinRAMGiB: 1, MinDiskGiB: 20},
		{ID: "img-debian-13", Name: "Debian 13 (Trixie) Minimal", OSFamily: "debian", Version: "13.0", Arch: "amd64", Format: "template", SizeGiB: 1.6, Storage: "ceph-nvme-01", TemplateVMID: 9002, Visibility: "public", CloudInitReady: true, MinVCPU: 1, MinRAMGiB: 1, MinDiskGiB: 16},
		{ID: "img-rocky-9", Name: "Rocky Linux 9.5 Enterprise", OSFamily: "rocky", Version: "9.5", Arch: "amd64", Format: "template", SizeGiB: 3.1, Storage: "ceph-nvme-01", TemplateVMID: 9003, Visibility: "public", CloudInitReady: true, MinVCPU: 2, MinRAMGiB: 2, MinDiskGiB: 25},
		{ID: "img-talos-k8s", Name: "Talos Linux (Kubernetes 1.32)", OSFamily: "talos", Version: "1.9.3", Arch: "amd64", Format: "qcow2", SizeGiB: 0.9, Storage: "ceph-nvme-01", TemplateVMID: 9010, Visibility: "public", CloudInitReady: true, MinVCPU: 2, MinRAMGiB: 4, MinDiskGiB: 20},
		{ID: "img-cuda-ai", Name: "Ubuntu 24.04 + CUDA 12.6", OSFamily: "ubuntu", Version: "24.04-gpu", Arch: "amd64", Format: "template", SizeGiB: 14.8, Storage: "ceph-nvme-01", TemplateVMID: 9020, Visibility: "tenant", TenantID: "ten-prod-core", CloudInitReady: true, MinVCPU: 8, MinRAMGiB: 32, MinDiskGiB: 120},
		{ID: "img-alpine-iso", Name: "Alpine 3.21 Virt ISO", OSFamily: "alpine", Version: "3.21.2", Arch: "amd64", Format: "iso", SizeGiB: 0.2, Storage: "nfs-eu-iso", TemplateVMID: 0, Visibility: "public", CloudInitReady: false, MinVCPU: 1, MinRAMGiB: 1, MinDiskGiB: 8},
	}

	vms := []VM{
		{
			ID: "vm-101", VMID: 101, Name: "web-ingress-01", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-01",
			Status: "running", OS: "Ubuntu 24.04 LTS", ImageID: "img-ubuntu-2404", Flavor: "c8.large", VCPU: 8, Sockets: 1, Cores: 8, CPUType: "host", MemoryGiB: 32,
			BootOrder: "scsi0;ide2;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-101-0", Name: "scsi0", Storage: "ceph-nvme-01", SizeGiB: 200, Interface: "scsi", Boot: true, SSD: true}, {ID: "d-101-1", Name: "scsi1", Storage: "ceph-nvme-01", SizeGiB: 500, Interface: "scsi", Boot: false, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnprod01", Bridge: "vmbr110", MAC: "BC:24:11:0A:10:01", IPv4: "10.110.1.11", IPv6: "fd10:110::11", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.110.1.11", PublicIP: "198.51.100.14", Tags: []string{"prod", "ingress", "ha"},
			FirewallGroupID: "sg-web-ingress", SSHKeyIDs: []string{"key-prod-1"}, CloudInitUser: "ubuntu",
			CloudInitYAML: "#cloud-config\npackage_update: true\npackages:\n  - qemu-guest-agent\n  - nginx\n",
			HAState: "started", QEMUAgent: true, UptimeSec: 1842200, CPUUsagePct: 48.2, MemUsagePct: 64.5, DiskReadIOPS: 1420, DiskWriteIOPS: 890, NetRxMbps: 242.6, NetTxMbps: 198.4,
			Notes: "Primary production HTTPS ingress proxy and TLS terminator.",
			Snapshots: []VMSnapshot{
				{ID: "snp-101-1", Name: "pre-nginx-upgrade", Description: "Baseline prior to ingress upgrade", IncludeRAM: false, SizeGiB: 12.4, CreatedAt: ts(60 * 18), CreatedBy: "elena.vance@company.internal"},
				{ID: "snp-101-2", Name: "release-2026-12", Description: "Stable release snapshot with RAM state", IncludeRAM: true, SizeGiB: 28.9, CreatedAt: ts(60 * 72), CreatedBy: "marcus.chen@company.internal"},
			},
			Backups:   []VMBackup{{ID: "bkp-101-1", Archive: "vzdump-qemu-101-2026_12_27-02_00.vma.zst", Storage: "pbs-backup-01", Mode: "snapshot", SizeGiB: 84.2, CreatedAt: ts(60 * 10), Status: "verified"}},
			RRDSeries: makeSeries(48, 64, 240, 195, 2200, true), CreatedAt: ts(60 * 24 * 60),
		},
		{
			ID: "vm-102", VMID: 102, Name: "ml-gpu-worker-01", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-03",
			Status: "running", OS: "Ubuntu 24.04 + CUDA 12.6", ImageID: "img-cuda-ai", Flavor: "g16.gpu", VCPU: 16, Sockets: 2, Cores: 8, CPUType: "host", MemoryGiB: 64,
			BootOrder: "scsi0;ide2;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-102-0", Name: "scsi0", Storage: "ceph-nvme-01", SizeGiB: 500, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnprod01", Bridge: "vmbr110", MAC: "BC:24:11:0A:10:02", IPv4: "10.110.1.24", IPv6: "fd10:110::24", RateLimit: "25 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.110.1.24", Tags: []string{"gpu", "ml", "pci-passthrough"},
			FirewallGroupID: "sg-internal-app", SSHKeyIDs: []string{"key-prod-1"}, CloudInitUser: "ubuntu",
			HAState: "ignored", QEMUAgent: true, UptimeSec: 691400, CPUUsagePct: 79.6, MemUsagePct: 81.2, DiskReadIOPS: 2940, DiskWriteIOPS: 1620, NetRxMbps: 618.4, NetTxMbps: 344.2,
			Notes: "GPU inference worker with PCIe passthrough enabled.",
			Snapshots: []VMSnapshot{{ID: "snp-102-1", Name: "cuda-12-6-baseline", Description: "Golden NVIDIA driver state", IncludeRAM: false, SizeGiB: 22.1, CreatedAt: ts(60 * 96), CreatedBy: "elena.vance@company.internal"}},
			RRDSeries: makeSeries(78, 80, 610, 340, 4400, true), CreatedAt: ts(60 * 24 * 34),
		},
		{
			ID: "vm-103", VMID: 103, Name: "api-gateway-01", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-01",
			Status: "running", OS: "Debian 13 Minimal", ImageID: "img-debian-13", Flavor: "b4.standard", VCPU: 4, Sockets: 1, Cores: 4, CPUType: "x86-64-v2-AES", MemoryGiB: 16,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-103-0", Name: "scsi0", Storage: "ceph-nvme-01", SizeGiB: 80, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnprod01", Bridge: "vmbr110", MAC: "BC:24:11:0A:10:03", IPv4: "10.110.2.10", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.110.2.10", PublicIP: "198.51.100.28", Tags: []string{"prod", "api", "critical"},
			FirewallGroupID: "sg-web-ingress", SSHKeyIDs: []string{"key-prod-1", "key-prod-2"}, CloudInitUser: "debian",
			HAState: "started", QEMUAgent: true, UptimeSec: 2918400, CPUUsagePct: 24.1, MemUsagePct: 49.8, DiskReadIOPS: 420, DiskWriteIOPS: 310, NetRxMbps: 84.5, NetTxMbps: 112.2,
			Notes: "Core REST API gateway backing customer mobile and web traffic.",
			RRDSeries: makeSeries(24, 50, 82, 110, 720, true), CreatedAt: ts(60 * 24 * 75),
		},
		{
			ID: "vm-104", VMID: 104, Name: "ci-runner-04", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-02",
			Status: "stopped", OS: "Ubuntu 24.04 LTS", ImageID: "img-ubuntu-2404", Flavor: "c4.medium", VCPU: 4, Sockets: 1, Cores: 4, CPUType: "host", MemoryGiB: 8,
			BootOrder: "scsi0;ide2;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-104-0", Name: "scsi0", Storage: "zfs-local-01", SizeGiB: 100, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnprod02", Bridge: "vmbr112", MAC: "BC:24:11:0A:10:04", IPv4: "10.112.0.44", RateLimit: "1 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.112.0.44", Tags: []string{"ci", "ephemeral"},
			FirewallGroupID: "sg-internal-app", SSHKeyIDs: []string{"key-prod-2"}, CloudInitUser: "runner",
			HAState: "disabled", QEMUAgent: true, UptimeSec: 0, Notes: "Parked between build pipelines to conserve compute quota.",
			RRDSeries: makeSeries(0, 0, 0, 0, 0, false), CreatedAt: ts(60 * 24 * 12),
		},
		{
			ID: "vm-105", VMID: 105, Name: "k8s-worker-02", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-02",
			Status: "suspended", OS: "Talos Linux 1.9.3", ImageID: "img-talos-k8s", Flavor: "c8.medium", VCPU: 8, Sockets: 1, Cores: 8, CPUType: "host", MemoryGiB: 16,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-105-0", Name: "scsi0", Storage: "ceph-nvme-01", SizeGiB: 160, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnprod01", Bridge: "vmbr110", MAC: "BC:24:11:0A:10:05", IPv4: "10.110.3.22", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.110.3.22", Tags: []string{"kubernetes", "worker"},
			FirewallGroupID: "sg-internal-app", SSHKeyIDs: []string{"key-prod-1"}, CloudInitUser: "talos",
			HAState: "started", QEMUAgent: false, Notes: "Paused pending host kernel maintenance window.",
			RRDSeries: makeSeries(0, 0, 0, 0, 0, false), CreatedAt: ts(60 * 24 * 22),
		},
		{
			ID: "vm-201", VMID: 201, Name: "edge-proxy-01", TenantID: "ten-eng-platform", ClusterID: "cls-use1", Node: "pve-use-01",
			Status: "running", OS: "Rocky Linux 9.5", ImageID: "img-rocky-9", Flavor: "c8.large", VCPU: 8, Sockets: 1, Cores: 8, CPUType: "host", MemoryGiB: 32,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-201-0", Name: "scsi0", Storage: "ceph-ssd-east", SizeGiB: 200, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vneng01", Bridge: "vmbr120", MAC: "BC:24:11:0B:20:01", IPv4: "10.120.1.10", RateLimit: "25 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.120.1.10", PublicIP: "203.0.113.51", Tags: []string{"edge", "prod"},
			FirewallGroupID: "sg-eng-shared", SSHKeyIDs: []string{"key-eng-1"}, CloudInitUser: "ops",
			HAState: "started", QEMUAgent: true, UptimeSec: 2145600, CPUUsagePct: 36.4, MemUsagePct: 58.1, DiskReadIOPS: 780, DiskWriteIOPS: 510, NetRxMbps: 842.0, NetTxMbps: 915.4,
			Notes: "Regional reverse proxy and WireGuard VPN concentrator.",
			Snapshots: []VMSnapshot{{ID: "snp-201-1", Name: "pre-route-change", Description: "Before BGP route policy update", IncludeRAM: false, SizeGiB: 9.8, CreatedAt: ts(60 * 30), CreatedBy: "priya.nair@company.internal"}},
			RRDSeries: makeSeries(36, 58, 840, 910, 1290, true), CreatedAt: ts(60 * 24 * 58),
		},
		{
			ID: "vm-202", VMID: 202, Name: "bgp-controller-01", TenantID: "ten-eng-platform", ClusterID: "cls-use1", Node: "pve-use-02",
			Status: "running", OS: "Debian 13 Minimal", ImageID: "img-debian-13", Flavor: "b4.standard", VCPU: 4, Sockets: 1, Cores: 4, CPUType: "host", MemoryGiB: 16,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-202-0", Name: "scsi0", Storage: "ceph-ssd-east", SizeGiB: 100, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vneng01", Bridge: "vmbr120", MAC: "BC:24:11:0B:20:02", IPv4: "10.120.1.20", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.120.1.20", Tags: []string{"routing", "evpn"},
			FirewallGroupID: "sg-eng-shared", SSHKeyIDs: []string{"key-eng-1"}, CloudInitUser: "ops",
			HAState: "started", QEMUAgent: true, UptimeSec: 1620400, CPUUsagePct: 18.9, MemUsagePct: 41.2, DiskReadIOPS: 210, DiskWriteIOPS: 140, NetRxMbps: 112.4, NetTxMbps: 108.1,
			Notes: "FRR route reflector for EVPN fabric.",
			RRDSeries: makeSeries(19, 41, 110, 108, 350, true), CreatedAt: ts(60 * 24 * 41),
		},
		{
			ID: "vm-203", VMID: 203, Name: "metrics-ingest-01", TenantID: "ten-eng-platform", ClusterID: "cls-usw1", Node: "pve-usw-01",
			Status: "running", OS: "Ubuntu 24.04 LTS", ImageID: "img-ubuntu-2404", Flavor: "c8.large", VCPU: 8, Sockets: 1, Cores: 8, CPUType: "host", MemoryGiB: 32,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-203-0", Name: "scsi0", Storage: "ceph-nvme-01", SizeGiB: 1000, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vneng02", Bridge: "vmbr122", MAC: "BC:24:11:0B:20:03", IPv4: "10.122.0.15", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.122.0.15", Tags: []string{"observability", "prometheus"},
			FirewallGroupID: "sg-eng-shared", SSHKeyIDs: []string{"key-eng-1"}, CloudInitUser: "ops",
			HAState: "started", QEMUAgent: true, UptimeSec: 942000, CPUUsagePct: 52.3, MemUsagePct: 72.4, DiskReadIOPS: 960, DiskWriteIOPS: 1840, NetRxMbps: 318.2, NetTxMbps: 64.9,
			Notes: "VictoriaMetrics / Prometheus remote-write ingest node.",
			RRDSeries: makeSeries(52, 72, 315, 65, 2800, true), CreatedAt: ts(60 * 24 * 28),
		},
		{
			ID: "vm-204", VMID: 204, Name: "dns-resolver-02", TenantID: "ten-eng-platform", ClusterID: "cls-use1", Node: "pve-use-01",
			Status: "stopped", OS: "Debian 13 Minimal", ImageID: "img-debian-13", Flavor: "c2.small", VCPU: 2, Sockets: 1, Cores: 2, CPUType: "host", MemoryGiB: 4,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-204-0", Name: "scsi0", Storage: "ceph-ssd-east", SizeGiB: 40, Interface: "scsi", Boot: true, SSD: true}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vneng01", Bridge: "vmbr120", MAC: "BC:24:11:0B:20:04", IPv4: "10.120.2.53", RateLimit: "1 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.120.2.53", Tags: []string{"dns", "standby"},
			FirewallGroupID: "sg-eng-shared", SSHKeyIDs: []string{"key-eng-1"}, CloudInitUser: "ops",
			HAState: "disabled", QEMUAgent: true, Notes: "Cold standby internal DNS resolver.",
			RRDSeries: makeSeries(0, 0, 0, 0, 0, false), CreatedAt: ts(60 * 24 * 16),
		},
		{
			ID: "vm-301", VMID: 301, Name: "dw-archive-01", TenantID: "ten-analytics", ClusterID: "cls-euc1", Node: "pve-euc-01",
			Status: "running", OS: "Rocky Linux 9.5", ImageID: "img-rocky-9", Flavor: "c8.large", VCPU: 8, Sockets: 1, Cores: 8, CPUType: "host", MemoryGiB: 32,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-301-0", Name: "scsi0", Storage: "ceph-eu-01", SizeGiB: 2000, Interface: "scsi", Boot: true, SSD: false}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnanly01", Bridge: "vmbr130", MAC: "BC:24:11:0C:30:01", IPv4: "10.130.1.10", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.130.1.10", Tags: []string{"warehouse", "compliance"},
			FirewallGroupID: "sg-analytics-ro", SSHKeyIDs: []string{"key-anly-1"}, CloudInitUser: "analytics",
			HAState: "started", QEMUAgent: true, UptimeSec: 4120800, CPUUsagePct: 14.2, MemUsagePct: 55.6, DiskReadIOPS: 340, DiskWriteIOPS: 180, NetRxMbps: 42.1, NetTxMbps: 18.4,
			Notes: "Encrypted EU compliance data archive.",
			Backups:   []VMBackup{{ID: "bkp-301-1", Archive: "vzdump-qemu-301-2026_12_27-03_30.vma.zst", Storage: "ceph-eu-01", Mode: "snapshot", SizeGiB: 412.6, CreatedAt: ts(60 * 8), Status: "verified"}},
			RRDSeries: makeSeries(14, 55, 42, 18, 520, true), CreatedAt: ts(60 * 24 * 44),
		},
		{
			ID: "vm-302", VMID: 302, Name: "etl-worker-02", TenantID: "ten-analytics", ClusterID: "cls-euc1", Node: "pve-euc-01",
			Status: "running", OS: "Ubuntu 24.04 LTS", ImageID: "img-ubuntu-2404", Flavor: "b4.standard", VCPU: 4, Sockets: 1, Cores: 4, CPUType: "host", MemoryGiB: 16,
			BootOrder: "scsi0;net0", MountedISO: "none",
			Disks:     []VMDisk{{ID: "d-302-0", Name: "scsi0", Storage: "ceph-eu-01", SizeGiB: 200, Interface: "scsi", Boot: true, SSD: false}},
			Networks:  []VMNetwork{{Interface: "net0", VNet: "vnanly01", Bridge: "vmbr130", MAC: "BC:24:11:0C:30:02", IPv4: "10.130.1.24", RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
			IPAddress: "10.130.1.24", Tags: []string{"etl", "staging"},
			FirewallGroupID: "sg-analytics-ro", SSHKeyIDs: []string{"key-anly-1"}, CloudInitUser: "analytics",
			HAState: "started", QEMUAgent: true, UptimeSec: 1294000, CPUUsagePct: 28.4, MemUsagePct: 44.0, DiskReadIOPS: 120, DiskWriteIOPS: 95, NetRxMbps: 24.8, NetTxMbps: 21.2,
			Notes: "Nightly batch ETL staging worker.",
			RRDSeries: makeSeries(28, 44, 25, 21, 215, true), CreatedAt: ts(60 * 24 * 30),
		},
	}

	tasks := []TaskRecord{
		{ID: "tsk-1", UPID: "UPID:pve-usw-01:00148A2C:08A2F110:6770B112:qmsnapshot:101:cloudplatform@pve!api:", TenantID: "ten-prod-core", ClusterID: "cls-usw1", Node: "pve-usw-01", VMID: "vm-101", VMName: "web-ingress-01", Action: "snapshot.create", Status: "ok", Progress: 100, ActorEmail: "elena.vance@company.internal", StartedAt: ts(60 * 18), FinishedAt: ts(60*18 - 1), Log: []string{"Locking VM 101 config...", "Creating Ceph RBD snapshot 'pre-nginx-upgrade'", "TASK OK"}},
		{ID: "tsk-2", UPID: "UPID:pve-use-01:00093C11:05F11D40:6770C208:qmstart:201:cloudplatform@pve!east:", TenantID: "ten-eng-platform", ClusterID: "cls-use1", Node: "pve-use-01", VMID: "vm-201", VMName: "edge-proxy-01", Action: "vm.start", Status: "ok", Progress: 100, ActorEmail: "priya.nair@company.internal", StartedAt: ts(60 * 6), FinishedAt: ts(60*6 - 1), Log: []string{"Starting QEMU guest 201 on pve-use-01", "Guest agent online (10.120.1.10)", "TASK OK"}},
		{ID: "tsk-3", UPID: "UPID:pve-euc-01:0002B80F:02D4A912:6770D001:vzdump:301:cloudplatform@pve!eu:", TenantID: "ten-analytics", ClusterID: "cls-euc1", Node: "pve-euc-01", VMID: "vm-301", VMName: "dw-archive-01", Action: "backup.verify", Status: "ok", Progress: 100, ActorEmail: "system@company.internal", StartedAt: ts(60 * 8), FinishedAt: ts(60*8 - 5), Log: []string{"Verifying PBS chunk integrity", "Archive 412.6 GiB verified", "TASK OK"}},
	}

	audits := []AuditEvent{
		{ID: "aud-1", Timestamp: ts(14), TenantID: "ten-prod-core", ActorEmail: "elena.vance@company.internal", ActorSub: "ak-sub-8812", Role: "tenant_admin", Action: "auth.oidc.login", ResourceType: "session", ResourceID: "ses-8812", ResourceName: "Authentik SSO (PKCE S256)", SourceIP: "10.18.42.9", Result: "success", Detail: "Group claim mapped to pool-prod-core"},
		{ID: "aud-2", Timestamp: ts(60 * 18), TenantID: "ten-prod-core", ActorEmail: "elena.vance@company.internal", ActorSub: "ak-sub-8812", Role: "tenant_admin", Action: "vm.snapshot.create", ResourceType: "vm", ResourceID: "vm-101", ResourceName: "web-ingress-01", UPID: tasks[0].UPID, SourceIP: "10.18.42.9", Result: "success", Detail: "Created snapshot pre-nginx-upgrade"},
		{ID: "aud-3", Timestamp: ts(60 * 6), TenantID: "ten-eng-platform", ActorEmail: "priya.nair@company.internal", ActorSub: "ak-sub-4402", Role: "tenant_admin", Action: "vm.power.start", ResourceType: "vm", ResourceID: "vm-201", ResourceName: "edge-proxy-01", UPID: tasks[1].UPID, SourceIP: "10.30.11.4", Result: "success", Detail: "Started instance on pve-use-01"},
		{ID: "aud-4", Timestamp: ts(95), TenantID: "ten-analytics", ActorEmail: "soren.lind@company.internal", ActorSub: "ak-sub-1991", Role: "viewer", Action: "vm.power.stop", ResourceType: "vm", ResourceID: "vm-301", ResourceName: "dw-archive-01", SourceIP: "10.40.8.22", Result: "denied", Detail: "RBAC policy blocked power stop for viewer role"},
	}

	return StateData{
		Settings:      defaultSettings(),
		Tenants:       tenants,
		Clusters:      clusters,
		VMs:           vms,
		Networks:      networks,
		FirewallRules: firewallRules,
		SSHKeys:       sshKeys,
		Images:        images,
		Tasks:         tasks,
		AuditLogs:     audits,
		NextVMID:      400,
	}
}
