package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Server struct {
	cfg         Config
	store       *Store
	auth        *AuthManager
	pve         *ProxmoxClient
	relay       *ConsoleRelay
	mcp         *MCPClient
	chatConfirm *ChatConfirmStore
	syncMu      sync.Mutex
}

func (s *Server) isLiveProxmox() bool {
	return s.cfg.ProxmoxMode == "live" && s.cfg.ProxmoxTokenSecret != ""
}

// verifyLivePoolLocked enforces live Proxmox resource pool containment before
// executing any VM lifecycle mutation (defense-in-depth beyond DB tenant checks).
func (s *Server) verifyLivePoolLocked(w http.ResponseWriter, r *http.Request, sess *UserSession, vm *VM) bool {
	if !s.isLiveProxmox() {
		return true
	}
	tenant := s.findTenantLocked(vm.TenantID)
	if tenant == nil || tenant.ProxmoxPool == "" {
		writeError(w, http.StatusForbidden, "Project has no assigned Proxmox resource pool")
		return false
	}
	inPool, err := s.pve.VerifyPoolContainsVM(tenant.ProxmoxPool, vm.VMID)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to verify pool membership: %v", err))
		return false
	}
	if !inPool {
		s.store.AddAudit(AuditEvent{
			TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
			Action: "vm.pool.denied", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
			SourceIP: clientIP(r), Result: "denied",
			Detail: fmt.Sprintf("Live pool check failed: VMID %d not in pool %s", vm.VMID, tenant.ProxmoxPool),
		})
		_ = s.store.saveLocked()
		writeError(w, http.StatusForbidden, "Access denied: VM is not a member of your project pool")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func (s *Server) sessionTTLHours() int {
	s.store.mu.RLock()
	h := s.store.data.Settings.SessionTimeoutHours
	s.store.mu.RUnlock()
	if h < 1 || h > 168 {
		return 12
	}
	return h
}

func (s *Server) saveOrError(w http.ResponseWriter) bool {
	if err := s.store.saveLocked(); err != nil {
		log.Printf("sqlite persist error: %v", err)
		writeError(w, http.StatusInternalServerError, "Failed to persist state to database")
		return false
	}
	return true
}

func (s *Server) isOriginAllowed(origin string) bool {
	if origin == "" || s.cfg.AllowedOrigin == "" {
		return false
	}
	for _, entry := range strings.Split(s.cfg.AllowedOrigin, ",") {
		candidate := strings.TrimSpace(entry)
		if candidate != "" && candidate != "*" && strings.EqualFold(candidate, origin) {
			return true
		}
	}
	return false
}

func (s *Server) securityAndCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		origin := r.Header.Get("Origin")
		if s.isOriginAllowed(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Tenant-Id")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(fn func(http.ResponseWriter, *http.Request, *UserSession)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.auth.GetSessionFromRequest(r)
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		if headerTenant := strings.TrimSpace(r.Header.Get("X-Tenant-Id")); headerTenant != "" && headerTenant != sess.ActiveTenantID {
			if s.canAccessTenant(sess, headerTenant) {
				sess.ActiveTenantID = headerTenant
			}
		}
		fn(w, r, sess)
	}
}

func (s *Server) canAccessTenant(sess *UserSession, tenantID string) bool {
	if sess.Role == "super_admin" {
		return true
	}
	for _, id := range sess.TenantIDs {
		if id == tenantID {
			return true
		}
	}
	return false
}

func canWrite(sess *UserSession) bool {
	return sess.Role == "super_admin" || sess.Role == "tenant_admin" || sess.Role == "operator"
}

func canAdminTenant(sess *UserSession) bool {
	return sess.Role == "super_admin" || sess.Role == "tenant_admin"
}

func makeUPID(node, action string, vmid int) string {
	return fmt.Sprintf("UPID:%s:%08X:%08X:%08X:%s:%d:cloudplatform@pve!api:", node, time.Now().Unix()&0xfffffff, vmid*991, time.Now().UnixNano()&0xfffffff, action, vmid)
}

func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		return strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	return strings.Split(r.RemoteAddr, ":")[0]
}

func isSafeLogoURL(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 2_200_000 {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(raw))
	// Reject SVG data URLs to eliminate stored XSS via inline script/event handlers.
	for _, prefix := range []string{
		"data:image/png;base64,",
		"data:image/jpeg;base64,",
		"data:image/webp;base64,",
		"data:image/gif;base64,",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || (strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//")) {
		return true
	}
	return false
}

func totalDiskGiB(vm *VM) int {
	sum := 0
	for _, d := range vm.Disks {
		sum += d.SizeGiB
	}
	return sum
}

func (s *Server) findTenantLocked(tenantID string) *Tenant {
	for i := range s.store.data.Tenants {
		if s.store.data.Tenants[i].ID == tenantID {
			return &s.store.data.Tenants[i]
		}
	}
	return nil
}

func (s *Server) findVM(vmID string) (int, *VM) {
	for i := range s.store.data.VMs {
		if s.store.data.VMs[i].ID == vmID {
			return i, &s.store.data.VMs[i]
		}
	}
	return -1, nil
}

func (s *Server) checkQuotaLocked(tenantID string, addVMs, addVCPU, addMemGiB, addDiskGiB int) error {
	tenant := s.findTenantLocked(tenantID)
	if tenant == nil {
		return errors.New("project not found")
	}
	usage := s.store.ComputeUsage(tenant.ID)
	if addVMs > 0 && usage.VMs+addVMs > tenant.Quota.VMs {
		return fmt.Errorf("quota exceeded: max %d VMs in %s", tenant.Quota.VMs, tenant.Name)
	}
	if addVCPU > 0 && usage.VCPU+addVCPU > tenant.Quota.VCPU {
		return fmt.Errorf("quota exceeded: %d/%d vCPU available", tenant.Quota.VCPU-usage.VCPU, tenant.Quota.VCPU)
	}
	if addMemGiB > 0 && usage.MemoryGiB+addMemGiB > tenant.Quota.MemoryGiB {
		return fmt.Errorf("quota exceeded: %d/%d GiB RAM available", tenant.Quota.MemoryGiB-usage.MemoryGiB, tenant.Quota.MemoryGiB)
	}
	if addDiskGiB > 0 && usage.StorageGiB+addDiskGiB > tenant.Quota.StorageGiB {
		return fmt.Errorf("quota exceeded: %d/%d GiB storage available", tenant.Quota.StorageGiB-usage.StorageGiB, tenant.Quota.StorageGiB)
	}
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	st := s.store.data.Settings
	hasAdmin := s.hasSuperAdminLocked()
	s.store.mu.RUnlock()
	sess := s.auth.GetSessionFromRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"service":               "stratos-cloud-api",
		"database":              "sqlite-wal",
		"authenticated":         sess != nil,
		"setupRequired":         !hasAdmin,
		"hasAdminAccount":       hasAdmin,
		"proxmoxMode":           s.cfg.ProxmoxMode,
		"authMode":              s.cfg.AuthMode,
		"authAllowDemoFallback": s.cfg.AuthAllowDemoFallback,
		"allowLocalLogin":       s.cfg.AuthAllowLocalLogin && st.AllowLocalLogin,
		"allowLocalSignup":      s.cfg.AuthAllowSignup && st.AllowLocalSignup,
		"authentikEnabled":      st.AuthentikEnabled,
		"authentikIssuer":       s.cfg.AuthentikIssuerURL,
		"authentikClientId":     s.cfg.AuthentikClientID,
		"authentikRedirectUri":  s.cfg.AuthentikRedirectURI,
		"authentikGroupsClaim":  s.cfg.AuthentikGroupsClaim,
		"superAdminGroup":       s.cfg.AuthentikSuperAdminGrp,
		"branding":              st,
		"timestamp":             time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handlePublicSettings(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	st := s.store.data.Settings
	s.store.mu.RUnlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	s.store.mu.RLock()
	st := s.store.data.Settings
	s.store.mu.RUnlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if sess.Role != "super_admin" {
		writeError(w, http.StatusForbidden, "Only Super Administrators can update platform settings")
		return
	}
	var req PlatformSettings
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid settings payload")
		return
	}
	req.PlatformTitle = strings.TrimSpace(req.PlatformTitle)
	if req.PlatformTitle == "" {
		writeError(w, http.StatusBadRequest, "Platform title is required")
		return
	}
	if req.SessionTimeoutHours < 1 || req.SessionTimeoutHours > 168 {
		req.SessionTimeoutHours = 12
	}
	req.LogoDataURL = strings.TrimSpace(req.LogoDataURL)
	if !isSafeLogoURL(req.LogoDataURL) {
		writeError(w, http.StatusBadRequest, "Logo must be a PNG, JPEG, WebP, or GIF upload (<= 1.5 MB) or an http(s)/relative URL")
		return
	}

	req.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	req.UpdatedBy = sess.Email

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.data.Settings = req
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "platform.settings.update", ResourceType: "settings", ResourceID: "global",
		ResourceName: req.PlatformTitle, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Updated branding title='%s', customLogo=%v", req.PlatformTitle, req.LogoDataURL != ""),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	authentikEnabled := s.store.data.Settings.AuthentikEnabled
	s.store.mu.RUnlock()
	if !authentikEnabled {
		writeError(w, http.StatusForbidden, "Authentik SSO is currently disabled by administrator")
		return
	}
	if s.cfg.AuthMode != "oidc" {
		writeJSON(w, http.StatusOK, map[string]any{
			"mode":    "demo",
			"message": "AUTH_MODE is set to demo. Set AUTH_MODE=oidc and AUTHENTIK_ISSUER_URL to redirect directly to Authentik.",
		})
		return
	}
	loginURL, err := s.auth.BeginOIDCLogin()
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("Authentik OIDC discovery failed: %v", err))
		return
	}
	http.Redirect(w, r, loginURL, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		writeError(w, http.StatusBadRequest, "Missing OIDC code or state")
		return
	}
	s.store.mu.RLock()
	tenants := append([]Tenant(nil), s.store.data.Tenants...)
	ttl := s.store.data.Settings.SessionTimeoutHours
	s.store.mu.RUnlock()

	sess, err := s.auth.CompleteOIDCCallback(state, code, tenants, ttl)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	s.auth.SetSessionCookie(w, sess, ttl)

	s.store.mu.Lock()
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "auth.oidc.login", ResourceType: "session", ResourceID: sess.ID[:8],
		ResourceName: "Authentik SSO (PKCE S256)", SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Groups: %s", strings.Join(sess.Groups, ", ")),
	})
	_ = s.store.saveLocked()
	s.store.mu.Unlock()

	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleDemoLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode == "oidc" && !s.cfg.AuthAllowDemoFallback {
		writeError(w, http.StatusForbidden, "Demo login is disabled in strict Authentik OIDC mode")
		return
	}
	var req struct {
		Persona string `json:"persona"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	ttl := s.sessionTTLHours()
	var sessInput UserSession
	switch req.Persona {
	case "super_admin":
		s.store.mu.RLock()
		allIDs := make([]string, 0, len(s.store.data.Tenants))
		for _, t := range s.store.data.Tenants {
			allIDs = append(allIDs, t.ID)
		}
		s.store.mu.RUnlock()
		if len(allIDs) == 0 {
			allIDs = []string{"ten-prod-core", "ten-eng-platform", "ten-analytics"}
		}
		sessInput = UserSession{
			Sub: "ak-sub-0001", Email: "admin@company.internal", Name: "Alex Mercer",
			Role: "super_admin", TenantIDs: allIDs,
			ActiveTenantID: allIDs[0], AuthProvider: "demo",
			Groups: []string{s.cfg.AuthentikSuperAdminGrp, "cloud-prod-admins"},
		}
	case "prod_admin":
		sessInput = UserSession{
			Sub: "ak-sub-8812", Email: "elena.vance@company.internal", Name: "Elena Vance",
			Role: "tenant_admin", TenantIDs: []string{"ten-prod-core"},
			ActiveTenantID: "ten-prod-core", AuthProvider: "demo",
			Groups: []string{"cloud-prod-admins"},
		}
	case "eng_operator":
		sessInput = UserSession{
			Sub: "ak-sub-4402", Email: "priya.nair@company.internal", Name: "Priya Nair",
			Role: "operator", TenantIDs: []string{"ten-eng-platform"},
			ActiveTenantID: "ten-eng-platform", AuthProvider: "demo",
			Groups: []string{"cloud-eng-ops"},
		}
	case "analytics_viewer":
		sessInput = UserSession{
			Sub: "ak-sub-1991", Email: "soren.lind@company.internal", Name: "Soren Lind",
			Role: "viewer", TenantIDs: []string{"ten-analytics"},
			ActiveTenantID: "ten-analytics", AuthProvider: "demo",
			Groups: []string{"cloud-analytics-viewers"},
		}
	default:
		writeError(w, http.StatusBadRequest, "Unknown demo account")
		return
	}

	sess, err := s.auth.CreateSession(sessInput, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create session")
		return
	}
	s.auth.SetSessionCookie(w, sess, ttl)

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "auth.demo.login", ResourceType: "session", ResourceID: sess.ID[:8],
		ResourceName: "Demo Account Session", SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Signed in as %s (%s)", req.Persona, sess.Role),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": sess})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func slugify(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *Server) handleSignup(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	signupAllowed := s.cfg.AuthAllowSignup && s.store.data.Settings.AllowLocalSignup
	ttl := s.store.data.Settings.SessionTimeoutHours
	s.store.mu.RUnlock()
	if !signupAllowed {
		writeError(w, http.StatusForbidden, "Self-service signup is currently disabled by administrator")
		return
	}

	var req struct {
		Name        string `json:"name"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		ProjectName string `json:"projectName"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid signup payload")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.ProjectName = strings.TrimSpace(req.ProjectName)

	if len(req.Name) < 2 || len(req.Name) > 80 {
		writeError(w, http.StatusBadRequest, "Name must be 2–80 characters")
		return
	}
	if !strings.Contains(req.Email, "@") || !strings.Contains(req.Email, ".") {
		writeError(w, http.StatusBadRequest, "Please enter a valid email address")
		return
	}
	if len(req.Password) < 10 {
		writeError(w, http.StatusBadRequest, "Password must be at least 10 characters")
		return
	}
	if req.ProjectName == "" {
		req.ProjectName = req.Name + " Workspace"
	}

	hash, err := HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for _, u := range s.store.data.Users {
		if strings.EqualFold(u.Email, req.Email) {
			writeError(w, http.StatusConflict, "An account with that email already exists")
			return
		}
	}

	baseSlug := slugify(req.ProjectName)
	if baseSlug == "" {
		baseSlug = "workspace"
	}
	slug := baseSlug
	suffix := 1
	for s.findTenantLocked("ten-"+slug) != nil {
		suffix++
		slug = fmt.Sprintf("%s-%d", baseSlug, suffix)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	tenantID := "ten-" + slug
	poolName := "pool-" + slug

	if s.isLiveProxmox() {
		if err := s.pve.EnsurePool(poolName, req.ProjectName); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to provision Proxmox pool: %v", err))
			return
		}
	}

	// Create an isolated starter project strictly scoped to this user
	tenant := Tenant{
		ID:             tenantID,
		Name:           req.ProjectName,
		Slug:           slug,
		Description:    "Self-service workspace created on signup.",
		ProxmoxPool:    poolName,
		AuthentikGroup: "cloud-" + slug + "-admins",
		Region:         "us-west-1",
		Status:         "active",
		Quota:          ResourceQuota{VCPU: 16, MemoryGiB: 64, StorageGiB: 1000, VMs: 6, VPCs: 2},
		Members: []TenantMember{
			{Email: req.Email, Name: req.Name, Role: "tenant_admin", Source: "local", LastLoginAt: nowStr},
		},
		CreatedAt: nowStr,
	}
	s.store.data.Tenants = append(s.store.data.Tenants, tenant)

	userID := fmt.Sprintf("usr-%d", time.Now().UnixNano())
	user := LocalUser{
		ID:           userID,
		Email:        req.Email,
		Name:         req.Name,
		PasswordHash: hash,
		Role:         "tenant_admin",
		TenantIDs:    []string{tenantID},
		AuthProvider: "local",
		Status:       "active",
		CreatedAt:    nowStr,
		LastLoginAt:  nowStr,
	}
	s.store.data.Users = append(s.store.data.Users, user)

	// Give the new tenant an isolated starter VPC so they can launch VMs right away
	clusterID := "cls-primary"
	if len(s.store.data.Clusters) > 0 {
		clusterID = s.store.data.Clusters[0].ID
	}
	vlanTag := 200 + (len(s.store.data.Networks) % 50)
	s.store.data.Networks = append([]VPCNetwork{{
		ID: fmt.Sprintf("vpc-%s", slug), Name: slug + "-default-vpc", TenantID: tenantID,
		ClusterID: clusterID, Zone: "vxlan-priv", VNet: fmt.Sprintf("vn%05d", vlanTag),
		Type: "vxlan", CIDR: fmt.Sprintf("10.%d.0.0/24", vlanTag), Gateway: fmt.Sprintf("10.%d.0.1", vlanTag),
		VLANTag: vlanTag, DHCPEnabled: true, DNSServers: []string{"1.1.1.1"}, Status: "active", CreatedAt: nowStr,
	}}, s.store.data.Networks...)

	s.store.AddAudit(AuditEvent{
		TenantID: tenantID, ActorEmail: req.Email, ActorSub: userID, Role: "tenant_admin",
		Action: "auth.local.signup", ResourceType: "user", ResourceID: userID, ResourceName: req.Email,
		SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Created isolated project '%s' (%s)", tenant.Name, poolName),
	})
	if !s.saveOrError(w) {
		return
	}

	sess, err := s.auth.CreateSession(UserSession{
		Sub: userID, Email: user.Email, Name: user.Name, Role: user.Role,
		TenantIDs: user.TenantIDs, ActiveTenantID: tenantID, AuthProvider: "local",
		Groups: []string{tenant.AuthentikGroup},
	}, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create session")
		return
	}
	s.auth.SetSessionCookie(w, sess, ttl)
	writeJSON(w, http.StatusCreated, map[string]any{"user": sess, "tenant": tenant})
}

func (s *Server) handleLocalLogin(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	loginAllowed := s.cfg.AuthAllowLocalLogin && s.store.data.Settings.AllowLocalLogin
	ttl := s.store.data.Settings.SessionTimeoutHours
	s.store.mu.RUnlock()
	if !loginAllowed {
		writeError(w, http.StatusForbidden, "Local email/password login is disabled; please use Authentik SSO")
		return
	}

	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid login payload")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))

	s.store.mu.Lock()
	var matched *LocalUser
	for i := range s.store.data.Users {
		if strings.EqualFold(s.store.data.Users[i].Email, email) {
			matched = &s.store.data.Users[i]
			break
		}
	}
	if matched == nil || matched.Status != "active" || !VerifyPassword(matched.PasswordHash, req.Password) {
		s.store.mu.Unlock()
		writeError(w, http.StatusUnauthorized, "Invalid email or password")
		return
	}
	if len(matched.TenantIDs) == 0 {
		s.store.mu.Unlock()
		writeError(w, http.StatusForbidden, "No project is assigned to this account")
		return
	}
	matched.LastLoginAt = time.Now().UTC().Format(time.RFC3339)
	activeTenant := matched.TenantIDs[0]
	uCopy := *matched
	s.store.AddAudit(AuditEvent{
		TenantID: activeTenant, ActorEmail: uCopy.Email, ActorSub: uCopy.ID, Role: uCopy.Role,
		Action: "auth.local.login", ResourceType: "session", ResourceID: uCopy.ID, ResourceName: "Local Account Login",
		SourceIP: clientIP(r), Result: "success", Detail: "Authenticated via local bcrypt credentials",
	})
	_ = s.store.saveLocked()
	s.store.mu.Unlock()

	sess, err := s.auth.CreateSession(UserSession{
		Sub: uCopy.ID, Email: uCopy.Email, Name: uCopy.Name, Role: uCopy.Role,
		TenantIDs: uCopy.TenantIDs, ActiveTenantID: activeTenant, AuthProvider: "local",
	}, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create session")
		return
	}
	s.auth.SetSessionCookie(w, sess, ttl)
	writeJSON(w, http.StatusOK, map[string]any{"user": sess})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if sess.Role != "super_admin" {
		writeError(w, http.StatusForbidden, "Super admin required")
		return
	}
	s.store.mu.RLock()
	users := append([]LocalUser(nil), s.store.data.Users...)
	s.store.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleSwitchTenant(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	var req struct {
		TenantID string `json:"tenantId"`
	}
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.TenantID) == "" {
		writeError(w, http.StatusBadRequest, "Invalid payload")
		return
	}
	s.store.mu.RLock()
	exists := s.findTenantLocked(req.TenantID) != nil
	s.store.mu.RUnlock()
	if !exists {
		writeError(w, http.StatusNotFound, "Project not found")
		return
	}
	updated, err := s.auth.UpdateActiveTenant(sess.ID, req.TenantID)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": updated})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	tenantID := sess.ActiveTenantID
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()

	vms := []VM{}
	for _, vm := range s.store.data.VMs {
		if vm.TenantID == tenantID || (r.URL.Query().Get("scope") == "all" && sess.Role == "super_admin") {
			vms = append(vms, vm)
		}
	}
	nets := []VPCNetwork{}
	for _, n := range s.store.data.Networks {
		if n.TenantID == tenantID || strings.HasPrefix(n.ID, "bridge-") || strings.HasPrefix(n.ID, "sdn-") {
			nets = append(nets, n)
		}
	}
	rules := []FirewallRule{}
	for _, fw := range s.store.data.FirewallRules {
		if fw.TenantID == tenantID {
			rules = append(rules, fw)
		}
	}
	keys := []SSHKey{}
	for _, k := range s.store.data.SSHKeys {
		if k.TenantID == tenantID {
			keys = append(keys, k)
		}
	}
	images := []OSImage{}
	for _, img := range s.store.data.Images {
		if img.Visibility == "public" || img.TenantID == tenantID || sess.Role == "super_admin" {
			images = append(images, img)
		}
	}
	tasks := []TaskRecord{}
	for _, t := range s.store.data.Tasks {
		if t.TenantID == tenantID || sess.Role == "super_admin" {
			tasks = append(tasks, t)
		}
	}
	audits := []AuditEvent{}
	for _, a := range s.store.data.AuditLogs {
		if a.TenantID == tenantID || sess.Role == "super_admin" {
			audits = append(audits, a)
		}
	}

	tenants := []map[string]any{}
	for _, t := range s.store.data.Tenants {
		if !s.canAccessTenant(sess, t.ID) {
			continue
		}
		tenants = append(tenants, map[string]any{
			"id": t.ID, "name": t.Name, "slug": t.Slug, "description": t.Description,
			"proxmoxPool": t.ProxmoxPool, "authentikGroup": t.AuthentikGroup, "region": t.Region,
			"status": t.Status, "quota": t.Quota, "members": t.Members,
			"usage": s.store.ComputeUsage(t.ID), "createdAt": t.CreatedAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user":          sess,
		"settings":      s.store.data.Settings,
		"tenants":       tenants,
		"clusters":      s.store.data.Clusters,
		"vms":           vms,
		"networks":      nets,
		"firewallRules": rules,
		"sshKeys":       keys,
		"images":        images,
		"tasks":         tasks,
		"auditLogs":     audits,
		"authConfig": map[string]any{
			"mode":            s.cfg.AuthMode,
			"proxmoxMode":     s.cfg.ProxmoxMode,
			"defaultStorage":  s.findImageStorageLocked(),
			"backupStorage":   s.findBackupStorageLocked(),
			"defaultBridge":   s.cfg.ProxmoxDefaultBridge,
			"databaseDriver":  "sqlite-wal",
			"databasePath":    s.cfg.DatabaseURL,
			"issuerUrl":       s.cfg.AuthentikIssuerURL,
			"clientId":        s.cfg.AuthentikClientID,
			"redirectUri":     s.cfg.AuthentikRedirectURI,
			"groupsClaim":     s.cfg.AuthentikGroupsClaim,
			"superAdminGroup": s.cfg.AuthentikSuperAdminGrp,
			"scopes":          s.cfg.AuthentikScopes,
		},
	})
}

func (s *Server) handleCreateVM(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Read-only role cannot create virtual machines")
		return
	}
	var req struct {
		Name            string   `json:"name"`
		ClusterID       string   `json:"clusterId"`
		Node            string   `json:"node"`
		ImageID         string   `json:"imageId"`
		Flavor          string   `json:"flavor"`
		VCPU            int      `json:"vcpu"`
		MemoryGiB       int      `json:"memoryGiB"`
		DiskGiB         int      `json:"diskGiB"`
		Storage         string   `json:"storage"`
		NetworkID       string   `json:"networkId"`
		FirewallGroupID string   `json:"firewallGroupId"`
		SSHKeyIDs       []string `json:"sshKeyIds"`
		CloudInitUser   string   `json:"cloudInitUser"`
		CloudInitYAML   string   `json:"cloudInitYaml"`
		Tags            []string `json:"tags"`
		HAEnabled       bool     `json:"haEnabled"`
		Notes           string   `json:"notes"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid instance payload")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 64 {
		writeError(w, http.StatusBadRequest, "Instance name must be 1–64 characters")
		return
	}
	if req.VCPU < 1 || req.VCPU > 256 || req.MemoryGiB < 1 || req.MemoryGiB > 2048 || req.DiskGiB < 8 || req.DiskGiB > 16384 {
		writeError(w, http.StatusBadRequest, "Specs out of allowed bounds (vCPU 1–256, RAM 1–2048 GiB, Disk 8–16384 GiB)")
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()

	tenant := s.findTenantLocked(sess.ActiveTenantID)
	if tenant == nil {
		writeError(w, http.StatusNotFound, "Active project not found")
		return
	}
	if err := s.checkQuotaLocked(tenant.ID, 1, req.VCPU, req.MemoryGiB, req.DiskGiB); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	osName := "Ubuntu 24.04 LTS"
	var selectedImage *OSImage
	for i := range s.store.data.Images {
		if s.store.data.Images[i].ID == req.ImageID {
			img := &s.store.data.Images[i]
			if img.Visibility != "public" && img.TenantID != tenant.ID && sess.Role != "super_admin" {
				writeError(w, http.StatusForbidden, "Access denied: image belongs to another project")
				return
			}
			selectedImage = img
			osName = selectedImage.Name
			break
		}
	}
	if s.isLiveProxmox() && tenant.ProxmoxPool == "" {
		writeError(w, http.StatusBadRequest, "Cannot create instances in a project without an assigned Proxmox resource pool")
		return
	}

	vnet, bridge, cidrPrefix := s.cfg.ProxmoxDefaultBridge, s.cfg.ProxmoxDefaultBridge, subnetPrefix(s.cfg.ProxmoxDefaultSubnet, "10.10.0")
	for _, n := range s.store.data.Networks {
		if n.ID == req.NetworkID && (n.TenantID == tenant.ID || strings.HasPrefix(n.ID, "bridge-") || strings.HasPrefix(n.ID, "sdn-")) {
			vnet = n.VNet
			if strings.HasPrefix(n.VNet, "vmbr") {
				bridge = n.VNet
			} else if n.VLANTag > 0 {
				bridge = fmt.Sprintf("vmbr%d", n.VLANTag)
			}
			if p := subnetPrefix(n.Gateway, ""); p != "" {
				cidrPrefix = p
			}
			break
		}
	}

	if len(s.store.data.Clusters) == 0 {
		writeError(w, http.StatusServiceUnavailable, "No hypervisor clusters synced yet")
		return
	}
	cluster := &s.store.data.Clusters[0]
	if req.ClusterID != "" {
		found := false
		for i := range s.store.data.Clusters {
			if s.store.data.Clusters[i].ID == req.ClusterID {
				cluster = &s.store.data.Clusters[i]
				found = true
				break
			}
		}
		if !found {
			writeError(w, http.StatusBadRequest, "Unknown target cluster")
			return
		}
	}
	if req.Node == "" && len(cluster.Nodes) > 0 {
		req.Node = cluster.Nodes[0].Name
	}
	if req.Storage == "" {
		if s.isLiveProxmox() {
			req.Storage = s.findImageStorageLocked()
		} else if len(cluster.StoragePools) > 0 {
			req.Storage = cluster.StoragePools[0].Name
		}
	}
	if req.CloudInitUser == "" {
		req.CloudInitUser = "ubuntu"
	}
	if req.Flavor == "" {
		req.Flavor = fmt.Sprintf("c%d.m%d", req.VCPU, req.MemoryGiB)
	}

	vmid := s.store.data.NextVMID
	var upid string
	if s.isLiveProxmox() {
		if err := s.pve.EnsurePool(tenant.ProxmoxPool, tenant.Name); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to ensure Proxmox pool: %v", err))
			return
		}
		if nextID, err := s.pve.GetNextVMID(); err == nil && nextID > 0 {
			vmid = nextID
		}
		if selectedImage != nil && selectedImage.Format == "template" && selectedImage.TemplateVMID > 0 {
			liveUPID, err := s.pve.CloneVM(req.Node, selectedImage.TemplateVMID, vmid, req.Name, tenant.ProxmoxPool, req.Storage)
			if err != nil {
				writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox template clone failed: %v", err))
				return
			}
			upid = liveUPID
			// Capture values for async post-clone configuration & startup (avoids HTTP timeout & mutex hold).
			cloneNode, cloneVMID, cloneVCPU, cloneMem, cloneDisk := req.Node, vmid, req.VCPU, req.MemoryGiB, req.DiskGiB
			cloneBridge, cloneCIUser, cloneNotes := bridge, req.CloudInitUser, req.Notes
			tplDiskGiB := int(selectedImage.SizeGiB)
			var pubKeys []string
			for _, kid := range req.SSHKeyIDs {
				for _, k := range s.store.data.SSHKeys {
					if k.ID == kid && k.TenantID == tenant.ID {
						pubKeys = append(pubKeys, k.PublicKey)
					}
				}
			}
			go func() {
				if _, err := s.pve.WaitForTask(cloneNode, liveUPID, 300*time.Second); err != nil {
					log.Printf("async clone task %s failed: %v", liveUPID, err)
					return
				}
				cfgParams := url.Values{}
				cfgParams.Set("cores", strconv.Itoa(cloneVCPU))
				cfgParams.Set("sockets", "1")
				cfgParams.Set("memory", strconv.Itoa(cloneMem*1024))
				cfgParams.Set("net0", fmt.Sprintf("virtio,bridge=%s,firewall=1", cloneBridge))
				if cloneCIUser != "" {
					cfgParams.Set("ciuser", cloneCIUser)
				}
				if len(pubKeys) > 0 {
					cfgParams.Set("sshkeys", url.QueryEscape(strings.Join(pubKeys, "\n")))
				}
				if cloneNotes != "" {
					cfgParams.Set("description", cloneNotes)
				}
				if err := s.pve.UpdateVMConfig(cloneNode, cloneVMID, cfgParams); err != nil {
					log.Printf("post-clone config error for VM %d: %v", cloneVMID, err)
				}
				if cloneDisk > tplDiskGiB && tplDiskGiB > 0 {
					if _, err := s.pve.ResizeDisk(cloneNode, cloneVMID, "scsi0", fmt.Sprintf("%dG", cloneDisk)); err != nil {
						log.Printf("post-clone resize error for VM %d: %v", cloneVMID, err)
					}
				}
				if startUPID, err := s.pve.VMPowerAction(cloneNode, cloneVMID, "start"); err != nil {
					log.Printf("post-clone start error for VM %d: %v", cloneVMID, err)
				} else {
					_, _ = s.pve.WaitForTask(cloneNode, startUPID, 60*time.Second)
				}
				_ = s.SyncLiveState(true)
			}()
		} else {
			extra := url.Values{}
			if selectedImage != nil && selectedImage.Format == "iso" && selectedImage.VolID != "" {
				extra.Set("ide2", selectedImage.VolID+",media=cdrom")
				extra.Set("boot", "order=ide2;scsi0;net0")
			}
			if req.Notes != "" {
				extra.Set("description", req.Notes)
			}
			liveUPID, err := s.pve.CreateVM(req.Node, vmid, req.Name, tenant.ProxmoxPool, req.VCPU, req.MemoryGiB, req.DiskGiB, req.Storage, bridge, extra)
			if err != nil {
				writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox VM create failed: %v", err))
				return
			}
			upid = liveUPID
			createNode, createVMID := req.Node, vmid
			go func() {
				_, _ = s.pve.VMPowerAction(createNode, createVMID, "start")
				_ = s.SyncLiveState(true)
			}()
		}
	} else {
		upid = makeUPID(req.Node, "qmcreate", vmid)
	}
	if vmid >= s.store.data.NextVMID {
		s.store.data.NextVMID = vmid + 1
	} else {
		s.store.data.NextVMID++
	}
	ipAddr := fmt.Sprintf("%s.%d", cidrPrefix, 20+(vmid%200))
	mac := fmt.Sprintf("BC:24:11:%02X:%02X:%02X", (vmid>>8)&0xff, vmid&0xff, 0x42)
	haState := "disabled"
	if req.HAEnabled {
		haState = "started"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	initialStatus := "running"
	if s.isLiveProxmox() {
		initialStatus = "provisioning"
	}
	vm := VM{
		ID: fmt.Sprintf("vm-%d", vmid), VMID: vmid, Name: req.Name,
		TenantID: tenant.ID, ClusterID: cluster.ID, Node: req.Node, Status: initialStatus,
		OS: osName, ImageID: req.ImageID, Flavor: req.Flavor, VCPU: req.VCPU,
		Sockets: 1, Cores: req.VCPU, CPUType: "host", MemoryGiB: req.MemoryGiB,
		BootOrder: "scsi0;ide2;net0", MountedISO: "none",
		Disks:     []VMDisk{{ID: fmt.Sprintf("d-%d-0", vmid), Name: "scsi0", Storage: req.Storage, SizeGiB: req.DiskGiB, Interface: "scsi", Boot: true, SSD: true}},
		Networks:  []VMNetwork{{Interface: "net0", VNet: vnet, Bridge: bridge, MAC: mac, IPv4: ipAddr, RateLimit: "10 Gbps", Firewall: true, LinkUp: true}},
		IPAddress: ipAddr, Tags: req.Tags, FirewallGroupID: req.FirewallGroupID, SSHKeyIDs: req.SSHKeyIDs,
		CloudInitUser: req.CloudInitUser, CloudInitYAML: req.CloudInitYAML, HAState: haState, QEMUAgent: true,
		UptimeSec: 12, CPUUsagePct: 11.4, MemUsagePct: 22.8, DiskReadIOPS: 140, DiskWriteIOPS: 210,
		NetRxMbps: 12.4, NetTxMbps: 8.2, Notes: req.Notes,
		RRDSeries: makeSeries(12, 23, 14, 9, 320, true), CreatedAt: nowStr,
	}

	s.store.data.VMs = append([]VM{vm}, s.store.data.VMs...)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: tenant.ID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "vm.create", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{
			fmt.Sprintf("Allocated VMID %d inside Proxmox pool %s", vm.VMID, tenant.ProxmoxPool),
			fmt.Sprintf("Cloned template %s -> %s (%d GiB)", osName, req.Storage, req.DiskGiB),
			fmt.Sprintf("Attached VPC VNet %s (%s) IP=%s", vnet, bridge, ipAddr),
			"Cloud-Init drive generated & QEMU guest started",
			"TASK OK",
		},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: tenant.ID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.create", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Created %d vCPU / %d GiB RAM / %d GiB disk in pool %s", vm.VCPU, vm.MemoryGiB, req.DiskGiB, tenant.ProxmoxPool),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, vm)
}

func (s *Server) handleVMPower(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid action payload")
		return
	}
	if !allowedPowerActions[req.Action] {
		writeError(w, http.StatusBadRequest, "Unsupported power action")
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) {
		writeError(w, http.StatusForbidden, "Project isolation boundary: access denied")
		return
	}
	if !canWrite(sess) {
		s.store.AddAudit(AuditEvent{
			TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
			Action: "vm.power." + req.Action, ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
			SourceIP: clientIP(r), Result: "denied", Detail: "Read-only viewer role denied power action",
		})
		_ = s.store.saveLocked()
		writeError(w, http.StatusForbidden, "Read-only role cannot perform VM power actions")
		return
	}

	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.VMPowerAction(vm.Node, vm.VMID, req.Action)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		upid = liveUPID
	} else {
		upid = makeUPID(vm.Node, "qm"+req.Action, vm.VMID)
	}

	switch req.Action {
	case "start", "resume":
		vm.Status = "running"
		if vm.UptimeSec == 0 {
			vm.UptimeSec = 10
		}
		vm.CPUUsagePct, vm.MemUsagePct, vm.NetRxMbps, vm.NetTxMbps = 14.8, 36.2, 18.4, 12.1
		vm.DiskReadIOPS, vm.DiskWriteIOPS = 220, 145
	case "reboot", "reset":
		vm.Status = "running"
		vm.UptimeSec = 4
		vm.CPUUsagePct = 28.0
	case "shutdown", "stop":
		vm.Status = "stopped"
		vm.UptimeSec, vm.CPUUsagePct, vm.MemUsagePct, vm.NetRxMbps, vm.NetTxMbps = 0, 0, 0, 0, 0
		vm.DiskReadIOPS, vm.DiskWriteIOPS = 0, 0
	case "suspend":
		vm.Status = "suspended"
		vm.CPUUsagePct, vm.NetRxMbps, vm.NetTxMbps = 0, 0, 0
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "vm." + req.Action, Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Dispatched %s to QEMU %d on %s", req.Action, vm.VMID, vm.Node), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.power." + req.Action, ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: fmt.Sprintf("VM state transitioned to %s", vm.Status),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleCloneVM(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid clone payload")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, src := s.findVM(vmID)
	if src == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, src.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	if err := s.checkQuotaLocked(src.TenantID, 1, src.VCPU, src.MemoryGiB, totalDiskGiB(src)); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	newID := s.store.data.NextVMID
	cloneName := strings.TrimSpace(req.Name)
	if cloneName == "" {
		cloneName = fmt.Sprintf("%s-clone-%d", src.Name, newID)
	}
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, src) {
			return
		}
		if nextID, err := s.pve.GetNextVMID(); err == nil && nextID > 0 {
			newID = nextID
			if strings.TrimSpace(req.Name) == "" {
				cloneName = fmt.Sprintf("%s-clone-%d", src.Name, newID)
			}
		}
		pool := ""
		if t := s.findTenantLocked(src.TenantID); t != nil {
			pool = t.ProxmoxPool
		}
		liveUPID, err := s.pve.CloneVM(src.Node, src.VMID, newID, cloneName, pool, "")
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		upid = liveUPID
		go func() {
			_, _ = s.pve.WaitForTask(src.Node, liveUPID, 180*time.Second)
			_ = s.SyncLiveState(true)
		}()
	} else {
		upid = makeUPID(src.Node, "qmclone", src.VMID)
	}
	if newID >= s.store.data.NextVMID {
		s.store.data.NextVMID = newID + 1
	} else {
		s.store.data.NextVMID++
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	cp := *src
	cp.ID = fmt.Sprintf("vm-%d", newID)
	cp.VMID = newID
	cp.Name = cloneName
	cp.Status = "stopped"
	cp.UptimeSec = 0
	cp.CPUUsagePct, cp.MemUsagePct = 0, 0
	cp.Snapshots = nil
	cp.Backups = nil
	cp.CreatedAt = nowStr
	ipParts := strings.Split(src.IPAddress, ".")
	if len(ipParts) == 4 {
		cp.IPAddress = fmt.Sprintf("%s.%d", strings.Join(ipParts[:3], "."), 100+(newID%140))
	}
	cp.Disks = append([]VMDisk(nil), src.Disks...)
	cp.Networks = append([]VMNetwork(nil), src.Networks...)
	if len(cp.Networks) > 0 {
		cp.Networks[0].IPv4 = cp.IPAddress
		cp.Networks[0].MAC = fmt.Sprintf("BC:24:11:%02X:%02X:CC", (newID>>8)&0xff, newID&0xff)
	}
	cp.RRDSeries = makeSeries(0, 0, 0, 0, 0, false)

	s.store.data.VMs = append([]VM{cp}, s.store.data.VMs...)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: cp.TenantID, ClusterID: cp.ClusterID, Node: cp.Node,
		VMID: cp.ID, VMName: cp.Name, Action: "vm.clone", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Full clone VM %d -> %d (%s)", src.VMID, cp.VMID, cp.Name), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: cp.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.clone", ResourceType: "vm", ResourceID: cp.ID, ResourceName: cp.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Cloned from %s (#%d)", src.Name, src.VMID),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, cp)
}

func (s *Server) handleMigrateVM(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		TargetNode string `json:"targetNode"`
	}
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.TargetNode) == "" {
		writeError(w, http.StatusBadRequest, "Target node is required")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	target := strings.TrimSpace(req.TargetNode)
	oldNode := vm.Node
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.MigrateVM(oldNode, vm.VMID, target, vm.Status == "running")
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		upid = liveUPID
	} else {
		upid = makeUPID(oldNode, "qmigrate", vm.VMID)
	}
	vm.Node = target
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "vm.migrate", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Live migrating VM %d from %s to %s", vm.VMID, oldNode, vm.Node), "Memory state synced, cutover complete", "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.migrate", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Migrated %s -> %s", oldNode, target),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleConsoleKey(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Key string `json:"key"`
	}
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.Key) == "" {
		writeError(w, http.StatusBadRequest, "Console key is required")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		if err := s.pve.SendConsoleKey(vm.Node, vm.VMID, req.Key); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox sendkey failed: %v", err))
			return
		}
	}
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.console.sendkey", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success", Detail: "Sent console key combo: " + req.Key,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": req.Key})
}

func (s *Server) handleDeleteVM(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	idx, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canAdminTenant(sess) {
		writeError(w, http.StatusForbidden, "Admin permission required to delete instances")
		return
	}
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.DeleteVM(vm.Node, vm.VMID)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox VM delete failed: %v", err))
			return
		}
		upid = liveUPID
	} else {
		upid = makeUPID(vm.Node, "qmdestroy", vm.VMID)
	}
	name, tenantID := vm.Name, vm.TenantID
	s.store.data.VMs = append(s.store.data.VMs[:idx], s.store.data.VMs[idx+1:]...)
	s.store.AddAudit(AuditEvent{
		TenantID: tenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.delete", ResourceType: "vm", ResourceID: vmID, ResourceName: name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: "Destroyed VM and purged attached disks",
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": vmID, "upid": upid})
}

func (s *Server) handleCreateSnapshot(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IncludeRAM  bool   `json:"includeRam"`
	}
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "Snapshot name is required")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	snapName := strings.TrimSpace(req.Name)
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.CreateSnapshot(vm.Node, vm.VMID, snapName, req.Description, req.IncludeRAM)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox snapshot create failed: %v", err))
			return
		}
		upid = liveUPID
	} else {
		upid = makeUPID(vm.Node, "qmsnapshot", vm.VMID)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	snap := VMSnapshot{
		ID: fmt.Sprintf("snp-%d", time.Now().UnixNano()), Name: snapName,
		Description: req.Description, IncludeRAM: req.IncludeRAM, SizeGiB: round1(float64(vm.MemoryGiB)*0.3 + 4.2),
		CreatedAt: nowStr, CreatedBy: sess.Email,
	}
	vm.Snapshots = append([]VMSnapshot{snap}, vm.Snapshots...)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "snapshot.create", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Creating snapshot '%s' on VM %d", snap.Name, vm.VMID), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.snapshot.create", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: "Created snapshot " + snap.Name,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, vm)
}

func (s *Server) handleRollbackSnapshot(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID, snapID := r.PathValue("id"), r.PathValue("snapId")
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	var snapName string
	for _, snap := range vm.Snapshots {
		if snap.ID == snapID {
			snapName = snap.Name
			break
		}
	}
	if snapName == "" {
		writeError(w, http.StatusNotFound, "Snapshot not found")
		return
	}
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.RollbackSnapshot(vm.Node, vm.VMID, snapName)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox snapshot rollback failed: %v", err))
			return
		}
		upid = liveUPID
	} else {
		upid = makeUPID(vm.Node, "qmrollback", vm.VMID)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "snapshot.rollback", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Rolling back VM %d to snapshot '%s'", vm.VMID, snapName), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.snapshot.rollback", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: "Rolled back to " + snapName,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleDeleteSnapshot(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID, snapID := r.PathValue("id"), r.PathValue("snapId")
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	next := []VMSnapshot{}
	removed := ""
	for _, snap := range vm.Snapshots {
		if snap.ID == snapID {
			removed = snap.Name
			continue
		}
		next = append(next, snap)
	}
	if removed == "" {
		writeError(w, http.StatusNotFound, "Snapshot not found")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		if _, err := s.pve.DeleteSnapshot(vm.Node, vm.VMID, removed); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox snapshot delete failed: %v", err))
			return
		}
	}
	vm.Snapshots = next
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.snapshot.delete", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success", Detail: "Deleted snapshot " + removed,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Storage string `json:"storage"`
		Mode    string `json:"mode"`
	}
	_ = decodeBody(w, r, &req)
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if req.Storage == "" {
		req.Storage = s.findBackupStorageLocked()
	}
	if req.Mode != "snapshot" && req.Mode != "suspend" && req.Mode != "stop" {
		req.Mode = "snapshot"
	}
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		liveUPID, err := s.pve.CreateBackup(vm.Node, vm.VMID, req.Storage, req.Mode)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox vzdump failed: %v", err))
			return
		}
		upid = liveUPID
		go func() {
			_, _ = s.pve.WaitForTask(vm.Node, liveUPID, 600*time.Second)
			_ = s.SyncLiveState(true)
		}()
	} else {
		upid = makeUPID(vm.Node, "vzdump", vm.VMID)
	}
	baseDisk := totalDiskGiB(vm)
	if baseDisk == 0 {
		baseDisk = 20
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	bkp := VMBackup{
		ID:        fmt.Sprintf("bkp-%d", now.UnixNano()),
		Archive:   fmt.Sprintf("vzdump-qemu-%d-%s.vma.zst", vm.VMID, now.Format("2006_01_02-15_04")),
		Storage:   req.Storage,
		Mode:      req.Mode,
		SizeGiB:   round1(float64(baseDisk)*0.42 + 2.1),
		CreatedAt: nowStr,
		Status:    "verified",
	}
	vm.Backups = append([]VMBackup{bkp}, vm.Backups...)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "backup.create", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Starting vzdump mode=%s storage=%s", req.Mode, req.Storage), fmt.Sprintf("Archive %s verified", bkp.Archive), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.backup.create", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: "Created backup " + bkp.Archive,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, vm)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID, bkpID := r.PathValue("id"), r.PathValue("bkpId")
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canAdminTenant(sess) {
		writeError(w, http.StatusForbidden, "Admin permission required")
		return
	}
	var archive, volid, storage string
	for _, b := range vm.Backups {
		if b.ID == bkpID {
			archive = b.Archive
			volid = b.VolID
			storage = b.Storage
			break
		}
	}
	if archive == "" {
		writeError(w, http.StatusNotFound, "Backup not found")
		return
	}
	var upid string
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		if volid == "" {
			volid = fmt.Sprintf("%s:backup/%s", storage, archive)
		}
		targetStorage := s.findImageStorageLocked()
		pool := ""
		if t := s.findTenantLocked(vm.TenantID); t != nil {
			pool = t.ProxmoxPool
		}
		liveUPID, err := s.pve.RestoreBackup(vm.Node, vm.VMID, volid, targetStorage, pool, true)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox qmrestore failed: %v", err))
			return
		}
		upid = liveUPID
		go func() {
			_, _ = s.pve.WaitForTask(vm.Node, liveUPID, 600*time.Second)
			_ = s.SyncLiveState(true)
		}()
	} else {
		upid = makeUPID(vm.Node, "qmrestore", vm.VMID)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.store.AddTask(TaskRecord{
		UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
		VMID: vm.ID, VMName: vm.Name, Action: "backup.restore", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{fmt.Sprintf("Restored VM %d from %s", vm.VMID, archive), "TASK OK"},
	})
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.backup.restore", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success", Detail: "Restored backup " + archive,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID, bkpID := r.PathValue("id"), r.PathValue("bkpId")
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canAdminTenant(sess) {
		writeError(w, http.StatusForbidden, "Admin permission required")
		return
	}
	next := []VMBackup{}
	removed := ""
	removedVolID := ""
	removedStorage := ""
	for _, b := range vm.Backups {
		if b.ID == bkpID {
			removed = b.Archive
			removedVolID = b.VolID
			removedStorage = b.Storage
			continue
		}
		next = append(next, b)
	}
	if removed == "" {
		writeError(w, http.StatusNotFound, "Backup not found")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		if removedVolID == "" {
			removedVolID = fmt.Sprintf("%s:backup/%s", removedStorage, removed)
		}
		if _, err := s.pve.DeleteStorageVolume(vm.Node, removedStorage, removedVolID); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox backup delete failed: %v", err))
			return
		}
	}
	vm.Backups = next
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.backup.delete", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success", Detail: "Deleted backup " + removed,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleUpdateHardware(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		VCPU       int    `json:"vcpu"`
		Sockets    int    `json:"sockets"`
		CPUType    string `json:"cpuType"`
		MemoryGiB  int    `json:"memoryGiB"`
		BootOrder  string `json:"bootOrder"`
		MountedISO string `json:"mountedIso"`
		AddDiskGiB int    `json:"addDiskGiB"`
		Storage    string `json:"storage"`
		Notes      string `json:"notes"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid hardware payload")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}

	deltaCPU := 0
	if req.VCPU > 0 {
		deltaCPU = req.VCPU - vm.VCPU
	}
	deltaMem := 0
	if req.MemoryGiB > 0 {
		deltaMem = req.MemoryGiB - vm.MemoryGiB
	}
	if deltaCPU > 0 || deltaMem > 0 || req.AddDiskGiB > 0 {
		if err := s.checkQuotaLocked(vm.TenantID, 0, max(0, deltaCPU), max(0, deltaMem), max(0, req.AddDiskGiB)); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}

	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		params := url.Values{}
		if req.VCPU > 0 {
			sock := vm.Sockets
			if req.Sockets > 0 {
				sock = req.Sockets
			}
			params.Set("sockets", strconv.Itoa(max(1, sock)))
			params.Set("cores", strconv.Itoa(max(1, req.VCPU/max(1, sock))))
		}
		if req.CPUType != "" {
			params.Set("cpu", req.CPUType)
		}
		if req.MemoryGiB > 0 {
			params.Set("memory", strconv.Itoa(req.MemoryGiB*1024))
		}
		if req.BootOrder != "" {
			order := strings.TrimPrefix(req.BootOrder, "order=")
			params.Set("boot", "order="+order)
		}
		if req.MountedISO != "" {
			if req.MountedISO == "none" {
				params.Set("ide2", "none,media=cdrom")
			} else {
				isoVol := req.MountedISO
				for _, img := range s.store.data.Images {
					if img.Format == "iso" && (img.Name == req.MountedISO || img.VolID == req.MountedISO) && img.VolID != "" {
						isoVol = img.VolID
						break
					}
				}
				params.Set("ide2", isoVol+",media=cdrom")
			}
		}
		if req.AddDiskGiB > 0 {
			st := req.Storage
			if st == "" && len(vm.Disks) > 0 {
				st = vm.Disks[0].Storage
			}
			if st == "" {
				st = s.findImageStorageLocked()
			}
			diskKey := fmt.Sprintf("scsi%d", len(vm.Disks))
			params.Set(diskKey, fmt.Sprintf("%s:%d,discard=on,ssd=1", st, req.AddDiskGiB))
		}
		if req.Notes != "" {
			params.Set("description", req.Notes)
		}
		if len(params) > 0 {
			if err := s.pve.UpdateVMConfig(vm.Node, vm.VMID, params); err != nil {
				writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox config update failed: %v", err))
				return
			}
		}
	}

	if req.VCPU > 0 {
		vm.VCPU = req.VCPU
		if req.Sockets > 0 {
			vm.Sockets = req.Sockets
		}
		vm.Cores = max(1, vm.VCPU/max(1, vm.Sockets))
	}
	if req.CPUType != "" {
		vm.CPUType = req.CPUType
	}
	if req.MemoryGiB > 0 {
		vm.MemoryGiB = req.MemoryGiB
	}
	if req.BootOrder != "" {
		vm.BootOrder = req.BootOrder
	}
	if req.MountedISO != "" {
		vm.MountedISO = req.MountedISO
	}
	if req.AddDiskGiB > 0 {
		idx := len(vm.Disks)
		st := req.Storage
		if st == "" && len(vm.Disks) > 0 {
			st = vm.Disks[0].Storage
		}
		vm.Disks = append(vm.Disks, VMDisk{
			ID: fmt.Sprintf("d-%d-%d", vm.VMID, idx), Name: fmt.Sprintf("scsi%d", idx),
			Storage: st, SizeGiB: req.AddDiskGiB, Interface: "scsi", Boot: false, SSD: true,
		})
	}
	if req.Notes != "" {
		vm.Notes = req.Notes
	}
	vm.Flavor = fmt.Sprintf("c%d.m%d", vm.VCPU, vm.MemoryGiB)
	upid := makeUPID(vm.Node, "qmconfig", vm.VMID)
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.hardware.update", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		UPID: upid, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Hardware updated: %d vCPU / %d GiB RAM / ISO=%s", vm.VCPU, vm.MemoryGiB, vm.MountedISO),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleUpdateCloudInit(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		CloudInitUser string   `json:"cloudInitUser"`
		CloudInitYAML string   `json:"cloudInitYaml"`
		SSHKeyIDs     []string `json:"sshKeyIds"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid cloud-init payload")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		params := url.Values{}
		if req.CloudInitUser != "" {
			params.Set("ciuser", req.CloudInitUser)
		}
		if req.SSHKeyIDs != nil {
			var pubKeys []string
			for _, kid := range req.SSHKeyIDs {
				for _, k := range s.store.data.SSHKeys {
					if k.ID == kid && k.TenantID == vm.TenantID {
						pubKeys = append(pubKeys, k.PublicKey)
					}
				}
			}
			if len(pubKeys) > 0 {
				params.Set("sshkeys", url.QueryEscape(strings.Join(pubKeys, "\n")))
			}
		}
		if len(params) > 0 {
			if err := s.pve.UpdateVMConfig(vm.Node, vm.VMID, params); err != nil {
				writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox cloud-init update failed: %v", err))
				return
			}
		}
		_ = s.pve.RegenerateCloudInit(vm.Node, vm.VMID)
	}
	if req.CloudInitUser != "" {
		vm.CloudInitUser = req.CloudInitUser
	}
	vm.CloudInitYAML = req.CloudInitYAML
	if req.SSHKeyIDs != nil {
		vm.SSHKeyIDs = req.SSHKeyIDs
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	s.store.AddTask(TaskRecord{
		UPID: makeUPID(vm.Node, "qmcloudinit", vm.VMID), TenantID: vm.TenantID, ClusterID: vm.ClusterID,
		Node: vm.Node, VMID: vm.ID, VMName: vm.Name, Action: "cloudinit.regenerate", Status: "ok", Progress: 100,
		ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
		Log: []string{"Regenerating Cloud-Init ISO image", "TASK OK"},
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleUpdateVMNetwork(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Interface       string `json:"interface"`
		Bridge          string `json:"bridge"`
		VLANTag         *int   `json:"vlanTag"`
		Model           string `json:"model"`
		Firewall        *bool  `json:"firewall"`
		LinkUp          *bool  `json:"linkUp"`
		RateLimit       string `json:"rateLimit"`
		FirewallGroupID string `json:"firewallGroupId"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid network payload")
		return
	}
	iface := strings.TrimSpace(req.Interface)
	if iface == "" {
		iface = "net0"
	}
	if !reNetIface.MatchString(iface) {
		writeError(w, http.StatusBadRequest, "Invalid network interface name (expected net0–net7)")
		return
	}
	if req.VLANTag != nil && (*req.VLANTag < 0 || *req.VLANTag > 4094) {
		writeError(w, http.StatusBadRequest, "VLAN tag must be 0 (untagged) or 1–4094")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil || !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		cfgMap, err := s.pve.GetVMConfig(vm.Node, vm.VMID)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to read VM config: %v", err))
			return
		}
		netSpec := asString(cfgMap, iface)
		if netSpec == "" {
			writeError(w, http.StatusNotFound, fmt.Sprintf("Interface %s not found on VM %d", iface, vm.VMID))
			return
		}
		parts := strings.Split(netSpec, ",")
		kept := []string{}
		for i, p := range parts {
			p = strings.TrimSpace(p)
			if i == 0 && req.Model != "" && allowedNICModels[req.Model] && strings.Contains(p, "=") {
				kv := strings.SplitN(p, "=", 2)
				kept = append(kept, req.Model+"="+kv[1])
				continue
			}
			if (req.Bridge != "" && strings.HasPrefix(p, "bridge=")) ||
				(req.VLANTag != nil && strings.HasPrefix(p, "tag=")) ||
				(req.Firewall != nil && strings.HasPrefix(p, "firewall=")) ||
				(req.LinkUp != nil && strings.HasPrefix(p, "link_down=")) ||
				(req.RateLimit != "" && strings.HasPrefix(p, "rate=")) {
				continue
			}
			kept = append(kept, p)
		}
		if req.Bridge != "" {
			kept = append(kept, "bridge="+strings.TrimSpace(req.Bridge))
		}
		if req.VLANTag != nil && *req.VLANTag > 0 {
			kept = append(kept, "tag="+strconv.Itoa(*req.VLANTag))
		}
		if req.Firewall != nil {
			if *req.Firewall {
				kept = append(kept, "firewall=1")
			} else {
				kept = append(kept, "firewall=0")
			}
		}
		if req.LinkUp != nil {
			if *req.LinkUp {
				kept = append(kept, "link_down=0")
			} else {
				kept = append(kept, "link_down=1")
			}
		}
		if req.RateLimit != "" && req.RateLimit != "unlimited" {
			if val := strings.Fields(req.RateLimit); len(val) > 0 {
				kept = append(kept, "rate="+val[0])
			}
		}
		params := url.Values{}
		params.Set(iface, strings.Join(kept, ","))
		if err := s.pve.UpdateVMConfig(vm.Node, vm.VMID, params); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox %s update failed: %v", iface, err))
			return
		}
		if updatedCfg, err := s.pve.GetVMConfig(vm.Node, vm.VMID); err == nil {
			parsed := parseNetSpec(iface, asString(updatedCfg, iface))
			found := false
			for i := range vm.Networks {
				if vm.Networks[i].Interface == iface {
					parsed.IPv4 = vm.Networks[i].IPv4
					vm.Networks[i] = parsed
					found = true
					break
				}
			}
			if !found {
				vm.Networks = append(vm.Networks, parsed)
			}
		}
	} else {
		for i := range vm.Networks {
			if vm.Networks[i].Interface != iface {
				continue
			}
			if req.Bridge != "" {
				vm.Networks[i].Bridge = strings.TrimSpace(req.Bridge)
			}
			if req.VLANTag != nil {
				vm.Networks[i].VLANTag = *req.VLANTag
			}
			vm.Networks[i].VNet = formatNetVNet(vm.Networks[i].Bridge, vm.Networks[i].VLANTag)
			if req.Model != "" {
				vm.Networks[i].Model = req.Model
			}
			if req.Firewall != nil {
				vm.Networks[i].Firewall = *req.Firewall
			}
			if req.LinkUp != nil {
				vm.Networks[i].LinkUp = *req.LinkUp
			}
			if req.RateLimit != "" {
				vm.Networks[i].RateLimit = req.RateLimit
			}
		}
	}
	if req.FirewallGroupID != "" {
		vm.FirewallGroupID = req.FirewallGroupID
	}
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.nic.update", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Updated %s (bridge=%q, vlan=%v)", iface, req.Bridge, req.VLANTag),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleVNCProxy(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	s.store.mu.RLock()
	_, vmPtr := s.findVM(vmID)
	var vmCopy VM
	if vmPtr != nil {
		vmCopy = *vmPtr
	}
	s.store.mu.RUnlock()

	if vmPtr == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vmCopy.TenantID) {
		s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.denied", "denied",
			"Blocked cross-tenant vncproxy ticket request", clientIP(r))
		writeError(w, http.StatusForbidden, "Access denied: VM belongs to another project")
		return
	}

	ticket, err := s.relay.MintTicket(sess, &vmCopy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to mint console ticket")
		return
	}
	// Never expose raw Proxmox API tokens or PVE VNC tickets to the browser!
	// The browser connects only to our authenticated, tenant-checked WebSocket relay.
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":      s.cfg.ProxmoxMode,
		"vmid":      vmCopy.VMID,
		"node":      vmCopy.Node,
		"ticket":    ticket.Token,
		"expiresAt": ticket.ExpiresAt.UTC().Format(time.RFC3339),
		"wsPath":    fmt.Sprintf("/api/v1/vms/%s/vncws?ticket=%s", vmCopy.ID, url.QueryEscape(ticket.Token)),
	})
}

func (s *Server) isTaskAllowedForSession(sess *UserSession, upid string) bool {
	if sess.Role == "super_admin" {
		return true
	}
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	for _, t := range s.store.data.Tasks {
		if t.UPID == upid && s.canAccessTenant(sess, t.TenantID) {
			return true
		}
	}
	return false
}

func (s *Server) handleTaskStatus(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	node := r.PathValue("node")
	upid := r.PathValue("upid")
	if !s.isTaskAllowedForSession(sess, upid) {
		writeError(w, http.StatusForbidden, "Access denied: task belongs to another project")
		return
	}
	if s.isLiveProxmox() {
		status, err := s.pve.GetTaskStatus(node, upid)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	for _, t := range s.store.data.Tasks {
		if t.UPID == upid && s.canAccessTenant(sess, t.TenantID) {
			writeJSON(w, http.StatusOK, t)
			return
		}
	}
	writeError(w, http.StatusNotFound, "Task not found")
}

func (s *Server) handleCreateNetwork(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canAdminTenant(sess) {
		writeError(w, http.StatusForbidden, "Project admin required")
		return
	}
	var req VPCNetwork
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "Network name is required")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	tenant := s.findTenantLocked(sess.ActiveTenantID)
	if tenant == nil {
		writeError(w, http.StatusNotFound, "Active project not found")
		return
	}
	if s.store.ComputeUsage(tenant.ID).VPCs+1 > tenant.Quota.VPCs {
		writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("Quota exceeded: max %d VPC networks in %s", tenant.Quota.VPCs, tenant.Name))
		return
	}
	req.ID = fmt.Sprintf("vpc-%d", time.Now().UnixNano())
	req.TenantID = sess.ActiveTenantID
	if req.VNet == "" {
		req.VNet = fmt.Sprintf("vn%05d", time.Now().Unix()%99999)
	}
	if req.Type == "" {
		req.Type = "vxlan"
	}
	if req.Zone == "" {
		req.Zone = "evpn-prod"
	}
	req.Status = "active"
	req.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	s.store.data.Networks = append([]VPCNetwork{req}, s.store.data.Networks...)
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "network.create", ResourceType: "vpc", ResourceID: req.ID, ResourceName: req.Name,
		SourceIP: clientIP(r), Result: "success", Detail: fmt.Sprintf("Created %s VNet %s (%s)", req.Type, req.VNet, req.CIDR),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleCreateFirewallRule(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Write access required")
		return
	}
	var req FirewallRule
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.PortRange) == "" {
		writeError(w, http.StatusBadRequest, "Port range is required")
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	req.ID = fmt.Sprintf("fw-%d", time.Now().UnixNano())
	req.TenantID = sess.ActiveTenantID
	req.Enabled = true
	if req.Direction != "ingress" && req.Direction != "egress" {
		req.Direction = "ingress"
	}
	if req.Action != "ACCEPT" && req.Action != "DROP" {
		req.Action = "ACCEPT"
	}
	if req.Protocol == "" {
		req.Protocol = "tcp"
	}
	s.store.data.FirewallRules = append([]FirewallRule{req}, s.store.data.FirewallRules...)
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "firewall.rule.create", ResourceType: "firewall", ResourceID: req.ID, ResourceName: req.GroupName,
		SourceIP: clientIP(r), Result: "success", Detail: fmt.Sprintf("%s %s %s:%s from %s", req.Direction, req.Action, req.Protocol, req.PortRange, req.SourceCIDR),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleCreateSSHKey(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Write access required")
		return
	}
	var req struct {
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.PublicKey) == "" {
		writeError(w, http.StatusBadRequest, "Name and SSH public key are required")
		return
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(req.PublicKey)))
	key := SSHKey{
		ID: fmt.Sprintf("key-%d", time.Now().UnixNano()), TenantID: sess.ActiveTenantID,
		Name: strings.TrimSpace(req.Name), Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]),
		PublicKey: strings.TrimSpace(req.PublicKey), CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.data.SSHKeys = append([]SSHKey{key}, s.store.data.SSHKeys...)
	s.store.AddAudit(AuditEvent{
		TenantID: sess.ActiveTenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "sshkey.create", ResourceType: "sshkey", ResourceID: key.ID, ResourceName: key.Name,
		SourceIP: clientIP(r), Result: "success", Detail: key.Fingerprint,
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, key)
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if sess.Role != "super_admin" {
		writeError(w, http.StatusForbidden, "Super admin required to create projects")
		return
	}
	var req Tenant
	if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "Project name is required")
		return
	}
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.Name), " ", "-"))
	req.ID = "ten-" + slug
	req.Slug = slug

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.findTenantLocked(req.ID) != nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("Project '%s' already exists", slug))
		return
	}
	if req.ProxmoxPool == "" {
		req.ProxmoxPool = "pool-" + slug
	}
	if req.AuthentikGroup == "" {
		req.AuthentikGroup = "cloud-" + slug + "-admins"
	}
	if req.Quota.VCPU == 0 {
		req.Quota = ResourceQuota{VCPU: 32, MemoryGiB: 128, StorageGiB: 2000, VMs: 10, VPCs: 3}
	}
	req.Status = "active"
	req.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	if s.isLiveProxmox() {
		if err := s.pve.EnsurePool(req.ProxmoxPool, req.Name); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to create Proxmox pool: %v", err))
			return
		}
	}

	s.store.data.Tenants = append(s.store.data.Tenants, req)
	s.store.AddAudit(AuditEvent{
		TenantID: req.ID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "project.create", ResourceType: "tenant", ResourceID: req.ID, ResourceName: req.Name,
		SourceIP: clientIP(r), Result: "success", Detail: fmt.Sprintf("Bound pool %s and SSO group %s", req.ProxmoxPool, req.AuthentikGroup),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleTaskLog(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	node := r.PathValue("node")
	upid := r.PathValue("upid")
	if !s.isTaskAllowedForSession(sess, upid) {
		writeError(w, http.StatusForbidden, "Access denied: task log belongs to another project")
		return
	}
	if s.isLiveProxmox() {
		lines, err := s.pve.GetTaskLog(node, upid, 200)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"upid": upid, "lines": lines})
		return
	}
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	for _, t := range s.store.data.Tasks {
		if t.UPID == upid && s.canAccessTenant(sess, t.TenantID) {
			writeJSON(w, http.StatusOK, map[string]any{"upid": upid, "lines": t.Log})
			return
		}
	}
	writeError(w, http.StatusNotFound, "Task not found")
}

func (s *Server) handleSyncLive(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !s.isLiveProxmox() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "mock"})
		return
	}
	if err := s.SyncLiveState(true); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "live"})
}

func (s *Server) handleAuditCluster(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if sess.Role != "super_admin" {
		writeError(w, http.StatusForbidden, "Super admin required")
		return
	}
	cid := r.PathValue("id")
	if s.isLiveProxmox() {
		audit, err := s.pve.AuditTokenPermissions()
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.store.mu.Lock()
		for i := range s.store.data.Clusters {
			if s.store.data.Clusters[i].ID == cid || cid == "cls-live" {
				s.store.data.Clusters[i].TokenAudit = audit
				s.store.data.Clusters[i].LastSyncAt = time.Now().UTC().Format(time.RFC3339)
			}
		}
		_ = s.store.saveLocked()
		s.store.mu.Unlock()
		writeJSON(w, http.StatusOK, audit)
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for i := range s.store.data.Clusters {
		if s.store.data.Clusters[i].ID == cid {
			s.store.data.Clusters[i].TokenAudit.CheckedAt = time.Now().UTC().Format(time.RFC3339)
			s.store.data.Clusters[i].LastSyncAt = time.Now().UTC().Format(time.RFC3339)
			if !s.saveOrError(w) {
				return
			}
			writeJSON(w, http.StatusOK, s.store.data.Clusters[i].TokenAudit)
			return
		}
	}
	writeError(w, http.StatusNotFound, "Cluster not found")
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/v1/setup/complete", s.handleSetupComplete)
	mux.HandleFunc("GET /api/v1/settings/public", s.handlePublicSettings)
	mux.HandleFunc("GET /api/v1/settings", s.requireAuth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.requireAuth(s.handleUpdateSettings))

	mux.HandleFunc("GET /api/v1/auth/oidc/login", s.handleOIDCLogin)
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("POST /api/v1/auth/signup", s.handleSignup)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLocalLogin)
	mux.HandleFunc("POST /api/v1/auth/demo-login", s.handleDemoLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/switch-tenant", s.requireAuth(s.handleSwitchTenant))
	mux.HandleFunc("GET /api/v1/users", s.requireAuth(s.handleListUsers))

	mux.HandleFunc("GET /api/v1/bootstrap", s.requireAuth(s.handleBootstrap))
	mux.HandleFunc("POST /api/v1/sync", s.requireAuth(s.handleSyncLive))
	mux.HandleFunc("GET /api/v1/tasks/{node}/{upid}", s.requireAuth(s.handleTaskStatus))
	mux.HandleFunc("GET /api/v1/tasks/{node}/{upid}/log", s.requireAuth(s.handleTaskLog))
	mux.HandleFunc("POST /api/v1/vms", s.requireAuth(s.handleCreateVM))
	mux.HandleFunc("POST /api/v1/vms/bulk", s.requireAuth(s.handleBulkCreateVMs))
	mux.HandleFunc("POST /api/v1/vms/bulk-delete", s.requireAuth(s.handleBulkDeleteVMs))
	mux.HandleFunc("POST /api/v1/vms/{id}/power", s.requireAuth(s.handleVMPower))
	mux.HandleFunc("POST /api/v1/vms/{id}/clone", s.requireAuth(s.handleCloneVM))
	mux.HandleFunc("POST /api/v1/vms/{id}/migrate", s.requireAuth(s.handleMigrateVM))
	mux.HandleFunc("POST /api/v1/vms/{id}/console-key", s.requireAuth(s.handleConsoleKey))
	mux.HandleFunc("DELETE /api/v1/vms/{id}", s.requireAuth(s.handleDeleteVM))
	mux.HandleFunc("PATCH /api/v1/vms/{id}", s.requireAuth(s.handleUpdateHardware))
	mux.HandleFunc("PATCH /api/v1/vms/{id}/hardware", s.requireAuth(s.handleUpdateHardware))
	mux.HandleFunc("PATCH /api/v1/vms/{id}/cloud-init", s.requireAuth(s.handleUpdateCloudInit))
	mux.HandleFunc("PATCH /api/v1/vms/{id}/network", s.requireAuth(s.handleUpdateVMNetwork))
	mux.HandleFunc("POST /api/v1/vms/{id}/network/nics", s.requireAuth(s.handleAddVMNIC))
	mux.HandleFunc("DELETE /api/v1/vms/{id}/network/nics/{iface}", s.requireAuth(s.handleDeleteVMNIC))
	mux.HandleFunc("POST /api/v1/vms/{id}/snapshots", s.requireAuth(s.handleCreateSnapshot))
	mux.HandleFunc("POST /api/v1/vms/{id}/snapshots/{snapId}/rollback", s.requireAuth(s.handleRollbackSnapshot))
	mux.HandleFunc("DELETE /api/v1/vms/{id}/snapshots/{snapId}", s.requireAuth(s.handleDeleteSnapshot))
	mux.HandleFunc("POST /api/v1/vms/{id}/backups", s.requireAuth(s.handleCreateBackup))
	mux.HandleFunc("POST /api/v1/vms/{id}/backups/{bkpId}/restore", s.requireAuth(s.handleRestoreBackup))
	mux.HandleFunc("DELETE /api/v1/vms/{id}/backups/{bkpId}", s.requireAuth(s.handleDeleteBackup))
	mux.HandleFunc("POST /api/v1/vms/{id}/vncproxy", s.requireAuth(s.handleVNCProxy))
	mux.HandleFunc("GET /api/v1/vms/{id}/vncws", s.requireAuth(s.handleVNCWebSocket))

	mux.HandleFunc("POST /api/v1/networks", s.requireAuth(s.handleCreateNetwork))
	mux.HandleFunc("POST /api/v1/firewall-rules", s.requireAuth(s.handleCreateFirewallRule))
	mux.HandleFunc("POST /api/v1/ssh-keys", s.requireAuth(s.handleCreateSSHKey))
	mux.HandleFunc("POST /api/v1/tenants", s.requireAuth(s.handleCreateTenant))
	mux.HandleFunc("POST /api/v1/clusters/{id}/audit", s.requireAuth(s.handleAuditCluster))
	mux.HandleFunc("GET /api/v1/chat/status", s.requireAuth(s.handleChatStatus))
	mux.HandleFunc("POST /api/v1/chat", s.requireAuth(s.handleChat))

	if s.cfg.StaticDir != "" {
		fs := http.FileServer(http.Dir(s.cfg.StaticDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			path := filepath.Join(s.cfg.StaticDir, filepath.Clean(r.URL.Path))
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				fs.ServeHTTP(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(s.cfg.StaticDir, "index.html"))
		})
	}
	return s.securityAndCORS(mux)
}

func main() {
	cfg := LoadConfig()
	store := NewStore(cfg.DatabaseURL, cfg)
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("sqlite close error: %v", err)
		}
	}()

	auth := NewAuthManager(cfg)
	pve := NewProxmoxClient(cfg)
	relay := NewConsoleRelay()
	mcp := NewMCPClient(cfg)
	chatConfirm := NewChatConfirmStore()
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: pve, relay: relay, mcp: mcp, chatConfirm: chatConfirm}
	srv.loadSavedSetupEnv()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if srv.isLiveProxmox() {
		if err := srv.SyncLiveState(true); err != nil {
			log.Printf("warning: initial live Proxmox sync failed: %v", err)
		} else {
			log.Printf("Initial live Proxmox sync completed (%d clusters, %d VMs, %d images)",
				len(store.data.Clusters), len(store.data.VMs), len(store.data.Images))
		}
	}

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		tickCount := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				tickCount++
				if srv.isLiveProxmox() {
					heavy := tickCount%6 == 0
					if err := srv.SyncLiveState(heavy); err != nil {
						log.Printf("live sync error: %v", err)
					}
				} else {
					store.TickTelemetry()
				}
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		log.Println("Shutting down Stratos Cloud API gracefully...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("Stratos Cloud API listening on %s (db=%s auth=%s proxmox=%s)", httpSrv.Addr, cfg.DatabaseURL, cfg.AuthMode, cfg.ProxmoxMode)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
