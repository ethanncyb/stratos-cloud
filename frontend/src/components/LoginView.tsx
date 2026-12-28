import React, { useState } from 'react'
import { ArrowRight, KeyRound, ShieldCheck, Layers, Server, Eye, Sun, Moon } from 'lucide-react'
import type { PlatformSettings } from '../types'
import { BrandLogo } from './Icons'

interface LoginViewProps {
  health: {
    database?: string
    proxmoxMode: string
    authMode: string
    authAllowDemoFallback: boolean
    authentikIssuer: string
    authentikClientId: string
    authentikRedirectUri: string
  } | null
  branding: PlatformSettings
  theme: 'dark' | 'light'
  onToggleTheme: () => void
  onDemoLogin: (persona: string) => Promise<void>
}

const PERSONAS = [
  {
    id: 'super_admin',
    name: 'Alex Mercer — Platform Super Admin',
    meta: 'ALL PROJECTS · CLUSTERS · SETTINGS · SSO',
    badge: 'SUPER ADMIN',
    icon: ShieldCheck,
  },
  {
    id: 'prod_admin',
    name: 'Elena Vance — Production Core',
    meta: 'pool-prod-core · 5 VMs · FULL CONTROL',
    badge: 'PROJECT ADMIN',
    icon: Layers,
  },
  {
    id: 'eng_operator',
    name: 'Priya Nair — Engineering Platform',
    meta: 'pool-eng-platform · 4 VMs · POWER + CONSOLE',
    badge: 'OPERATOR',
    icon: Server,
  },
  {
    id: 'analytics_viewer',
    name: 'Soren Lind — Analytics & Staging',
    meta: 'pool-analytics-stage · READ-ONLY ACCESS',
    badge: 'VIEWER',
    icon: Eye,
  },
]

export const LoginView: React.FC<LoginViewProps> = ({ health, branding, theme, onToggleTheme, onDemoLogin }) => {
  const [loading, setLoading] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [ssoNotice, setSsoNotice] = useState<string | null>(null)

  const handleAuthentikSSO = () => {
    setError(null)
    if (health?.authMode === 'oidc') {
      window.location.href = '/api/v1/auth/oidc/login'
      return
    }
    setSsoNotice(
      'Demo mode active (AUTH_MODE=demo). Set AUTH_MODE=oidc, AUTHENTIK_ISSUER_URL, and AUTHENTIK_CLIENT_ID in .env to redirect users directly to Authentik SSO (PKCE S256).'
    )
  }

  const handlePersona = async (id: string) => {
    setLoading(id)
    setError(null)
    try {
      await onDemoLogin(id)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Sign-in failed')
    } finally {
      setLoading(null)
    }
  }

  return (
    <div className="login-shell">
      <section className="login-hero">
        <img
          src="/orbital-horizon.jpg"
          alt="Cloud horizon backdrop"
          className="login-hero-img"
        />
        <div className="login-hero-overlay" />

        <div className="login-hero-content">
          <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
            <BrandLogo logoUrl={branding.logoDataUrl} size={28} />
            <span className="brand-name" style={{ fontSize: 15 }}>
              {branding.platformTitle}
            </span>
          </div>
          <h1>{branding.loginHeadline}</h1>
          <p>{branding.loginDescription}</p>
        </div>

        <div className="login-metrics-strip">
          <div>
            <div className="login-metric-val">PVE 8 / 9</div>
            <div className="login-metric-lbl">API v2 · privsep=1</div>
          </div>
          <div>
            <div className="login-metric-val">OIDC SSO</div>
            <div className="login-metric-lbl">Authentik + PKCE</div>
          </div>
          <div>
            <div className="login-metric-val">SQLITE / PG</div>
            <div className="login-metric-lbl">Persistent Storage</div>
          </div>
        </div>
      </section>

      <section className="login-panel" style={{ position: 'relative' }}>
        <button
          id="btn-login-theme-toggle"
          className="btn btn-sm"
          onClick={onToggleTheme}
          style={{ position: 'absolute', top: 20, right: 24 }}
        >
          {theme === 'dark' ? <Sun size={13} /> : <Moon size={13} />}
          {theme === 'dark' ? 'Light' : 'Dark'}
        </button>
        <div className="login-box">
          <div className="eyebrow">
            {health?.authMode === 'oidc' ? 'IDENTITY FEDERATION ACTIVE' : 'CLOUD CONSOLE SANDBOX'}
          </div>
          <h2>Sign in to {branding.platformTitle}</h2>
          <p className="login-subtitle">
            {branding.platformSubtitle || 'Sign in with Authentik SSO to manage your assigned cloud resources.'}
          </p>

          <button
            id="btn-authentik-sso"
            className="btn btn-primary btn-lg"
            style={{ width: '100%', justifyContent: 'space-between' }}
            onClick={handleAuthentikSSO}
          >
            <span style={{ display: 'flex', alignItems: 'center', gap: 9 }}>
              <KeyRound size={15} />
              Sign in with Authentik SSO
            </span>
            <ArrowRight size={15} />
          </button>

          {ssoNotice && (
            <div
              className="sso-info-card"
              style={{ borderColor: 'rgba(56, 189, 248, 0.4)', color: '#bae6fd', marginTop: 12 }}
            >
              {ssoNotice}
            </div>
          )}

          {error && (
            <div
              className="sso-info-card"
              style={{ borderColor: 'rgba(239, 68, 68, 0.45)', color: '#fca5a5', marginTop: 12 }}
            >
              {error}
            </div>
          )}

          {health?.authAllowDemoFallback !== false && (
            <>
              <div className="login-divider">Or select a demo project account</div>
              <div className="persona-list">
                {PERSONAS.map((p) => {
                  const Icon = p.icon
                  return (
                    <button
                      key={p.id}
                      id={`persona-${p.id}`}
                      className="persona-btn"
                      disabled={loading !== null}
                      onClick={() => handlePersona(p.id)}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
                        <Icon size={16} color="#93c5fd" />
                        <div>
                          <div className="persona-name">
                            {loading === p.id ? 'Signing in…' : p.name}
                          </div>
                          <div className="persona-meta">{p.meta}</div>
                        </div>
                      </div>
                      <span className="tag">{p.badge}</span>
                    </button>
                  )
                })}
              </div>
            </>
          )}

          <div className="sso-info-card">
            <div style={{ color: 'var(--text-primary)', fontWeight: 600, marginBottom: 4 }}>SSO PROVIDER ENDPOINT</div>
            <div style={{ wordBreak: 'break-all' }}>
              {health?.authentikIssuer || 'https://sso.cloud.internal/application/o/stratos-cloud'}
            </div>
            <div style={{ marginTop: 6, color: 'var(--text-muted)' }}>
              Database: {(health?.database || 'sqlite-wal').toUpperCase()} · Backend:{' '}
              {health?.proxmoxMode === 'live' ? 'LIVE PROXMOX API' : 'SIMULATION MODE'}
            </div>
          </div>
        </div>
      </section>
    </div>
  )
}
