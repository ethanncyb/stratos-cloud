package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstTimeSetupWizardAndLockdown(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "setup.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.ProxmoxMode = "live"
	cfg.ProxmoxURL = "https://10.168.30.30:8006"
	cfg.ProxmoxTokenID = "cloudplatform@pve!test"
	cfg.ProxmoxTokenSecret = "SUPER_SECRET_NEVER_EXPOSE"
	cfg.SessionSecret = "SESSION_SECRET_NEVER_EXPOSE"
	cfg.MCPAuthTokenAdmin = "MCP_ADMIN_SECRET_NEVER_EXPOSE"
	cfg.ProxmoxClusterName = "pve-lab"
	cfg.ProxmoxDefaultStorage = "local-lvm"
	cfg.ProxmoxBackupStorage = "hdd-ext4-5tb"
	cfg.ProxmoxDefaultBridge = "vmbr0"
	cfg.ProxmoxDefaultSubnet = "10.168.30"

	store := NewStore(dbFile, cfg)
	defer store.Close()
	auth := NewAuthManager(cfg)
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: NewProxmoxClient(cfg), relay: NewConsoleRelay(), mcp: NewMCPClient(cfg), chatConfirm: NewChatConfirmStore()}
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	// 1. Health reports setupRequired=true on fresh DB
	resp, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("health GET failed: %v", err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	resp.Body.Close()
	if health["setupRequired"] != true {
		t.Fatalf("expected setupRequired=true on fresh DB, got %v", health["setupRequired"])
	}

	// 2. Setup status exposes defaults without leaking ANY secrets
	resp, err = http.Get(ts.URL + "/api/v1/setup/status")
	if err != nil {
		t.Fatalf("setup/status GET failed: %v", err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	resp.Body.Close()
	rawStatus := buf.String()
	for _, secret := range []string{"SUPER_SECRET_NEVER_EXPOSE", "SESSION_SECRET_NEVER_EXPOSE", "MCP_ADMIN_SECRET_NEVER_EXPOSE"} {
		if strings.Contains(rawStatus, secret) {
			t.Fatalf("setup/status leaked secret %q!", secret)
		}
	}
	var st map[string]any
	if err := json.Unmarshal(buf.Bytes(), &st); err != nil {
		t.Fatalf("decode setup status: %v", err)
	}
	if st["setupRequired"] != true {
		t.Fatalf("expected setup/status setupRequired=true, got %v", st["setupRequired"])
	}

	// 3. Reject weak password / invalid subnet
	badPayload := `{"adminName":"Admin","adminEmail":"admin@example.com","adminPassword":"short","defaultSubnet":"bad-cidr"}`
	resp, err = http.Post(ts.URL+"/api/v1/setup/complete", "application/json", bytes.NewBufferString(badPayload))
	if err != nil {
		t.Fatalf("bad setup POST failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d", resp.StatusCode)
	}

	badSubnet := `{"adminName":"Admin","adminEmail":"admin@example.com","adminPassword":"very-strong-password-123","defaultSubnet":"999.1.1.0/24"}`
	resp, err = http.Post(ts.URL+"/api/v1/setup/complete", "application/json", bytes.NewBufferString(badSubnet))
	if err != nil {
		t.Fatalf("bad subnet setup POST failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid subnet, got %d", resp.StatusCode)
	}

	// 4. Complete first-time setup
	allowSignup := false
	akEnabled := false
	payload, _ := json.Marshal(map[string]any{
		"adminName":           "Site Admin",
		"adminEmail":          "siteadmin@example.com",
		"adminPassword":       "very-strong-password-123",
		"platformTitle":       "Acme Cloud",
		"platformSubtitle":    "Lab Control Plane",
		"primaryDomain":       "cloud.acme.internal",
		"supportEmail":        "ops@acme.internal",
		"sessionTimeoutHours": 24,
		"clusterName":         "pve-main",
		"defaultStorage":      "fast-nvme",
		"backupStorage":       "hdd-ext4-5tb",
		"defaultBridge":       "vmbr0",
		"defaultSubnet":       "10.168.40.0/24",
		"allowLocalLogin":     false, // must be forced true so new admin isn't locked out
		"allowLocalSignup":    allowSignup,
		"authentikEnabled":    akEnabled,
	})
	resp, err = http.Post(ts.URL+"/api/v1/setup/complete", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("setup/complete POST failed: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		var errBuf bytes.Buffer
		_, _ = errBuf.ReadFrom(resp.Body)
		resp.Body.Close()
		t.Fatalf("expected 201 from setup/complete, got %d: %s", resp.StatusCode, errBuf.String())
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie to be set after setup/complete")
	}

	// 5. Health now reports setupRequired=false and AllowLocalLogin remains true
	resp, err = http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("health GET failed: %v", err)
	}
	health = nil
	_ = json.NewDecoder(resp.Body).Decode(&health)
	resp.Body.Close()
	if health["setupRequired"] != false || health["hasAdminAccount"] != true {
		t.Fatalf("expected setupRequired=false & hasAdminAccount=true, got %v", health)
	}
	if health["allowLocalLogin"] != true {
		t.Fatalf("expected allowLocalLogin forced true so admin cannot lock themselves out")
	}

	// 6. Second setup attempt must be blocked with 409 Conflict
	resp, err = http.Post(ts.URL+"/api/v1/setup/complete", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("second setup POST failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict after setup completed, got %d", resp.StatusCode)
	}

	// 7. New admin can log in via /api/v1/auth/login
	loginBody := `{"email":"siteadmin@example.com","password":"very-strong-password-123"}`
	resp, err = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(loginBody))
	if err != nil {
		t.Fatalf("login POST failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login for new super_admin, got %d", resp.StatusCode)
	}
	var loginRes struct {
		User UserSession `json:"user"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()
	if loginRes.User.Role != "super_admin" {
		t.Fatalf("expected super_admin role, got %s", loginRes.User.Role)
	}

	// 8. Saved environment overrides reload cleanly across server restart
	cfg2 := LoadConfig()
	cfg2.DatabaseURL = dbFile
	store2 := NewStore(dbFile, cfg2)
	defer store2.Close()
	srv2 := &Server{cfg: cfg2, store: store2, auth: NewAuthManager(cfg2)}
	srv2.loadSavedSetupEnv()
	if srv2.cfg.ProxmoxDefaultStorage != "fast-nvme" || srv2.cfg.ProxmoxDefaultSubnet != "10.168.40" || srv2.cfg.ProxmoxClusterName != "pve-main" {
		t.Fatalf("expected saved setup_env overrides to reload, got storage=%s subnet=%s cluster=%s",
			srv2.cfg.ProxmoxDefaultStorage, srv2.cfg.ProxmoxDefaultSubnet, srv2.cfg.ProxmoxClusterName)
	}
	if !srv2.hasSuperAdminLocked() {
		t.Fatal("expected hasSuperAdminLocked() true after reload")
	}
}
