# Authentik OIDC Integration Guide

Stratos Cloud authenticates users via **Authentik OpenID Connect (Authorization Code + PKCE `S256`)** with cryptographic JWT signature verification against Authentik's JWKS endpoint (`RS256` and `ES256`), automatic signing-key rotation retry, and strict validation of `exp`, `iss`, `aud`, `sub`, and `nonce` claims.

## 1. Create the Provider & Application in Authentik

1. Open **Authentik Admin → Applications → Providers → Create → OAuth2/OpenID Provider**.
2. Set:
   - **Name**: `stratos-cloud-console`
   - **Client type**: `Confidential`
   - **Client ID**: `stratos-cloud-console`
   - **Redirect URIs**: `https://your-cloud-domain/api/v1/auth/oidc/callback` (strict)
   - **Signing Key**: **RSA key** (recommended — also required if you reuse this Authentik instance directly for Proxmox VE OIDC realms, since Proxmox has known issues with ECDSA signing keys).
   - **Scopes**: `openid`, `profile`, `email`, and a custom/default `groups` claim mapping.
3. Create an **Application** named `Stratos Cloud` with slug `stratos-cloud` linked to the provider above.

## 2. Configure Groups for Multi-Tenant RBAC

Create groups in Authentik matching your Stratos Cloud projects:

| Authentik Group | Granted Access |
|---|---|
| `cloud-superadmins` | Global `super_admin` across all projects, clusters, settings, and ACL audits |
| `cloud-prod-admins` | `tenant_admin` in `pool-prod-core` |
| `cloud-eng-ops` | `operator` in `pool-eng-platform` |
| `cloud-analytics-viewers` | Read-only `viewer` in `pool-analytics-stage` |

## 3. Enable OIDC on Stratos Cloud

```env
AUTH_MODE=oidc
AUTH_ALLOW_DEMO_FALLBACK=false
COOKIE_SECURE=true
AUTHENTIK_ISSUER_URL=https://sso.cloud.internal/application/o/stratos-cloud
AUTHENTIK_CLIENT_ID=stratos-cloud-console
AUTHENTIK_CLIENT_SECRET=<client-secret>
AUTHENTIK_REDIRECT_URI=https://your-cloud-domain/api/v1/auth/oidc/callback
AUTHENTIK_GROUPS_CLAIM=groups
AUTHENTIK_SUPERADMIN_GROUP=cloud-superadmins
```

You can copy a ready-to-import **Authentik Blueprint YAML** directly inside the console under **Administration → Identity Provider (SSO)**.

## 4. Hybrid Mode (Local Login & Self-Service Signup)

Alongside Authentik SSO, Stratos Cloud supports local email/password accounts stored in the SQLite `users` table (`bcrypt` cost 12):

```env
AUTH_ALLOW_LOCAL_LOGIN=true
AUTH_ALLOW_SIGNUP=true
```

- Self-service signup automatically creates an isolated starter project, a matching Proxmox resource pool (in live mode), and a starter VPC.
- Super Admins can toggle local login, signup, and demo fallback live under **Administration → Platform Settings**.
- Set both to `false` (along with `AUTH_ALLOW_DEMO_FALLBACK=false` and `AUTH_MODE=oidc`) to enforce Authentik SSO only.
