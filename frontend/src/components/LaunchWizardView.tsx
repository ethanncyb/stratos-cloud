import React, { useState } from 'react'
import { Plus, CheckCircle2, AlertTriangle, ArrowLeft } from 'lucide-react'
import type { Cluster, OSImage, SSHKey, Tenant, VPCNetwork } from '../types'

interface LaunchWizardViewProps {
  tenant: Tenant
  clusters: Cluster[]
  images: OSImage[]
  networks: VPCNetwork[]
  sshKeys: SSHKey[]
  onCancel: () => void
  onSubmit: (payload: Record<string, unknown>) => Promise<void>
  onBulkSubmit?: (payload: Record<string, unknown>) => Promise<void>
}

const FLAVORS = [
  { id: 'c2.small', name: 'c2.small', vcpu: 2, mem: 4, tier: 'GENERAL PURPOSE', note: 'Lightweight services & DNS' },
  { id: 'c4.medium', name: 'c4.medium', vcpu: 4, mem: 8, tier: 'GENERAL PURPOSE', note: 'CI runners & dev environments' },
  { id: 'b4.standard', name: 'b4.standard', vcpu: 4, mem: 16, tier: 'BALANCED', note: 'Web servers & API gateways' },
  { id: 'c8.large', name: 'c8.large', vcpu: 8, mem: 32, tier: 'COMPUTE OPTIMIZED', note: 'Production application nodes' },
  { id: 'm16.xlarge', name: 'm16.xlarge', vcpu: 16, mem: 64, tier: 'MEMORY OPTIMIZED', note: 'Databases & analytics' },
  { id: 'g16.gpu', name: 'g16.gpu', vcpu: 16, mem: 64, tier: 'ACCELERATED GPU', note: 'ML / CUDA PCIe passthrough' },
]

export const LaunchWizardView: React.FC<LaunchWizardViewProps> = ({
  tenant,
  clusters,
  images,
  networks,
  sshKeys,
  onCancel,
  onSubmit,
  onBulkSubmit,
}) => {
  const preferredImage =
    images.find((i) => i.format === 'template' && i.cloudInitReady) ||
    images.find((i) => i.format === 'template') ||
    images[0]
  const [name, setName] = useState('app-server-01')
  const [count, setCount] = useState(1)
  const [vlanTag, setVlanTag] = useState(0)
  const [imageId, setImageId] = useState(preferredImage?.id || '')
  const [flavorId, setFlavorId] = useState('b4.standard')
  const [clusterId, setClusterId] = useState(clusters[0]?.id || '')
  const selectedCluster = clusters.find((c) => c.id === clusterId) || clusters[0]
  const imageStoragePools = (selectedCluster?.storagePools || []).filter((s) => s.content.includes('images'))
  const storageOptions = imageStoragePools.length > 0 ? imageStoragePools : (selectedCluster?.storagePools || [])
  const [node, setNode] = useState(selectedCluster?.nodes[0]?.name || '')
  const [storage, setStorage] = useState(
    storageOptions.find((s) => s.type === 'lvmthin')?.name || storageOptions[0]?.name || ''
  )
  const [diskGiB, setDiskGiB] = useState(Math.max(32, Math.round(preferredImage?.minDiskGiB || 64)))
  const [networkId, setNetworkId] = useState(networks[0]?.id || '')
  const [sshKeyId, setSshKeyId] = useState(sshKeys[0]?.id || '')
  const [cloudInitUser, setCloudInitUser] = useState('ubuntu')
  const [cloudInitYaml, setCloudInitYaml] = useState(
    '#cloud-config\npackage_update: true\npackages:\n  - qemu-guest-agent\n  - htop\nruncmd:\n  - systemctl enable --now qemu-guest-agent\n'
  )
  const [haEnabled, setHaEnabled] = useState((selectedCluster?.nodes?.length || 0) > 1)
  const [tagsText, setTagsText] = useState('prod, cloud-init')
  const [submitting, setSubmitting] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  const flavor = FLAVORS.find((f) => f.id === flavorId) || FLAVORS[2]
  const img = images.find((i) => i.id === imageId)

  const vcpuAfter = tenant.usage.vcpu + flavor.vcpu * count
  const memAfter = tenant.usage.memoryGiB + flavor.mem * count
  const diskAfter = tenant.usage.storageGiB + diskGiB * count
  const vmsAfter = tenant.usage.vms + count
  const quotaOk =
    vcpuAfter <= tenant.quota.vcpu &&
    memAfter <= tenant.quota.memoryGiB &&
    diskAfter <= tenant.quota.storageGiB &&
    vmsAfter <= tenant.quota.vms

  const handleLaunch = async (e: React.FormEvent) => {
    e.preventDefault()
    setErr(null)
    if (!name.trim()) {
      setErr('Instance hostname is required')
      return
    }
    setSubmitting(true)
    try {
      const common = {
        clusterId: selectedCluster?.id,
        node: node || selectedCluster?.nodes[0]?.name,
        imageId,
        flavor: flavor.id,
        vcpu: flavor.vcpu,
        memoryGiB: flavor.mem,
        diskGiB,
        storage,
        networkId,
        vlanTag,
        firewallGroupId: 'sg-default',
        sshKeyIds: sshKeyId ? [sshKeyId] : [],
        cloudInitUser,
        cloudInitYaml,
        haEnabled,
        tags: tagsText.split(',').map((t) => t.trim()).filter(Boolean),
        notes: `Created in project ${tenant.name} (pool ${tenant.proxmoxPool})`,
      }
      if (count > 1 && onBulkSubmit) {
        await onBulkSubmit({ ...common, namePrefix: name.trim(), count, startIndex: 1 })
      } else {
        await onSubmit({ ...common, name: name.trim() })
      }
    } catch (error) {
      setErr(error instanceof Error ? error.message : 'Provisioning failed')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form onSubmit={handleLaunch}>
      <div className="page-header">
        <div>
          <button type="button" className="btn btn-ghost btn-sm" style={{ marginBottom: 8, marginLeft: -8 }} onClick={onCancel}>
            <ArrowLeft size={13} /> Back to Virtual Machines
          </button>
          <div className="eyebrow">COMPUTE PROVISIONING · {tenant.proxmoxPool}</div>
          <h1 className="page-title">Create Virtual Machine</h1>
          <p className="page-desc">
            Provision a new QEMU instance inside your project's assigned Proxmox VE resource pool with quota validation.
          </p>
        </div>
      </div>

      <div className="wizard-grid">
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div className="panel">
            <div className="panel-header"><h2 className="panel-title">01 · Name &amp; Placement</h2></div>
            <div className="panel-body grid-2">
              <div className="field">
                <label>{count > 1 ? 'Name Prefix' : 'Instance Name'}</label>
                <input id="launch-name" className="input mono" value={name} onChange={(e) => setName(e.target.value)} required />
              </div>
              <div className="grid-2">
                <div className="field">
                  <label>Instance Count (Bulk 1–10)</label>
                  <input id="launch-count" type="number" min={1} max={10} className="input mono" value={count} onChange={(e) => setCount(Math.max(1, Math.min(10, Number(e.target.value) || 1)))} />
                </div>
                <div className="field">
                  <label>VLAN Tag (0 = native)</label>
                  <input id="launch-vlan" type="number" min={0} max={4094} className="input mono" value={vlanTag} onChange={(e) => setVlanTag(Math.max(0, Math.min(4094, Number(e.target.value) || 0)))} />
                </div>
              </div>
              <div className="field" style={{ gridColumn: '1 / -1' }}>
                <label>Labels / Tags</label>
                <input className="input" value={tagsText} onChange={(e) => setTagsText(e.target.value)} />
              </div>
              <div className="field">
                <label>Region / Cluster</label>
                <select
                  className="select"
                  value={clusterId}
                  onChange={(e) => {
                    const cid = e.target.value
                    setClusterId(cid)
                    const c = clusters.find((x) => x.id === cid)
                    if (c) {
                      const imgsPools = c.storagePools.filter((s) => s.content.includes('images'))
                      setNode(c.nodes[0]?.name || '')
                      setStorage(imgsPools[0]?.name || c.storagePools[0]?.name || '')
                    }
                  }}
                >
                  {clusters.map((c) => (
                    <option key={c.id} value={c.id}>{c.region} ({c.zone} · {c.version})</option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>Hypervisor Node</label>
                <select className="select" value={node} onChange={(e) => setNode(e.target.value)}>
                  {selectedCluster?.nodes.map((n) => (
                    <option key={n.name} value={n.name}>{n.name} — {n.cpuCores}c / {n.memTotalGB}G ({n.status})</option>
                  ))}
                </select>
              </div>
            </div>
          </div>

          <div className="panel">
            <div className="panel-header"><h2 className="panel-title">02 · Boot Image / OS Template</h2></div>
            <div className="panel-body flavor-grid">
              {images.map((item) => (
                <button type="button" key={item.id} className={`choice-card ${imageId === item.id ? 'selected' : ''}`} onClick={() => setImageId(item.id)}>
                  <div className="eyebrow" style={{ marginBottom: 4 }}>{item.osFamily.toUpperCase()} · {item.format.toUpperCase()}</div>
                  <div style={{ fontWeight: 500, color: 'var(--text-heading)', fontSize: 12.5 }}>{item.name}</div>
                  <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)', marginTop: 4 }}>
                    {item.cloudInitReady ? 'Cloud-Init Ready' : 'ISO Boot'} · {item.sizeGiB} GiB
                  </div>
                </button>
              ))}
            </div>
          </div>

          <div className="panel">
            <div className="panel-header"><h2 className="panel-title">03 · Instance Shape</h2></div>
            <div className="panel-body flavor-grid">
              {FLAVORS.map((f) => (
                <button type="button" key={f.id} className={`choice-card ${flavorId === f.id ? 'selected' : ''}`} onClick={() => setFlavorId(f.id)}>
                  <div className="eyebrow" style={{ marginBottom: 4 }}>{f.tier}</div>
                  <div className="mono" style={{ fontWeight: 600, color: 'var(--text-heading)', fontSize: 13 }}>{f.name}</div>
                  <div className="mono" style={{ fontSize: 11, color: 'var(--accent-ice)', marginTop: 3 }}>
                    {f.vcpu} vCPU · {f.mem} GiB RAM
                  </div>
                  <div style={{ fontSize: 10.5, color: 'var(--text-muted)', marginTop: 4 }}>{f.note}</div>
                </button>
              ))}
            </div>
          </div>

          <div className="panel">
            <div className="panel-header"><h2 className="panel-title">04 · Storage, Networking &amp; Cloud-Init</h2></div>
            <div className="panel-body grid-2">
              <div className="field">
                <label>Storage Pool</label>
                <select className="select" value={storage} onChange={(e) => setStorage(e.target.value)}>
                  {storageOptions.map((s) => (
                    <option key={s.name} value={s.name}>{s.name} ({s.type} · {s.totalGiB - s.usedGiB} GiB free)</option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>Root Disk Size (GiB)</label>
                <input type="number" min={16} max={4000} className="input mono" value={diskGiB} onChange={(e) => setDiskGiB(Number(e.target.value))} />
              </div>
              <div className="field">
                <label>Virtual Network (VPC)</label>
                <select className="select" value={networkId} onChange={(e) => setNetworkId(e.target.value)}>
                  {networks.map((n) => (
                    <option key={n.id} value={n.id}>{n.name} ({n.vnet} · {n.cidr})</option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>SSH Public Key</label>
                <select className="select" value={sshKeyId} onChange={(e) => setSshKeyId(e.target.value)}>
                  <option value="">None (Console login only)</option>
                  {sshKeys.map((k) => <option key={k.id} value={k.id}>{k.name}</option>)}
                </select>
              </div>
              <div className="field" style={{ gridColumn: '1 / -1' }}>
                <label>Cloud-Init User-Data (YAML)</label>
                <textarea className="textarea" value={cloudInitYaml} onChange={(e) => setCloudInitYaml(e.target.value)} />
              </div>
              <div className="field">
                <label>Default OS Username</label>
                <input className="input mono" value={cloudInitUser} onChange={(e) => setCloudInitUser(e.target.value)} />
              </div>
              <label style={{ display: 'flex', alignItems: 'center', gap: 9, paddingTop: 18, color: 'var(--text-secondary)', fontSize: 12 }}>
                <input type="checkbox" checked={haEnabled} onChange={(e) => setHaEnabled(e.target.checked)} />
                Enable High Availability (Proxmox HA Manager)
              </label>
            </div>
          </div>
        </div>

        <aside className="summary-sticky">
          <div className="panel">
            <div className="panel-header"><h2 className="panel-title">Configuration Summary</h2></div>
            <div className="panel-body">
              <div className="kv-row"><span className="kv-key">Project Pool</span><span className="kv-val">{tenant.proxmoxPool}</span></div>
              <div className="kv-row"><span className="kv-key">Instance Name</span><span className="kv-val">{name || '—'}</span></div>
              <div className="kv-row"><span className="kv-key">OS Image</span><span className="kv-val">{img?.osFamily.toUpperCase()}</span></div>
              <div className="kv-row"><span className="kv-key">Shape</span><span className="kv-val">{flavor.name}</span></div>
              <div className="kv-row"><span className="kv-key">Allocation</span><span className="kv-val">{flavor.vcpu}c / {flavor.mem}G / {diskGiB}G</span></div>
              <div className="kv-row"><span className="kv-key">Host Node</span><span className="kv-val">{node || 'auto'}</span></div>

              <div style={{ marginTop: 16, paddingTop: 14, borderTop: '1px solid var(--border-subtle)' }}>
                <div className="eyebrow" style={{ marginBottom: 8 }}>QUOTA CHECK AFTER CREATE</div>
                <div className="kv-row">
                  <span className="kv-key">vCPU</span>
                  <span className="kv-val" style={{ color: vcpuAfter > tenant.quota.vcpu ? '#f87171' : '#4ade80' }}>
                    {vcpuAfter} / {tenant.quota.vcpu}
                  </span>
                </div>
                <div className="kv-row">
                  <span className="kv-key">Memory</span>
                  <span className="kv-val" style={{ color: memAfter > tenant.quota.memoryGiB ? '#f87171' : '#4ade80' }}>
                    {memAfter} / {tenant.quota.memoryGiB} GiB
                  </span>
                </div>
                <div className="kv-row">
                  <span className="kv-key">Storage</span>
                  <span className="kv-val" style={{ color: diskAfter > tenant.quota.storageGiB ? '#f87171' : '#4ade80' }}>
                    {diskAfter} / {tenant.quota.storageGiB} GiB
                  </span>
                </div>
              </div>

              <div
                style={{
                  marginTop: 14,
                  padding: '9px 11px',
                  border: `1px solid ${quotaOk ? 'rgba(34,197,94,0.3)' : 'rgba(239,68,68,0.4)'}`,
                  background: quotaOk ? 'var(--status-nominal-bg)' : 'var(--status-abort-bg)',
                  borderRadius: 2,
                  display: 'flex',
                  gap: 8,
                  alignItems: 'center',
                  fontSize: 11.5,
                  color: quotaOk ? '#4ade80' : '#f87171',
                }}
              >
                {quotaOk ? <CheckCircle2 size={14} /> : <AlertTriangle size={14} />}
                {quotaOk ? 'Within project quota limits.' : 'Exceeds assigned project quota.'}
              </div>

              {err && <div style={{ marginTop: 10, color: '#f87171', fontSize: 11.5, fontFamily: 'var(--font-mono)' }}>{err}</div>}

              <button id="btn-confirm-launch" type="submit" className="btn btn-primary btn-lg" style={{ width: '100%', marginTop: 14 }} disabled={!quotaOk || submitting}>
                <Plus size={14} />
                {submitting ? 'Creating Instance…' : 'Create Instance'}
              </button>
            </div>
          </div>
        </aside>
      </div>
    </form>
  )
}
