package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func VerifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

const sessionCookieName = "stratos_session"

type OIDCDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JwksURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type JWKS struct {
	Keys []JWK `json:"keys"`
}

type pendingOIDCFlow struct {
	State        string
	Nonce        string
	CodeVerifier string
	CreatedAt    time.Time
}

type AuthManager struct {
	cfg      Config
	mu       sync.RWMutex
	sessions map[string]*UserSession
	flows    map[string]pendingOIDCFlow
	disc     *OIDCDiscovery
	discExp  time.Time
	jwks     *JWKS
	jwksExp  time.Time
	http     *http.Client
}

func NewAuthManager(cfg Config) *AuthManager {
	return &AuthManager{
		cfg:      cfg,
		sessions: make(map[string]*UserSession),
		flows:    make(map[string]pendingOIDCFlow),
		http: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		},
	}
}

func (a *AuthManager) discover() (*OIDCDiscovery, error) {
	a.mu.RLock()
	if a.disc != nil && time.Now().Before(a.discExp) {
		d := a.disc
		a.mu.RUnlock()
		return d, nil
	}
	a.mu.RUnlock()

	wellKnown := strings.TrimRight(a.cfg.AuthentikIssuerURL, "/") + "/.well-known/openid-configuration"
	resp, err := a.http.Get(wellKnown)
	if err != nil {
		return nil, fmt.Errorf("fetch authentik discovery %s: %w", wellKnown, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("authentik discovery returned HTTP %d", resp.StatusCode)
	}
	var d OIDCDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return nil, err
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JwksURI == "" {
		return nil, errors.New("authentik discovery document missing required endpoints")
	}

	a.mu.Lock()
	a.disc = &d
	a.discExp = time.Now().Add(30 * time.Minute)
	a.mu.Unlock()
	return &d, nil
}

func (a *AuthManager) getJWKS(jwksURI string, forceRefresh bool) (*JWKS, error) {
	if !forceRefresh {
		a.mu.RLock()
		if a.jwks != nil && time.Now().Before(a.jwksExp) {
			j := a.jwks
			a.mu.RUnlock()
			return j, nil
		}
		a.mu.RUnlock()
	}

	resp, err := a.http.Get(jwksURI)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch JWKS returned HTTP %d", resp.StatusCode)
	}
	var j JWKS
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j); err != nil {
		return nil, err
	}

	a.mu.Lock()
	a.jwks = &j
	a.jwksExp = time.Now().Add(15 * time.Minute)
	a.mu.Unlock()
	return &j, nil
}

func randomURLToken(bytesLen int) (string, error) {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("crypto/rand failed: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// BeginOIDCLogin constructs the Authentik Authorization Code + PKCE (S256) redirect URL.
func (a *AuthManager) BeginOIDCLogin() (string, error) {
	disc, err := a.discover()
	if err != nil {
		return "", err
	}
	state, err := randomURLToken(24)
	if err != nil {
		return "", err
	}
	nonce, err := randomURLToken(24)
	if err != nil {
		return "", err
	}
	verifier, err := randomURLToken(48)
	if err != nil {
		return "", err
	}
	challenge := pkceChallengeS256(verifier)

	a.mu.Lock()
	for k, f := range a.flows {
		if time.Since(f.CreatedAt) > 10*time.Minute {
			delete(a.flows, k)
		}
	}
	a.flows[state] = pendingOIDCFlow{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: verifier,
		CreatedAt:    time.Now(),
	}
	a.mu.Unlock()

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", a.cfg.AuthentikClientID)
	q.Set("redirect_uri", a.cfg.AuthentikRedirectURI)
	q.Set("scope", a.cfg.AuthentikScopes)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return disc.AuthorizationEndpoint + "?" + q.Encode(), nil
}

func findJWK(jwks *JWKS, kid string) *JWK {
	if jwks == nil {
		return nil
	}
	if kid != "" {
		for i := range jwks.Keys {
			if jwks.Keys[i].Kid == kid {
				return &jwks.Keys[i]
			}
		}
		return nil
	}
	for i := range jwks.Keys {
		k := &jwks.Keys[i]
		if k.Use == "" || k.Use == "sig" {
			return k
		}
	}
	return nil
}

func audienceMatches(audClaim any, expected string) bool {
	if expected == "" {
		return false
	}
	switch v := audClaim.(type) {
	case string:
		return v == expected
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == expected {
				return true
			}
		}
	}
	return false
}

// VerifyIDToken validates RS256/ES256 JWT signature against Authentik JWKS and enforces
// exp, iss, aud, sub, and nonce claims.
func (a *AuthManager) VerifyIDToken(rawJWT, expectedNonce string, disc *OIDCDiscovery) (map[string]any, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed JWT")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}

	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, err
	}

	jwks, err := a.getJWKS(disc.JwksURI, false)
	if err != nil {
		return nil, err
	}
	matched := findJWK(jwks, header.Kid)
	// Retry once on missing kid to handle Authentik signing key rotation cleanly.
	if matched == nil && header.Kid != "" {
		jwks, err = a.getJWKS(disc.JwksURI, true)
		if err != nil {
			return nil, err
		}
		matched = findJWK(jwks, header.Kid)
	}
	if matched == nil {
		return nil, errors.New("no matching JWKS signing key found")
	}

	signingInput := []byte(parts[0] + "." + parts[1])
	digest := sha256.Sum256(signingInput)

	switch header.Alg {
	case "RS256":
		nBytes, err := base64.RawURLEncoding.DecodeString(matched.N)
		if err != nil {
			return nil, err
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(matched.E)
		if err != nil {
			return nil, err
		}
		eBig := new(big.Int).SetBytes(eBytes)
		if !eBig.IsInt64() || eBig.Int64() <= 0 || eBig.Int64() > math.MaxInt32 {
			return nil, errors.New("invalid RSA exponent in JWK")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: int(eBig.Int64())}
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sigBytes); err != nil {
			return nil, fmt.Errorf("invalid RS256 signature: %w", err)
		}
	case "ES256":
		xBytes, err := base64.RawURLEncoding.DecodeString(matched.X)
		if err != nil {
			return nil, err
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(matched.Y)
		if err != nil {
			return nil, err
		}
		if len(sigBytes) != 64 {
			return nil, errors.New("invalid ES256 signature length")
		}
		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		r := new(big.Int).SetBytes(sigBytes[:32])
		s := new(big.Int).SetBytes(sigBytes[32:])
		if !ecdsa.Verify(pub, digest[:], r, s) {
			return nil, errors.New("invalid ES256 signature")
		}
	default:
		return nil, fmt.Errorf("unsupported JWT algorithm: %s", header.Alg)
	}

	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, err
	}

	exp, ok := claims["exp"].(float64)
	if !ok {
		return nil, errors.New("id_token missing required exp claim")
	}
	if time.Now().Unix() > int64(exp) {
		return nil, errors.New("id_token expired")
	}

	iss, ok := claims["iss"].(string)
	if !ok || strings.TrimRight(iss, "/") != strings.TrimRight(disc.Issuer, "/") {
		return nil, fmt.Errorf("unexpected issuer claim: %q", iss)
	}

	if !audienceMatches(claims["aud"], a.cfg.AuthentikClientID) {
		return nil, errors.New("id_token audience does not match configured client ID")
	}

	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, errors.New("id_token missing required sub claim")
	}

	if expectedNonce != "" {
		if n, _ := claims["nonce"].(string); n != expectedNonce {
			return nil, errors.New("nonce mismatch")
		}
	}
	return claims, nil
}

// CompleteOIDCCallback exchanges code and maps Authentik groups to Stratos Cloud projects.
func (a *AuthManager) CompleteOIDCCallback(state, code string, tenants []Tenant, ttlHours int) (*UserSession, error) {
	a.mu.Lock()
	flow, ok := a.flows[state]
	delete(a.flows, state)
	a.mu.Unlock()
	if !ok || time.Since(flow.CreatedAt) > 10*time.Minute {
		return nil, errors.New("invalid or expired OIDC state")
	}

	disc, err := a.discover()
	if err != nil {
		return nil, err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", a.cfg.AuthentikRedirectURI)
	form.Set("client_id", a.cfg.AuthentikClientID)
	form.Set("code_verifier", flow.CodeVerifier)
	if a.cfg.AuthentikClientSecret != "" {
		form.Set("client_secret", a.cfg.AuthentikClientSecret)
	}

	resp, err := a.http.PostForm(disc.TokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("token exchange HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var tokenRes struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokenRes); err != nil {
		return nil, err
	}

	claims, err := a.VerifyIDToken(tokenRes.IDToken, flow.Nonce, disc)
	if err != nil {
		return nil, err
	}

	sub, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	if name == "" {
		name, _ = claims["preferred_username"].(string)
	}
	if name == "" {
		name = email
	}

	var groups []string
	if rawGroups, ok := claims[a.cfg.AuthentikGroupsClaim].([]any); ok {
		for _, g := range rawGroups {
			if s, ok := g.(string); ok {
				groups = append(groups, s)
			}
		}
	}

	role := "viewer"
	tenantIDs := []string{}
	isSuperAdmin := false
	for _, g := range groups {
		if g == a.cfg.AuthentikSuperAdminGrp {
			isSuperAdmin = true
		}
	}

	if isSuperAdmin {
		role = "super_admin"
		for _, t := range tenants {
			tenantIDs = append(tenantIDs, t.ID)
		}
	} else {
		for _, t := range tenants {
			for _, g := range groups {
				if g == t.AuthentikGroup || strings.HasPrefix(g, t.AuthentikGroup+":") {
					tenantIDs = append(tenantIDs, t.ID)
					if strings.HasSuffix(g, ":admin") || strings.Contains(g, "admins") {
						role = "tenant_admin"
					} else if role != "tenant_admin" && (strings.Contains(g, "ops") || strings.Contains(g, "operator")) {
						role = "operator"
					}
					break
				}
			}
		}
	}

	if len(tenantIDs) == 0 {
		return nil, errors.New("authenticated via Authentik, but no Stratos Cloud project group is assigned to this account")
	}

	return a.CreateSession(UserSession{
		Sub:            sub,
		Email:          email,
		Name:           name,
		Role:           role,
		TenantIDs:      tenantIDs,
		ActiveTenantID: tenantIDs[0],
		AuthProvider:   "authentik",
		Groups:         groups,
	}, ttlHours)
}

func (a *AuthManager) signID(id string) string {
	mac := hmac.New(sha256.New, []byte(a.cfg.SessionSecret))
	mac.Write([]byte(id))
	return id + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *AuthManager) verifyCookie(val string) (string, bool) {
	parts := strings.Split(val, ".")
	if len(parts) != 2 || parts[0] == "" {
		return "", false
	}
	expected := a.signID(parts[0])
	if !hmac.Equal([]byte(val), []byte(expected)) {
		return "", false
	}
	return parts[0], true
}

func (a *AuthManager) CreateSession(s UserSession, ttlHours int) (*UserSession, error) {
	if ttlHours < 1 || ttlHours > 168 {
		ttlHours = 12
	}
	id, err := randomURLToken(24)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	s.ID = id
	s.ExpiresAt = now.Add(time.Duration(ttlHours) * time.Hour).Unix()
	copySession := s

	a.mu.Lock()
	for k, existing := range a.sessions {
		if existing == nil || now.Unix() > existing.ExpiresAt {
			delete(a.sessions, k)
		}
	}
	a.sessions[id] = &copySession
	a.mu.Unlock()
	return &copySession, nil
}

func (a *AuthManager) SetSessionCookie(w http.ResponseWriter, s *UserSession, ttlHours int) {
	if ttlHours < 1 || ttlHours > 168 {
		ttlHours = 12
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.signID(s.ID),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.cfg.CookieSecure,
		MaxAge:   ttlHours * 3600,
	})
}

func (a *AuthManager) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if id, ok := a.verifyCookie(c.Value); ok {
			a.mu.Lock()
			delete(a.sessions, id)
			a.mu.Unlock()
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.cfg.CookieSecure,
		MaxAge:   -1,
	})
}

func (a *AuthManager) GetSessionFromRequest(r *http.Request) *UserSession {
	var sid string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if id, ok := a.verifyCookie(c.Value); ok {
			sid = id
		}
	}
	if sid == "" {
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			if id, ok := a.verifyCookie(token); ok {
				sid = id
			}
		}
	}
	if sid == "" {
		return nil
	}
	a.mu.RLock()
	s := a.sessions[sid]
	a.mu.RUnlock()
	if s == nil || time.Now().Unix() > s.ExpiresAt {
		return nil
	}
	cp := *s
	return &cp
}

func (a *AuthManager) UpdateActiveTenant(sessionID, tenantID string) (*UserSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sessionID]
	if s == nil {
		return nil, errors.New("session not found")
	}
	allowed := s.Role == "super_admin"
	for _, id := range s.TenantIDs {
		if id == tenantID {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("project access denied")
	}
	s.ActiveTenantID = tenantID
	cp := *s
	return &cp, nil
}
