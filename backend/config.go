package main

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port          string
	StaticDir     string
	DatabaseURL   string // e.g., file:data/platform.db or postgres://...
	DBDriver      string // "sqlite" (default) or "postgres" (reference)
	AllowedOrigin string
	SessionSecret string
	CookieSecure  bool

	// Proxmox VE configuration
	ProxmoxMode           string // "mock" or "live"
	ProxmoxURL            string
	ProxmoxTokenID        string
	ProxmoxTokenSecret    string
	ProxmoxTLSSkipVerify  bool
	ProxmoxCABundle       string
	ProxmoxClusterName    string
	ProxmoxDefaultStorage string
	ProxmoxBackupStorage  string
	ProxmoxDefaultBridge  string
	ProxmoxDefaultSubnet  string

	// Authentik OIDC & local auth configuration
	AuthMode               string // "demo" or "oidc"
	AuthAllowDemoFallback  bool
	AuthAllowLocalLogin    bool
	AuthAllowSignup        bool
	AuthentikIssuerURL     string
	AuthentikClientID      string
	AuthentikClientSecret  string
	AuthentikRedirectURI   string
	AuthentikGroupsClaim   string
	AuthentikSuperAdminGrp string
	AuthentikScopes        string

	// Proxmox MCP Server & AI Chatbot configuration
	MCPEnabled           bool
	MCPServerURL         string // e.g. http://proxmox-mcp:8811/mcp
	MCPAuthToken         string
	MCPAuthTokenRead     string
	MCPAuthTokenOperator string
	MCPAuthTokenAdmin    string
	ChatLLMBaseURL       string // Optional OpenAI-compatible API endpoint
	ChatLLMAPIKey        string
	ChatLLMModel         string
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

// subnetPrefix normalizes an IPv4 CIDR (e.g. "10.10.0.0/24"), host IP
// (e.g. "10.10.0.10"), or 3-octet prefix (e.g. "10.10.0") into a /24 prefix.
func subnetPrefix(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 && len(parts) != 4 {
		return fallback
	}
	for _, p := range parts {
		if len(p) == 0 {
			return fallback
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return fallback
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return fallback
		}
	}
	return strings.Join(parts[:3], ".")
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "stratos-dev-secret-fallback-change-me"
	}
	return hex.EncodeToString(b)
}

func LoadConfig() Config {
	authMode := strings.ToLower(envOr("AUTH_MODE", "demo"))
	if authMode != "oidc" {
		authMode = "demo"
	}

	pveMode := strings.ToLower(envOr("PROXMOX_MODE", "mock"))
	if pveMode != "live" {
		pveMode = "mock"
	}

	dbDriver := strings.ToLower(envOr("DB_DRIVER", "sqlite"))
	dbURL := envOr("DATABASE_URL", "data/platform.db")

	return Config{
		Port:                   envOr("PORT", "8080"),
		StaticDir:              envOr("STATIC_DIR", ""),
		DBDriver:               dbDriver,
		DatabaseURL:            dbURL,
		AllowedOrigin:          envOr("ALLOWED_ORIGIN", ""),
		SessionSecret:          envOr("SESSION_SECRET", randomHex(32)),
		CookieSecure:           envBool("COOKIE_SECURE", false),
		ProxmoxMode:            pveMode,
		ProxmoxURL:             strings.TrimRight(envOr("PROXMOX_URL", "https://pve-usw.cloud.internal:8006"), "/"),
		ProxmoxTokenID:         envOr("PROXMOX_TOKEN_ID", "cloudplatform@pve!api"),
		ProxmoxTokenSecret:     envOr("PROXMOX_TOKEN_SECRET", ""),
		ProxmoxTLSSkipVerify:   envBool("PROXMOX_TLS_SKIP_VERIFY", true),
		ProxmoxCABundle:        envOr("PROXMOX_CA_BUNDLE", ""),
		ProxmoxClusterName:     envOr("PROXMOX_CLUSTER_NAME", "us-west-1"),
		ProxmoxDefaultStorage:  envOr("PROXMOX_DEFAULT_STORAGE", ""),
		ProxmoxBackupStorage:   envOr("PROXMOX_BACKUP_STORAGE", ""),
		ProxmoxDefaultBridge:   envOr("PROXMOX_DEFAULT_BRIDGE", "vmbr0"),
		ProxmoxDefaultSubnet:   subnetPrefix(envOr("PROXMOX_DEFAULT_SUBNET", "10.10.0"), "10.10.0"),
		AuthMode:               authMode,
		AuthAllowDemoFallback:  envBool("AUTH_ALLOW_DEMO_FALLBACK", true),
		AuthAllowLocalLogin:    envBool("AUTH_ALLOW_LOCAL_LOGIN", true),
		AuthAllowSignup:        envBool("AUTH_ALLOW_SIGNUP", true),
		AuthentikIssuerURL:     strings.TrimRight(envOr("AUTHENTIK_ISSUER_URL", "https://sso.cloud.internal/application/o/stratos-cloud"), "/"),
		AuthentikClientID:      envOr("AUTHENTIK_CLIENT_ID", "stratos-cloud-console"),
		AuthentikClientSecret:  envOr("AUTHENTIK_CLIENT_SECRET", ""),
		AuthentikRedirectURI:   envOr("AUTHENTIK_REDIRECT_URI", "http://localhost:8080/api/v1/auth/oidc/callback"),
		AuthentikGroupsClaim:   envOr("AUTHENTIK_GROUPS_CLAIM", "groups"),
		AuthentikSuperAdminGrp: envOr("AUTHENTIK_SUPERADMIN_GROUP", "cloud-superadmins"),
		AuthentikScopes:        envOr("AUTHENTIK_SCOPES", "openid profile email groups"),
		MCPEnabled:             envBool("MCP_ENABLED", true),
		MCPServerURL:           strings.TrimRight(envOr("MCP_SERVER_URL", ""), "/"),
		MCPAuthToken:           envOr("MCP_AUTH_TOKEN", ""),
		MCPAuthTokenRead:       envOr("MCP_AUTH_TOKEN_READ", ""),
		MCPAuthTokenOperator:   envOr("MCP_AUTH_TOKEN_OPERATOR", ""),
		MCPAuthTokenAdmin:      envOr("MCP_AUTH_TOKEN_ADMIN", ""),
		ChatLLMBaseURL:         strings.TrimRight(envOr("CHAT_LLM_BASE_URL", ""), "/"),
		ChatLLMAPIKey:          envOr("CHAT_LLM_API_KEY", ""),
		ChatLLMModel:           envOr("CHAT_LLM_MODEL", "gpt-4o-mini"),
	}
}
