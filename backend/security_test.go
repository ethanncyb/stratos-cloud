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
	"testing"
	"time"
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
