import React, { useEffect, useState } from 'react'
import {
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  KeyRound,
  Moon,
  Server,
  ShieldCheck,
  Sparkles,
  Sun,
  UserCheck,
} from 'lucide-react'
import { api } from '../api'
import type { PlatformSettings, SetupCompletePayload, SetupStatus } from '../types'
import { BrandLogo } from './Icons'

interface SetupWizardViewProps {
  branding: PlatformSettings
  theme: 'dark' | 'light'
  onToggleTheme: () => void
  onSkip: () => void
  onCompleted: (settings: PlatformSettings) => Promise<void>
}

const STEPS = [
  { id: 1, title: 'Admin Account', icon: UserCheck },
  { id: 2, title: 'Platform', icon: Sparkles },
  { id: 3, title: 'Environment', icon: Server },
  { id: 4, title: 'Auth & Review', icon: ShieldCheck },
]

export const SetupWizardView: React.FC<SetupWizardViewProps> = ({
  branding,
  theme,
  onToggleTheme,
  onSkip,
  onCompleted,
}) => {
  const [step, setStep] = useState(1)
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // Step 1: Admin Account
  const [adminName, setAdminName] = useState('')
  const [adminEmail, setAdminEmail] = useState('')
  const [adminPassword, setAdminPassword] = useState('')
  const [adminPasswordConfirm, setAdminPasswordConfirm] = useState('')

  // Step 2: Platform Branding
  const [platformTitle, setPlatformTitle] = useState(branding.platformTitle || 'Stratos Cloud')
  const [platformSubtitle, setPlatformSubtitle] = useState(branding.platformSubtitle || 'Multi-Tenant Proxmox VE Console')
  const [primaryDomain, setPrimaryDomain] = useState(branding.primaryDomain || '')
  const [supportEmail, setSupportEmail] = useState(branding.supportEmail || '')
  const [sessionTimeoutHours, setSessionTimeoutHours] = useState(branding.sessionTimeoutHours || 12)

  // Step 3: Environment & Proxmox defaults
  const [clusterName, setClusterName] = useState('')
  const [defaultStorage, setDefaultStorage] = useState('')
  const [backupStorage, setBackupStorage] = useState('')
  const [defaultBridge, setDefaultBridge] = useState('vmbr0')
  const [defaultSubnet, setDefaultSubnet] = useState('10.10.0.0/24')

  // Step 4: Authentication policy
  const [allowLocalLogin, setAllowLocalLogin] = useState(true)
  const [allowLocalSignup, setAllowLocalSignup] = useState(true)
  const [authentikEnabled, setAuthentikEnabled] = useState(false)
  const [authentikIssuer, setAuthentikIssuer] = useState('')
  const [authentikClientId, setAuthentikClientId] = useState('')
  const [authentikRedirectUri, setAuthentikRedirectUri] = useState('')
  const [authentikGroupsClaim, setAuthentikGroupsClaim] = useState('groups')
  const [superAdminGroup, setSuperAdminGroup] = useState('cloud-superadmins')

  useEffect(() => {
    let active = true
    ;(async () => {
      try {
        const s = await api.setupStatus()
        if (!active) return
        setStatus(s)
        setPlatformTitle(s.settings.platformTitle || 'Stratos Cloud')
        setPlatformSubtitle(s.settings.platformSubtitle || 'Multi-Tenant Proxmox VE Console')
        setPrimaryDomain(s.settings.primaryDomain || window.location.hostname)
        setSupportEmail(s.settings.supportEmail || '')
        setSessionTimeoutHours(s.settings.sessionTimeoutHours || 12)
        setClusterName(s.environment.clusterName || '')
        setDefaultStorage(s.environment.defaultStorage || s.detectedStorages[0] || 'local-lvm')
        setBackupStorage(s.environment.backupStorage || s.detectedBackups[0] || 'local')
        setDefaultBridge(s.environment.defaultBridge || s.detectedBridges[0] || 'vmbr0')
        setDefaultSubnet(s.environment.defaultSubnet || '10.10.0.0/24')
        setAllowLocalLogin(true)
        setAllowLocalSignup(s.settings.allowLocalSignup !== false)
        setAuthentikEnabled(s.authMode === 'oidc')
        setAuthentikIssuer(s.environment.authentikIssuer || '')
        setAuthentikClientId(s.environment.authentikClientId || 'stratos-cloud-console')
        setAuthentikRedirectUri(
          s.environment.authentikRedirectUri || `${window.location.origin}/api/v1/auth/oidc/callback`
        )
        setAuthentikGroupsClaim(s.environment.authentikGroupsClaim || 'groups')
        setSuperAdminGroup(s.environment.superAdminGroup || 'cloud-superadmins')
      } catch (e) {
        if (active) setError(e instanceof Error ? e.message : 'Failed to load setup status')
      } finally {
        if (active) setLoading(false)
      }
    })()
    return () => {
      active = false
    }
  }, [])

  const validateStep = (target: number): string | null => {
    if (step === 1 && target > 1) {
      if (adminName.trim().length < 2) return 'Administrator name must be at least 2 characters.'
      if (!adminEmail.includes('@') || !adminEmail.includes('.')) return 'Please enter a valid administrator email.'
      if (adminPassword.length < 10) return 'Password must be at least 10 characters.'
      if (adminPassword !== adminPasswordConfirm) return 'Passwords do not match.'
    }
    if (step === 2 && target > 2) {
      if (!platformTitle.trim()) return 'Platform title is required.'
      if (sessionTimeoutHours < 1 || sessionTimeoutHours > 168) return 'Session timeout must be 1–168 hours.'
    }
    if (step === 3 && target > 3) {
      if (defaultSubnet.trim() && !/^\d{1,3}(\.\d{1,3}){2,3}(\/\d{1,2})?$/.test(defaultSubnet.trim())) {
        return 'Default VM subnet must be an IPv4 CIDR like 10.168.30.0/24.'
      }
    }
    return null
  }

  const goStep = (next: number) => {
    setError(null)
    if (next > step) {
      const msg = validateStep(next)
      if (msg) {
        setError(msg)
        return
      }
    }
    setStep(next)
  }

  const handleFinish = async (e: React.FormEvent) => {
    e.preventDefault()
    if (step < 4) {
      goStep(step + 1)
      return
    }
    setError(null)
    const msg =
      validateStep(2) ||
      validateStep(3) ||
      validateStep(4)
    if (msg) {
      setError(msg)
      return
    }
    if (authentikEnabled) {
      if (authentikIssuer.trim() && !/^https?:\/\//.test(authentikIssuer.trim())) {
        setError('Authentik issuer URL must start with http:// or https://.')
        return
      }
      if (authentikRedirectUri.trim() && !/^https?:\/\//.test(authentikRedirectUri.trim())) {
        setError('Authentik redirect URI must start with http:// or https://.')
        return
      }
    }

    const payload: SetupCompletePayload = {
      adminName: adminName.trim(),
      adminEmail: adminEmail.trim(),
      adminPassword,
      platformTitle: platformTitle.trim(),
      platformSubtitle: platformSubtitle.trim(),
      primaryDomain: primaryDomain.trim(),
      supportEmail: supportEmail.trim(),
      sessionTimeoutHours: Number(sessionTimeoutHours) || 12,
      clusterName: clusterName.trim(),
      defaultStorage: defaultStorage.trim(),
      backupStorage: backupStorage.trim(),
      defaultBridge: defaultBridge.trim(),
      defaultSubnet: defaultSubnet.trim(),
      allowLocalLogin,
      allowLocalSignup,
      authentikEnabled,
      authentikIssuer: authentikIssuer.trim(),
      authentikClientId: authentikClientId.trim(),
      authentikRedirectUri: authentikRedirectUri.trim(),
      authentikGroupsClaim: authentikGroupsClaim.trim(),
      superAdminGroup: superAdminGroup.trim(),
    }

    setSubmitting(true)
    try {
      const res = await api.completeSetup(payload)
      await onCompleted(res.settings)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Setup failed')
    } finally {
      setSubmitting(false)
    }
  }

  const pwMatches = adminPassword.length > 0 && adminPassword === adminPasswordConfirm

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
              {platformTitle || branding.platformTitle}
            </span>
          </div>
          <h1>First-Time Setup Wizard</h1>
          <p>
            Configure your initial Super Administrator account, platform identity, Proxmox VE
            storage/network defaults, and authentication policy before opening the console to users.
          </p>
        </div>

        <div className="login-metrics-strip">
          <div>
            <div className="login-metric-val">
              {status?.proxmoxMode === 'live' ? 'PVE LIVE' : 'SIM MODE'}
            </div>
            <div className="login-metric-lbl">
              {status?.proxmoxTlsVerify ? 'Verified TLS' : 'TLS Check Off'}
            </div>
          </div>
          <div>
            <div className="login-metric-val">
              {status?.mcpEnabled ? 'MCP READY' : 'MCP OFF'}
            </div>
            <div className="login-metric-lbl">Copilot Integration</div>
          </div>
          <div>
            <div className="login-metric-val">{status?.tenants.length ?? 0} POOLS</div>
            <div className="login-metric-lbl">Tenant Isolation</div>
          </div>
        </div>
      </section>

      <section className="login-panel" style={{ position: 'relative' }}>
        <div style={{ position: 'absolute', top: 20, right: 24, display: 'flex', gap: 8 }}>
          <button
            id="btn-setup-skip"
            type="button"
            className="btn btn-sm btn-ghost"
            onClick={onSkip}
          >
            Skip for now
          </button>
          <button
            id="btn-setup-theme-toggle"
            type="button"
            className="btn btn-sm"
            onClick={onToggleTheme}
          >
            {theme === 'dark' ? <Sun size={13} /> : <Moon size={13} />}
            {theme === 'dark' ? 'Light' : 'Dark'}
          </button>
        </div>

        <div className="login-box" style={{ maxWidth: 560 }}>
          <div className="eyebrow">INITIAL CONFIGURATION · STEP {step} OF {STEPS.length}</div>
          <h2 style={{ marginBottom: 6 }}>
            {step === 1 && 'Create Administrator Account'}
            {step === 2 && 'Platform & Branding Details'}
            {step === 3 && 'Environment & Proxmox Defaults'}
            {step === 4 && 'Authentication & Review'}
          </h2>
          <p className="login-subtitle" style={{ marginBottom: 16 }}>
            {step === 1 && 'This account receives full Super Admin privileges across all projects and clusters.'}
            {step === 2 && 'Set how this console appears to your users and operators.'}
            {step === 3 && 'Confirm the default storage, bridge, and IPv4 subnet used when launching new VMs.'}
            {step === 4 && 'Choose sign-in policies and review your setup before finishing.'}
          </p>

          {/* Stepper */}
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: `repeat(${STEPS.length}, minmax(0, 1fr))`,
              gap: 6,
              marginBottom: 18,
            }}
          >
            {STEPS.map((s) => {
              const Icon = s.icon
              const active = step === s.id
              const done = step > s.id
              return (
                <button
                  key={s.id}
                  type="button"
                  onClick={() => (s.id <= step ? goStep(s.id) : goStep(s.id))}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '8px 10px',
                    borderRadius: 8,
                    border: active
                      ? '1px solid var(--accent-ice)'
                      : done
                      ? '1px solid rgba(74, 222, 128, 0.4)'
                      : '1px solid var(--border-subtle)',
                    background: active ? 'rgba(56, 189, 248, 0.12)' : 'var(--bg-elevated)',
                    color: active ? 'var(--text-heading)' : done ? '#4ade80' : 'var(--text-muted)',
                    fontSize: 11,
                    fontWeight: active ? 600 : 500,
                    cursor: 'pointer',
                    textAlign: 'left',
                  }}
                >
                  {done ? <CheckCircle2 size={13} /> : <Icon size={13} />}
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {s.title}
                  </span>
                </button>
              )
            })}
          </div>

          {error && (
            <div
              className="sso-info-card"
              style={{
                marginTop: 0,
                marginBottom: 14,
                borderColor: 'rgba(239, 68, 68, 0.45)',
                color: 'var(--status-abort-fg)',
              }}
            >
              {error}
            </div>
          )}

          {loading ? (
            <div className="sso-info-card" style={{ marginTop: 0 }}>
              Detecting Proxmox VE environment &amp; storage pools…
            </div>
          ) : (
            <form onSubmit={handleFinish} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              {step === 1 && (
                <>
                  <div className="field">
                    <label htmlFor="setup-admin-name">Full Name</label>
                    <input
                      id="setup-admin-name"
                      className="input"
                      value={adminName}
                      onChange={(e) => setAdminName(e.target.value)}
                      placeholder="Alex Mercer"
                      required
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="setup-admin-email">Administrator Email</label>
                    <input
                      id="setup-admin-email"
                      type="email"
                      className="input"
                      value={adminEmail}
                      onChange={(e) => setAdminEmail(e.target.value)}
                      placeholder="admin@yourdomain.com"
                      required
                    />
                  </div>
                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="setup-admin-password">Password (min 10 chars)</label>
                      <input
                        id="setup-admin-password"
                        type="password"
                        className="input"
                        value={adminPassword}
                        onChange={(e) => setAdminPassword(e.target.value)}
                        placeholder="Strong password"
                        minLength={10}
                        required
                      />
                    </div>
                    <div className="field">
                      <label htmlFor="setup-admin-confirm">Confirm Password</label>
                      <input
                        id="setup-admin-confirm"
                        type="password"
                        className="input"
                        value={adminPasswordConfirm}
                        onChange={(e) => setAdminPasswordConfirm(e.target.value)}
                        placeholder="Repeat password"
                        minLength={10}
                        required
                      />
                    </div>
                  </div>
                  <div className="mono" style={{ fontSize: 11, color: pwMatches ? '#4ade80' : 'var(--text-muted)' }}>
                    {adminPassword.length === 0
                      ? 'Stored securely using bcrypt (cost 12). Setup locks automatically once created.'
                      : adminPassword.length < 10
                      ? `${10 - adminPassword.length} more character(s) required.`
                      : pwMatches
                      ? 'Passwords match and meet minimum strength.'
                      : 'Passwords do not match yet.'}
                  </div>
                </>
              )}

              {step === 2 && (
                <>
                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="setup-title">Platform Title</label>
                      <input
                        id="setup-title"
                        className="input"
                        value={platformTitle}
                        onChange={(e) => setPlatformTitle(e.target.value)}
                        required
                      />
                    </div>
                    <div className="field">
                      <label htmlFor="setup-subtitle">Subtitle</label>
                      <input
                        id="setup-subtitle"
                        className="input"
                        value={platformSubtitle}
                        onChange={(e) => setPlatformSubtitle(e.target.value)}
                      />
                    </div>
                  </div>
                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="setup-domain">Primary Domain / Host</label>
                      <input
                        id="setup-domain"
                        className="input mono"
                        value={primaryDomain}
                        onChange={(e) => setPrimaryDomain(e.target.value)}
                        placeholder="console.company.internal"
                      />
                    </div>
                    <div className="field">
                      <label htmlFor="setup-support-email">Support Email</label>
                      <input
                        id="setup-support-email"
                        type="email"
                        className="input mono"
                        value={supportEmail}
                        onChange={(e) => setSupportEmail(e.target.value)}
                        placeholder="cloud-ops@company.internal"
                      />
                    </div>
                  </div>
                  <div className="field" style={{ maxWidth: 200 }}>
                    <label htmlFor="setup-session-ttl">Session Timeout (Hours)</label>
                    <input
                      id="setup-session-ttl"
                      type="number"
                      min={1}
                      max={168}
                      className="input mono"
                      value={sessionTimeoutHours}
                      onChange={(e) => setSessionTimeoutHours(Number(e.target.value))}
                    />
                  </div>
                </>
              )}

              {step === 3 && (
                <>
                  <div className="sso-info-card" style={{ marginTop: 0 }}>
                    <div style={{ color: 'var(--text-heading)', fontWeight: 600, marginBottom: 4 }}>
                      DETECTED PROXMOX CONNECTION (FROM .ENV)
                    </div>
                    <div className="mono" style={{ fontSize: 11, lineHeight: 1.6 }}>
                      Mode: <strong>{status?.proxmoxMode === 'live' ? 'LIVE' : 'SIMULATION'}</strong> · URL:{' '}
                      {status?.proxmoxUrl || '—'}
                      <br />
                      Token ID: {status?.proxmoxTokenId || '—'} · TLS Verify:{' '}
                      {status?.proxmoxTlsVerify ? 'ON' : 'OFF'}
                      <br />
                      MCP Server: {status?.mcpEnabled ? status.mcpServerUrl || 'configured' : 'disabled'}
                    </div>
                  </div>

                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="setup-cluster-name">Cluster / Region Label</label>
                      <input
                        id="setup-cluster-name"
                        className="input mono"
                        value={clusterName}
                        onChange={(e) => setClusterName(e.target.value)}
                        placeholder="pve"
                      />
                    </div>
                    <div className="field">
                      <label htmlFor="setup-bridge">Default Network Bridge</label>
                      <input
                        id="setup-bridge"
                        className="input mono"
                        list="setup-bridges-list"
                        value={defaultBridge}
                        onChange={(e) => setDefaultBridge(e.target.value)}
                        placeholder="vmbr0"
                      />
                      <datalist id="setup-bridges-list">
                        {(status?.detectedBridges || []).map((b) => (
                          <option key={b} value={b} />
                        ))}
                      </datalist>
                    </div>
                  </div>

                  <div className="grid-2">
                    <div className="field">
                      <label htmlFor="setup-storage">Default VM Storage Pool</label>
                      <input
                        id="setup-storage"
                        className="input mono"
                        list="setup-storages-list"
                        value={defaultStorage}
                        onChange={(e) => setDefaultStorage(e.target.value)}
                        placeholder="local-lvm"
                      />
                      <datalist id="setup-storages-list">
                        {(status?.detectedStorages || []).map((s) => (
                          <option key={s} value={s} />
                        ))}
                      </datalist>
                    </div>
                    <div className="field">
                      <label htmlFor="setup-backup-storage">Default Backup Storage</label>
                      <input
                        id="setup-backup-storage"
                        className="input mono"
                        list="setup-backups-list"
                        value={backupStorage}
                        onChange={(e) => setBackupStorage(e.target.value)}
                        placeholder="local"
                      />
                      <datalist id="setup-backups-list">
                        {(status?.detectedBackups || []).map((s) => (
                          <option key={s} value={s} />
                        ))}
                      </datalist>
                    </div>
                  </div>

                  <div className="field">
                    <label htmlFor="setup-subnet">Default VM IPv4 Subnet (CIDR)</label>
                    <input
                      id="setup-subnet"
                      className="input mono"
                      value={defaultSubnet}
                      onChange={(e) => setDefaultSubnet(e.target.value)}
                      placeholder="10.168.30.0/24"
                    />
                  </div>
                </>
              )}

              {step === 4 && (
                <>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    <label style={{ display: 'flex', alignItems: 'center', gap: 9, fontSize: 13, cursor: 'pointer' }}>
                      <input
                        type="checkbox"
                        checked={allowLocalLogin}
                        disabled
                        onChange={(e) => setAllowLocalLogin(e.target.checked)}
                      />
                      <span>Enable Local Email/Password Sign-In (required for this admin account)</span>
                    </label>
                    <label style={{ display: 'flex', alignItems: 'center', gap: 9, fontSize: 13, cursor: 'pointer' }}>
                      <input
                        type="checkbox"
                        checked={allowLocalSignup}
                        onChange={(e) => setAllowLocalSignup(e.target.checked)}
                      />
                      <span>Allow Self-Service User Signup (creates an isolated pool per new user)</span>
                    </label>
                    <label style={{ display: 'flex', alignItems: 'center', gap: 9, fontSize: 13, cursor: 'pointer' }}>
                      <input
                        type="checkbox"
                        checked={authentikEnabled}
                        onChange={(e) => setAuthentikEnabled(e.target.checked)}
                      />
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                        <KeyRound size={13} /> Enable Authentik SSO (OIDC + PKCE S256)
                      </span>
                    </label>
                  </div>

                  {authentikEnabled && (
                    <div className="sso-info-card" style={{ marginTop: 4, display: 'flex', flexDirection: 'column', gap: 8 }}>
                      <div className="grid-2">
                        <div className="field">
                          <label htmlFor="setup-ak-issuer">Issuer URL</label>
                          <input
                            id="setup-ak-issuer"
                            className="input mono"
                            value={authentikIssuer}
                            onChange={(e) => setAuthentikIssuer(e.target.value)}
                            placeholder="https://sso.domain/application/o/stratos-cloud"
                          />
                        </div>
                        <div className="field">
                          <label htmlFor="setup-ak-client">Client ID</label>
                          <input
                            id="setup-ak-client"
                            className="input mono"
                            value={authentikClientId}
                            onChange={(e) => setAuthentikClientId(e.target.value)}
                          />
                        </div>
                      </div>
                      <div className="field">
                        <label htmlFor="setup-ak-redirect">Redirect URI</label>
                        <input
                          id="setup-ak-redirect"
                          className="input mono"
                          value={authentikRedirectUri}
                          onChange={(e) => setAuthentikRedirectUri(e.target.value)}
                        />
                      </div>
                      <div className="grid-2">
                        <div className="field">
                          <label htmlFor="setup-ak-groups">Groups Claim</label>
                          <input
                            id="setup-ak-groups"
                            className="input mono"
                            value={authentikGroupsClaim}
                            onChange={(e) => setAuthentikGroupsClaim(e.target.value)}
                          />
                        </div>
                        <div className="field">
                          <label htmlFor="setup-ak-admin-group">Super Admin Group</label>
                          <input
                            id="setup-ak-admin-group"
                            className="input mono"
                            value={superAdminGroup}
                            onChange={(e) => setSuperAdminGroup(e.target.value)}
                          />
                        </div>
                      </div>
                    </div>
                  )}

                  <div className="sso-info-card" style={{ marginTop: 4 }}>
                    <div style={{ color: 'var(--text-heading)', fontWeight: 600, marginBottom: 4 }}>
                      SETUP SUMMARY
                    </div>
                    <div className="mono" style={{ fontSize: 11, lineHeight: 1.65 }}>
                      Admin: <strong>{adminEmail || '—'}</strong> ({adminName || '—'})
                      <br />
                      Platform: <strong>{platformTitle}</strong> ({primaryDomain || 'default'})
                      <br />
                      Cluster / Bridge: <strong>{clusterName || '—'}</strong> / <strong>{defaultBridge}</strong>
                      <br />
                      Storage / Backup: <strong>{defaultStorage}</strong> / <strong>{backupStorage}</strong>
                      <br />
                      Default Subnet: <strong>{defaultSubnet}</strong>
                    </div>
                  </div>
                </>
              )}

              <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: 10 }}>
                <button
                  type="button"
                  className="btn"
                  onClick={() => (step === 1 ? onSkip() : goStep(step - 1))}
                  disabled={submitting}
                >
                  <ArrowLeft size={14} /> {step === 1 ? 'Skip for now' : 'Back'}
                </button>
                {step < 4 ? (
                  <button
                    key="setup-btn-next"
                    id={`btn-setup-next-${step}`}
                    type="button"
                    className="btn btn-primary"
                    onClick={(e) => {
                      e.preventDefault()
                      goStep(step + 1)
                    }}
                  >
                    Next <ArrowRight size={14} />
                  </button>
                ) : (
                  <button
                    key="setup-btn-complete"
                    id="btn-setup-complete"
                    type="submit"
                    className="btn btn-primary"
                    disabled={submitting}
                  >
                    <CheckCircle2 size={14} />
                    {submitting ? 'Completing Setup…' : 'Complete Setup & Launch Console'}
                  </button>
                )}
              </div>
            </form>
          )}
        </div>
      </section>
    </div>
  )
}
