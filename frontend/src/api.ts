import type {
  BootstrapPayload,
  ChatResponse,
  ChatStatus,
  FirewallRule,
  LocalUser,
  PlatformSettings,
  SetupCompletePayload,
  SetupStatus,
  SSHKey,
  Tenant,
  TokenAudit,
  UserSession,
  VM,
  VPCNetwork,
} from './types'

async function req<T>(path: string, init: RequestInit = {}, tenantId?: string): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...((init.headers as Record<string, string>) || {}),
  }
  if (tenantId) {
    headers['X-Tenant-Id'] = tenantId
  }
  const res = await fetch(path, {
    ...init,
    credentials: 'include',
    headers,
  })
  const text = await res.text()
  let data: unknown = {}
  try {
    data = text ? JSON.parse(text) : {}
  } catch {
    data = { error: text || 'Unexpected response' }
  }
  if (!res.ok) {
    const errMsg = (data as { error?: string })?.error || `HTTP ${res.status}`
    throw new Error(errMsg)
  }
  return data as T
}

export const api = {
  health: () =>
    req<{
      status: string
      database: string
      authenticated: boolean
      setupRequired?: boolean
      hasAdminAccount?: boolean
      proxmoxMode: string
      authMode: string
      authAllowDemoFallback: boolean
      allowLocalLogin: boolean
      allowLocalSignup: boolean
      authentikEnabled: boolean
      authentikIssuer: string
      authentikClientId: string
      authentikRedirectUri: string
      authentikGroupsClaim: string
      superAdminGroup: string
      branding: PlatformSettings
    }>('/api/v1/health'),

  publicSettings: () => req<PlatformSettings>('/api/v1/settings/public'),

  setupStatus: () => req<SetupStatus>('/api/v1/setup/status'),

  completeSetup: (payload: SetupCompletePayload) =>
    req<{ user: UserSession; setupCompletedAt: string; settings: PlatformSettings }>('/api/v1/setup/complete', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateSettings: (payload: PlatformSettings) =>
    req<PlatformSettings>('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  demoLogin: (persona: string) =>
    req<{ user: UserSession }>('/api/v1/auth/demo-login', {
      method: 'POST',
      body: JSON.stringify({ persona }),
    }),

  signup: (payload: { name: string; email: string; password: string; projectName: string }) =>
    req<{ user: UserSession; tenant: Tenant }>('/api/v1/auth/signup', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  localLogin: (email: string, password: string) =>
    req<{ user: UserSession }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password }),
    }),

  listUsers: () => req<{ users: LocalUser[] }>('/api/v1/users'),

  logout: () => req<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),

  switchTenant: (tenantId: string) =>
    req<{ user: UserSession }>('/api/v1/auth/switch-tenant', {
      method: 'POST',
      body: JSON.stringify({ tenantId }),
    }),

  bootstrap: (tenantId?: string) => req<BootstrapPayload>('/api/v1/bootstrap', {}, tenantId),

  createVM: (payload: Record<string, unknown>, tenantId?: string) =>
    req<VM>('/api/v1/vms', { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  bulkCreateVMs: (payload: Record<string, unknown>, tenantId?: string) =>
    req<{ count: number; created: VM[] }>('/api/v1/vms/bulk', { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  bulkDeleteVMs: (vmIds: string[], tenantId?: string) =>
    req<{ deleted: string[]; errors: Array<{ vmId: string; error: string }> }>(
      '/api/v1/vms/bulk-delete',
      { method: 'POST', body: JSON.stringify({ vmIds, force: true }) },
      tenantId
    ),

  powerVM: (vmId: string, action: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/power`, { method: 'POST', body: JSON.stringify({ action }) }, tenantId),

  cloneVM: (vmId: string, name: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/clone`, { method: 'POST', body: JSON.stringify({ name }) }, tenantId),

  migrateVM: (vmId: string, targetNode: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/migrate`, { method: 'POST', body: JSON.stringify({ targetNode }) }, tenantId),

  consoleKey: (vmId: string, key: string, tenantId?: string) =>
    req<{ ok: boolean; key: string }>(`/api/v1/vms/${vmId}/console-key`, { method: 'POST', body: JSON.stringify({ key }) }, tenantId),

  deleteVM: (vmId: string, tenantId?: string) =>
    req<{ deleted: string; upid: string }>(`/api/v1/vms/${vmId}`, { method: 'DELETE' }, tenantId),

  updateHardware: (vmId: string, payload: Record<string, unknown>, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/hardware`, { method: 'PATCH', body: JSON.stringify(payload) }, tenantId),

  updateCloudInit: (vmId: string, payload: Record<string, unknown>, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/cloud-init`, { method: 'PATCH', body: JSON.stringify(payload) }, tenantId),

  updateVMNetwork: (vmId: string, payload: Record<string, unknown>, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/network`, { method: 'PATCH', body: JSON.stringify(payload) }, tenantId),

  addVMNIC: (vmId: string, payload: Record<string, unknown>, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/network/nics`, { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  deleteVMNIC: (vmId: string, iface: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/network/nics/${encodeURIComponent(iface)}`, { method: 'DELETE' }, tenantId),

  createSnapshot: (vmId: string, payload: { name: string; description: string; includeRam: boolean }, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/snapshots`, { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  rollbackSnapshot: (vmId: string, snapId: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/snapshots/${snapId}/rollback`, { method: 'POST' }, tenantId),

  deleteSnapshot: (vmId: string, snapId: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/snapshots/${snapId}`, { method: 'DELETE' }, tenantId),

  createBackup: (vmId: string, payload: { storage: string; mode: string }, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/backups`, { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  restoreBackup: (vmId: string, bkpId: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/backups/${bkpId}/restore`, { method: 'POST' }, tenantId),

  deleteBackup: (vmId: string, bkpId: string, tenantId?: string) =>
    req<VM>(`/api/v1/vms/${vmId}/backups/${bkpId}`, { method: 'DELETE' }, tenantId),

  vncProxy: (vmId: string, tenantId?: string) =>
    req<{ mode: string; vmid: number; node: string; ticket: string; expiresAt: string; wsPath: string }>(
      `/api/v1/vms/${vmId}/vncproxy`,
      { method: 'POST' },
      tenantId
    ),

  createNetwork: (payload: Partial<VPCNetwork>, tenantId?: string) =>
    req<VPCNetwork>('/api/v1/networks', { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  createFirewallRule: (payload: Partial<FirewallRule>, tenantId?: string) =>
    req<FirewallRule>('/api/v1/firewall-rules', { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  createSSHKey: (payload: { name: string; publicKey: string }, tenantId?: string) =>
    req<SSHKey>('/api/v1/ssh-keys', { method: 'POST', body: JSON.stringify(payload) }, tenantId),

  createTenant: (payload: Partial<Tenant>) =>
    req<Tenant>('/api/v1/tenants', { method: 'POST', body: JSON.stringify(payload) }),

  auditCluster: (clusterId: string) =>
    req<TokenAudit>(`/api/v1/clusters/${clusterId}/audit`, { method: 'POST' }),

  syncLive: () => req<{ ok: boolean; mode: string }>('/api/v1/sync', { method: 'POST' }),

  taskLog: (node: string, upid: string) =>
    req<{ upid: string; lines: string[] }>(
      `/api/v1/tasks/${encodeURIComponent(node)}/${encodeURIComponent(upid)}/log`
    ),

  chatStatus: (tenantId?: string) => req<ChatStatus>('/api/v1/chat/status', {}, tenantId),

  chat: (payload: { message?: string; confirmActionId?: string; cancelActionId?: string }, tenantId?: string) =>
    req<ChatResponse>('/api/v1/chat', { method: 'POST', body: JSON.stringify(payload) }, tenantId),
}

export function formatUptime(sec: number): string {
  if (!sec || sec <= 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${m}m`
  return `${m}m`
}

export function formatRelativeTime(iso: string): string {
  const diff = Date.now() - new Date(iso).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hrs = Math.floor(mins / 60)
  if (hrs < 24) return `${hrs}h ago`
  return `${Math.floor(hrs / 24)}d ago`
}

export function pctColor(pct: number): string {
  if (pct >= 90) return 'abort'
  if (pct >= 72) return 'warn'
  return 'ice'
}
