import React, { useState, useRef } from 'react'
import { Save, Upload, RotateCcw, ShieldAlert, Image as ImageIcon } from 'lucide-react'
import type { PlatformSettings } from '../types'
import { BrandLogo } from './Icons'

interface SettingsViewProps {
  settings: PlatformSettings
  isSuperAdmin: boolean
  onSave: (next: PlatformSettings) => Promise<void>
}

export const SettingsView: React.FC<SettingsViewProps> = ({ settings, isSuperAdmin, onSave }) => {
  const [form, setForm] = useState<PlatformSettings>(settings)
  const [saving, setSaving] = useState(false)
  const [uploadErr, setUploadErr] = useState<string | null>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const handleFileUpload = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    e.target.value = ''
    setUploadErr(null)
    if (!file) return
    const allowed = ['image/png', 'image/jpeg', 'image/webp', 'image/gif']
    if (!allowed.includes(file.type)) {
      setUploadErr('Only PNG, JPEG, WebP, or GIF image uploads are permitted.')
      return
    }
    if (file.size > 1_500_000) {
      setUploadErr('Please choose an image smaller than 1.5 MB.')
      return
    }
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        setForm((prev) => ({ ...prev, logoDataUrl: reader.result as string }))
      }
    }
    reader.readAsDataURL(file)
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setUploadErr(null)
    try {
      await onSave(form)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">ADMINISTRATION · WHITE-LABEL &amp; GLOBAL CONFIG</div>
          <h1 className="page-title">Platform Settings</h1>
          <p className="page-desc">
            Customize the platform title, uploaded brand logo, login headline, and global console preferences.
          </p>
        </div>
      </div>

      {!isSuperAdmin && (
        <div
          className="sso-info-card"
          style={{ marginTop: 0, marginBottom: 16, borderColor: 'rgba(245,158,11,0.35)', color: '#fbbf24', display: 'flex', gap: 8, alignItems: 'center' }}
        >
          <ShieldAlert size={15} />
          Read-only view. Only Super Administrators can modify global platform branding and settings.
        </div>
      )}

      <div className="grid-main-side">
        <form className="panel" onSubmit={handleSubmit}>
          <div className="panel-header">
            <h2 className="panel-title">Branding &amp; General Settings</h2>
          </div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div className="grid-2">
              <div className="field">
                <label>Platform Title</label>
                <input
                  id="settings-title"
                  className="input"
                  value={form.platformTitle}
                  onChange={(e) => setForm({ ...form, platformTitle: e.target.value })}
                  disabled={!isSuperAdmin}
                  required
                />
              </div>
              <div className="field">
                <label>Platform Subtitle</label>
                <input
                  className="input"
                  value={form.platformSubtitle}
                  onChange={(e) => setForm({ ...form, platformSubtitle: e.target.value })}
                  disabled={!isSuperAdmin}
                />
              </div>
            </div>

            <div className="field">
              <label>Brand Logo (PNG/JPEG/WebP/GIF Upload or HTTPS URL)</label>
              <div style={{ display: 'flex', gap: 8 }}>
                <input
                  className="input mono"
                  placeholder="https://example.com/logo.png (or upload file)"
                  value={form.logoDataUrl}
                  onChange={(e) => {
                    setUploadErr(null)
                    setForm({ ...form, logoDataUrl: e.target.value })
                  }}
                  disabled={!isSuperAdmin}
                />
                <input
                  ref={fileRef}
                  type="file"
                  accept="image/png,image/jpeg,image/webp,image/gif"
                  style={{ display: 'none' }}
                  onChange={handleFileUpload}
                />
                <button type="button" className="btn" disabled={!isSuperAdmin} onClick={() => fileRef.current?.click()}>
                  <Upload size={13} /> Upload
                </button>
                <button
                  type="button"
                  className="btn"
                  title="Reset to default geometric logo"
                  disabled={!isSuperAdmin}
                  onClick={() => {
                    setUploadErr(null)
                    setForm({ ...form, logoDataUrl: '' })
                  }}
                >
                  <RotateCcw size={13} />
                </button>
              </div>
              {uploadErr && (
                <div className="mono" style={{ fontSize: 11, color: 'var(--status-abort-fg)', marginTop: 4 }}>
                  {uploadErr}
                </div>
              )}
            </div>

            <div className="field">
              <label>Login Screen Headline</label>
              <input
                className="input"
                value={form.loginHeadline}
                onChange={(e) => setForm({ ...form, loginHeadline: e.target.value })}
                disabled={!isSuperAdmin}
              />
            </div>

            <div className="field">
              <label>Login Screen Description</label>
              <textarea
                className="textarea"
                style={{ minHeight: 72 }}
                value={form.loginDescription}
                onChange={(e) => setForm({ ...form, loginDescription: e.target.value })}
                disabled={!isSuperAdmin}
              />
            </div>

            <div className="grid-2">
              <div className="field">
                <label>Primary Domain</label>
                <input className="input mono" value={form.primaryDomain} onChange={(e) => setForm({ ...form, primaryDomain: e.target.value })} disabled={!isSuperAdmin} />
              </div>
              <div className="field">
                <label>Support Email</label>
                <input className="input mono" value={form.supportEmail} onChange={(e) => setForm({ ...form, supportEmail: e.target.value })} disabled={!isSuperAdmin} />
              </div>
            </div>

            <div className="grid-main-side" style={{ gridTemplateColumns: 'minmax(0, 1fr) 160px' }}>
              <div className="field">
                <label>Global Maintenance Banner (optional)</label>
                <input
                  className="input"
                  placeholder="Leave blank to hide banner"
                  value={form.maintenanceBanner}
                  onChange={(e) => setForm({ ...form, maintenanceBanner: e.target.value })}
                  disabled={!isSuperAdmin}
                />
              </div>
              <div className="field">
                <label>Session TTL (Hours)</label>
                <input
                  type="number"
                  min={1}
                  max={168}
                  className="input mono"
                  value={form.sessionTimeoutHours}
                  onChange={(e) => setForm({ ...form, sessionTimeoutHours: Number(e.target.value) })}
                  disabled={!isSuperAdmin}
                />
              </div>
            </div>

            <div
              style={{
                border: '1px solid var(--border-subtle)',
                padding: '12px 14px',
                display: 'flex',
                flexDirection: 'column',
                gap: 10,
                background: 'var(--bg-elevated)',
              }}
            >
              <div className="eyebrow">AUTHENTICATION &amp; REGISTRATION OPTIONS</div>
              <label style={{ display: 'flex', alignItems: 'center', gap: 10, cursor: isSuperAdmin ? 'pointer' : 'default', fontSize: 12.5, color: 'var(--text-primary)' }}>
                <input
                  id="settings-allow-local-login"
                  type="checkbox"
                  checked={form.allowLocalLogin !== false}
                  onChange={(e) => setForm({ ...form, allowLocalLogin: e.target.checked })}
                  disabled={!isSuperAdmin}
                />
                <span>Allow local email &amp; password sign-in (bcrypt hashed in SQLite)</span>
              </label>
              <label style={{ display: 'flex', alignItems: 'center', gap: 10, cursor: isSuperAdmin ? 'pointer' : 'default', fontSize: 12.5, color: 'var(--text-primary)' }}>
                <input
                  id="settings-allow-local-signup"
                  type="checkbox"
                  checked={form.allowLocalSignup !== false}
                  onChange={(e) => setForm({ ...form, allowLocalSignup: e.target.checked })}
                  disabled={!isSuperAdmin}
                />
                <span>Allow self-service account signup (auto-provisions isolated project + starter VPC)</span>
              </label>
              <label style={{ display: 'flex', alignItems: 'center', gap: 10, cursor: isSuperAdmin ? 'pointer' : 'default', fontSize: 12.5, color: 'var(--text-primary)' }}>
                <input
                  id="settings-authentik-enabled"
                  type="checkbox"
                  checked={form.authentikEnabled !== false}
                  onChange={(e) => setForm({ ...form, authentikEnabled: e.target.checked })}
                  disabled={!isSuperAdmin}
                />
                <span>Enable Authentik OIDC SSO login button</span>
              </label>
            </div>

            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', paddingTop: 8 }}>
              <span className="mono" style={{ fontSize: 10.5, color: 'var(--text-muted)' }}>
                Persisted in SQLite database · Last updated by {settings.updatedBy || 'system'}
              </span>
              {isSuperAdmin && (
                <button id="btn-save-settings" type="submit" className="btn btn-primary" disabled={saving}>
                  <Save size={13} />
                  {saving ? 'Saving…' : 'Save Platform Settings'}
                </button>
              )}
            </div>
          </div>
        </form>

        {/* Live Preview Panel */}
        <div className="panel" style={{ alignSelf: 'start' }}>
          <div className="panel-header">
            <h2 className="panel-title"><ImageIcon size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Live Branding Preview</h2>
          </div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div>
              <div className="eyebrow" style={{ marginBottom: 6 }}>TOPBAR HEADER</div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '12px 14px', background: '#050608', color: '#ffffff', border: '1px solid var(--border-default)', borderRadius: 2 }}>
                <BrandLogo logoUrl={form.logoDataUrl} size={22} />
                <span className="brand-name" style={{ fontSize: 13.5, color: '#ffffff' }}>{form.platformTitle || 'Platform'}</span>
              </div>
            </div>

            <div>
              <div className="eyebrow" style={{ marginBottom: 6 }}>LOGIN HERO CARD</div>
              <div style={{ padding: 18, background: '#000000', color: '#ffffff', border: '1px solid var(--border-default)', borderRadius: 2 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 9, marginBottom: 12, color: '#ffffff' }}>
                  <BrandLogo logoUrl={form.logoDataUrl} size={22} />
                  <span className="brand-name" style={{ fontSize: 12, color: '#ffffff' }}>{form.platformTitle}</span>
                </div>
                <div style={{ fontFamily: 'var(--font-display)', fontSize: 17, fontWeight: 500, color: '#ffffff', lineHeight: 1.2 }}>
                  {form.loginHeadline}
                </div>
                <div style={{ fontSize: 11.5, color: '#a1a9b8', marginTop: 8 }}>
                  {form.loginDescription}
                </div>
              </div>
            </div>

            {form.maintenanceBanner && (
              <div>
                <div className="eyebrow" style={{ marginBottom: 6 }}>MAINTENANCE BANNER</div>
                <div style={{ padding: '8px 12px', background: 'var(--status-warn-bg)', border: '1px solid rgba(245,158,11,0.35)', color: '#fbbf24', fontSize: 11.5, borderRadius: 2 }}>
                  {form.maintenanceBanner}
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
