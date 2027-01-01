import React from 'react'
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
  Cpu,
  HardDrive,
  MemoryStick,
  Server,
  Plus,
  ArrowUpRight,
  Network,
  Activity,
} from 'lucide-react'
import type { Cluster, RouteId, TaskRecord, Tenant, VM } from '../types'
import { formatRelativeTime, pctColor } from '../api'
import { StatusBadge } from './Icons'

interface OverviewViewProps {
  tenant: Tenant
  vms: VM[]
  clusters: Cluster[]
  tasks: TaskRecord[]
  onNavigate: (route: RouteId) => void
  onSelectVM: (vmId: string) => void
  canWrite: boolean
}

export const OverviewView: React.FC<OverviewViewProps> = ({
  tenant,
  vms,
  clusters,
  tasks,
  onNavigate,
  onSelectVM,
  canWrite,
}) => {
  const runningVMs = vms.filter((v) => v.status === 'running')
  const avgCpu = runningVMs.length
    ? (runningVMs.reduce((acc, v) => acc + v.cpuUsagePct, 0) / runningVMs.length).toFixed(1)
    : '0.0'
  const totalRx = runningVMs.reduce((acc, v) => acc + v.netRxMbps, 0).toFixed(1)
  const totalTx = runningVMs.reduce((acc, v) => acc + v.netTxMbps, 0).toFixed(1)

  const seriesLen = Math.max(0, ...runningVMs.map((v) => (v.rrdSeries || []).length))
  const fleetSeries = Array.from({ length: seriesLen }, (_, idx) => {
    const sampleTime = runningVMs.find((v) => (v.rrdSeries || [])[idx])?.rrdSeries[idx]?.time || ''
    let cpuSum = 0
    let rxSum = 0
    let count = 0
    for (const vm of runningVMs) {
      const p = (vm.rrdSeries || [])[idx]
      if (!p) continue
      cpuSum += p.cpu
      rxSum += p.netRxMbps
      count++
    }
    return {
      time: sampleTime,
      cpu: count ? Number((cpuSum / count).toFixed(1)) : 0,
      netRx: Number(rxSum.toFixed(1)),
    }
  })

  const vcpuPct = Math.min(100, Math.round((tenant.usage.vcpu / Math.max(1, tenant.quota.vcpu)) * 100))
  const memPct = Math.min(100, Math.round((tenant.usage.memoryGiB / Math.max(1, tenant.quota.memoryGiB)) * 100))
  const diskPct = Math.min(100, Math.round((tenant.usage.storageGiB / Math.max(1, tenant.quota.storageGiB)) * 100))
  const vmPct = Math.min(100, Math.round((tenant.usage.vms / Math.max(1, tenant.quota.vms)) * 100))

  return (
    <div>
      <div className="hero-banner page-header">
        <div className="hero-banner-content">
          <div className="eyebrow">
            PROJECT DASHBOARD · POOL {tenant.proxmoxPool} · REGION {tenant.region}
          </div>
          <h1 className="page-title">{tenant.name}</h1>
          <p className="page-desc">{tenant.description}</p>
        </div>
        <div className="page-actions hero-banner-content">
          <button className="btn" onClick={() => onNavigate('instances')}>
            View Virtual Machines
            <ArrowUpRight size={13} />
          </button>
          <button
            className="btn btn-primary"
            disabled={!canWrite}
            onClick={() => onNavigate('launch')}
          >
            <Plus size={14} />
            Create Instance
          </button>
        </div>
      </div>

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-top">
            <span className="eyebrow">RUNNING INSTANCES</span>
            <Server size={14} />
          </div>
          <div className="kpi-value">
            {runningVMs.length}{' '}
            <span style={{ color: 'var(--text-muted)', fontSize: 15 }}>/ {vms.length}</span>
          </div>
          <div className="quota-bar">
            <div className={`quota-fill ${pctColor(vmPct)}`} style={{ width: `${vmPct}%` }} />
          </div>
          <div className="kpi-sub">
            {tenant.usage.vms} of {tenant.quota.vms} VM quota used ({vmPct}%)
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span className="eyebrow">ALLOCATED vCPU</span>
            <Cpu size={14} />
          </div>
          <div className="kpi-value">
            {tenant.usage.vcpu}{' '}
            <span style={{ color: 'var(--text-muted)', fontSize: 15 }}>/ {tenant.quota.vcpu}</span>
          </div>
          <div className="quota-bar">
            <div className={`quota-fill ${pctColor(vcpuPct)}`} style={{ width: `${vcpuPct}%` }} />
          </div>
          <div className="kpi-sub">Avg CPU utilization: {avgCpu}%</div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span className="eyebrow">ALLOCATED MEMORY</span>
            <MemoryStick size={14} />
          </div>
          <div className="kpi-value">
            {tenant.usage.memoryGiB}{' '}
            <span style={{ color: 'var(--text-muted)', fontSize: 15 }}>GiB</span>
          </div>
          <div className="quota-bar">
            <div className={`quota-fill ${pctColor(memPct)}`} style={{ width: `${memPct}%` }} />
          </div>
          <div className="kpi-sub">
            Project limit: {tenant.quota.memoryGiB} GiB ({memPct}%)
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span className="eyebrow">BLOCK STORAGE / NET</span>
            <HardDrive size={14} />
          </div>
          <div className="kpi-value">
            {(tenant.usage.storageGiB / 1000).toFixed(2)}{' '}
            <span style={{ color: 'var(--text-muted)', fontSize: 15 }}>TB</span>
          </div>
          <div className="quota-bar">
            <div className={`quota-fill ${pctColor(diskPct)}`} style={{ width: `${diskPct}%` }} />
          </div>
          <div className="kpi-sub">
            Rx {totalRx} · Tx {totalTx} Mbps
          </div>
        </div>
      </div>

      <div className="grid-main-side" style={{ marginBottom: 14 }}>
        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">
              <Activity size={13} style={{ marginRight: 7, verticalAlign: -2 }} />
              Compute &amp; Network Metrics (RRD Live)
            </h2>
            <span className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
              REFRESH 4S
            </span>
          </div>
          <div className="panel-body" style={{ height: 270 }}>
            {fleetSeries.length === 0 ? (
              <div style={{ color: 'var(--text-muted)', paddingTop: 90, textAlign: 'center' }}>
                No running instances in this project. Start or create a VM to view metrics.
              </div>
            ) : (
              <ResponsiveContainer width="100%" height="100%">
                <AreaChart data={fleetSeries} margin={{ top: 8, right: 12, left: -18, bottom: 0 }}>
                  <defs>
                    <linearGradient id="cpuGrad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="5%" stopColor="var(--chart-primary)" stopOpacity={0.2} />
                      <stop offset="95%" stopColor="var(--chart-primary)" stopOpacity={0.01} />
                    </linearGradient>
                    <linearGradient id="netGrad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="5%" stopColor="#38bdf8" stopOpacity={0.24} />
                      <stop offset="95%" stopColor="#38bdf8" stopOpacity={0.01} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid stroke="var(--chart-grid)" vertical={false} />
                  <XAxis dataKey="time" stroke="var(--chart-axis)" fontSize={10} tickLine={false} minTickGap={24} />
                  <YAxis yAxisId="cpu" stroke="var(--text-secondary)" fontSize={10} tickLine={false} domain={[0, 100]} unit="%" />
                  <YAxis yAxisId="net" orientation="right" stroke="var(--accent-telemetry)" fontSize={10} tickLine={false} />
                  <Tooltip
                    contentStyle={{
                      background: 'var(--chart-tooltip-bg)',
                      border: '1px solid var(--chart-tooltip-border)',
                      color: 'var(--text-primary)',
                      borderRadius: 2,
                      fontFamily: 'JetBrains Mono, monospace',
                      fontSize: 11,
                    }}
                  />
                  <Area yAxisId="cpu" type="monotone" dataKey="cpu" name="Avg CPU (%)" stroke="var(--chart-primary)" strokeWidth={1.6} fill="url(#cpuGrad)" />
                  <Area yAxisId="net" type="monotone" dataKey="netRx" name="Net Rx (Mbps)" stroke="var(--accent-telemetry)" strokeWidth={1.4} fill="url(#netGrad)" />
                </AreaChart>
              </ResponsiveContainer>
            )}
          </div>
        </div>

        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">Recent Operations</h2>
            <span className="eyebrow">{tasks.length} TASKS</span>
          </div>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Operation</th>
                  <th>Resource</th>
                  <th>Status</th>
                </tr>
              </thead>
              <tbody>
                {tasks.slice(0, 6).map((t) => (
                  <tr key={t.id}>
                    <td>
                      <div className="mono" style={{ color: 'var(--text-heading)', fontSize: 11 }}>{t.action}</div>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                        {formatRelativeTime(t.startedAt)}
                      </div>
                    </td>
                    <td>
                      <div style={{ color: 'var(--text-primary)', fontSize: 12 }}>{t.vmName}</div>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>{t.node}</div>
                    </td>
                    <td><StatusBadge status={t.status} /></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div className="grid-main-side">
        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">Project Virtual Machines</h2>
            <button className="btn btn-sm" onClick={() => onNavigate('instances')}>Manage All</button>
          </div>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Instance</th>
                  <th>Status</th>
                  <th>Host Node</th>
                  <th>Shape</th>
                  <th>CPU</th>
                  <th>Private IP</th>
                </tr>
              </thead>
              <tbody>
                {vms.slice(0, 6).map((vm) => (
                  <tr key={vm.id}>
                    <td>
                      <button className="row-link" onClick={() => onSelectVM(vm.id)}>{vm.name}</button>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                        VMID {vm.vmid} · {vm.flavor}
                      </div>
                    </td>
                    <td><StatusBadge status={vm.status} /></td>
                    <td className="mono">{vm.node}</td>
                    <td className="mono">{vm.vcpu}c / {vm.memoryGiB}G</td>
                    <td className="mono" style={{ color: 'var(--text-heading)' }}>
                      {vm.status === 'running' ? `${vm.cpuUsagePct.toFixed(1)}%` : '—'}
                    </td>
                    <td className="mono">{vm.ipAddress}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>

        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title">
              <Network size={13} style={{ marginRight: 7, verticalAlign: -2 }} />
              Regions &amp; Clusters
            </h2>
            <button className="btn btn-sm" onClick={() => onNavigate('clusters')}>Inspect</button>
          </div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {clusters.map((c) => (
              <div
                key={c.id}
                style={{
                  padding: '11px 12px',
                  border: '1px solid var(--border-subtle)',
                  background: 'var(--bg-input)',
                  borderRadius: 2,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="mono" style={{ color: 'var(--text-heading)', fontWeight: 500, fontSize: 12 }}>
                    {c.name}
                  </span>
                  <StatusBadge status={c.tokenAudit.overallStatus === 'pass' ? 'online' : 'warn'} label={c.quorum ? 'HEALTHY' : 'CHECK'} />
                </div>
                <div className="mono" style={{ fontSize: 10.5, color: 'var(--text-muted)', marginTop: 5 }}>
                  {c.version} · {c.nodes.length} host nodes · {c.zone}
                </div>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}
