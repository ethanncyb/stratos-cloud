import React, { useMemo, useState } from 'react'
import { Play, Square, RotateCw, Plus, Search, Monitor, Trash2 } from 'lucide-react'
import type { Cluster, Tenant, VM } from '../types'
import { formatUptime } from '../api'
import { StatusBadge } from './Icons'

interface InstancesViewProps {
  tenant: Tenant
  vms: VM[]
  clusters: Cluster[]
  canWrite: boolean
  canAdmin: boolean
  onSelectVM: (vmId: string, initialTab?: string) => void
  onPowerVM: (vmId: string, action: string) => Promise<void>
  onDeleteVM: (vmId: string) => Promise<void>
  onBulkDeleteVMs?: (vmIds: string[]) => Promise<void>
  onLaunch: () => void
}

export const InstancesView: React.FC<InstancesViewProps> = ({
  tenant,
  vms,
  clusters,
  canWrite,
  canAdmin,
  onSelectVM,
  onPowerVM,
  onDeleteVM,
  onBulkDeleteVMs,
  onLaunch,
}) => {
  const [query, setQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState('all')
  const [clusterFilter, setClusterFilter] = useState('all')
  const [selected, setSelected] = useState<string[]>([])
  const [busyId, setBusyId] = useState<string | null>(null)

  const filtered = useMemo(() => {
    return vms.filter((vm) => {
      if (statusFilter !== 'all' && vm.status !== statusFilter) return false
      if (clusterFilter !== 'all' && vm.clusterId !== clusterFilter) return false
      if (!query.trim()) return true
      const q = query.toLowerCase()
      return (
        vm.name.toLowerCase().includes(q) ||
        String(vm.vmid).includes(q) ||
        vm.ipAddress.includes(q) ||
        vm.node.toLowerCase().includes(q) ||
        (vm.tags || []).some((t) => t.toLowerCase().includes(q))
      )
    })
  }, [vms, query, statusFilter, clusterFilter])

  const toggleSelect = (id: string) => {
    setSelected((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  const toggleAll = () => {
    if (selected.length === filtered.length) setSelected([])
    else setSelected(filtered.map((v) => v.id))
  }

  const runAction = async (vmId: string, action: string) => {
    setBusyId(vmId)
    try {
      await onPowerVM(vmId, action)
    } finally {
      setBusyId(null)
    }
  }

  const runBulk = async (action: string) => {
    for (const id of selected) await runAction(id, action)
    setSelected([])
  }

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">COMPUTE · {tenant.proxmoxPool}</div>
          <h1 className="page-title">Virtual Machines</h1>
          <p className="page-desc">
            Full lifecycle management, live screen console, snapshots, and backups for instances in {tenant.name}.
          </p>
        </div>
        <div className="page-actions">
          {selected.length > 0 && canWrite && (
            <>
              <button className="btn btn-sm" onClick={() => runBulk('start')}>
                <Play size={12} /> Start ({selected.length})
              </button>
              <button className="btn btn-sm" onClick={() => runBulk('reboot')}>
                <RotateCw size={12} /> Reboot
              </button>
              <button className="btn btn-sm btn-danger" onClick={() => runBulk('stop')}>
                <Square size={12} /> Stop
              </button>
              {canAdmin && onBulkDeleteVMs && (
                <button
                  id="btn-bulk-delete"
                  className="btn btn-sm btn-danger"
                  onClick={async () => {
                    if (!window.confirm(`Permanently delete ${selected.length} selected virtual machine(s)?`)) return
                    await onBulkDeleteVMs(selected)
                    setSelected([])
                  }}
                >
                  <Trash2 size={12} /> Delete ({selected.length})
                </button>
              )}
            </>
          )}
          <button id="btn-launch-instance" className="btn btn-primary" disabled={!canWrite} onClick={onLaunch}>
            <Plus size={14} /> Create Instance
          </button>
        </div>
      </div>

      <div className="panel">
        <div className="table-toolbar">
          <div className="search-wrap">
            <Search size={14} />
            <input
              id="vm-search-input"
              className="input"
              placeholder="Filter by hostname, VMID, IP, host node, or tag…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>

          <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
            <select className="select" style={{ width: 140 }} value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
              <option value="all">All States</option>
              <option value="running">Running</option>
              <option value="stopped">Stopped</option>
              <option value="suspended">Suspended</option>
            </select>

            <select className="select" style={{ width: 160 }} value={clusterFilter} onChange={(e) => setClusterFilter(e.target.value)}>
              <option value="all">All Regions</option>
              {clusters.map((c) => (
                <option key={c.id} value={c.id}>{c.region}</option>
              ))}
            </select>

            <span className="eyebrow" style={{ marginLeft: 4 }}>
              {filtered.length} OF {vms.length}
            </span>
          </div>
        </div>

        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th style={{ width: 34 }}>
                  <input type="checkbox" checked={filtered.length > 0 && selected.length === filtered.length} onChange={toggleAll} />
                </th>
                <th>Name / VMID</th>
                <th>Status</th>
                <th>Region / Host</th>
                <th>Shape / Usage</th>
                <th>IP / Network</th>
                <th>Uptime</th>
                <th style={{ textAlign: 'right' }}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {filtered.length === 0 ? (
                <tr>
                  <td colSpan={8} style={{ textAlign: 'center', padding: 36, color: 'var(--text-muted)' }}>
                    No virtual machines match the current filter.
                  </td>
                </tr>
              ) : (
                filtered.map((vm) => (
                  <tr key={vm.id}>
                    <td>
                      <input type="checkbox" checked={selected.includes(vm.id)} onChange={() => toggleSelect(vm.id)} />
                    </td>
                    <td>
                      <button className="row-link" onClick={() => onSelectVM(vm.id)}>
                        {vm.name}
                      </button>
                      <div style={{ display: 'flex', gap: 5, alignItems: 'center', marginTop: 4, flexWrap: 'wrap' }}>
                        <span className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                          #{vm.vmid} · {vm.os}
                        </span>
                        {(vm.tags || []).slice(0, 2).map((t) => (
                          <span key={t} className="tag">{t}</span>
                        ))}
                      </div>
                    </td>
                    <td><StatusBadge status={vm.status} /></td>
                    <td>
                      <div className="mono" style={{ color: 'var(--text-primary)', fontSize: 11.5 }}>{vm.node}</div>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                        {clusters.find((c) => c.id === vm.clusterId)?.region || vm.clusterId}
                      </div>
                    </td>
                    <td>
                      <div className="mono" style={{ color: 'var(--text-heading)', fontSize: 11.5 }}>
                        {vm.vcpu} vCPU · {vm.memoryGiB} GiB
                      </div>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>
                        {vm.status === 'running' ? `CPU ${vm.cpuUsagePct.toFixed(1)}% · RAM ${vm.memUsagePct.toFixed(0)}%` : vm.flavor}
                      </div>
                    </td>
                    <td>
                      <div className="mono" style={{ color: 'var(--text-primary)', fontSize: 11.5 }}>{vm.ipAddress}</div>
                      <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)' }}>{(vm.networks || [])[0]?.vnet || 'vmbr0'}</div>
                    </td>
                    <td className="mono">{formatUptime(vm.uptimeSec)}</td>
                    <td style={{ textAlign: 'right' }}>
                      <div style={{ display: 'inline-flex', gap: 4 }}>
                        <button className="btn btn-sm btn-icon" title="Open VM Screen Console" onClick={() => onSelectVM(vm.id, 'console')}>
                          <Monitor size={12} />
                        </button>
                        {vm.status !== 'running' ? (
                          <button className="btn btn-sm btn-icon" title="Start" disabled={!canWrite || busyId === vm.id} onClick={() => runAction(vm.id, 'start')}>
                            <Play size={12} />
                          </button>
                        ) : (
                          <>
                            <button className="btn btn-sm btn-icon" title="Reboot" disabled={!canWrite || busyId === vm.id} onClick={() => runAction(vm.id, 'reboot')}>
                              <RotateCw size={12} />
                            </button>
                            <button className="btn btn-sm btn-icon" title="Stop" disabled={!canWrite || busyId === vm.id} onClick={() => runAction(vm.id, 'stop')}>
                              <Square size={12} />
                            </button>
                          </>
                        )}
                        {canAdmin && (
                          <button
                            className="btn btn-sm btn-icon btn-danger"
                            title="Delete VM"
                            onClick={() => {
                              if (window.confirm(`Delete virtual machine ${vm.name} (#${vm.vmid})?`)) onDeleteVM(vm.id)
                            }}
                          >
                            <Trash2 size={12} />
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
