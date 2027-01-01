import React, { useState } from 'react'
import { ArrowRight, KeyRound, ShieldCheck, Layers, Server, Eye, Sun, Moon, UserPlus, LogIn } from 'lucide-react'
import type { PlatformSettings } from '../types'
import { BrandLogo } from './Icons'

interface LoginViewProps {
  health: {
    database?: string
    setupRequired?: boolean
    hasAdminAccount?: boolean
    proxmoxMode: string
    authMode: string
    authAllowDemoFallback: boolean
    allowLocalLogin?: boolean
    allowLocalSignup?: boolean
    authentikEnabled?: boolean
    authentikIssuer: string
    authentikClientId: string
    authentikRedirectUri: string
  } | null
  branding: PlatformSettings
  theme: 'dark' | 'light'
  onToggleTheme: () => void
  onOpenSetup?: () => void
  onDemoLogin: (persona: string) => Promise<void>
  onLocalLogin: (email: string, password: string) => Promise<void>
  onSignup: (payload: { name: string; email: string; password: string; projectName: string }) => Promise<void>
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

export const LoginView: React.FC<LoginViewProps> = ({
  health,
  branding,
  theme,
  onToggleTheme,
  onOpenSetup,
  onDemoLogin,
  onLocalLogin,
  onSignup,
}) => {
  const allowLocalLogin = health?.allowLocalLogin !== false
  const allowLocalSignup = health?.allowLocalSignup !== false
  const authentikEnabled = health?.authentikEnabled !== false

  const [mode, setMode] = useState<'login' | 'signup'>('login')
  const [loading, setLoading] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [ssoNotice, setSsoNotice] = useState<string | null>(null)

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [name, setName] = useState('')
  const [projectName, setProjectName] = useState('')

  const handleAuthentikSSO = () => {
    setError(null)
    if (health?.authMode === 'oidc') {
      window.location.href = '/api/v1/auth/oidc/login'
      return
    }
    setSsoNotice(
      'Authentik SSO runs in demo mode right now (AUTH_MODE=demo). Set AUTH_MODE=oidc, AUTHENTIK_ISSUER_URL, and AUTHENTIK_CLIENT_ID in .env to redirect users directly to Authentik (PKCE S256).'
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

  const handleLocalSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    setSsoNotice(null)
    setLoading('local')
    try {
      if (mode === 'login') {
        await onLocalLogin(email.trim(), password)
      } else {
        if (password.length < 10) {
          throw new Error('Password must be at least 10 characters.')
        }
        await onSignup({
          name: name.trim(),
          email: email.trim(),
          password,
          projectName: projectName.trim(),
        })
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Authentication failed')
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
            <div className="login-metric-val">HYBRID AUTH</div>
            <div className="login-metric-lbl">Local + Authentik SSO</div>
          </div>
          <div>
            <div className="login-metric-val">WS RELAY</div>
            <div className="login-metric-lbl">Tenant-Isolated noVNC</div>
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
            {health?.authMode === 'oidc' ? 'IDENTITY FEDERATION ACTIVE' : 'CLOUD CONSOLE ACCESS'}
          </div>
          <h2>{mode === 'signup' ? `Create your ${branding.platformTitle} account` : `Sign in to ${branding.platformTitle}`}</h2>
          <p className="login-subtitle">
            {mode === 'signup'
              ? 'New accounts automatically receive an isolated starter project and private VPC.'
              : branding.platformSubtitle || 'Sign in with your account or Authentik SSO to manage assigned cloud resources.'}
          </p>

          {health?.setupRequired && onOpenSetup && (
            <div
              className="sso-info-card"
              style={{
                marginTop: 0,
                marginBottom: 14,
                borderColor: 'rgba(245, 158, 11, 0.5)',
                background: 'rgba(245, 158, 11, 0.08)',
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
              }}
            >
              <div style={{ color: '#fbbf24', fontWeight: 600, fontSize: 12 }}>
                First-time setup not completed yet
              </div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                No administrator account has been configured. Run the guided setup wizard to create
                your Super Admin account and confirm environment defaults.
              </div>
              <button
                id="btn-open-first-time-setup"
                type="button"
                className="btn btn-primary btn-sm"
                style={{ alignSelf: 'flex-start' }}
                onClick={onOpenSetup}
              >
                <ShieldCheck size={13} /> Run First-Time Setup
              </button>
            </div>
          )}

          {authentikEnabled && (
            <button
              id="btn-authentik-sso"
              type="button"
              className="btn btn-primary btn-lg"
              style={{ width: '100%', justifyContent: 'space-between' }}
              onClick={handleAuthentikSSO}
            >
              <span style={{ display: 'flex', alignItems: 'center', gap: 9 }}>
                <KeyRound size={15} />
                Continue with Authentik SSO
              </span>
              <ArrowRight size={15} />
            </button>
          )}

          {ssoNotice && (
            <div
              className="sso-info-card"
              style={{ borderColor: 'rgba(56, 189, 248, 0.45)', color: 'var(--accent-ice)', marginTop: 12 }}
            >
              {ssoNotice}
            </div>
          )}

          {error && (
            <div
              className="sso-info-card"
              style={{ borderColor: 'rgba(239, 68, 68, 0.45)', color: 'var(--status-abort-fg)', marginTop: 12 }}
            >
              {error}
            </div>
          )}

          {(allowLocalLogin || allowLocalSignup) && (
            <div style={{ marginTop: 16 }}>
              <div className="tabs" style={{ marginBottom: 14 }}>
                {allowLocalLogin && (
                  <button
                    id="tab-auth-login"
                    type="button"
                    className={`tab-btn ${mode === 'login' ? 'active' : ''}`}
                    onClick={() => { setMode('login'); setError(null) }}
                  >
                    <LogIn size={12} style={{ marginRight: 5, verticalAlign: -2 }} /> Sign In
                  </button>
                )}
                {allowLocalSignup && (
                  <button
                    id="tab-auth-signup"
                    type="button"
                    className={`tab-btn ${mode === 'signup' ? 'active' : ''}`}
                    onClick={() => { setMode('signup'); setError(null) }}
                  >
                    <UserPlus size={12} style={{ marginRight: 5, verticalAlign: -2 }} /> Create Account
                  </button>
                )}
              </div>

              <form onSubmit={handleLocalSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                {mode === 'signup' && (
                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="auth-name">Full Name</label>
                      <input
                        id="auth-name"
                        className="input"
                        value={name}
                        onChange={(e) => setName(e.target.value)}
                        placeholder="Ada Lovelace"
                        required
                      />
                    </div>
                    <div className="field">
                      <label htmlFor="auth-project">Workspace / Project</label>
                      <input
                        id="auth-project"
                        className="input"
                        value={projectName}
                        onChange={(e) => setProjectName(e.target.value)}
                        placeholder="Analytical Engine"
                      />
                    </div>
                  </div>
                )}

                <div className="field">
                  <label htmlFor="auth-email">Email Address</label>
                  <input
                    id="auth-email"
                    type="email"
                    className="input"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    placeholder="you@company.com"
                    required
                  />
                </div>

                <div className="field">
                  <label htmlFor="auth-password">
                    Password {mode === 'signup' ? '(min 10 characters)' : ''}
                  </label>
                  <input
                    id="auth-password"
                    type="password"
                    className="input"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder={mode === 'signup' ? 'Choose a strong password' : '••••••••••'}
                    minLength={mode === 'signup' ? 10 : 1}
                    required
                  />
                </div>

                <button
                  id={mode === 'signup' ? 'btn-local-signup' : 'btn-local-login'}
                  type="submit"
                  className="btn btn-lg"
                  style={{ width: '100%', justifyContent: 'center', marginTop: 4 }}
                  disabled={loading !== null}
                >
                  {loading === 'local'
                    ? mode === 'signup' ? 'Creating isolated project…' : 'Signing in…'
                    : mode === 'signup' ? 'Create Account & Launch Workspace' : 'Sign In with Email'}
                </button>
              </form>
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
                        <Icon size={16} color="var(--accent-ice)" />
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
            <div style={{ color: 'var(--text-heading)', fontWeight: 600, marginBottom: 4 }}>IDENTITY &amp; BACKEND</div>
            <div style={{ wordBreak: 'break-all' }}>
              {authentikEnabled
                ? health?.authentikIssuer || 'https://sso.cloud.internal/application/o/stratos-cloud'
                : 'Authentik SSO disabled (local authentication only)'}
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
