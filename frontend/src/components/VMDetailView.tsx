import React, { useState, useRef, useEffect } from 'react'
import {
  AreaChart,
  Area,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
  ResponsiveContainer,
} from 'recharts'
import {
  ArrowLeft,
  Play,
  Square,
  RotateCw,
  Pause,
  Camera,
  Monitor,
  Terminal,
  Trash2,
  Cpu,
  HardDrive,
  Network,
  Activity,
  Copy,
  ArrowRightLeft,
  Maximize2,
  Keyboard,
  RefreshCw,
  Archive,
  Power,
  RotateCcw,
  Plus,
} from 'lucide-react'
import type { Cluster, OSImage, TaskRecord, VM } from '../types'
import { api, formatRelativeTime, formatUptime } from '../api'
import { StatusBadge } from './Icons'
import { NoVNCViewer, type NoVNCViewerHandle } from './NoVNCViewer'

interface VMDetailViewProps {
  vm: VM
  cluster?: Cluster
  images: OSImage[]
  tasks: TaskRecord[]
  proxmoxMode?: string
  initialTab?: string
  canWrite: boolean
  canAdmin: boolean
  onBack: () => void
  onRefresh: () => Promise<void>
  onToast: (msg: string, tone?: 'ok' | 'error') => void
  onDeleted: () => void
  onOpenVM: (vmId: string) => void
}

type VMTab =
  | 'summary'
  | 'console'
  | 'hardware'
  | 'cloudinit'
  | 'snapshots'
  | 'backups'
  | 'network'
  | 'metrics'
  | 'tasks'

export const VMDetailView: React.FC<VMDetailViewProps> = ({
  vm,
  cluster,
  images,
  tasks,
  proxmoxMode = 'mock',
  initialTab,
  canWrite,
  canAdmin,
  onBack,
  onRefresh,
  onToast,
  onDeleted,
  onOpenVM,
}) => {
  const isLive = proxmoxMode === 'live'
  const [tab, setTab] = useState<VMTab>((initialTab as VMTab) || 'summary')
  const [consoleMode, setConsoleMode] = useState<'novnc' | 'serial'>('novnc')
  const [screenFlash, setScreenFlash] = useState<string | null>(null)
  const [vncInfo, setVncInfo] = useState<string | null>(null)
  const [liveWsUrl, setLiveWsUrl] = useState<string | null>(null)
  const [relayState, setRelayState] = useState<'disconnected' | 'connecting' | 'connected' | 'error'>('disconnected')
  const [relayLog, setRelayLog] = useState<string[]>([])
  const [taskLogView, setTaskLogView] = useState<{ upid: string; lines: string[] } | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const novncRef = useRef<NoVNCViewerHandle>(null)
  const consoleWrapRef = useRef<HTMLDivElement>(null)

  // Modal states for Clone / Migrate
  const [cloneOpen, setCloneOpen] = useState(false)
  const [cloneName, setCloneName] = useState(`${vm.name}-clone`)
  const [migrateOpen, setMigrateOpen] = useState(false)
  const [migrateNode, setMigrateNode] = useState(cluster?.nodes.find((n) => n.name !== vm.node)?.name || vm.node)

  // Snapshots state
  const [snapName, setSnapName] = useState('')
  const [snapDesc, setSnapDesc] = useState('')
  const [snapRam, setSnapRam] = useState(false)

  // Backup state
  const backupPools = (cluster?.storagePools || []).filter((s) => s.content.includes('backup'))
  const defaultBackupPool =
    backupPools.find((s) => s.name !== 'local')?.name ||
    backupPools[0]?.name ||
    cluster?.storagePools[0]?.name ||
    'local'
  const [bkpStorage, setBkpStorage] = useState(defaultBackupPool)
  const [bkpMode, setBkpMode] = useState('snapshot')

  // Add NIC state
  const [newNicBridge, setNewNicBridge] = useState(vm.networks[0]?.bridge || 'vmbr0')
  const [newNicVlan, setNewNicVlan] = useState(0)
  const [newNicModel, setNewNicModel] = useState('virtio')
  const [newNicRate, setNewNicRate] = useState('unlimited')
  const [newNicFw, setNewNicFw] = useState(true)
  const [vlanDrafts, setVlanDrafts] = useState<Record<string, number>>({})

  // Hardware state
  const [vcpu, setVcpu] = useState(vm.vcpu)
  const [sockets, setSockets] = useState(vm.sockets || 1)
  const [cpuType, setCpuType] = useState(vm.cpuType || 'host')
  const [memGiB, setMemGiB] = useState(vm.memoryGiB)
  const [bootOrder, setBootOrder] = useState(vm.bootOrder || 'scsi0;ide2;net0')
  const [mountedIso, setMountedIso] = useState(vm.mountedIso || 'none')
  const [addDiskGiB, setAddDiskGiB] = useState(0)
  const [notes, setNotes] = useState(vm.notes)

  // Cloud-Init state
  const [ciUser, setCiUser] = useState(vm.cloudInitUser)
  const [ciYaml, setCiYaml] = useState(vm.cloudInitYaml || '#cloud-config\npackage_update: true\n')

  // Serial console state
  const [termLines, setTermLines] = useState<string[]>([
    `Connected via serial/SSH console -> ${vm.node} / VMID ${vm.vmid} (${vm.name})`,
    `${cluster?.nodes[0]?.kernel ? `Host kernel ${cluster.nodes[0].kernel} · ` : ''}IP ${vm.ipAddress} · Type "help" for available commands.`,
    '',
  ])
  const [termCmd, setTermCmd] = useState('')
  const termEndRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setBkpStorage(defaultBackupPool)
  }, [defaultBackupPool])

  useEffect(() => {
    if (initialTab) setTab(initialTab as VMTab)
  }, [initialTab, vm.id])

  useEffect(() => {
    setVcpu(vm.vcpu)
    setSockets(vm.sockets || 1)
    setCpuType(vm.cpuType || 'host')
    setMemGiB(vm.memoryGiB)
    setBootOrder(vm.bootOrder || 'scsi0;ide2;net0')
    setMountedIso(vm.mountedIso || 'none')
    setNotes(vm.notes)
    setCiUser(vm.cloudInitUser)
    setCiYaml(vm.cloudInitYaml || '#cloud-config\npackage_update: true\n')
    setCloneName(`${vm.name}-clone`)
  }, [vm.id, vm.vcpu, vm.memoryGiB, vm.notes, vm.mountedIso, vm.cloudInitUser])

  useEffect(() => {
    termEndRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [termLines])

  const runAction = async (fn: () => Promise<void>, successMsg?: string) => {
    try {
      await fn()
      await onRefresh()
      if (successMsg) onToast(successMsg)
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Operation failed', 'error')
    }
  }

  const triggerPower = async (action: string) => {
    try {
      await api.powerVM(vm.id, action, vm.tenantId)
      if (action === 'reboot' || action === 'reset') {
        setScreenFlash(`Sending ACPI ${action.toUpperCase()} signal…`)
        setTimeout(() => setScreenFlash(null), 1600)
      }
      await onRefresh()
      onToast(`${vm.name}: ${action.toUpperCase()} executed`)
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Action failed', 'error')
    }
  }

  useEffect(() => {
    return () => {
      if (wsRef.current) {
        wsRef.current.close()
        wsRef.current = null
      }
    }
  }, [vm.id])

  const sendKey = async (key: string) => {
    try {
      if (isLive && key === 'ctrl-alt-delete' && novncRef.current && relayState === 'connected') {
        novncRef.current.sendCtrlAltDel()
      }
      await api.consoleKey(vm.id, key, vm.tenantId)
      if (wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
        wsRef.current.send(`key:${key}`)
      }
      setScreenFlash(`Key sent: ${key.toUpperCase()}`)
      setTimeout(() => setScreenFlash(null), 1200)
      onToast(`Sent ${key.toUpperCase()} to VM console`)
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Send key failed', 'error')
    }
  }

  const requestVNC = async () => {
    if (wsRef.current) {
      wsRef.current.close()
      wsRef.current = null
    }
    setLiveWsUrl(null)
    setRelayState('connecting')
    setRelayLog([])
    try {
      const res = await api.vncProxy(vm.id, vm.tenantId)
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      const wsURL = `${proto}//${window.location.host}${res.wsPath}`
      if (res.mode === 'live') {
        setVncInfo(`Ticket minted (expires ${new Date(res.expiresAt).toLocaleTimeString()}) · Launching live noVNC framebuffer…`)
        setLiveWsUrl(wsURL)
        return
      }
      setVncInfo(`Ticket minted (expires ${new Date(res.expiresAt).toLocaleTimeString()}) · Opening tenant-isolated relay…`)

      const ws = new WebSocket(wsURL)
      wsRef.current = ws
      ws.onmessage = (evt) => {
        try {
          const msg = JSON.parse(String(evt.data))
          if (msg.type === 'connected') {
            setRelayState('connected')
            setVncInfo(`RELAY CONNECTED · POOL VERIFIED (${msg.pool || 'assigned'}) · Mode: ${String(msg.mode).toUpperCase()}`)
            setRelayLog((prev) => [...prev.slice(-5), `[relay] Authenticated as ${msg.actor} -> VM ${msg.vmName} (#${msg.vmid})`])
            onToast('Connected to tenant-isolated WebSocket relay')
          } else if (msg.type === 'ack') {
            setRelayLog((prev) => [...prev.slice(-5), `[relay ${msg.time}] ack: ${msg.echo}`])
          } else if (msg.type === 'error') {
            setRelayState('error')
            setVncInfo(`Relay error: ${msg.message}`)
          }
        } catch {
          setRelayLog((prev) => [...prev.slice(-5), `[binary frame received]`])
        }
      }
      ws.onerror = () => {
        setRelayState('error')
        setVncInfo('WebSocket relay connection failed or rejected by tenant policy.')
      }
      ws.onclose = () => {
        setRelayState((prev) => (prev === 'error' ? 'error' : 'disconnected'))
        if (wsRef.current === ws) wsRef.current = null
      }
    } catch (e) {
      setRelayState('error')
      onToast(e instanceof Error ? e.message : 'Failed to issue ticket', 'error')
    }
  }

  const handleFullscreen = () => {
    if (!consoleWrapRef.current) return
    if (document.fullscreenElement) {
      document.exitFullscreen().catch(() => {})
    } else {
      consoleWrapRef.current.requestFullscreen().catch(() => {})
    }
  }

  const handleConsoleCmd = (e: React.FormEvent) => {
    e.preventDefault()
    const cmd = termCmd.trim()
    setTermCmd('')
    if (!cmd) return
    const prefix = `${vm.cloudInitUser}@${vm.name}:~$ ${cmd}`
    let out: string[] = []
    switch (cmd.toLowerCase()) {
      case 'help':
        out = ['Commands: uname -a, uptime, free -m, df -h, ip a, ps aux, systemctl status, whoami, clear']
        break
      case 'uname -a':
        out = [`Linux ${vm.name} 6.14.8-2-pve #1 SMP PREEMPT_DYNAMIC x86_64 GNU/Linux`]
        break
      case 'uptime':
        out = [` ${new Date().toTimeString().slice(0, 8)} up ${formatUptime(vm.uptimeSec)}, 1 user, load average: 0.41, 0.36, 0.29`]
        break
      case 'free -m': {
        const tot = vm.memoryGiB * 1024
        const used = Math.round((tot * vm.memUsagePct) / 100)
        out = [
          '               total        used        free      available',
          `Mem:           ${String(tot).padStart(5)}       ${String(used).padStart(5)}       ${String(tot - used).padStart(5)}          ${String(tot - used).padStart(5)}`,
        ]
        break
      }
      case 'df -h':
        out = [
          'Filesystem      Size  Used Avail Use% Mounted on',
          `/dev/sda1       ${vm.disks[0]?.sizeGiB || 100}G   ${Math.round((vm.disks[0]?.sizeGiB || 100) * 0.28)}G   ${Math.round((vm.disks[0]?.sizeGiB || 100) * 0.72)}G  28% /`,
        ]
        break
      case 'ip a':
        out = [
          `1: lo: <LOOPBACK,UP> inet 127.0.0.1/8`,
          `2: eth0: <BROADCAST,MULTICAST,UP> link/ether ${vm.networks[0]?.mac || 'BC:24:11:00:00:01'}`,
          `   inet ${vm.ipAddress}/24 brd ${vm.ipAddress.split('.').slice(0, 3).join('.')}.255 scope global eth0`,
        ]
        break
      case 'ps aux':
        out = [
          'USER       PID %CPU %MEM COMMAND',
          'root         1  0.0  0.1 /sbin/init',
          'root       412  0.2  0.2 /usr/bin/qemu-ga',
          'root       688  0.1  0.4 /usr/sbin/sshd -D',
          `root       920  ${vm.cpuUsagePct.toFixed(1).padStart(4)} ${(vm.memUsagePct * 0.4).toFixed(1).padStart(4)} /usr/local/bin/app-server`,
        ]
        break
      case 'systemctl status':
        out = [`● ${vm.name} — State: ${vm.status} · qemu-guest-agent: ${vm.qemuAgent ? 'active (running)' : 'inactive'}`]
        break
      case 'whoami':
        out = [vm.cloudInitUser || 'ubuntu']
        break
      case 'clear':
        setTermLines([])
        return
      default:
        out = [`bash: ${cmd}: simulated console — type "help"`]
    }
    setTermLines((prev) => [...prev, prefix, ...out, ''])
  }

  const vmTasks = tasks.filter((t) => t.vmId === vm.id)
  const isoOptions = images.filter((i) => i.format === 'iso')

  const renderScreenSurface = (compact = false) => {
    const isRunning = vm.status === 'running'
    const isPaused = vm.status === 'suspended'
    return (
      <div
        className={`vm-screen ${compact ? 'vm-screen-compact' : ''}`}
        onClick={compact ? () => setTab('console') : undefined}
        style={compact ? { cursor: 'pointer' } : undefined}
      >
        <div className="vm-screen-chrome">
          <span>
            {vm.name} (VMID {vm.vmid}) · {vm.node} · 1280×800 noVNC
          </span>
          <span style={{ color: isRunning ? '#4ade80' : isPaused ? '#fbbf24' : '#64748b' }}>
            ● {isRunning ? 'SIGNAL LIVE' : isPaused ? 'PAUSED' : 'NO SIGNAL'}
          </span>
        </div>

        <div className="vm-screen-body">
          {screenFlash ? (
            <div className="vm-screen-overlay">{screenFlash}</div>
          ) : !isRunning ? (
            <div className="vm-screen-off">
              <Power size={compact ? 22 : 34} />
              <div className="mono" style={{ marginTop: 8, fontSize: compact ? 10 : 12 }}>
                {isPaused ? 'GUEST SUSPENDED — RESUME TO RESTORE FRAMEBUFFER' : 'POWERED OFF — START INSTANCE TO BOOT'}
              </div>
            </div>
          ) : (
            <div className="vm-tty">
              <div>{vm.os} · {vm.name} tty1</div>
              <div style={{ color: '#64748b' }}>[  OK  ] Started QEMU Guest Agent (qemu-ga).</div>
              <div style={{ color: '#64748b' }}>[  OK  ] Reached target Multi-User System.</div>
              <div style={{ color: '#64748b' }}>[  OK  ] Cloud-Init v24.3 finished in 2.41s.</div>
              <div style={{ marginTop: compact ? 6 : 12, color: '#93c5fd' }}>
                IPv4: {vm.ipAddress} {vm.publicIp ? `· Public: ${vm.publicIp}` : ''}
              </div>
              {!compact && (
                <>
                  <div style={{ marginTop: 8, display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10, maxWidth: 460 }}>
                    <div>
                      <div style={{ fontSize: 10, color: '#64748b', marginBottom: 3 }}>CPU {vm.cpuUsagePct.toFixed(1)}% ({vm.vcpu} vCPU)</div>
                      <div className="quota-bar"><div className="quota-fill" style={{ width: `${vm.cpuUsagePct}%` }} /></div>
                    </div>
                    <div>
                      <div style={{ fontSize: 10, color: '#64748b', marginBottom: 3 }}>RAM {vm.memUsagePct.toFixed(1)}% ({vm.memoryGiB} GiB)</div>
                      <div className="quota-bar"><div className="quota-fill ice" style={{ width: `${vm.memUsagePct}%` }} /></div>
                    </div>
                  </div>
                  <div style={{ marginTop: 14, color: '#e2e8f0' }}>
                    {vm.name} login: <span className="vm-cursor">_</span>
                  </div>
                  <div style={{ marginTop: 18, fontSize: 10.5, color: '#64748b' }}>
                    {isLive
                      ? 'Click "Connect Console Relay" above to open the live Proxmox VE noVNC framebuffer over the 5-gate tenant-isolated WebSocket relay.'
                      : 'Preview framebuffer rendered in simulation mode. Click "Connect Console Relay" above to connect through the tenant-isolated WebSocket relay (bridges directly to Proxmox VE noVNC when PROXMOX_MODE=live).'}
                  </div>
                </>
              )}
              {compact && (
                <div style={{ marginTop: 6, fontSize: 10, color: '#94a3b8' }}>
                  Click screen to open full interactive console →
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    )
  }

  return (
    <div>
      {/* Header & PVE Lifecycle Action Bar */}
      <div className="page-header">
        <div>
          <button className="btn btn-ghost btn-sm" style={{ marginBottom: 8, marginLeft: -8 }} onClick={onBack}>
            <ArrowLeft size={13} /> Back to Virtual Machines
          </button>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
            <h1 className="page-title" style={{ margin: 0 }}>{vm.name}</h1>
            <StatusBadge status={vm.status} />
            <span className="tag">VMID {vm.vmid}</span>
            <span className="tag">{vm.node}</span>
          </div>
          <p className="page-desc" style={{ marginTop: 4 }}>
            {vm.os} · {vm.vcpu} vCPU / {vm.memoryGiB} GiB RAM · {vm.ipAddress}
            {vm.publicIp ? ` · Public ${vm.publicIp}` : ''}
          </p>
        </div>

        <div className="page-actions">
          <button className="btn btn-sm" onClick={() => setTab('console')}>
            <Monitor size={12} /> Console
          </button>
          {vm.status !== 'running' ? (
            <button className="btn btn-primary btn-sm" disabled={!canWrite} onClick={() => triggerPower(vm.status === 'suspended' ? 'resume' : 'start')}>
              <Play size={12} /> {vm.status === 'suspended' ? 'Resume' : 'Start'}
            </button>
          ) : (
            <>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => triggerPower('shutdown')}>
                <Power size={12} /> Shutdown
              </button>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => triggerPower('reboot')}>
                <RotateCw size={12} /> Reboot
              </button>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => triggerPower('suspend')}>
                <Pause size={12} /> Pause
              </button>
              <button className="btn btn-sm btn-danger" disabled={!canWrite} onClick={() => triggerPower('stop')}>
                <Square size={12} /> Stop
              </button>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => triggerPower('reset')} title="Hard Reset">
                <RotateCcw size={12} /> Reset
              </button>
            </>
          )}
          <button className="btn btn-sm" disabled={!canWrite} onClick={() => setCloneOpen(true)}>
            <Copy size={12} /> Clone
          </button>
          <button className="btn btn-sm" disabled={!canWrite} onClick={() => setMigrateOpen(true)}>
            <ArrowRightLeft size={12} /> Migrate
          </button>
          {canAdmin && (
            <button
              className="btn btn-sm btn-danger"
              onClick={async () => {
                if (!window.confirm(`Permanently delete ${vm.name} (#${vm.vmid})?`)) return
                try {
                  await api.deleteVM(vm.id, vm.tenantId)
                  onDeleted()
                } catch (e) {
                  onToast(e instanceof Error ? e.message : 'Delete failed', 'error')
                }
              }}
            >
              <Trash2 size={12} /> Delete
            </button>
          )}
        </div>
      </div>

      {/* PVE-Style Horizontal Tabs */}
      <div className="tabs">
        {[
          { id: 'summary', label: 'Summary' },
          { id: 'console', label: 'Console / Screen' },
          { id: 'hardware', label: 'Hardware' },
          { id: 'cloudinit', label: 'Cloud-Init' },
          { id: 'snapshots', label: `Snapshots (${vm.snapshots?.length || 0})` },
          { id: 'backups', label: `Backups (${vm.backups?.length || 0})` },
          { id: 'network', label: 'Network & Firewall' },
          { id: 'metrics', label: 'Metrics' },
          { id: 'tasks', label: `Task History (${vmTasks.length})` },
        ].map((t) => (
          <button key={t.id} className={`tab-btn ${tab === t.id ? 'active' : ''}`} onClick={() => setTab(t.id as VMTab)}>
            {t.label}
          </button>
        ))}
      </div>

      {tab === 'summary' && (
        <div className="grid-main-side">
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div className="kpi-grid" style={{ gridTemplateColumns: 'repeat(4, 1fr)', marginBottom: 0 }}>
              <div className="kpi-card">
                <span className="eyebrow">CPU</span>
                <div className="kpi-value" style={{ fontSize: 20 }}>{vm.status === 'running' ? `${vm.cpuUsagePct.toFixed(1)}%` : '0.0%'}</div>
                <div className="kpi-sub">{vm.vcpu} vCPU</div>
              </div>
              <div className="kpi-card">
                <span className="eyebrow">MEMORY</span>
                <div className="kpi-value" style={{ fontSize: 20 }}>{vm.status === 'running' ? `${vm.memUsagePct.toFixed(1)}%` : '0.0%'}</div>
                <div className="kpi-sub">{vm.memoryGiB} GiB</div>
              </div>
              <div className="kpi-card">
                <span className="eyebrow">DISK IOPS</span>
                <div className="kpi-value" style={{ fontSize: 20 }}>{vm.diskReadIops + vm.diskWriteIops}</div>
                <div className="kpi-sub">R {vm.diskReadIops} / W {vm.diskWriteIops}</div>
              </div>
              <div className="kpi-card">
                <span className="eyebrow">UPTIME</span>
                <div className="kpi-value" style={{ fontSize: 20 }}>{formatUptime(vm.uptimeSec)}</div>
                <div className="kpi-sub">Agent: {vm.qemuAgent ? 'OK' : 'OFF'}</div>
              </div>
            </div>

            <div className="panel">
              <div className="panel-header">
                <h3 className="panel-title">Metadata &amp; Notes</h3>
              </div>
              <div className="panel-body">
                <div className="grid-2" style={{ gap: 18 }}>
                  <div>
                    <div className="kv-row"><span className="kv-key">VMID</span><span className="kv-val">{vm.vmid}</span></div>
                    <div className="kv-row"><span className="kv-key">Host Node</span><span className="kv-val">{vm.node}</span></div>
                    <div className="kv-row"><span className="kv-key">Boot Order</span><span className="kv-val">{vm.bootOrder || 'scsi0;ide2;net0'}</span></div>
                    <div className="kv-row"><span className="kv-key">Mounted ISO</span><span className="kv-val">{vm.mountedIso || 'none'}</span></div>
                  </div>
                  <div>
                    <div className="kv-row"><span className="kv-key">HA State</span><span className="kv-val">{vm.haState.toUpperCase()}</span></div>
                    <div className="kv-row"><span className="kv-key">Private IP</span><span className="kv-val">{vm.ipAddress}</span></div>
                    <div className="kv-row"><span className="kv-key">Firewall Group</span><span className="kv-val">{vm.firewallGroupId}</span></div>
                    <div className="kv-row"><span className="kv-key">Created</span><span className="kv-val">{formatRelativeTime(vm.createdAt)}</span></div>
                  </div>
                </div>
                <div style={{ marginTop: 12, color: 'var(--text-secondary)', fontSize: 12 }}>
                  <strong className="eyebrow" style={{ marginRight: 8 }}>NOTES:</strong>
                  {vm.notes || 'No notes recorded.'}
                </div>
              </div>
            </div>
          </div>

          {/* Live Screen Thumbnail Preview just like Proxmox/vSphere */}
          <div className="panel">
            <div className="panel-header">
              <h3 className="panel-title"><Monitor size={13} style={{ marginRight: 6, verticalAlign: -2 }} />VM Screen Preview</h3>
              <button className="btn btn-sm" onClick={() => setTab('console')}>Open Console</button>
            </div>
            <div className="panel-body">
              {renderScreenSurface(true)}
            </div>
          </div>
        </div>
      )}

      {tab === 'console' && (
        <div ref={consoleWrapRef} style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <div className="panel" style={{ padding: '10px 14px', display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
            <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <button className={`btn btn-sm ${consoleMode === 'novnc' ? 'btn-primary' : ''}`} onClick={() => setConsoleMode('novnc')}>
                <Monitor size={12} /> noVNC Screen
              </button>
              <button className={`btn btn-sm ${consoleMode === 'serial' ? 'btn-primary' : ''}`} onClick={() => setConsoleMode('serial')}>
                <Terminal size={12} /> Serial Terminal
              </button>
              <span className="topbar-sep" />
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => sendKey('ctrl-alt-delete')}>
                <Keyboard size={12} /> Ctrl+Alt+Del
              </button>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => sendKey('ctrl-c')}>Ctrl+C</button>
              <button className="btn btn-sm" disabled={!canWrite} onClick={() => sendKey('esc')}>Esc</button>
            </div>

            <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <span
                className="tag"
                style={{
                  color:
                    relayState === 'connected'
                      ? 'var(--status-nominal-fg)'
                      : relayState === 'error'
                        ? 'var(--status-abort-fg)'
                        : 'var(--text-muted)',
                }}
              >
                {relayState === 'connected'
                  ? '● RELAY LIVE'
                  : relayState === 'connecting'
                    ? '● CONNECTING'
                    : relayState === 'error'
                      ? '● RELAY ERROR'
                      : '○ RELAY IDLE'}
              </span>
              <button id="btn-connect-relay" className="btn btn-sm" onClick={requestVNC}>
                <RefreshCw size={12} /> {relayState === 'connected' ? 'Reconnect Relay' : 'Connect Console Relay'}
              </button>
              <button className="btn btn-sm" onClick={handleFullscreen}>
                <Maximize2 size={12} /> Fullscreen
              </button>
            </div>
          </div>

          {vncInfo && (
            <div
              className="sso-info-card"
              style={{
                marginTop: 0,
                borderColor:
                  relayState === 'connected'
                    ? 'rgba(34,197,94,0.45)'
                    : relayState === 'error'
                      ? 'rgba(239,68,68,0.45)'
                      : 'rgba(56,189,248,0.4)',
                color:
                  relayState === 'connected'
                    ? 'var(--status-nominal-fg)'
                    : relayState === 'error'
                      ? 'var(--status-abort-fg)'
                      : 'var(--accent-ice)',
              }}
            >
              <div>{vncInfo}</div>
              {relayLog.length > 0 && (
                <div style={{ marginTop: 6, fontSize: 10.5, color: 'var(--text-secondary)' }}>
                  {relayLog.map((line, idx) => (
                    <div key={idx}>{line}</div>
                  ))}
                </div>
              )}
            </div>
          )}

          {consoleMode === 'novnc' ? (
            isLive && liveWsUrl ? (
              <NoVNCViewer
                ref={novncRef}
                wsUrl={liveWsUrl}
                viewOnly={!canWrite}
                onStateChange={(st, detail) => {
                  setRelayState(st)
                  if (st === 'connected') {
                    setVncInfo(`LIVE noVNC CONNECTED · ${vm.node} / VMID ${vm.vmid} (server-side VNCAuth, zero credentials exposed)`)
                  } else if (detail) {
                    setVncInfo(detail)
                  }
                }}
              />
            ) : (
              renderScreenSurface(false)
            )
          ) : (
            <div className="terminal-wrap">
              <div className="terminal-bar">
                <span>{vm.name} (VMID {vm.vmid}) · Serial ttyS0</span>
                <span style={{ color: vm.status === 'running' ? '#4ade80' : '#94a3b8' }}>
                  ● {vm.status === 'running' ? 'CONNECTED' : 'OFFLINE'}
                </span>
              </div>
              <div className="terminal-body">
                {termLines.map((line, i) => <div key={i}>{line || '\u00A0'}</div>)}
                <div ref={termEndRef} />
              </div>
              <form className="terminal-input-row" onSubmit={handleConsoleCmd}>
                <span className="terminal-prompt">{vm.cloudInitUser}@{vm.name}:~$</span>
                <input
                  className="terminal-input"
                  value={termCmd}
                  onChange={(e) => setTermCmd(e.target.value)}
                  placeholder={vm.status === 'running' ? 'Type help, uname -a, ps aux, ip a, df -h…' : 'Start VM to interact'}
                  disabled={vm.status !== 'running'}
                  autoFocus
                />
              </form>
            </div>
          )}
        </div>
      )}

      {tab === 'hardware' && (
        <div className="grid-main-side">
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title"><HardDrive size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Attached Virtual Disks</h3></div>
            <div className="table-scroll">
              <table className="data-table">
                <thead><tr><th>Device</th><th>Storage Pool</th><th>Size</th><th>Bus</th><th>Role</th></tr></thead>
                <tbody>
                  {vm.disks.map((d) => (
                    <tr key={d.id}>
                      <td className="mono" style={{ color: 'var(--text-heading)' }}>{d.name}</td>
                      <td className="mono">{d.storage}</td>
                      <td className="mono">{d.sizeGiB} GiB</td>
                      <td className="mono">{d.interface.toUpperCase()}</td>
                      <td><span className="tag">{d.boot ? 'BOOT' : 'DATA'}</span></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>

          <form
            className="panel"
            onSubmit={async (e) => {
              e.preventDefault()
              await runAction(async () => {
                await api.updateHardware(vm.id, { vcpu, sockets, cpuType, memoryGiB: memGiB, bootOrder, mountedIso, addDiskGiB, notes }, vm.tenantId)
                setAddDiskGiB(0)
              }, 'Hardware configuration updated')
            }}
          >
            <div className="panel-header"><h3 className="panel-title"><Cpu size={13} style={{ marginRight: 6, verticalAlign: -2 }} />CPU, Memory, ISO &amp; Disk</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="grid-2">
                <div className="field"><label>Total vCPU</label><select className="select" value={vcpu} onChange={(e) => setVcpu(Number(e.target.value))} disabled={!canWrite}>{[1, 2, 4, 8, 12, 16, 24, 32].map((n) => <option key={n} value={n}>{n} vCPU</option>)}</select></div>
                <div className="field"><label>Sockets</label><select className="select" value={sockets} onChange={(e) => setSockets(Number(e.target.value))} disabled={!canWrite}>{[1, 2, 4].map((n) => <option key={n} value={n}>{n}</option>)}</select></div>
                <div className="field"><label>Memory (GiB)</label><select className="select" value={memGiB} onChange={(e) => setMemGiB(Number(e.target.value))} disabled={!canWrite}>{[2, 4, 8, 16, 32, 64, 128].map((n) => <option key={n} value={n}>{n} GiB</option>)}</select></div>
                <div className="field"><label>CPU Type</label><select className="select" value={cpuType} onChange={(e) => setCpuType(e.target.value)} disabled={!canWrite}><option value="host">host</option><option value="x86-64-v2-AES">x86-64-v2-AES</option><option value="kvm64">kvm64</option></select></div>
              </div>
              <div className="field"><label>Boot Order</label><input className="input mono" value={bootOrder} onChange={(e) => setBootOrder(e.target.value)} disabled={!canWrite} /></div>
              <div className="field">
                <label>CD/DVD Mounted ISO</label>
                <select className="select" value={mountedIso} onChange={(e) => setMountedIso(e.target.value)} disabled={!canWrite}>
                  <option value="none">None (Ejected)</option>
                  {isoOptions.map((iso) => <option key={iso.id} value={iso.name}>{iso.name}</option>)}
                </select>
              </div>
              <div className="field"><label>Add Extra Disk (GiB, 0 = skip)</label><input type="number" min={0} max={2000} className="input mono" value={addDiskGiB} onChange={(e) => setAddDiskGiB(Number(e.target.value))} disabled={!canWrite} /></div>
              <div className="field"><label>Notes</label><textarea className="textarea" value={notes} onChange={(e) => setNotes(e.target.value)} disabled={!canWrite} /></div>
              <button className="btn btn-primary" type="submit" disabled={!canWrite}>Apply Hardware Changes</button>
            </div>
          </form>
        </div>
      )}

      {tab === 'cloudinit' && (
        <form
          className="panel"
          style={{ maxWidth: 740 }}
          onSubmit={async (e) => {
            e.preventDefault()
            await runAction(async () => {
              await api.updateCloudInit(vm.id, { cloudInitUser: ciUser, cloudInitYaml: ciYaml }, vm.tenantId)
            }, 'Regenerated Cloud-Init image')
          }}
        >
          <div className="panel-header"><h3 className="panel-title">Cloud-Init Drive Configuration</h3></div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div className="field"><label>Default User</label><input className="input mono" value={ciUser} onChange={(e) => setCiUser(e.target.value)} disabled={!canWrite} /></div>
            <div className="field"><label>User-Data YAML</label><textarea className="textarea" style={{ minHeight: 180 }} value={ciYaml} onChange={(e) => setCiYaml(e.target.value)} disabled={!canWrite} /></div>
            <button className="btn btn-primary" type="submit" disabled={!canWrite} style={{ alignSelf: 'flex-start' }}>Regenerate Cloud-Init Image</button>
          </div>
        </form>
      )}

      {tab === 'snapshots' && (
        <div className="grid-main-side">
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title">VM Snapshot Chain</h3></div>
            <div className="table-scroll">
              <table className="data-table">
                <thead><tr><th>Name</th><th>RAM</th><th>Size</th><th>Created</th><th style={{ textAlign: 'right' }}>Actions</th></tr></thead>
                <tbody>
                  {(!vm.snapshots || vm.snapshots.length === 0) ? (
                    <tr><td colSpan={5} style={{ textAlign: 'center', padding: 28, color: 'var(--text-muted)' }}>No snapshots yet.</td></tr>
                  ) : vm.snapshots.map((s) => (
                    <tr key={s.id}>
                      <td><div className="mono" style={{ color: 'var(--text-heading)' }}>{s.name}</div><div style={{ fontSize: 11, color: 'var(--text-muted)' }}>{s.description}</div></td>
                      <td><span className="tag">{s.includeRam ? 'RAM+DISK' : 'DISK'}</span></td>
                      <td className="mono">{s.sizeGiB} GiB</td>
                      <td className="mono">{formatRelativeTime(s.createdAt)}</td>
                      <td style={{ textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: 5 }}>
                          <button className="btn btn-sm" disabled={!canWrite} onClick={() => runAction(() => api.rollbackSnapshot(vm.id, s.id, vm.tenantId).then(() => {}), `Rolled back to ${s.name}`)}>Rollback</button>
                          <button className="btn btn-sm btn-danger" disabled={!canWrite} onClick={() => runAction(() => api.deleteSnapshot(vm.id, s.id, vm.tenantId).then(() => {}), `Deleted snapshot ${s.name}`)}><Trash2 size={12} /></button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>

          <form
            className="panel"
            onSubmit={async (e) => {
              e.preventDefault()
              if (!snapName.trim()) return
              await runAction(async () => {
                await api.createSnapshot(vm.id, { name: snapName.trim(), description: snapDesc.trim(), includeRam: snapRam }, vm.tenantId)
                setSnapName(''); setSnapDesc(''); setSnapRam(false)
              }, 'Snapshot created')
            }}
          >
            <div className="panel-header"><h3 className="panel-title"><Camera size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Take Snapshot</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="field"><label>Snapshot Name</label><input className="input" placeholder="pre-upgrade-v2" value={snapName} onChange={(e) => setSnapName(e.target.value)} disabled={!canWrite} required /></div>
              <div className="field"><label>Description</label><input className="input" placeholder="Safe rollback point" value={snapDesc} onChange={(e) => setSnapDesc(e.target.value)} disabled={!canWrite} /></div>
              <label style={{ display: 'flex', gap: 8, alignItems: 'center', fontSize: 12, color: 'var(--text-secondary)' }}>
                <input type="checkbox" checked={snapRam} onChange={(e) => setSnapRam(e.target.checked)} disabled={!canWrite} />
                Include RAM state (vmstate=1)
              </label>
              <button className="btn btn-primary" type="submit" disabled={!canWrite}><Plus size={13} /> Take Snapshot</button>
            </div>
          </form>
        </div>
      )}

      {tab === 'backups' && (
        <div className="grid-main-side">
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title">Proxmox Backup Archives (vzdump / PBS)</h3></div>
            <div className="table-scroll">
              <table className="data-table">
                <thead><tr><th>Archive</th><th>Storage</th><th>Mode</th><th>Size</th><th style={{ textAlign: 'right' }}>Actions</th></tr></thead>
                <tbody>
                  {(!vm.backups || vm.backups.length === 0) ? (
                    <tr><td colSpan={5} style={{ textAlign: 'center', padding: 28, color: 'var(--text-muted)' }}>No backups found.</td></tr>
                  ) : vm.backups.map((b) => (
                    <tr key={b.id}>
                      <td><div className="mono" style={{ color: 'var(--text-heading)', fontSize: 11 }}>{b.archive}</div><div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>{formatRelativeTime(b.createdAt)}</div></td>
                      <td className="mono">{b.storage}</td>
                      <td><span className="tag">{b.mode.toUpperCase()}</span></td>
                      <td className="mono">{b.sizeGiB} GiB</td>
                      <td style={{ textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: 5 }}>
                          <button className="btn btn-sm" disabled={!canAdmin} onClick={() => runAction(() => api.restoreBackup(vm.id, b.id, vm.tenantId).then(() => {}), 'Backup restore task completed')}>Restore</button>
                          <button className="btn btn-sm btn-danger" disabled={!canAdmin} onClick={() => runAction(() => api.deleteBackup(vm.id, b.id, vm.tenantId).then(() => {}), 'Backup deleted')}><Trash2 size={12} /></button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>

          <form
            className="panel"
            onSubmit={async (e) => {
              e.preventDefault()
              await runAction(() => api.createBackup(vm.id, { storage: bkpStorage, mode: bkpMode }, vm.tenantId).then(() => {}), 'Backup created and verified')
            }}
          >
            <div className="panel-header"><h3 className="panel-title"><Archive size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Backup Now</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="field">
                <label>Target Storage</label>
                <select className="select" value={bkpStorage} onChange={(e) => setBkpStorage(e.target.value)}>
                  {(backupPools.length > 0 ? backupPools : cluster?.storagePools || []).map((s) => (
                    <option key={s.name} value={s.name}>{s.name} ({s.type} · {s.totalGiB - s.usedGiB} GiB free)</option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>Backup Mode</label>
                <select className="select" value={bkpMode} onChange={(e) => setBkpMode(e.target.value)}>
                  <option value="snapshot">Snapshot (Zero downtime)</option>
                  <option value="suspend">Suspend</option>
                  <option value="stop">Stop (Full consistency)</option>
                </select>
              </div>
              <button className="btn btn-primary" type="submit" disabled={!canWrite}>Start Backup</button>
            </div>
          </form>
        </div>
      )}

      {tab === 'network' && (
        <div className="grid-main-side">
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title"><Network size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Network Interfaces, VLANs &amp; Firewall</h3></div>
            <div className="table-scroll">
              <table className="data-table">
                <thead><tr><th>NIC</th><th>Model / Bridge</th><th>VLAN Tag</th><th>MAC / IPv4</th><th>Rate</th><th>Link</th><th>Firewall</th><th style={{ textAlign: 'right' }}>Actions</th></tr></thead>
                <tbody>
                  {vm.networks.length === 0 ? (
                    <tr><td colSpan={8} style={{ textAlign: 'center', padding: 28, color: 'var(--text-muted)' }}>No network interfaces attached.</td></tr>
                  ) : vm.networks.map((n) => {
                    const draftVlan = vlanDrafts[n.interface] ?? (n.vlanTag || 0)
                    return (
                      <tr key={n.interface}>
                        <td className="mono" style={{ color: 'var(--text-heading)' }}>{n.interface}</td>
                        <td className="mono">{(n.model || 'virtio').toUpperCase()} · {n.bridge || n.vnet}</td>
                        <td>
                          <div style={{ display: 'inline-flex', gap: 4, alignItems: 'center' }}>
                            <input
                              type="number"
                              min={0}
                              max={4094}
                              className="input mono"
                              style={{ width: 76, padding: '3px 6px', fontSize: 11 }}
                              value={draftVlan}
                              disabled={!canWrite}
                              onChange={(e) => setVlanDrafts((prev) => ({ ...prev, [n.interface]: Math.max(0, Math.min(4094, Number(e.target.value) || 0)) }))}
                            />
                            <button
                              className="btn btn-sm"
                              disabled={!canWrite}
                              onClick={() => runAction(() => api.updateVMNetwork(vm.id, { interface: n.interface, vlanTag: draftVlan }, vm.tenantId).then(() => {}), `Set ${n.interface} VLAN to ${draftVlan || 'untagged'}`)}
                            >
                              Apply
                            </button>
                          </div>
                        </td>
                        <td className="mono">
                          <div style={{ fontSize: 11 }}>{n.mac || 'auto'}</div>
                          <div style={{ fontSize: 10, color: 'var(--text-muted)' }}>{n.ipv4 || '—'}</div>
                        </td>
                        <td className="mono">{n.rateLimit}</td>
                        <td>
                          <button className="btn btn-sm" disabled={!canWrite} onClick={() => runAction(() => api.updateVMNetwork(vm.id, { interface: n.interface, linkUp: !(n.linkUp !== false) }, vm.tenantId).then(() => {}), `Updated ${n.interface} link state`)}>
                            {n.linkUp !== false ? 'UP' : 'DOWN'}
                          </button>
                        </td>
                        <td>
                          <button className="btn btn-sm" disabled={!canWrite} onClick={() => runAction(() => api.updateVMNetwork(vm.id, { interface: n.interface, firewall: !n.firewall }, vm.tenantId).then(() => {}), `Updated ${n.interface} firewall`)}>
                            {n.firewall ? 'ON' : 'OFF'}
                          </button>
                        </td>
                        <td style={{ textAlign: 'right' }}>
                          <button
                            className="btn btn-sm btn-danger"
                            disabled={!canWrite}
                            title={`Remove ${n.interface}`}
                            onClick={() => {
                              if (!window.confirm(`Remove interface ${n.interface} from ${vm.name}?`)) return
                              runAction(() => api.deleteVMNIC(vm.id, n.interface, vm.tenantId).then(() => {}), `Removed ${n.interface}`)
                            }}
                          >
                            <Trash2 size={12} />
                          </button>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </div>

          <form
            className="panel"
            onSubmit={async (e) => {
              e.preventDefault()
              await runAction(async () => {
                await api.addVMNIC(
                  vm.id,
                  { bridge: newNicBridge, vlanTag: newNicVlan, model: newNicModel, rateLimit: newNicRate, firewall: newNicFw },
                  vm.tenantId
                )
                setNewNicVlan(0)
              }, 'Added network interface')
            }}
          >
            <div className="panel-header"><h3 className="panel-title"><Plus size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Add Network Interface (NIC)</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="field">
                <label>Bridge</label>
                <input className="input mono" value={newNicBridge} onChange={(e) => setNewNicBridge(e.target.value)} placeholder="vmbr0" disabled={!canWrite} required />
              </div>
              <div className="grid-2">
                <div className="field">
                  <label>VLAN Tag (0 = native)</label>
                  <input type="number" min={0} max={4094} className="input mono" value={newNicVlan} onChange={(e) => setNewNicVlan(Math.max(0, Math.min(4094, Number(e.target.value) || 0)))} disabled={!canWrite} />
                </div>
                <div className="field">
                  <label>Model</label>
                  <select className="select" value={newNicModel} onChange={(e) => setNewNicModel(e.target.value)} disabled={!canWrite}>
                    <option value="virtio">virtio (paravirt)</option>
                    <option value="e1000">e1000 (Intel)</option>
                    <option value="rtl8139">rtl8139</option>
                    <option value="vmxnet3">vmxnet3</option>
                  </select>
                </div>
              </div>
              <div className="field">
                <label>Rate Limit (MB/s or unlimited)</label>
                <input className="input mono" value={newNicRate} onChange={(e) => setNewNicRate(e.target.value)} placeholder="unlimited" disabled={!canWrite} />
              </div>
              <label style={{ display: 'flex', gap: 8, alignItems: 'center', fontSize: 12, color: 'var(--text-secondary)' }}>
                <input type="checkbox" checked={newNicFw} onChange={(e) => setNewNicFw(e.target.checked)} disabled={!canWrite} />
                Enable Proxmox Firewall on NIC
              </label>
              <button className="btn btn-primary" type="submit" disabled={!canWrite}><Plus size={13} /> Attach NIC</button>
            </div>
          </form>
        </div>
      )}

      {tab === 'metrics' && (
        <div className="grid-2">
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title"><Activity size={13} style={{ marginRight: 6, verticalAlign: -2 }} />CPU &amp; Memory (%)</h3></div>
            <div className="panel-body" style={{ height: 260 }}>
              <ResponsiveContainer width="100%" height="100%">
                <AreaChart data={vm.rrdSeries}>
                  <CartesianGrid stroke="var(--chart-grid)" vertical={false} />
                  <XAxis dataKey="time" stroke="var(--chart-axis)" fontSize={10} tickLine={false} minTickGap={20} />
                  <YAxis stroke="var(--chart-axis)" fontSize={10} tickLine={false} unit="%" domain={[0, 100]} />
                  <Tooltip contentStyle={{ background: 'var(--chart-tooltip-bg)', border: '1px solid var(--chart-tooltip-border)', color: 'var(--text-primary)', fontSize: 11 }} />
                  <Area type="monotone" dataKey="cpu" name="CPU %" stroke="var(--chart-primary)" fill="rgba(148,163,184,0.16)" />
                  <Area type="monotone" dataKey="memory" name="RAM %" stroke="var(--accent-telemetry)" fill="rgba(56,189,248,0.12)" />
                </AreaChart>
              </ResponsiveContainer>
            </div>
          </div>
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title"><Network size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Network Throughput (Mbps)</h3></div>
            <div className="panel-body" style={{ height: 260 }}>
              <ResponsiveContainer width="100%" height="100%">
                <AreaChart data={vm.rrdSeries}>
                  <CartesianGrid stroke="var(--chart-grid)" vertical={false} />
                  <XAxis dataKey="time" stroke="var(--chart-axis)" fontSize={10} tickLine={false} minTickGap={20} />
                  <YAxis stroke="var(--chart-axis)" fontSize={10} tickLine={false} />
                  <Tooltip contentStyle={{ background: 'var(--chart-tooltip-bg)', border: '1px solid var(--chart-tooltip-border)', color: 'var(--text-primary)', fontSize: 11 }} />
                  <Area type="monotone" dataKey="netRxMbps" name="Rx Mbps" stroke="var(--status-nominal)" fill="rgba(34,197,94,0.12)" />
                  <Area type="monotone" dataKey="netTxMbps" name="Tx Mbps" stroke="var(--accent-ice)" fill="rgba(147,197,253,0.14)" />
                </AreaChart>
              </ResponsiveContainer>
            </div>
          </div>
        </div>
      )}

      {tab === 'tasks' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div className="panel">
            <div className="panel-header"><h3 className="panel-title">Proxmox Task History (UPID)</h3></div>
            <div className="table-scroll">
              <table className="data-table">
                <thead><tr><th>Action</th><th>UPID</th><th>Actor</th><th>Status</th><th>Time</th><th style={{ textAlign: 'right' }}>Log</th></tr></thead>
                <tbody>
                  {vmTasks.length === 0 ? (
                    <tr><td colSpan={6} style={{ textAlign: 'center', padding: 28, color: 'var(--text-muted)' }}>No tasks recorded for this VM.</td></tr>
                  ) : vmTasks.map((t) => (
                    <tr key={t.id}>
                      <td className="mono" style={{ color: 'var(--text-heading)' }}>{t.action}</td>
                      <td className="mono" style={{ fontSize: 10 }}>{t.upid}</td>
                      <td className="mono">{t.actorEmail}</td>
                      <td><StatusBadge status={t.status} /></td>
                      <td className="mono">{formatRelativeTime(t.startedAt)}</td>
                      <td style={{ textAlign: 'right' }}>
                        <button
                          className="btn btn-sm"
                          onClick={async () => {
                            try {
                              const res = await api.taskLog(t.node, t.upid)
                              setTaskLogView({ upid: t.upid, lines: res.lines || [] })
                            } catch (e) {
                              onToast(e instanceof Error ? e.message : 'Failed to load task log', 'error')
                            }
                          }}
                        >
                          View Log
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
          {taskLogView && (
            <div className="panel">
              <div className="panel-header">
                <h3 className="panel-title mono" style={{ fontSize: 11 }}>{taskLogView.upid}</h3>
                <button className="btn btn-sm" onClick={() => setTaskLogView(null)}>Close</button>
              </div>
              <div className="panel-body">
                <pre className="code-block" style={{ maxHeight: 260, overflow: 'auto', margin: 0 }}>
                  {taskLogView.lines.length > 0 ? taskLogView.lines.join('\n') : '(No log lines available)'}
                </pre>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Clone Modal */}
      {cloneOpen && (
        <div className="overlay-backdrop overlay-center" onClick={() => setCloneOpen(false)}>
          <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={async (e) => {
            e.preventDefault()
            try {
              const cloned = await api.cloneVM(vm.id, cloneName, vm.tenantId)
              setCloneOpen(false)
              await onRefresh()
              onToast(`Cloned to ${cloned.name} (#${cloned.vmid})`)
              onOpenVM(cloned.id)
            } catch (err) {
              onToast(err instanceof Error ? err.message : 'Clone failed', 'error')
            }
          }}>
            <div className="panel-header"><h3 className="panel-title">Clone Virtual Machine</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="field"><label>New Instance Name</label><input className="input mono" value={cloneName} onChange={(e) => setCloneName(e.target.value)} required /></div>
              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                <button type="button" className="btn" onClick={() => setCloneOpen(false)}>Cancel</button>
                <button type="submit" className="btn btn-primary">Create Clone</button>
              </div>
            </div>
          </form>
        </div>
      )}

      {/* Migrate Modal */}
      {migrateOpen && (
        <div className="overlay-backdrop overlay-center" onClick={() => setMigrateOpen(false)}>
          <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={async (e) => {
            e.preventDefault()
            try {
              await api.migrateVM(vm.id, migrateNode, vm.tenantId)
              setMigrateOpen(false)
              await onRefresh()
              onToast(`Migrated ${vm.name} to ${migrateNode}`)
            } catch (err) {
              onToast(err instanceof Error ? err.message : 'Migration failed', 'error')
            }
          }}>
            <div className="panel-header"><h3 className="panel-title">Live Migrate Host Node</h3></div>
            <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div className="field">
                <label>Destination Node</label>
                <select className="select" value={migrateNode} onChange={(e) => setMigrateNode(e.target.value)}>
                  {(cluster?.nodes || []).map((n) => <option key={n.name} value={n.name}>{n.name} ({n.status})</option>)}
                </select>
              </div>
              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                <button type="button" className="btn" onClick={() => setMigrateOpen(false)}>Cancel</button>
                <button type="submit" className="btn btn-primary">Start Migration</button>
              </div>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}
