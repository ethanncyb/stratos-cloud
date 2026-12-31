package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	pld, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(pld)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyIDTokenClaims(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	jwks := JWKS{Keys: []JWK{{
		Kty: "RSA",
		Kid: "kid-1",
		Use: "sig",
		N:   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.PublicKey.E)).Bytes()),
	}}}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jwks)
	}))
	defer jwksSrv.Close()

	cfg := LoadConfig()
	cfg.AuthentikClientID = "stratos-test-client"
	auth := NewAuthManager(cfg)
	disc := &OIDCDiscovery{Issuer: "https://sso.test/o/stratos", JwksURI: jwksSrv.URL}

	validClaims := map[string]any{
		"sub":   "user-123",
		"iss":   disc.Issuer,
		"aud":   cfg.AuthentikClientID,
		"exp":   time.Now().Add(time.Hour).Unix(),
		"nonce": "nonce-abc",
	}
	tok := signTestJWT(t, priv, "kid-1", validClaims)
	if _, err := auth.VerifyIDToken(tok, "nonce-abc", disc); err != nil {
		t.Fatalf("expected valid token to pass, got: %v", err)
	}

	// Missing exp must fail
	noExp := map[string]any{"sub": "u", "iss": disc.Issuer, "aud": cfg.AuthentikClientID, "nonce": "n"}
	if _, err := auth.VerifyIDToken(signTestJWT(t, priv, "kid-1", noExp), "n", disc); err == nil {
		t.Fatal("expected missing exp claim to be rejected")
	}

	// Wrong audience must fail
	badAud := map[string]any{"sub": "u", "iss": disc.Issuer, "aud": "other-app", "exp": time.Now().Add(time.Hour).Unix(), "nonce": "n"}
	if _, err := auth.VerifyIDToken(signTestJWT(t, priv, "kid-1", badAud), "n", disc); err == nil {
		t.Fatal("expected mismatched aud claim to be rejected")
	}

	// Expired token must fail
	expired := map[string]any{"sub": "u", "iss": disc.Issuer, "aud": cfg.AuthentikClientID, "exp": time.Now().Add(-time.Minute).Unix(), "nonce": "n"}
	if _, err := auth.VerifyIDToken(signTestJWT(t, priv, "kid-1", expired), "n", disc); err == nil {
		t.Fatal("expected expired token to be rejected")
	}

	// Wrong issuer must fail
	badIss := map[string]any{"sub": "u", "iss": "https://evil.example", "aud": cfg.AuthentikClientID, "exp": time.Now().Add(time.Hour).Unix(), "nonce": "n"}
	if _, err := auth.VerifyIDToken(signTestJWT(t, priv, "kid-1", badIss), "n", disc); err == nil {
		t.Fatal("expected wrong issuer to be rejected")
	}

	// Wrong nonce must fail
	if _, err := auth.VerifyIDToken(tok, "wrong-nonce", disc); err == nil {
		t.Fatal("expected nonce mismatch to be rejected")
	}
}

func TestLogoValidationBlocksSVGXSS(t *testing.T) {
	if isSafeLogoURL("data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+PC9zdmc+") {
		t.Fatal("expected SVG data URL to be rejected")
	}
	if isSafeLogoURL("javascript:alert(1)") {
		t.Fatal("expected javascript: URI to be rejected")
	}
	if !isSafeLogoURL("data:image/png;base64,iVBORw0KGgo=") {
		t.Fatal("expected PNG data URL to be allowed")
	}
	if !isSafeLogoURL("https://cdn.example.com/logo.png") {
		t.Fatal("expected HTTPS URL to be allowed")
	}
}

func TestSQLitePersistenceAndRBAC(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowDemoFallback = true
	cfg.AllowedOrigin = "https://console.example.com"

	store := NewStore(dbFile, cfg)
	auth := NewAuthManager(cfg)
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: NewProxmoxClient(cfg)}
	handler := srv.routes()

	// 1. Disallowed CORS origin must not be reflected
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected evil origin rejected, got %q", got)
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("expected nosniff security header")
	}

	// 2. Allowed CORS origin should be reflected
	req = httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("Origin", "https://console.example.com")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "https://console.example.com" {
		t.Fatalf("expected allowed origin echoed, got %q", got)
	}

	// 3. Demo login as viewer -> verify cannot stop VM and cannot touch another tenant's VM
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"analytics_viewer"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("demo login failed: %d %s", rr.Code, rr.Body.String())
	}
	cookies := rr.Result().Cookies()

	// Viewer cannot stop own VM
	req = httptest.NewRequest(http.MethodPost, "/api/v1/vms/vm-301/power", bytes.NewBufferString(`{"action":"stop"}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected viewer stop own VM to return 403, got %d", rr.Code)
	}

	// Viewer cannot access another tenant's VM
	req = httptest.NewRequest(http.MethodPost, "/api/v1/vms/vm-101/power", bytes.NewBufferString(`{"action":"stop"}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected cross-tenant VM access to return 403, got %d", rr.Code)
	}

	// 4. Super admin updates settings -> close DB -> reopen DB -> verify persisted
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"super_admin"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	adminCookies := rr.Result().Cookies()

	// SVG logo must be blocked
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"platformTitle":"Test Cloud","logoDataUrl":"data:image/svg+xml;base64,PHN2Zz4="}`))
	for _, c := range adminCookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected SVG logo to return 400, got %d", rr.Code)
	}

	// Valid title persists across SQLite close + reopen
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"platformTitle":"Persisted Cloud","platformSubtitle":"Prod","sessionTimeoutHours":8}`))
	for _, c := range adminCookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected settings save 200, got %d %s", rr.Code, rr.Body.String())
	}

	// Unsigned Bearer token must be rejected
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	req.Header.Set("Authorization", "Bearer unsigned-fake-session")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected unsigned bearer token to return 401, got %d", rr.Code)
	}

	_ = store.Close()

	reopened := NewStore(dbFile, cfg)
	defer func() { _ = reopened.Close() }()
	if reopened.data.Settings.PlatformTitle != "Persisted Cloud" {
		t.Fatalf("expected persisted title 'Persisted Cloud', got %q", reopened.data.Settings.PlatformTitle)
	}
}

func TestSignupLocalLoginAndToggles(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "auth.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowLocalLogin = true
	cfg.AuthAllowSignup = true
	cfg.AuthAllowDemoFallback = false

	store := NewStore(dbFile, cfg)
	defer func() { _ = store.Close() }()
	auth := NewAuthManager(cfg)
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: NewProxmoxClient(cfg), relay: NewConsoleRelay()}
	handler := srv.routes()

	// 1. Weak password rejected
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", bytes.NewBufferString(`{"name":"Ada Lovelace","email":"ada@example.com","password":"short","projectName":"Ada Lab"}`))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected weak password 400, got %d", rr.Code)
	}

	// 2. Valid signup creates isolated tenant, starter VPC, bcrypt user (hash never leaked)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", bytes.NewBufferString(`{"name":"Ada Lovelace","email":"ada@example.com","password":"super-secret-password","projectName":"Ada Lab"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected signup 201, got %d %s", rr.Code, rr.Body.String())
	}
	if bytes.Contains(rr.Body.Bytes(), []byte("passwordHash")) || bytes.Contains(rr.Body.Bytes(), []byte("$2a$")) {
		t.Fatal("password hash must never be exposed in API responses")
	}
	adaCookies := rr.Result().Cookies()

	// 3. New user cannot see other tenants' VMs in bootstrap
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	for _, c := range adaCookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected bootstrap 200, got %d", rr.Code)
	}
	var boot struct {
		VMs     []VM     `json:"vms"`
		Tenants []Tenant `json:"tenants"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if len(boot.Tenants) != 1 || len(boot.VMs) != 0 {
		t.Fatalf("expected strictly isolated empty starter tenant, got tenants=%d vms=%d", len(boot.Tenants), len(boot.VMs))
	}

	// 4. Duplicate email returns 409 Conflict
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", bytes.NewBufferString(`{"name":"Ada Two","email":"ADA@example.com","password":"another-strong-password"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected duplicate email 409, got %d", rr.Code)
	}

	// 5. Wrong password returns 401
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"ada@example.com","password":"wrong-password"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected wrong password 401, got %d", rr.Code)
	}

	// 6. Correct password returns 200
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"ada@example.com","password":"super-secret-password"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected valid local login 200, got %d %s", rr.Code, rr.Body.String())
	}

	// 7. Disabled toggles block signup and login with 403
	store.mu.Lock()
	store.data.Settings.AllowLocalSignup = false
	store.data.Settings.AllowLocalLogin = false
	store.mu.Unlock()

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", bytes.NewBufferString(`{"name":"Bob","email":"bob@example.com","password":"strong-password-123"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected disabled signup 403, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"ada@example.com","password":"super-secret-password"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected disabled local login 403, got %d", rr.Code)
	}
}

func TestWebSocketConsoleRelayIsolation(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ws.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowDemoFallback = true
	cfg.AllowedOrigin = "https://console.example.com"

	store := NewStore(dbFile, cfg)
	defer func() { _ = store.Close() }()
	auth := NewAuthManager(cfg)
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: NewProxmoxClient(cfg), relay: NewConsoleRelay()}
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	// Log in as analytics_viewer (only allowed vm-301 in pool-analytics-stage)
	resp, err := http.Post(ts.URL+"/api/v1/auth/demo-login", "application/json", bytes.NewBufferString(`{"persona":"analytics_viewer"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("analytics login failed: %v", err)
	}
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	cookieHdr := http.Header{}
	for _, c := range cookies {
		cookieHdr.Add("Cookie", c.Name+"="+c.Value)
	}

	// 1. Cross-tenant ticket mint (vm-101 belongs to prod-core) must return 403
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/vms/vm-101/vncproxy", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("vncproxy req failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected cross-tenant vncproxy 403, got %d", resp.StatusCode)
	}

	// 2. Mint valid ticket for own VM (vm-301)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/vms/vm-301/vncproxy", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("own vncproxy failed: %v", err)
	}
	var ticketResp struct {
		Ticket string `json:"ticket"`
		WSPath string `json:"wsPath"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ticketResp)
	_ = resp.Body.Close()
	if ticketResp.Ticket == "" || ticketResp.WSPath == "" {
		t.Fatalf("expected non-empty ticket and wsPath, got %+v", ticketResp)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + ticketResp.WSPath

	// 3. CSWSH: disallowed Origin header must be rejected
	evilHdr := cookieHdr.Clone()
	evilHdr.Set("Origin", "https://evil.example.com")
	if _, r, err := websocket.DefaultDialer.Dial(wsURL, evilHdr); err == nil {
		t.Fatal("expected CSWSH origin to be rejected")
	} else if r != nil && r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected CSWSH 403, got %d", r.StatusCode)
	}

	// 4. Cross-tenant WS connect using own ticket against another tenant's VM must be rejected
	crossURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/vms/vm-101/vncws?ticket=" + ticketResp.Ticket
	if _, r, err := websocket.DefaultDialer.Dial(crossURL, cookieHdr); err == nil {
		t.Fatal("expected cross-tenant WS connect to be rejected")
	} else if r != nil && r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected cross-tenant WS 403, got %d", r.StatusCode)
	}

	// 5. Valid same-tenant WS connect succeeds and echoes authenticated frames
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, cookieHdr)
	if err != nil {
		t.Fatalf("expected valid WS connect to succeed, got: %v", err)
	}
	_, welcomeBytes, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("expected welcome frame: %v", err)
	}
	var welcome map[string]any
	_ = json.Unmarshal(welcomeBytes, &welcome)
	if welcome["type"] != "connected" || welcome["vmId"] != "vm-301" {
		t.Fatalf("unexpected welcome payload: %+v", welcome)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ping-key")); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	_, ackBytes, err := conn.ReadMessage()
	if err != nil || !bytes.Contains(ackBytes, []byte("ping-key")) {
		t.Fatalf("expected ack echo, got err=%v body=%s", err, string(ackBytes))
	}
	_ = conn.Close()

	// 6. Ticket replay (single-use) must be rejected with 403
	if _, r, err := websocket.DefaultDialer.Dial(wsURL, cookieHdr); err == nil {
		t.Fatal("expected replayed single-use ticket to be rejected")
	} else if r != nil && r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected replay 403, got %d", r.StatusCode)
	}
}

func TestMultiTenancyTaskLogPrivateImageAndHeaderSpoofing(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "mt.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowDemoFallback = true

	store := NewStore(dbFile, cfg)
	defer func() { _ = store.Close() }()
	auth := NewAuthManager(cfg)
	srv := &Server{cfg: cfg, store: store, auth: auth, pve: NewProxmoxClient(cfg), relay: NewConsoleRelay()}
	handler := srv.routes()

	// Log in as eng_operator (ten-eng-platform only)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"eng_operator"}`))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("eng_operator login failed: %d", rr.Code)
	}
	engCookies := rr.Result().Cookies()

	// 1. Cross-tenant task status & log access must return 403
	store.mu.RLock()
	prodUPID := ""
	prodNode := ""
	for _, tk := range store.data.Tasks {
		if tk.TenantID == "ten-prod-core" {
			prodUPID = tk.UPID
			prodNode = tk.Node
			break
		}
	}
	store.mu.RUnlock()
	if prodUPID == "" {
		t.Fatal("expected seeded prod task UPID")
	}
	for _, path := range []string{
		"/api/v1/tasks/" + prodNode + "/" + prodUPID,
		"/api/v1/tasks/" + prodNode + "/" + prodUPID + "/log",
	} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		for _, c := range engCookies {
			req.AddCookie(c)
		}
		rr = httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected cross-tenant %s to return 403, got %d %s", path, rr.Code, rr.Body.String())
		}
	}

	// 2. Private image owned by ten-prod-core (img-cuda-ai) must be rejected for ten-eng-platform
	for _, ep := range []struct {
		path string
		body string
	}{
		{"/api/v1/vms", `{"name":"steal-img","imageId":"img-cuda-ai","vcpu":2,"memoryGiB":4,"diskGiB":20}`},
		{"/api/v1/vms/bulk", `{"namePrefix":"steal","count":2,"imageId":"img-cuda-ai","vcpu":2,"memoryGiB":4,"diskGiB":20}`},
	} {
		req = httptest.NewRequest(http.MethodPost, ep.path, bytes.NewBufferString(ep.body))
		for _, c := range engCookies {
			req.AddCookie(c)
		}
		rr = httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected private image clone on %s to return 403, got %d %s", ep.path, rr.Code, rr.Body.String())
		}
	}

	// 3. X-Tenant-Id header spoofing must NOT leak ten-prod-core VMs in bootstrap
	req = httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	req.Header.Set("X-Tenant-Id", "ten-prod-core")
	for _, c := range engCookies {
		req.AddCookie(c)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap failed: %d", rr.Code)
	}
	var boot struct {
		VMs []VM `json:"vms"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &boot)
	for _, vm := range boot.VMs {
		if vm.TenantID != "ten-eng-platform" {
			t.Fatalf("X-Tenant-Id spoofing leaked VM %s from tenant %s!", vm.Name, vm.TenantID)
		}
	}
}
