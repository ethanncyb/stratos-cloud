package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	metaKeySetupEnv         = "setup_env"
	metaKeySetupCompletedAt = "setup_completed_at"
)

func (s *Server) hasSuperAdminLocked() bool {
	for _, u := range s.store.data.Users {
		if u.Role == "super_admin" && u.Status == "active" && u.PasswordHash != "" {
			return true
		}
	}
	return false
}

func (s *Server) isSetupRequired() bool {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	return !s.hasSuperAdminLocked()
}

func formatSubnetCIDR(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return "10.10.0.0/24"
	}
	if strings.Contains(p, "/") {
		return p
	}
	parts := strings.Split(p, ".")
	if len(parts) == 3 {
		return p + ".0/24"
	}
	return p
}

func (s *Server) currentSetupEnvLocked() SetupEnvConfig {
	return SetupEnvConfig{
		ClusterName:          s.cfg.ProxmoxClusterName,
		DefaultRegion:        s.cfg.ProxmoxClusterName,
		DefaultStorage:       s.cfg.ProxmoxDefaultStorage,
		BackupStorage:        s.cfg.ProxmoxBackupStorage,
		DefaultBridge:        s.cfg.ProxmoxDefaultBridge,
		DefaultSubnet:        formatSubnetCIDR(s.cfg.ProxmoxDefaultSubnet),
		AuthentikIssuer:      s.cfg.AuthentikIssuerURL,
		AuthentikClientID:    s.cfg.AuthentikClientID,
		AuthentikRedirectURI: s.cfg.AuthentikRedirectURI,
		AuthentikGroupsClaim: s.cfg.AuthentikGroupsClaim,
		SuperAdminGroup:      s.cfg.AuthentikSuperAdminGrp,
	}
}

func (s *Server) applySetupEnvLocked(env SetupEnvConfig) {
	if v := strings.TrimSpace(env.ClusterName); v != "" {
		s.cfg.ProxmoxClusterName = v
	}
	if v := strings.TrimSpace(env.DefaultStorage); v != "" {
		s.cfg.ProxmoxDefaultStorage = v
	}
	if v := strings.TrimSpace(env.BackupStorage); v != "" {
		s.cfg.ProxmoxBackupStorage = v
	}
	if v := strings.TrimSpace(env.DefaultBridge); v != "" {
		s.cfg.ProxmoxDefaultBridge = v
	}
	if v := strings.TrimSpace(env.DefaultSubnet); v != "" {
		if norm := subnetPrefix(v, ""); norm != "" {
			s.cfg.ProxmoxDefaultSubnet = norm
		}
	}
	if v := strings.TrimRight(strings.TrimSpace(env.AuthentikIssuer), "/"); v != "" {
		s.cfg.AuthentikIssuerURL = v
	}
	if v := strings.TrimSpace(env.AuthentikClientID); v != "" {
		s.cfg.AuthentikClientID = v
	}
	if v := strings.TrimSpace(env.AuthentikRedirectURI); v != "" {
		s.cfg.AuthentikRedirectURI = v
	}
	if v := strings.TrimSpace(env.AuthentikGroupsClaim); v != "" {
		s.cfg.AuthentikGroupsClaim = v
	}
	if v := strings.TrimSpace(env.SuperAdminGroup); v != "" {
		s.cfg.AuthentikSuperAdminGrp = v
	}

	if s.auth != nil {
		s.auth.mu.Lock()
		s.auth.cfg.AuthentikIssuerURL = s.cfg.AuthentikIssuerURL
		s.auth.cfg.AuthentikClientID = s.cfg.AuthentikClientID
		s.auth.cfg.AuthentikRedirectURI = s.cfg.AuthentikRedirectURI
		s.auth.cfg.AuthentikGroupsClaim = s.cfg.AuthentikGroupsClaim
		s.auth.cfg.AuthentikSuperAdminGrp = s.cfg.AuthentikSuperAdminGrp
		s.auth.disc = nil
		s.auth.mu.Unlock()
	}
}

// loadSavedSetupEnv restores non-secret environment defaults persisted during first-time setup.
func (s *Server) loadSavedSetupEnv() {
	raw, ok := s.store.GetMetaKV(metaKeySetupEnv)
	if !ok || strings.TrimSpace(raw) == "" {
		return
	}
	var env SetupEnvConfig
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		log.Printf("warning: invalid saved setup_env in sqlite: %v", err)
		return
	}
	s.store.mu.Lock()
	s.applySetupEnvLocked(env)
	s.store.mu.Unlock()
	log.Printf("Applied saved setup environment overrides (cluster=%s, storage=%s, bridge=%s, subnet=%s)",
		env.ClusterName, env.DefaultStorage, env.DefaultBridge, env.DefaultSubnet)
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	hasAdmin := s.hasSuperAdminLocked()
	settings := s.store.data.Settings
	env := s.currentSetupEnvLocked()
	tenants := make([]SetupTenantSummary, 0, len(s.store.data.Tenants))
	for _, t := range s.store.data.Tenants {
		tenants = append(tenants, SetupTenantSummary{
			ID: t.ID, Name: t.Name, ProxmoxPool: t.ProxmoxPool, Region: t.Region,
		})
	}
	storageSet := make(map[string]bool)
	storages := make([]string, 0)
	backupStorages := make([]string, 0)
	bkpSet := make(map[string]bool)
	for _, c := range s.store.data.Clusters {
		for _, sp := range c.StoragePools {
			if !sp.Available {
				continue
			}
			if (strings.Contains(sp.Content, "images") || sp.Content == "") && !storageSet[sp.Name] {
				storageSet[sp.Name] = true
				storages = append(storages, sp.Name)
			}
			if strings.Contains(sp.Content, "backup") && !bkpSet[sp.Name] {
				bkpSet[sp.Name] = true
				backupStorages = append(backupStorages, sp.Name)
			}
		}
	}
	bridgeSet := make(map[string]bool)
	bridges := make([]string, 0)
	for _, n := range s.store.data.Networks {
		if n.VNet != "" && !bridgeSet[n.VNet] {
			bridgeSet[n.VNet] = true
			bridges = append(bridges, n.VNet)
		}
	}
	s.store.mu.RUnlock()

	completedAt, _ := s.store.GetMetaKV(metaKeySetupCompletedAt)

	writeJSON(w, http.StatusOK, map[string]any{
		"setupRequired":       !hasAdmin,
		"hasAdminAccount":     hasAdmin,
		"setupCompletedAt":    completedAt,
		"proxmoxMode":         s.cfg.ProxmoxMode,
		"proxmoxUrl":          s.cfg.ProxmoxURL,
		"proxmoxTokenId":      s.cfg.ProxmoxTokenID,
		"proxmoxTlsVerify":    !s.cfg.ProxmoxTLSSkipVerify || s.cfg.ProxmoxCABundle != "",
		"mcpEnabled":          s.cfg.MCPEnabled,
		"mcpServerUrl":        s.cfg.MCPServerURL,
		"authMode":            s.cfg.AuthMode,
		"environment":         env,
		"settings":            settings,
		"tenants":             tenants,
		"detectedStorages":    storages,
		"detectedBackups":     backupStorages,
		"detectedBridges":     bridges,
	})
}

func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		// Step 1: Administrator account
		AdminName     string `json:"adminName"`
		AdminEmail    string `json:"adminEmail"`
		AdminPassword string `json:"adminPassword"`

		// Step 2: Platform & branding
		PlatformTitle       string `json:"platformTitle"`
		PlatformSubtitle    string `json:"platformSubtitle"`
		PrimaryDomain       string `json:"primaryDomain"`
		SupportEmail        string `json:"supportEmail"`
		SessionTimeoutHours int    `json:"sessionTimeoutHours"`

		// Step 3: Environment & Proxmox defaults (non-secret)
		ClusterName    string `json:"clusterName"`
		DefaultStorage string `json:"defaultStorage"`
		BackupStorage  string `json:"backupStorage"`
		DefaultBridge  string `json:"defaultBridge"`
		DefaultSubnet  string `json:"defaultSubnet"`

		// Step 4: Auth policy
		AllowLocalLogin      *bool  `json:"allowLocalLogin"`
		AllowLocalSignup     *bool  `json:"allowLocalSignup"`
		AuthentikEnabled     *bool  `json:"authentikEnabled"`
		AuthentikIssuer      string `json:"authentikIssuer"`
		AuthentikClientID    string `json:"authentikClientId"`
		AuthentikRedirectURI string `json:"authentikRedirectUri"`
		AuthentikGroupsClaim string `json:"authentikGroupsClaim"`
		SuperAdminGroup      string `json:"superAdminGroup"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid setup payload")
		return
	}

	req.AdminName = strings.TrimSpace(req.AdminName)
	req.AdminEmail = strings.ToLower(strings.TrimSpace(req.AdminEmail))
	req.DefaultSubnet = strings.TrimSpace(req.DefaultSubnet)
	req.AuthentikIssuer = strings.TrimSpace(req.AuthentikIssuer)
	req.AuthentikRedirectURI = strings.TrimSpace(req.AuthentikRedirectURI)

	if len(req.AdminName) < 2 || len(req.AdminName) > 80 {
		writeError(w, http.StatusBadRequest, "Administrator name must be 2–80 characters")
		return
	}
	if !strings.Contains(req.AdminEmail, "@") || !strings.Contains(req.AdminEmail, ".") {
		writeError(w, http.StatusBadRequest, "Please enter a valid administrator email address")
		return
	}
	if len(req.AdminPassword) < 10 {
		writeError(w, http.StatusBadRequest, "Administrator password must be at least 10 characters")
		return
	}
	if req.DefaultSubnet != "" && subnetPrefix(req.DefaultSubnet, "") == "" {
		writeError(w, http.StatusBadRequest, "Default VM subnet must be a valid IPv4 CIDR (e.g. 10.10.0.0/24)")
		return
	}
	if req.AuthentikIssuer != "" && !isValidHTTPURL(req.AuthentikIssuer) {
		writeError(w, http.StatusBadRequest, "Authentik issuer URL must start with http:// or https://")
		return
	}
	if req.AuthentikRedirectURI != "" && !isValidHTTPURL(req.AuthentikRedirectURI) {
		writeError(w, http.StatusBadRequest, "Authentik redirect URI must start with http:// or https://")
		return
	}

	hash, err := HashPassword(req.AdminPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to hash administrator password")
		return
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)

	s.store.mu.Lock()
	if s.hasSuperAdminLocked() {
		s.store.mu.Unlock()
		writeError(w, http.StatusConflict, "First-time setup is already completed; an administrator account already exists")
		return
	}
	for _, u := range s.store.data.Users {
		if strings.EqualFold(u.Email, req.AdminEmail) {
			s.store.mu.Unlock()
			writeError(w, http.StatusConflict, "An account with that email already exists")
			return
		}
	}

	// Ensure at least one project exists so the new super admin has a valid active tenant.
	if len(s.store.data.Tenants) == 0 {
		s.store.data.Tenants = append(s.store.data.Tenants, Tenant{
			ID: "ten-prod-core", Name: "Production Core", Slug: "prod-core",
			Description: "Default primary project created during first-time setup.",
			ProxmoxPool: "pool-prod-core", AuthentikGroup: "cloud-prod-admins",
			Region: s.cfg.ProxmoxClusterName, Status: "active",
			Quota:     ResourceQuota{VCPU: 64, MemoryGiB: 256, StorageGiB: 4000, VMs: 25, VPCs: 8},
			Members:   []TenantMember{},
			CreatedAt: nowStr,
		})
	}
	allTenantIDs := make([]string, 0, len(s.store.data.Tenants))
	for _, t := range s.store.data.Tenants {
		allTenantIDs = append(allTenantIDs, t.ID)
	}

	// Update platform settings
	st := s.store.data.Settings
	if v := strings.TrimSpace(req.PlatformTitle); v != "" {
		st.PlatformTitle = v
	}
	if v := strings.TrimSpace(req.PlatformSubtitle); v != "" {
		st.PlatformSubtitle = v
	}
	if v := strings.TrimSpace(req.PrimaryDomain); v != "" {
		st.PrimaryDomain = v
	}
	if v := strings.TrimSpace(req.SupportEmail); v != "" {
		st.SupportEmail = v
	}
	if req.SessionTimeoutHours >= 1 && req.SessionTimeoutHours <= 168 {
		st.SessionTimeoutHours = req.SessionTimeoutHours
	}
	if req.AllowLocalLogin != nil {
		st.AllowLocalLogin = *req.AllowLocalLogin
	}
	if req.AllowLocalSignup != nil {
		st.AllowLocalSignup = *req.AllowLocalSignup
	}
	if req.AuthentikEnabled != nil {
		st.AuthentikEnabled = *req.AuthentikEnabled
	}
	// Never lock the newly created local super admin out of the console.
	if !st.AllowLocalLogin {
		st.AllowLocalLogin = true
	}
	st.UpdatedAt = nowStr
	st.UpdatedBy = req.AdminEmail
	s.store.data.Settings = st

	// Persist and apply non-secret environment defaults
	env := s.currentSetupEnvLocked()
	if v := strings.TrimSpace(req.ClusterName); v != "" {
		env.ClusterName = v
		env.DefaultRegion = v
	}
	if v := strings.TrimSpace(req.DefaultStorage); v != "" {
		env.DefaultStorage = v
	}
	if v := strings.TrimSpace(req.BackupStorage); v != "" {
		env.BackupStorage = v
	}
	if v := strings.TrimSpace(req.DefaultBridge); v != "" {
		env.DefaultBridge = v
	}
	if req.DefaultSubnet != "" {
		env.DefaultSubnet = formatSubnetCIDR(subnetPrefix(req.DefaultSubnet, "10.10.0"))
	}
	if req.AuthentikIssuer != "" {
		env.AuthentikIssuer = req.AuthentikIssuer
	}
	if v := strings.TrimSpace(req.AuthentikClientID); v != "" {
		env.AuthentikClientID = v
	}
	if req.AuthentikRedirectURI != "" {
		env.AuthentikRedirectURI = req.AuthentikRedirectURI
	}
	if v := strings.TrimSpace(req.AuthentikGroupsClaim); v != "" {
		env.AuthentikGroupsClaim = v
	}
	if v := strings.TrimSpace(req.SuperAdminGroup); v != "" {
		env.SuperAdminGroup = v
	}
	s.applySetupEnvLocked(env)

	// Create local Super Admin account
	userID := fmt.Sprintf("usr-admin-%d", time.Now().UnixNano())
	adminUser := LocalUser{
		ID:           userID,
		Email:        req.AdminEmail,
		Name:         req.AdminName,
		PasswordHash: hash,
		Role:         "super_admin",
		TenantIDs:    allTenantIDs,
		AuthProvider: "local",
		Status:       "active",
		CreatedAt:    nowStr,
		LastLoginAt:  nowStr,
	}
	s.store.data.Users = append(s.store.data.Users, adminUser)

	// Ensure admin appears on default tenant members list
	s.store.data.Tenants[0].Members = append(s.store.data.Tenants[0].Members, TenantMember{
		Email: adminUser.Email, Name: adminUser.Name, Role: "super_admin", Source: "local", LastLoginAt: nowStr,
	})

	s.store.AddAudit(AuditEvent{
		TenantID: allTenantIDs[0], ActorEmail: adminUser.Email, ActorSub: userID, Role: "super_admin",
		Action: "platform.setup.complete", ResourceType: "settings", ResourceID: "global",
		ResourceName: st.PlatformTitle, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Completed first-time setup (cluster=%s, storage=%s, bridge=%s, subnet=%s)",
			env.ClusterName, env.DefaultStorage, env.DefaultBridge, env.DefaultSubnet),
	})

	if !s.saveOrError(w) {
		s.store.mu.Unlock()
		return
	}
	if rawEnv, err := json.Marshal(env); err == nil {
		if err := s.store.SetMetaKV(metaKeySetupEnv, string(rawEnv)); err != nil {
			log.Printf("warning: failed to persist setup_env: %v", err)
		}
	}
	if err := s.store.SetMetaKV(metaKeySetupCompletedAt, nowStr); err != nil {
		log.Printf("warning: failed to persist setup_completed_at: %v", err)
	}
	ttl := st.SessionTimeoutHours
	s.store.mu.Unlock()

	sess, err := s.auth.CreateSession(UserSession{
		Sub: userID, Email: adminUser.Email, Name: adminUser.Name, Role: "super_admin",
		TenantIDs: allTenantIDs, ActiveTenantID: allTenantIDs[0], AuthProvider: "local",
		Groups: []string{s.cfg.AuthentikSuperAdminGrp},
	}, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Setup completed, but failed to create session")
		return
	}
	s.auth.SetSessionCookie(w, sess, ttl)

	writeJSON(w, http.StatusCreated, map[string]any{
		"user":             sess,
		"setupCompletedAt": nowStr,
		"environment":      env,
		"settings":         st,
	})
}
