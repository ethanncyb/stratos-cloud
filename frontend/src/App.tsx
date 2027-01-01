import React, { useCallback, useEffect, useState } from 'react'
import {
  Activity,
  Bot,
  Camera,
  ChevronRight,
  Disc,
  FileText,
  Key,
  KeyRound,
  Layers,
  LayoutDashboard,
  LogOut,
  Menu,
  Moon,
  Network,
  Plus,
  RefreshCw,
  Search,
  Server,
  Settings,
  Shield,
  Sun,
  Terminal,
  X,
  CheckCircle2,
  AlertCircle,
} from 'lucide-react'
import { api, formatRelativeTime } from './api'
import type { BootstrapPayload, PlatformSettings, RouteId } from './types'
import { BrandLogo, StatusBadge } from './components/Icons'
import { LoginView } from './components/LoginView'
import { SetupWizardView } from './components/SetupWizardView'
import { OverviewView } from './components/OverviewView'
import { InstancesView } from './components/InstancesView'
import { VMDetailView } from './components/VMDetailView'
import { LaunchWizardView } from './components/LaunchWizardView'
import { FirewallView, ImagesView, NetworksView, SSHKeysView, SnapshotsView } from './components/NetworkViews'
import { AuditView, AuthentikView, ClustersView, TenantsView } from './components/PlatformViews'
import { SettingsView } from './components/SettingsView'
import { ChatBotPanel } from './components/ChatBotPanel'

interface ToastItem {
  id: number
  msg: string
  tone: 'ok' | 'error'
}

const DEFAULT_BRANDING: PlatformSettings = {
  platformTitle: 'Stratos Cloud',
  platformSubtitle: 'Multi-Tenant Proxmox VE Console',
  logoDataUrl: '',
  loginHeadline: 'Multi-Tenant Cloud Infrastructure, Built on Proxmox VE.',
  loginDescription: 'Self-service compute, virtual networking, snapshots, backups, and Authentik SSO over isolated Proxmox resource pools.',
  primaryDomain: 'console.cloud.internal',
  supportEmail: 'cloud-ops@company.internal',
  maintenanceBanner: '',
  sessionTimeoutHours: 12,
  allowLocalLogin: true,
  allowLocalSignup: true,
  authentikEnabled: true,
  updatedAt: '',
  updatedBy: 'system',
}

const NAV_GROUPS: Array<{
  title: string
  items: Array<{ id: RouteId; label: string; icon: React.ElementType }>
}> = [
  {
    title: 'HOME',
    items: [{ id: 'overview', label: 'Dashboard', icon: LayoutDashboard }],
  },
  {
    title: 'COMPUTE',
    items: [
      { id: 'instances', label: 'Virtual Machines', icon: Server },
      { id: 'launch', label: 'Create Instance', icon: Plus },
      { id: 'images', label: 'Images & ISOs', icon: Disc },
      { id: 'snapshots', label: 'Snapshots & Backups', icon: Camera },
    ],
  },
  {
    title: 'NETWORKING',
    items: [
      { id: 'networks', label: 'Virtual Networks (VPC)', icon: Network },
      { id: 'firewall', label: 'Firewall / Security', icon: Shield },
      { id: 'sshkeys', label: 'SSH Keys', icon: Key },
    ],
  },
  {
    title: 'ADMINISTRATION',
    items: [
      { id: 'tenants', label: 'Projects & Quotas', icon: Layers },
      { id: 'authentik', label: 'Identity Provider (SSO)', icon: KeyRound },
      { id: 'clusters', label: 'Hypervisor Clusters', icon: Activity },
      { id: 'audit', label: 'Audit Logs', icon: FileText },
      { id: 'settings', label: 'Platform Settings', icon: Settings },
    ],
  },
]

export default function App() {
  const [health, setHealth] = useState<Awaited<ReturnType<typeof api.health>> | null>(null)
  const [branding, setBranding] = useState<PlatformSettings>(DEFAULT_BRANDING)
  const [data, setData] = useState<BootstrapPayload | null>(null)
  const [initializing, setInitializing] = useState(true)
  const [route, setRoute] = useState<RouteId>('overview')
  const [selectedVMId, setSelectedVMId] = useState<string | null>(null)
  const [vmInitialTab, setVmInitialTab] = useState<string>('summary')
  const [sidebarOpen, setSidebarOpen] = useState(true)
  const [cmdOpen, setCmdOpen] = useState(false)
  const [cmdQuery, setCmdQuery] = useState('')
  const [tasksOpen, setTasksOpen] = useState(false)
  const [chatOpen, setChatOpen] = useState(false)
  const [showSetupWizard, setShowSetupWizard] = useState(false)
  const [setupSkipped, setSetupSkipped] = useState(false)
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const [theme, setTheme] = useState<'dark' | 'light'>(() => {
    const saved = localStorage.getItem('stratos-theme')
    return saved === 'light' ? 'light' : 'dark'
  })

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme)
    localStorage.setItem('stratos-theme', theme)
  }, [theme])

  const toggleTheme = () => setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'))

  const toast = useCallback((msg: string, tone: 'ok' | 'error' = 'ok') => {
    const id = Date.now() + Math.random()
    setToasts((prev) => [...prev, { id, msg, tone }])
    setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3600)
  }, [])

  const activeTenantRef = React.useRef<string>('')
  const pollInFlightRef = React.useRef(false)

  const loadBootstrap = useCallback(async (tenantId?: string) => {
    const requestedTenant = tenantId || activeTenantRef.current
    const payload = await api.bootstrap(tenantId)
    // Ignore stale response if the user switched projects while request was in flight.
    if (requestedTenant && activeTenantRef.current && requestedTenant !== activeTenantRef.current) {
      return
    }
    activeTenantRef.current = payload.user.activeTenantId
    setData(payload)
    if (payload.settings) {
      setBranding(payload.settings)
    }
  }, [])

  useEffect(() => {
    document.title = `${branding.platformTitle} — ${branding.platformSubtitle || 'Cloud Console'}`
  }, [branding.platformTitle, branding.platformSubtitle])

  useEffect(() => {
    ;(async () => {
      try {
        const h = await api.health()
        setHealth(h)
        if (h.branding) setBranding(h.branding)
        if (h.authenticated) {
          await loadBootstrap()
        } else {
          setData(null)
          if (h.setupRequired) {
            setShowSetupWizard(true)
          }
        }
      } catch {
        setData(null)
      } finally {
        setInitializing(false)
      }
    })()
  }, [loadBootstrap])

  useEffect(() => {
    if (!data?.user.activeTenantId) return
    const tid = data.user.activeTenantId
    const timer = setInterval(() => {
      if (pollInFlightRef.current) return
      pollInFlightRef.current = true
      loadBootstrap(tid)
        .catch(() => {})
        .finally(() => {
          pollInFlightRef.current = false
        })
    }, 4000)
    return () => clearInterval(timer)
  }, [data?.user.activeTenantId, loadBootstrap])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setCmdOpen((v) => !v)
      } else if (e.key === 'Escape') {
        setCmdOpen(false)
        setTasksOpen(false)
        setChatOpen(false)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  if (initializing) {
    return (
      <div style={{ minHeight: '100vh', background: '#000', display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 12, fontFamily: 'var(--font-mono)', letterSpacing: '0.16em', fontSize: 12 }}>
        <BrandLogo logoUrl={branding.logoDataUrl} size={24} />
        LOADING {branding.platformTitle.toUpperCase()}…
      </div>
    )
  }

  if (showSetupWizard && health?.setupRequired) {
    return (
      <SetupWizardView
        branding={branding}
        theme={theme}
        onToggleTheme={toggleTheme}
        onSkip={() => {
          setSetupSkipped(true)
          setShowSetupWizard(false)
        }}
        onCompleted={async (nextSettings) => {
          setBranding(nextSettings)
          setShowSetupWizard(false)
          setSetupSkipped(false)
          try {
            const h = await api.health()
            setHealth(h)
          } catch {
            setHealth((prev) => (prev ? { ...prev, setupRequired: false, hasAdminAccount: true } : prev))
          }
          await loadBootstrap()
          setRoute('overview')
          toast(`Setup complete — welcome to ${nextSettings.platformTitle}`)
        }}
      />
    )
  }

  if (!data) {
    return (
      <LoginView
        health={health}
        branding={branding}
        theme={theme}
        onToggleTheme={toggleTheme}
        onOpenSetup={() => {
          setSetupSkipped(false)
          setShowSetupWizard(true)
        }}
        onDemoLogin={async (persona) => {
          await api.demoLogin(persona)
          await loadBootstrap()
          setRoute('overview')
          toast(`Signed in to ${branding.platformTitle}`)
        }}
        onLocalLogin={async (email, password) => {
          await api.localLogin(email, password)
          await loadBootstrap()
          setRoute('overview')
          toast(`Signed in to ${branding.platformTitle}`)
        }}
        onSignup={async (payload) => {
          await api.signup(payload)
          await loadBootstrap()
          setRoute('overview')
          toast(`Account created — welcome to ${branding.platformTitle}`)
        }}
      />
    )
  }

  const user = data.user
  const activeTenant = data.tenants.find((t) => t.id === user.activeTenantId) || data.tenants[0]
  const canWrite = user.role === 'super_admin' || user.role === 'tenant_admin' || user.role === 'operator'
  const canAdmin = user.role === 'super_admin' || user.role === 'tenant_admin'
  const isSuperAdmin = user.role === 'super_admin'
  const selectedVM = data.vms.find((v) => v.id === selectedVMId) || null
  const selectedCluster = selectedVM ? data.clusters.find((c) => c.id === selectedVM.clusterId) : undefined

  const openVM = (id: string, tab = 'summary') => {
    setSelectedVMId(id)
    setVmInitialTab(tab)
    setRoute('vm-detail')
  }

  const handleSwitchTenant = async (tid: string) => {
    try {
      await api.switchTenant(tid)
      activeTenantRef.current = tid
      setSelectedVMId(null)
      await loadBootstrap(tid)
      setRoute('overview')
      toast('Switched active project')
    } catch (e) {
      toast(e instanceof Error ? e.message : 'Switch failed', 'error')
    }
  }

  const handleLogout = async () => {
    await api.logout()
    activeTenantRef.current = ''
    setData(null)
    setSelectedVMId(null)
    setRoute('overview')
    try {
      const h = await api.health()
      setHealth(h)
      if (h.branding) setBranding(h.branding)
    } catch {
      // ignore transient error
    }
  }

  const allCmdItems = [
    ...NAV_GROUPS.flatMap((g) => g.items.map((i) => ({ label: `Go to ${i.label}`, meta: g.title, run: () => setRoute(i.id) }))),
    ...data.vms.map((v) => ({ label: `${v.name} (#${v.vmid})`, meta: `VM · ${v.ipAddress} · ${v.status}`, run: () => openVM(v.id, 'summary') })),
  ].filter((item) => !cmdQuery.trim() || `${item.label} ${item.meta}`.toLowerCase().includes(cmdQuery.toLowerCase()))

  return (
    <div className="app-shell">
      {branding.maintenanceBanner && <div className="maintenance-bar">{branding.maintenanceBanner}</div>}

      <header className="topbar">
        <div className="topbar-left">
          <button className="btn btn-ghost btn-icon" title="Toggle Navigation" onClick={() => setSidebarOpen((v) => !v)}>
            <Menu size={16} />
          </button>

          <button className="brand-mark" onClick={() => setRoute('overview')}>
            <BrandLogo logoUrl={branding.logoDataUrl} size={22} />
            <span className="brand-name">{branding.platformTitle}</span>
          </button>

          <span className="topbar-sep" />

          <div className="tenant-switcher" title="Active Project / Proxmox Pool">
            <Layers size={13} color="#93c5fd" />
            <select id="tenant-switcher-select" value={activeTenant?.id || ''} onChange={(e) => handleSwitchTenant(e.target.value)}>
              {data.tenants.map((t) => (
                <option key={t.id} value={t.id}>{t.name}</option>
              ))}
            </select>
          </div>

          <button className="cmd-trigger" onClick={() => setCmdOpen(true)}>
            <Search size={13} />
            <span className="cmd-text">Search resources, VMs, settings…</span>
            <span className="kbd">⌘K</span>
          </button>
        </div>

        <div className="topbar-right">
          {health?.setupRequired && (
            <button
              id="btn-topbar-setup"
              className="btn btn-sm"
              style={{ borderColor: 'rgba(245, 158, 11, 0.5)', color: '#fbbf24' }}
              title="No administrator account configured yet — open guided first-time setup"
              onClick={() => setShowSetupWizard(true)}
            >
              <Shield size={12} /> {setupSkipped ? 'Finish Setup' : 'First-Time Setup'}
            </button>
          )}
          <span className="tag" style={{ color: data.authConfig.proxmoxMode === 'live' ? '#4ade80' : '#7dd3fc' }}>
            {data.authConfig.proxmoxMode === 'live' ? 'PVE LIVE' : 'SIM MODE'}
          </span>

          {data.authConfig.proxmoxMode === 'live' && (
            <button
              id="btn-sync-live"
              className="btn btn-sm"
              title="Sync Live State from Proxmox VE"
              onClick={async () => {
                try {
                  await api.syncLive()
                  await loadBootstrap(activeTenant?.id)
                  toast('Synced live state from Proxmox VE')
                } catch (e) {
                  toast(e instanceof Error ? e.message : 'Sync failed', 'error')
                }
              }}
            >
              <RefreshCw size={12} /> Sync
            </button>
          )}

          <button
            id="btn-theme-toggle"
            className="btn btn-sm"
            title={theme === 'dark' ? 'Switch to Light Mode' : 'Switch to Dark Mode'}
            onClick={toggleTheme}
          >
            {theme === 'dark' ? <Sun size={13} /> : <Moon size={13} />}
            {theme === 'dark' ? 'Light' : 'Dark'}
          </button>

          <button id="btn-topbar-copilot" className="btn btn-sm" onClick={() => setChatOpen(true)}>
            <Bot size={12} /> Copilot
          </button>

          <button className="btn btn-sm" onClick={() => setTasksOpen(true)}>
            <Terminal size={12} /> Tasks ({data.tasks.length})
          </button>

          <div className="user-pill">
            <div className="user-avatar">{user.name.slice(0, 2).toUpperCase()}</div>
            <div style={{ lineHeight: 1.15 }}>
              <div style={{ fontSize: 11.5, color: 'var(--text-heading)', fontWeight: 500 }}>{user.name.split(' ')[0]}</div>
              <div className="mono" style={{ fontSize: 9, color: 'var(--text-muted)', textTransform: 'uppercase' }}>
                {user.role.replace('_', ' ')}
              </div>
            </div>
          </div>

          <button id="btn-logout" className="btn btn-ghost btn-icon" title="Sign out" onClick={handleLogout}>
            <LogOut size={15} />
          </button>
        </div>
      </header>

      <div className="workspace">
        <aside className={`sidebar ${sidebarOpen ? '' : 'collapsed'}`}>
          <div>
            {NAV_GROUPS.map((group) => (
              <div key={group.title} className="nav-group">
                {sidebarOpen && <div className="nav-group-title">{group.title}</div>}
                {group.items.map((item) => {
                  const Icon = item.icon
                  const isActive = route === item.id || (route === 'vm-detail' && item.id === 'instances')
                  return (
                    <button key={item.id} id={`nav-${item.id}`} className={`nav-item ${isActive ? 'active' : ''}`} onClick={() => setRoute(item.id)} title={item.label}>
                      <Icon size={15} />
                      {sidebarOpen && <span>{item.label}</span>}
                      {sidebarOpen && item.id === 'instances' && <span className="nav-item-badge">{data.vms.length}</span>}
                    </button>
                  )
                })}
              </div>
            ))}
          </div>

          {sidebarOpen && (
            <div className="sidebar-footer">
              <div style={{ color: 'var(--text-secondary)', marginBottom: 4 }}>DB: SQLITE (WAL)</div>
              <div>POOL: {activeTenant?.proxmoxPool}</div>
              <div style={{ marginTop: 4 }}>REGION: {activeTenant?.region}</div>
            </div>
          )}
        </aside>

        <main className="main-content">
          {route === 'overview' && activeTenant && (
            <OverviewView
              tenant={activeTenant}
              vms={data.vms}
              clusters={data.clusters}
              tasks={data.tasks}
              canWrite={canWrite}
              onNavigate={setRoute}
              onSelectVM={(id) => openVM(id, 'summary')}
            />
          )}

          {route === 'instances' && activeTenant && (
            <InstancesView
              tenant={activeTenant}
              vms={data.vms}
              clusters={data.clusters}
              canWrite={canWrite}
              canAdmin={canAdmin}
              onSelectVM={openVM}
              onLaunch={() => setRoute('launch')}
              onPowerVM={async (vmId, action) => {
                try {
                  await api.powerVM(vmId, action, activeTenant.id)
                  await loadBootstrap(activeTenant.id)
                  toast(`Executed ${action.toUpperCase()}`)
                } catch (e) {
                  toast(e instanceof Error ? e.message : 'Action failed', 'error')
                }
              }}
              onDeleteVM={async (vmId) => {
                try {
                  await api.deleteVM(vmId, activeTenant.id)
                  await loadBootstrap(activeTenant.id)
                  toast('Virtual machine deleted')
                } catch (e) {
                  toast(e instanceof Error ? e.message : 'Delete failed', 'error')
                }
              }}
              onBulkDeleteVMs={async (vmIds) => {
                try {
                  const res = await api.bulkDeleteVMs(vmIds, activeTenant.id)
                  await loadBootstrap(activeTenant.id)
                  if (res.errors.length > 0) {
                    toast(`Deleted ${res.deleted.length}, ${res.errors.length} failed`, 'error')
                  } else {
                    toast(`Deleted ${res.deleted.length} virtual machine(s)`)
                  }
                } catch (e) {
                  toast(e instanceof Error ? e.message : 'Bulk delete failed', 'error')
                }
              }}
            />
          )}

          {route === 'vm-detail' && selectedVM && (
            <VMDetailView
              vm={selectedVM}
              cluster={selectedCluster}
              images={data.images}
              tasks={data.tasks}
              proxmoxMode={data.authConfig.proxmoxMode}
              initialTab={vmInitialTab}
              canWrite={canWrite}
              canAdmin={canAdmin}
              onBack={() => setRoute('instances')}
              onRefresh={() => loadBootstrap(activeTenant.id)}
              onToast={toast}
              onOpenVM={(id) => openVM(id, 'summary')}
              onDeleted={async () => {
                await loadBootstrap(activeTenant.id)
                setSelectedVMId(null)
                setRoute('instances')
                toast('Virtual machine deleted')
              }}
            />
          )}

          {route === 'launch' && activeTenant && (
            <LaunchWizardView
              tenant={activeTenant}
              clusters={data.clusters}
              images={data.images}
              networks={data.networks}
              sshKeys={data.sshKeys}
              onCancel={() => setRoute('instances')}
              onSubmit={async (payload) => {
                const vm = await api.createVM(payload, activeTenant.id)
                await loadBootstrap(activeTenant.id)
                toast(`Created ${vm.name} (VMID ${vm.vmid})`)
                openVM(vm.id, 'summary')
              }}
              onBulkSubmit={async (payload) => {
                const res = await api.bulkCreateVMs(payload, activeTenant.id)
                await loadBootstrap(activeTenant.id)
                toast(`Queued bulk creation of ${res.count} VM(s)`)
                setRoute('instances')
              }}
            />
          )}

          {route === 'images' && <ImagesView images={data.images} onLaunch={() => setRoute('launch')} />}
          {route === 'snapshots' && <SnapshotsView vms={data.vms} onSelectVM={(id) => openVM(id, 'snapshots')} />}

          {route === 'networks' && activeTenant && (
            <NetworksView
              tenant={activeTenant}
              networks={data.networks}
              canAdmin={canAdmin}
              onCreate={async (payload) => {
                await api.createNetwork(payload, activeTenant.id)
                await loadBootstrap(activeTenant.id)
                toast('Created virtual network')
              }}
            />
          )}

          {route === 'firewall' && activeTenant && (
            <FirewallView
              rules={data.firewallRules}
              canWrite={canWrite}
              onCreate={async (payload) => {
                await api.createFirewallRule(payload, activeTenant.id)
                await loadBootstrap(activeTenant.id)
                toast('Firewall rule saved')
              }}
            />
          )}

          {route === 'sshkeys' && activeTenant && (
            <SSHKeysView
              keys={data.sshKeys}
              canWrite={canWrite}
              onCreate={async (name, publicKey) => {
                await api.createSSHKey({ name, publicKey }, activeTenant.id)
                await loadBootstrap(activeTenant.id)
                toast(`Added SSH key '${name}'`)
              }}
            />
          )}

          {route === 'tenants' && (
            <TenantsView
              tenants={data.tenants}
              isSuperAdmin={isSuperAdmin}
              onCreateTenant={async (payload) => {
                await api.createTenant(payload)
                await loadBootstrap(activeTenant.id)
                toast('Created project and pool binding')
              }}
            />
          )}

          {route === 'authentik' && <AuthentikView authConfig={data.authConfig} tenants={data.tenants} />}

          {route === 'clusters' && (
            <ClustersView
              clusters={data.clusters}
              isSuperAdmin={isSuperAdmin}
              onAudit={async (cid) => {
                await api.auditCluster(cid)
                await loadBootstrap(activeTenant.id)
                toast('Completed Proxmox API token ACL audit')
              }}
            />
          )}

          {route === 'audit' && <AuditView logs={data.auditLogs} />}

          {route === 'settings' && (
            <SettingsView
              settings={branding}
              isSuperAdmin={isSuperAdmin}
              onSave={async (next) => {
                try {
                  const saved = await api.updateSettings(next)
                  setBranding(saved)
                  await loadBootstrap(activeTenant.id)
                  toast('Platform branding & settings saved')
                } catch (e) {
                  toast(e instanceof Error ? e.message : 'Save failed', 'error')
                }
              }}
            />
          )}
        </main>
      </div>

      {cmdOpen && (
        <div className="overlay-backdrop overlay-center" onClick={() => setCmdOpen(false)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '12px 14px', borderBottom: '1px solid var(--border-subtle)' }}>
              <Search size={14} color="#646f80" />
              <input className="terminal-input" placeholder="Search VMs, pages, settings…" value={cmdQuery} onChange={(e) => setCmdQuery(e.target.value)} autoFocus />
              <button className="btn btn-ghost btn-icon" onClick={() => setCmdOpen(false)}><X size={14} /></button>
            </div>
            <div style={{ maxHeight: 340, overflowY: 'auto', padding: 6 }}>
              {allCmdItems.map((item, idx) => (
                <button
                  key={idx}
                  className="nav-item"
                  style={{ height: 38, justifyContent: 'space-between' }}
                  onClick={() => { item.run(); setCmdOpen(false); setCmdQuery('') }}
                >
                  <span style={{ color: 'var(--text-heading)' }}>{item.label}</span>
                  <span className="mono" style={{ fontSize: 10, color: 'var(--text-muted)', display: 'flex', alignItems: 'center', gap: 5 }}>
                    {item.meta} <ChevronRight size={12} />
                  </span>
                </button>
              ))}
            </div>
          </div>
        </div>
      )}

      {tasksOpen && (
        <div className="overlay-backdrop" onClick={() => setTasksOpen(false)}>
          <div className="drawer" onClick={(e) => e.stopPropagation()}>
            <div className="panel-header">
              <h2 className="panel-title">Recent Tasks (Proxmox UPID)</h2>
              <button className="btn btn-ghost btn-icon" onClick={() => setTasksOpen(false)}><X size={15} /></button>
            </div>
            <div style={{ flex: 1, overflowY: 'auto', padding: 14, display: 'flex', flexDirection: 'column', gap: 10 }}>
              {data.tasks.map((t) => (
                <div key={t.id} className="panel" style={{ padding: 12 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6 }}>
                    <span className="mono" style={{ color: 'var(--text-heading)', fontSize: 11.5 }}>{t.action}</span>
                    <StatusBadge status={t.status} />
                  </div>
                  <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)', wordBreak: 'break-all' }}>{t.upid}</div>
                  <div style={{ fontSize: 11.5, color: 'var(--text-secondary)', marginTop: 6 }}>
                    {t.vmName} · {t.node} · {formatRelativeTime(t.startedAt)}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {!chatOpen && (
        <button id="btn-fab-copilot" className="chat-fab" onClick={() => setChatOpen(true)} title="Open Stratos Copilot (Proxmox MCP)">
          <Bot size={15} />
          <span>Copilot (MCP)</span>
        </button>
      )}

      {activeTenant && (
        <ChatBotPanel
          open={chatOpen}
          activeTenantId={activeTenant.id}
          activeTenantName={activeTenant.name}
          activePool={activeTenant.proxmoxPool}
          onClose={() => setChatOpen(false)}
          onActionExecuted={async () => {
            await loadBootstrap(activeTenant.id)
          }}
        />
      )}

      <div className="toast-stack">
        {toasts.map((t) => (
          <div key={t.id} className="toast">
            {t.tone === 'ok' ? <CheckCircle2 size={15} color="#4ade80" /> : <AlertCircle size={15} color="#f87171" />}
            <span>{t.msg}</span>
          </div>
        ))}
      </div>
    </div>
  )
}
