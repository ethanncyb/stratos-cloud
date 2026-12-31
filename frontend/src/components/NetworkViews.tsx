import React, { useState } from 'react'
import { Plus, Disc, Camera, Network, Shield, Key } from 'lucide-react'
import type { FirewallRule, OSImage, SSHKey, Tenant, VM, VPCNetwork } from '../types'
import { formatRelativeTime } from '../api'
import { StatusBadge } from './Icons'

export const ImagesView: React.FC<{ images: OSImage[]; onLaunch: () => void }> = ({ images, onLaunch }) => (
  <div>
    <div className="page-header">
      <div>
        <div className="eyebrow">TEMPLATE CATALOG · PROXMOX CLOUD-INIT</div>
        <h1 className="page-title">Images &amp; ISOs</h1>
        <p className="page-desc">Curated OS templates and tenant-private golden images replicated across clusters.</p>
      </div>
      <button className="btn btn-primary" onClick={onLaunch}>
        <Plus size={14} /> Deploy from Image
      </button>
    </div>

    <div className="grid-3">
      {images.map((img) => (
        <div key={img.id} className="panel">
          <div className="panel-header">
            <span className="eyebrow">{img.osFamily} · {img.arch}</span>
            <Disc size={14} color="#646f80" />
          </div>
          <div className="panel-body">
            <div style={{ fontWeight: 500, color: 'var(--text-heading)', fontSize: 14, marginBottom: 6 }}>{img.name}</div>
            <div className="kv-row"><span className="kv-key">Format</span><span className="kv-val">{img.format.toUpperCase()}</span></div>
            <div className="kv-row"><span className="kv-key">Size</span><span className="kv-val">{img.sizeGiB} GiB</span></div>
            <div className="kv-row"><span className="kv-key">Storage</span><span className="kv-val">{img.storage || '—'}</span></div>
            <div className="kv-row"><span className="kv-key">Template ID</span><span className="kv-val">{img.templateVmid || 'ISO'}</span></div>
            <div className="kv-row"><span className="kv-key">Scope</span><span className="kv-val"><span className="tag">{img.visibility.toUpperCase()}</span></span></div>
            <div className="kv-row"><span className="kv-key">Cloud-Init</span><span className="kv-val">{img.cloudInitReady ? 'YES' : 'NO'}</span></div>
          </div>
        </div>
      ))}
    </div>
  </div>
)

export const SnapshotsView: React.FC<{ vms: VM[]; onSelectVM: (id: string) => void }> = ({ vms, onSelectVM }) => {
  const rows = vms.flatMap((vm) => (vm.snapshots || []).map((s) => ({ vm, s })))
  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">DATA PROTECTION · CEPH RBD &amp; PBS</div>
          <h1 className="page-title">Snapshots &amp; Backups</h1>
          <p className="page-desc">Consolidated view of point-in-time VM snapshots and Proxmox Backup Server archives.</p>
        </div>
      </div>

      <div className="panel">
        <div className="panel-header">
          <h2 className="panel-title"><Camera size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Tenant Snapshot Inventory</h2>
          <span className="eyebrow">{rows.length} SNAPSHOTS</span>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Snapshot</th>
                <th>VM Instance</th>
                <th>Type</th>
                <th>Size</th>
                <th>Created</th>
                <th>Created By</th>
              </tr>
            </thead>
            <tbody>
              {rows.length === 0 ? (
                <tr><td colSpan={6} style={{ textAlign: 'center', padding: 30, color: 'var(--text-muted)' }}>No snapshots recorded for this tenant.</td></tr>
              ) : (
                rows.map(({ vm, s }) => (
                  <tr key={s.id}>
                    <td>
                      <div className="mono" style={{ color: 'var(--text-heading)' }}>{s.name}</div>
                      <div style={{ fontSize: 11, color: 'var(--text-muted)' }}>{s.description}</div>
                    </td>
                    <td><button className="row-link" onClick={() => onSelectVM(vm.id)}>{vm.name}</button></td>
                    <td><span className="tag">{s.includeRam ? 'RAM+DISK' : 'DISK'}</span></td>
                    <td className="mono">{s.sizeGiB} GiB</td>
                    <td className="mono">{formatRelativeTime(s.createdAt)}</td>
                    <td className="mono">{s.createdBy}</td>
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

export const NetworksView: React.FC<{
  tenant: Tenant
  networks: VPCNetwork[]
  canAdmin: boolean
  onCreate: (payload: Partial<VPCNetwork>) => Promise<void>
}> = ({ tenant, networks, canAdmin, onCreate }) => {
  const [name, setName] = useState('')
  const [cidr, setCidr] = useState('10.140.0.0/24')
  const [gateway, setGateway] = useState('10.140.0.1')
  const [type, setType] = useState<'vlan' | 'vxlan' | 'evpn'>('vxlan')
  const [vlanTag, setVlanTag] = useState(140)
  const [open, setOpen] = useState(false)
  const [netErr, setNetErr] = useState<string | null>(null)

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">PROXMOX SDN · {tenant.name}</div>
          <h1 className="page-title">VPC Networks (SDN)</h1>
          <p className="page-desc">Isolated tenant VNets backed by Proxmox EVPN, VXLAN, and VLAN zones.</p>
        </div>
        {canAdmin && (
          <button className="btn btn-primary" onClick={() => setOpen((v) => !v)}>
            <Plus size={14} /> Create VNet
          </button>
        )}
      </div>

      {open && (
        <form
          className="panel"
          style={{ marginBottom: 14 }}
          onSubmit={async (e) => {
            e.preventDefault()
            setNetErr(null)
            try {
              await onCreate({ name, cidr, gateway, type, vlanTag, dhcpEnabled: true })
              setName('')
              setOpen(false)
            } catch (err) {
              setNetErr(err instanceof Error ? err.message : 'Failed to create virtual network')
            }
          }}
        >
          <div className="panel-header"><h2 className="panel-title">Provision SDN Virtual Network</h2></div>
          {netErr && <div className="mono" style={{ color: 'var(--status-abort-fg)', fontSize: 11, padding: '10px 16px 0' }}>{netErr}</div>}
          <div className="panel-body grid-3">
            <div className="field"><label>Name</label><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="staging-mesh-vpc" required /></div>
            <div className="field"><label>CIDR Block</label><input className="input mono" value={cidr} onChange={(e) => setCidr(e.target.value)} required /></div>
            <div className="field"><label>Gateway</label><input className="input mono" value={gateway} onChange={(e) => setGateway(e.target.value)} required /></div>
            <div className="field">
              <label>Encapsulation</label>
              <select className="select" value={type} onChange={(e) => setType(e.target.value as 'vlan' | 'vxlan' | 'evpn')}>
                <option value="evpn">EVPN (BGP)</option>
                <option value="vxlan">VXLAN</option>
                <option value="vlan">VLAN</option>
              </select>
            </div>
            <div className="field"><label>VLAN / VNI Tag</label><input type="number" className="input mono" value={vlanTag} onChange={(e) => setVlanTag(Number(e.target.value))} /></div>
            <div style={{ display: 'flex', alignItems: 'flex-end', gap: 8 }}>
              <button className="btn btn-primary" type="submit">Create</button>
              <button className="btn" type="button" onClick={() => setOpen(false)}>Cancel</button>
            </div>
          </div>
        </form>
      )}

      <div className="panel">
        <div className="panel-header">
          <h2 className="panel-title"><Network size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Tenant VNets</h2>
          <span className="eyebrow">{networks.length} / {tenant.quota.vpcs} QUOTA</span>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>VPC Name</th>
                <th>VNet ID</th>
                <th>Zone / Type</th>
                <th>CIDR / Gateway</th>
                <th>Tag</th>
                <th>DHCP</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {networks.map((n) => (
                <tr key={n.id}>
                  <td style={{ color: 'var(--text-heading)', fontWeight: 500 }}>{n.name}</td>
                  <td className="mono">{n.vnet}</td>
                  <td className="mono">{n.zone} · <span className="tag">{n.type.toUpperCase()}</span></td>
                  <td className="mono">{n.cidr || '—'} {n.gateway ? `/ ${n.gateway}` : ''}</td>
                  <td className="mono">{n.vlanTag > 0 ? n.vlanTag : 'NATIVE'}</td>
                  <td><span className="tag">{n.dhcpEnabled ? 'ON' : 'STATIC'}</span></td>
                  <td><StatusBadge status={n.status} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

export const FirewallView: React.FC<{
  rules: FirewallRule[]
  canWrite: boolean
  onCreate: (payload: Partial<FirewallRule>) => Promise<void>
}> = ({ rules, canWrite, onCreate }) => {
  const [groupName, setGroupName] = useState('sg-web-ingress')
  const [portRange, setPortRange] = useState('443')
  const [sourceCidr, setSourceCidr] = useState('10.0.0.0/8')
  const [protocol, setProtocol] = useState('tcp')
  const [action, setAction] = useState<'ACCEPT' | 'DROP'>('ACCEPT')
  const [direction, setDirection] = useState<'ingress' | 'egress'>('ingress')
  const [description, setDescription] = useState('')
  const [open, setOpen] = useState(false)
  const [fwErr, setFwErr] = useState<string | null>(null)

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">SECURITY GROUPS · PROXMOX PVE-FIREWALL</div>
          <h1 className="page-title">Firewall Rules</h1>
          <p className="page-desc">Zero-trust ingress and egress policies enforced at the guest tap interface.</p>
        </div>
        {canWrite && (
          <button className="btn btn-primary" onClick={() => setOpen((v) => !v)}>
            <Plus size={14} /> Add Rule
          </button>
        )}
      </div>

      {open && (
        <form
          className="panel"
          style={{ marginBottom: 14 }}
          onSubmit={async (e) => {
            e.preventDefault()
            setFwErr(null)
            try {
              await onCreate({ groupName, portRange, sourceCidr, protocol, action, direction, description })
              setDescription('')
              setOpen(false)
            } catch (err) {
              setFwErr(err instanceof Error ? err.message : 'Failed to save rule')
            }
          }}
        >
          {fwErr && <div className="mono" style={{ color: 'var(--status-abort-fg)', fontSize: 11, padding: '10px 16px 0' }}>{fwErr}</div>}
          <div className="panel-body grid-3">
            <div className="field"><label>Security Group</label><input className="input mono" value={groupName} onChange={(e) => setGroupName(e.target.value)} required /></div>
            <div className="field">
              <label>Direction</label>
              <select className="select" value={direction} onChange={(e) => setDirection(e.target.value as 'ingress' | 'egress')}>
                <option value="ingress">Ingress</option>
                <option value="egress">Egress</option>
              </select>
            </div>
            <div className="field">
              <label>Action</label>
              <select className="select" value={action} onChange={(e) => setAction(e.target.value as 'ACCEPT' | 'DROP')}>
                <option value="ACCEPT">ACCEPT</option>
                <option value="DROP">DROP</option>
              </select>
            </div>
            <div className="field"><label>Protocol</label><input className="input mono" value={protocol} onChange={(e) => setProtocol(e.target.value)} /></div>
            <div className="field"><label>Ports</label><input className="input mono" value={portRange} onChange={(e) => setPortRange(e.target.value)} required /></div>
            <div className="field"><label>Source CIDR</label><input className="input mono" value={sourceCidr} onChange={(e) => setSourceCidr(e.target.value)} required /></div>
            <div className="field" style={{ gridColumn: '1 / 3' }}><label>Description</label><input className="input" value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Allow telemetry scrape" /></div>
            <div style={{ display: 'flex', alignItems: 'flex-end', gap: 8 }}>
              <button className="btn btn-primary" type="submit">Save Rule</button>
              <button className="btn" type="button" onClick={() => setOpen(false)}>Cancel</button>
            </div>
          </div>
        </form>
      )}

      <div className="panel">
        <div className="panel-header">
          <h2 className="panel-title"><Shield size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Active Policies</h2>
        </div>
        <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>Group</th>
                <th>Dir</th>
                <th>Action</th>
                <th>Proto / Ports</th>
                <th>CIDR</th>
                <th>Description</th>
              </tr>
            </thead>
            <tbody>
              {rules.map((r) => (
                <tr key={r.id}>
                  <td className="mono" style={{ color: 'var(--text-heading)' }}>{r.groupName}</td>
                  <td><span className="tag">{r.direction.toUpperCase()}</span></td>
                  <td><StatusBadge status={r.action === 'ACCEPT' ? 'active' : 'drop'} label={r.action} /></td>
                  <td className="mono">{r.protocol.toUpperCase()} : {r.portRange}</td>
                  <td className="mono">{r.sourceCidr}</td>
                  <td>{r.description}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

export const SSHKeysView: React.FC<{
  keys: SSHKey[]
  canWrite: boolean
  onCreate: (name: string, publicKey: string) => Promise<void>
}> = ({ keys, canWrite, onCreate }) => {
  const [name, setName] = useState('')
  const [publicKey, setPublicKey] = useState('')
  const [keyErr, setKeyErr] = useState<string | null>(null)

  return (
    <div>
      <div className="page-header">
        <div>
          <div className="eyebrow">ACCESS CREDENTIALS · CLOUD-INIT</div>
          <h1 className="page-title">SSH Keys</h1>
          <p className="page-desc">Tenant-scoped Ed25519/RSA public keys automatically injected into new VMs.</p>
        </div>
      </div>

      <div className="grid-main-side">
        <div className="panel">
          <div className="panel-header">
            <h2 className="panel-title"><Key size={13} style={{ marginRight: 6, verticalAlign: -2 }} />Registered Public Keys</h2>
          </div>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Fingerprint</th>
                  <th>Added</th>
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id}>
                    <td style={{ color: 'var(--text-heading)', fontWeight: 500 }}>{k.name}</td>
                    <td className="mono" style={{ fontSize: 10.5 }}>{k.fingerprint}</td>
                    <td className="mono">{formatRelativeTime(k.createdAt)}</td>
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
            if (!name.trim() || !publicKey.trim()) return
            setKeyErr(null)
            try {
              await onCreate(name.trim(), publicKey.trim())
              setName('')
              setPublicKey('')
            } catch (err) {
              setKeyErr(err instanceof Error ? err.message : 'Failed to import SSH key')
            }
          }}
        >
          <div className="panel-header"><h2 className="panel-title">Import Key</h2></div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            {keyErr && <div className="mono" style={{ color: 'var(--status-abort-fg)', fontSize: 11 }}>{keyErr}</div>}
            <div className="field"><label>Key Name</label><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="ops-laptop-ed25519" disabled={!canWrite} required /></div>
            <div className="field"><label>Public Key</label><textarea className="textarea" value={publicKey} onChange={(e) => setPublicKey(e.target.value)} placeholder="ssh-ed25519 AAAA..." disabled={!canWrite} required /></div>
            <button className="btn btn-primary" type="submit" disabled={!canWrite}>Add SSH Key</button>
          </div>
        </form>
      </div>
    </div>
  )
}
