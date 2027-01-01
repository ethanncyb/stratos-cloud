import React, { useEffect, useState } from 'react'
import {
  Plus,
  Layers,
  KeyRound,
  Server,
  ShieldCheck,
  RefreshCw,
  Copy,
  Check,
  FileText,
  Database,
  Users,
} from 'lucide-react'
import type { AuditEvent, AuthConfigInfo, Cluster, LocalUser, Tenant } from '../types'
import { api, formatRelativeTime, pctColor } from '../api'
import { StatusBadge } from './Icons'

export const TenantsView: React.FC<{
  tenants: Tenant[]
  isSuperAdmin: boolean
  onCreateTenant: (payload: Partial<Tenant>) => Promise<void>
}> = ({ tenants, isSuperAdmin, onCreateTenant }) => {
  const [users, setUsers] = useState<LocalUser[]>([])
  useEffect(() => {
    if (!isSuperAdmin) return
    api.listUsers().then((res) => setUsers(res.users || [])).catch(() => {})
  }, [isSuperAdmin, tenants.length])
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [region, setRegion] = useState('us-west-1')
  const [authentikGroup, setAuthentikGroup] = useState('')
  const [vcpu, setVcpu] = useState(64)
  const [mem, setMem] = useState(256)
  const [tenErr, setTenErr] = useState<string | null>(null)

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">MULTI-TENANCY · RESOURCE POOLS &amp; QUOTAS</div>
          <h1 className="page-title">Projects &amp; Quotas</h1>
          <p className="page-desc">
            Each project maps 1:1 to an isolated Proxmox VE resource pool and an Authentik SSO group claim.
          </p>
        </div>
        {isSuperAdmin && (
          <button className="btn btn-primary" onClick={() => setOpen((v) => !v)}>
            <Plus size={14} /> Create Project
          </button>
        )}
      </div>

      {open && (
        <form
          className="panel"
          style={{ marginBottom: 14 }}
          onSubmit={async (e) => {
            e.preventDefault()
            setTenErr(null)
            try {
              await onCreateTenant({
                name,
                description,
                region,
                authentikGroup,
                quota: { vcpu, memoryGiB: mem, storageGiB: 4000, vms: 16, vpcs: 4 },
              })
              setName('')
              setDescription('')
              setAuthentikGroup('')
              setOpen(false)
            } catch (err) {
              setTenErr(err instanceof Error ? err.message : 'Failed to create project')
            }
          }}
        >
          <div className="panel-header"><h2 className="panel-title">Create Isolated Project</h2></div>
          {tenErr && <div className="mono" style={{ color: 'var(--status-abort-fg)', fontSize: 11, padding: '10px 16px 0' }}>{tenErr}</div>}
          <div className="panel-body grid-3">
            <div className="field"><label>Project Name</label><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="Data Engineering" required /></div>
            <div className="field"><label>Authentik Group</label><input className="input mono" value={authentikGroup} onChange={(e) => setAuthentikGroup(e.target.value)} placeholder="cloud-data-admins" /></div>
            <div className="field"><label>Primary Region</label><input className="input mono" value={region} onChange={(e) => setRegion(e.target.value)} /></div>
            <div className="field"><label>vCPU Quota</label><input type="number" className="input mono" value={vcpu} onChange={(e) => setVcpu(Number(e.target.value))} /></div>
            <div className="field"><label>RAM Quota (GiB)</label><input type="number" className="input mono" value={mem} onChange={(e) => setMem(Number(e.target.value))} /></div>
            <div className="field"><label>Description</label><input className="input" value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Project description" /></div>
            <div style={{ display: 'flex', gap: 8 }}>
              <button className="btn btn-primary" type="submit">Create Project</button>
              <button className="btn" type="button" onClick={() => setOpen(false)}>Cancel</button>
            </div>
          </div>
        </form>
      )}

      <div className="grid-3">
        {tenants.map((t) => {
          const cpuPct = Math.round((t.usage.vcpu / Math.max(1, t.quota.vcpu)) * 100)
          const memPct = Math.round((t.usage.memoryGiB / Math.max(1, t.quota.memoryGiB)) * 100)
          return (
            <div key={t.id} className="panel">
              <div className="panel-header">
                <span className="eyebrow"><Layers size={12} style={{ marginRight: 5, verticalAlign: -2 }} />{t.slug}</span>
                <StatusBadge status={t.status} />
              </div>
              <div className="panel-body">
                <div style={{ fontFamily: 'var(--font-display)', fontSize: 17, fontWeight: 500, color: 'var(--text-heading)' }}>{t.name}</div>
                <p style={{ fontSize: 12, color: 'var(--text-secondary)', margin: '6px 0 14px' }}>{t.description}</p>
                <div className="kv-row"><span className="kv-key">Proxmox Pool</span><span className="kv-val">{t.proxmoxPool}</span></div>
                <div className="kv-row"><span className="kv-key">SSO Group</span><span className="kv-val" style={{ color: 'var(--accent-ice)' }}>{t.authentikGroup}</span></div>
                <div className="kv-row"><span className="kv-key">Instances</span><span className="kv-val">{t.usage.vms} / {t.quota.vms}</span></div>

                <div style={{ marginTop: 12 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 10, fontFamily: 'var(--font-mono)', marginBottom: 4 }}>
                    <span style={{ color: 'var(--text-muted)' }}>vCPU</span>
                    <span>{t.usage.vcpu} / {t.quota.vcpu} ({cpuPct}%)</span>
                  </div>
                  <div className="quota-bar"><div className={`quota-fill ${pctColor(cpuPct)}`} style={{ width: `${Math.min(100, cpuPct)}%` }} /></div>
                </div>

                <div style={{ marginTop: 10 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 10, fontFamily: 'var(--font-mono)', marginBottom: 4 }}>
                    <span style={{ color: 'var(--text-muted)' }}>MEMORY</span>
                    <span>{t.usage.memoryGiB} / {t.quota.memoryGiB} GiB ({memPct}%)</span>
                  </div>
                  <div className="quota-bar"><div className={`quota-fill ${pctColor(memPct)}`} style={{ width: `${Math.min(100, memPct)}%` }} /></div>
                </div>

                <div style={{ marginTop: 14, paddingTop: 10, borderTop: '1px solid var(--border-subtle)', fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)' }}>
                  {t.members?.length || 0} members assigned
                </div>
              </div>
            </div>
          )
        })}
      </div>

      {isSuperAdmin && (
        <div className="panel" style={{ marginTop: 18 }}>
          <div className="panel-header">
            <h2 className="panel-title">
              <Users size={13} style={{ marginRight: 6, verticalAlign: -2 }} />
              Registered Accounts (Local Signup Directory)
            </h2>
            <span className="tag">{users.length} accounts</span>
          </div>
          {users.length === 0 ? (
            <div className="panel-body mono" style={{ fontSize: 11.5, color: 'var(--text-muted)' }}>
              No local accounts created yet. Users who sign up from the login screen automatically appear here with an isolated starter project.
            </div>
          ) : (
            <div className="table-scroll">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Email</th>
                    <th>Provider</th>
                    <th>Role</th>
                    <th>Projects</th>
                    <th>Status</th>
                    <th>Last Login</th>
                  </tr>
                </thead>
                <tbody>
                  {users.map((u) => (
                    <tr key={u.id}>
                      <td style={{ color: 'var(--text-heading)', fontWeight: 500 }}>{u.name}</td>
                      <td className="mono">{u.email}</td>
                      <td><span className="tag">{u.authProvider.toUpperCase()}</span></td>
                      <td className="mono">{u.role}</td>
                      <td className="mono">{u.tenantIds.join(', ')}</td>
                      <td><StatusBadge status={u.status} /></td>
                      <td className="mono" style={{ color: 'var(--text-muted)' }}>{formatRelativeTime(u.lastLoginAt)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

export const AuthentikView: React.FC<{ authConfig: AuthConfigInfo; tenants: Tenant[] }> = ({ authConfig, tenants }) => {
  const [copied, setCopied] = useState<string | null>(null)
  const copyText = (key: string, text: string) => {
    navigator.clipboard.writeText(text)
    setCopied(key)
    setTimeout(() => setCopied(null), 1600)
  }

  const envSnippet = `AUTH_MODE=oidc
AUTH_ALLOW_DEMO_FALLBACK=false
AUTHENTIK_ISSUER_URL=${authConfig.issuerUrl}
AUTHENTIK_CLIENT_ID=${authConfig.clientId}
AUTHENTIK_CLIENT_SECRET=<paste-from-authentik-provider>
AUTHENTIK_REDIRECT_URI=${authConfig.redirectUri}
AUTHENTIK_GROUPS_CLAIM=${authConfig.groupsClaim}
AUTHENTIK_SUPERADMIN_GROUP=${authConfig.superAdminGroup}
AUTHENTIK_SCOPES="openid profile email groups"`

  const blueprintYaml = `version: 1
metadata:
  name: Cloud Console OIDC Provider
entries:
  - model: authentik_providers_oauth2.oauth2provider
    id: cloud-console-provider
    attrs:
      name: ${authConfig.clientId}
      authorization_flow: !Find [authentik_flows.flow, [slug, default-provider-authorization-implicit-consent]]
      client_type: confidential
      client_id: ${authConfig.clientId}
      redirect_uris:
        - matching_mode: strict
          url: ${authConfig.redirectUri}
      sub_mode: hashed_user_id
      include_claims_in_id_token: true
  - model: authentik_core.application
    attrs:
      name: Cloud Console
      slug: stratos-cloud
      provider: !KeyOf cloud-console-provider`

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">SINGLE SIGN-ON · AUTHENTIK OIDC + PKCE S256</div>
          <h1 className="page-title">Identity Provider (SSO)</h1>
          <p className="page-desc">
            Direct Authentik OpenID Connect integration with JWKS RS256/ES256 verification and automatic project role mapping.
          </p>
        </div>
        <StatusBadge status={authConfig.mode === 'oidc' ? 'active' : 'warn'} label={authConfig.mode === 'oidc' ? 'OIDC LIVE' : 'DEMO MODE'} />
      </div>

      <div className="grid-2" style={{ marginBottom: 14 }}>
        <div className="panel">
          <div className="panel-header"><h2 className="panel-title"><KeyRound size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Active OIDC Configuration</h2></div>
          <div className="panel-body">
            <div className="kv-row"><span className="kv-key">Issuer URL</span><span className="kv-val" style={{ fontSize: 10.5 }}>{authConfig.issuerUrl}</span></div>
            <div className="kv-row"><span className="kv-key">Client ID</span><span className="kv-val">{authConfig.clientId}</span></div>
            <div className="kv-row"><span className="kv-key">Redirect URI</span><span className="kv-val" style={{ fontSize: 10.5 }}>{authConfig.redirectUri}</span></div>
            <div className="kv-row"><span className="kv-key">PKCE</span><span className="kv-val">S256 (Enforced)</span></div>
            <div className="kv-row"><span className="kv-key">Groups Claim</span><span className="kv-val">{authConfig.groupsClaim}</span></div>
            <div className="kv-row"><span className="kv-key">Super Admin Group</span><span className="kv-val" style={{ color: 'var(--accent-ice)' }}>{authConfig.superAdminGroup}</span></div>
            <div className="kv-row"><span className="kv-key">Database</span><span className="kv-val"><Database size={11} style={{ marginRight: 5, verticalAlign: -1 }} />{(authConfig.databaseDriver || 'sqlite-wal').toUpperCase()}</span></div>
          </div>
        </div>

        <div className="panel">
          <div className="panel-header"><h2 className="panel-title">SSO Group → Proxmox Pool Mapping</h2></div>
          <div className="table-scroll">
            <table className="data-table">
              <thead><tr><th>Authentik Group</th><th>Project</th><th>Resource Pool</th></tr></thead>
              <tbody>
                <tr>
                  <td className="mono" style={{ color: 'var(--accent-ice)' }}>{authConfig.superAdminGroup}</td>
                  <td style={{ color: 'var(--text-heading)' }}>All Projects</td>
                  <td className="mono">GLOBAL</td>
                </tr>
                {tenants.map((t) => (
                  <tr key={t.id}>
                    <td className="mono" style={{ color: 'var(--accent-ice)' }}>{t.authentikGroup}</td>
                    <td style={{ color: 'var(--text-heading)' }}>{t.name}</td>
                    <td className="mono">{t.proxmoxPool}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div className="grid-2">
        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">Environment Variables (.env)</h2>
            <button className="btn btn-sm" onClick={() => copyText('env', envSnippet)}>
              {copied === 'env' ? <Check size={12} /> : <Copy size={12} />} {copied === 'env' ? 'Copied' : 'Copy'}
            </button>
          </div>
          <div className="panel-body"><pre className="code-block">{envSnippet}</pre></div>
        </div>

        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">Authentik Blueprint YAML</h2>
            <button className="btn btn-sm" onClick={() => copyText('bp', blueprintYaml)}>
              {copied === 'bp' ? <Check size={12} /> : <Copy size={12} />} {copied === 'bp' ? 'Copied' : 'Copy'}
            </button>
          </div>
          <div className="panel-body"><pre className="code-block">{blueprintYaml}</pre></div>
        </div>
      </div>
    </div>
  )
}

export const ClustersView: React.FC<{
  clusters: Cluster[]
  isSuperAdmin: boolean
  onAudit: (clusterId: string) => Promise<void>
}> = ({ clusters, isSuperAdmin, onAudit }) => {
  const [auditing, setAuditing] = useState<string | null>(null)
  return (
    <div>
      <div className="cluster-hero-banner page-header">
        <div className="hero-banner-content">
          <div className="eyebrow" style={{ color: '#94a3b8' }}>INFRASTRUCTURE · PROXMOX VE 8 / 9</div>
          <h1 className="page-title" style={{ color: '#ffffff' }}>Hypervisor Clusters</h1>
          <p className="page-desc" style={{ color: '#cbd5e1' }}>
            Regional Proxmox VE host nodes, shared storage pools, and least-privilege API token (privsep=1) audits.
          </p>
        </div>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        {clusters.map((c) => (
          <div key={c.id} className="panel">
            <div className="panel-header">
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
                <Server size={15} color="var(--text-heading)" />
                <h2 className="panel-title">{c.name}</h2>
                <span className="tag">{c.version}</span>
                <span className="tag">{c.zone}</span>
                <StatusBadge status={c.quorum ? 'online' : 'warn'} label={c.quorum ? 'HEALTHY' : 'CHECK'} />
              </div>
              <button
                className="btn btn-sm"
                disabled={!isSuperAdmin || auditing === c.id}
                onClick={async () => {
                  setAuditing(c.id)
                  try {
                    await onAudit(c.id)
                  } finally {
                    setAuditing(null)
                  }
                }}
              >
                <RefreshCw size={12} /> {auditing === c.id ? 'Auditing…' : 'Audit Token ACL'}
              </button>
            </div>

            <div className="panel-body">
              <div className="grid-main-side">
                <div>
                  <div className="eyebrow" style={{ marginBottom: 8 }}>HOST NODES</div>
                  <div className="table-scroll" style={{ border: '1px solid var(--border-subtle)', borderRadius: 2 }}>
                    <table className="data-table">
                      <thead><tr><th>Node</th><th>Status</th><th>CPU</th><th>Memory</th><th>Load Avg</th><th>VMs</th></tr></thead>
                      <tbody>
                        {c.nodes.map((n) => (
                          <tr key={n.name}>
                            <td><div className="mono" style={{ color: 'var(--text-heading)' }}>{n.name}</div><div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>{n.ipAddress} · {n.kernel}</div></td>
                            <td><StatusBadge status={n.status} /></td>
                            <td className="mono">{n.cpuUsage.toFixed(1)}% ({n.cpuCores}c)</td>
                            <td className="mono">{n.memUsedGB} / {n.memTotalGB} GB</td>
                            <td className="mono">{n.loadAvg}</td>
                            <td className="mono">{n.vmCount}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>

                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
                    <span className="eyebrow"><ShieldCheck size={12} style={{ marginRight: 5, verticalAlign: -2 }} />TOKEN ACL AUDIT</span>
                    <StatusBadge status={c.tokenAudit.overallStatus} label={c.tokenAudit.overallStatus.toUpperCase()} />
                  </div>
                  <div style={{ border: '1px solid var(--border-subtle)', borderRadius: 2, padding: '8px 12px', background: 'var(--bg-input)' }}>
                    <div className="mono" style={{ fontSize: 10.5, color: 'var(--text-secondary)', marginBottom: 8 }}>
                      {c.tokenAudit.tokenId} · privsep={c.tokenAudit.privSep ? '1' : '0'} · {formatRelativeTime(c.tokenAudit.checkedAt)}
                    </div>
                    {c.tokenAudit.checks.map((chk, idx) => (
                      <div key={idx} style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11, fontFamily: 'var(--font-mono)', padding: '3px 0', borderTop: idx ? '1px solid var(--border-subtle)' : 'none' }}>
                        <span style={{ color: 'var(--text-secondary)' }}>{chk.path} → {chk.priv}</span>
                        <span style={{ color: chk.granted ? '#4ade80' : '#fbbf24' }}>{chk.granted ? 'OK' : 'WARN'}</span>
                      </div>
                    ))}
                  </div>
                </div>
              </div>

              {c.storagePools && c.storagePools.length > 0 && (
                <div style={{ marginTop: 14 }}>
                  <div className="eyebrow" style={{ marginBottom: 8 }}>STORAGE POOLS</div>
                  <div className="table-scroll" style={{ border: '1px solid var(--border-subtle)', borderRadius: 2 }}>
                    <table className="data-table">
                      <thead><tr><th>Pool</th><th>Type</th><th>Content</th><th>Used / Total</th><th>Free</th><th>Shared</th><th>Status</th></tr></thead>
                      <tbody>
                        {c.storagePools.map((sp) => (
                          <tr key={sp.name}>
                            <td className="mono" style={{ color: 'var(--text-heading)' }}>{sp.name}</td>
                            <td className="mono">{sp.type}</td>
                            <td className="mono" style={{ fontSize: 10.5 }}>{sp.content}</td>
                            <td className="mono">{sp.usedGiB} / {sp.totalGiB} GiB</td>
                            <td className="mono">{Math.max(0, sp.totalGiB - sp.usedGiB)} GiB</td>
                            <td><span className="tag">{sp.shared ? 'SHARED' : 'LOCAL'}</span></td>
                            <td><StatusBadge status={sp.available ? 'online' : 'offline'} /></td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

export const AuditView: React.FC<{ logs: AuditEvent[] }> = ({ logs }) => (
  <div>
    <div className="page-header">
      <div>
        <div className="eyebrow">SECURITY &amp; COMPLIANCE</div>
        <h1 className="page-title">Audit Logs</h1>
        <p className="page-desc">Recorded sign-ins, RBAC checks, VM lifecycle actions, and platform configuration changes.</p>
      </div>
    </div>

    <div className="panel">
      <div className="panel-header">
        <h2 className="panel-title"><FileText size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Event History</h2>
        <span className="eyebrow">{logs.length} EVENTS</span>
      </div>
      <div className="table-scroll">
        <table className="data-table">
          <thead><tr><th>Time</th><th>User</th><th>Action</th><th>Resource</th><th>Result</th><th>Details</th></tr></thead>
          <tbody>
            {logs.map((a) => (
              <tr key={a.id}>
                <td className="mono">{formatRelativeTime(a.timestamp)}</td>
                <td><div className="mono" style={{ color: 'var(--text-heading)', fontSize: 11 }}>{a.actorEmail}</div><div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>{a.role} · {a.sourceIp}</div></td>
                <td className="mono" style={{ color: 'var(--accent-ice)' }}>{a.action}</td>
                <td className="mono">{a.resourceName}</td>
                <td><StatusBadge status={a.result} /></td>
                <td style={{ fontSize: 11.5 }}>{a.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  </div>
)
