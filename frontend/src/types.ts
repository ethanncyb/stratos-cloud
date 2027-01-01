export type Role = 'super_admin' | 'tenant_admin' | 'operator' | 'viewer'

export interface PlatformSettings {
  platformTitle: string
  platformSubtitle: string
  logoDataUrl: string
  loginHeadline: string
  loginDescription: string
  primaryDomain: string
  supportEmail: string
  maintenanceBanner: string
  sessionTimeoutHours: number
  allowLocalLogin: boolean
  allowLocalSignup: boolean
  authentikEnabled: boolean
  updatedAt: string
  updatedBy: string
}

export interface LocalUser {
  id: string
  email: string
  name: string
  role: Role
  tenantIds: string[]
  authProvider: 'local' | 'authentik'
  status: string
  createdAt: string
  lastLoginAt: string
}

export interface ResourceQuota {
  vcpu: number
  memoryGiB: number
  storageGiB: number
  vms: number
  vpcs: number
}

export interface UsageSummary {
  vcpu: number
  memoryGiB: number
  storageGiB: number
  vms: number
  runningVMs: number
  vpcs: number
}

export interface TenantMember {
  email: string
  name: string
  role: string
  source: string
  lastLoginAt: string
}

export interface Tenant {
  id: string
  name: string
  slug: string
  description: string
  proxmoxPool: string
  authentikGroup: string
  region: string
  status: string
  quota: ResourceQuota
  usage: UsageSummary
  members: TenantMember[]
  createdAt: string
}

export interface PermissionCheck {
  path: string
  priv: string
  granted: boolean
  note: string
}

export interface TokenAudit {
  tokenId: string
  privSep: boolean
  isRoot: boolean
  overallStatus: 'pass' | 'warn' | 'fail'
  checkedAt: string
  checks: PermissionCheck[]
}

export interface ClusterNode {
  name: string
  status: string
  role: string
  cpuCores: number
  cpuUsage: number
  memTotalGB: number
  memUsedGB: number
  uptimeSec: number
  loadAvg: string
  kernel: string
  ipAddress: string
  vmCount: number
}

export interface StoragePool {
  name: string
  type: string
  totalGiB: number
  usedGiB: number
  content: string
  shared: boolean
  available: boolean
}

export interface Cluster {
  id: string
  name: string
  region: string
  zone: string
  endpoint: string
  version: string
  status: string
  mode: string
  quorum: boolean
  nodes: ClusterNode[]
  storagePools: StoragePool[]
  tokenAudit: TokenAudit
  lastSyncAt: string
}

export interface VMDisk {
  id: string
  name: string
  storage: string
  sizeGiB: number
  interface: string
  boot: boolean
  ssd: boolean
}

export interface VMNetwork {
  interface: string
  vnet: string
  bridge: string
  mac: string
  ipv4: string
  ipv6?: string
  vlanTag?: number
  model?: string
  rateLimit: string
  firewall: boolean
  linkUp?: boolean
}

export interface VMSnapshot {
  id: string
  name: string
  description: string
  includeRam: boolean
  sizeGiB: number
  createdAt: string
  createdBy: string
}

export interface VMBackup {
  id: string
  archive: string
  volId?: string
  storage: string
  mode: string
  sizeGiB: number
  createdAt: string
  status: string
}

export interface TelemetryPoint {
  time: string
  cpu: number
  memory: number
  netRxMbps: number
  netTxMbps: number
  diskIops: number
}

export interface VM {
  id: string
  vmid: number
  name: string
  tenantId: string
  clusterId: string
  node: string
  status: 'running' | 'stopped' | 'suspended' | 'provisioning' | 'migrating' | 'error'
  os: string
  imageId: string
  flavor: string
  vcpu: number
  sockets: number
  cores: number
  cpuType?: string
  memoryGiB: number
  bootOrder?: string
  mountedIso?: string
  disks: VMDisk[]
  networks: VMNetwork[]
  ipAddress: string
  publicIp?: string
  tags: string[]
  firewallGroupId: string
  sshKeyIds: string[]
  cloudInitUser: string
  cloudInitYaml?: string
  haState: string
  qemuAgent: boolean
  uptimeSec: number
  cpuUsagePct: number
  memUsagePct: number
  diskReadIops: number
  diskWriteIops: number
  netRxMbps: number
  netTxMbps: number
  notes: string
  snapshots?: VMSnapshot[]
  backups?: VMBackup[]
  rrdSeries: TelemetryPoint[]
  createdAt: string
}

export interface VPCNetwork {
  id: string
  name: string
  tenantId: string
  clusterId: string
  zone: string
  vnet: string
  type: 'vlan' | 'vxlan' | 'evpn'
  cidr: string
  gateway: string
  vlanTag: number
  dhcpEnabled: boolean
  dnsServers: string[]
  status: string
  createdAt: string
}

export interface FirewallRule {
  id: string
  tenantId: string
  groupName: string
  direction: 'ingress' | 'egress'
  action: 'ACCEPT' | 'DROP'
  protocol: string
  portRange: string
  sourceCidr: string
  description: string
  enabled: boolean
}

export interface SSHKey {
  id: string
  tenantId: string
  name: string
  fingerprint: string
  publicKey: string
  createdAt: string
}

export interface OSImage {
  id: string
  name: string
  osFamily: string
  version: string
  arch: string
  format: string
  sizeGiB: number
  storage: string
  volId?: string
  templateVmid: number
  visibility: string
  tenantId?: string
  cloudInitReady: boolean
  minVcpu: number
  minRamGiB: number
  minDiskGiB: number
}

export interface TaskRecord {
  id: string
  upid: string
  tenantId: string
  clusterId: string
  node: string
  vmId: string
  vmName: string
  action: string
  status: string
  progress: number
  actorEmail: string
  startedAt: string
  finishedAt: string
  log: string[]
}

export interface AuditEvent {
  id: string
  timestamp: string
  tenantId: string
  actorEmail: string
  actorSub: string
  role: string
  action: string
  resourceType: string
  resourceId: string
  resourceName: string
  upid?: string
  sourceIp: string
  result: string
  detail: string
}

export interface UserSession {
  id: string
  sub: string
  email: string
  name: string
  role: Role
  tenantIds: string[]
  activeTenantId: string
  authProvider: 'authentik' | 'local' | 'demo'
  groups: string[]
  expiresAt: number
}

export interface AuthConfigInfo {
  mode: string
  proxmoxMode: string
  defaultStorage?: string
  backupStorage?: string
  defaultBridge?: string
  databaseDriver?: string
  databasePath?: string
  issuerUrl: string
  clientId: string
  redirectUri: string
  groupsClaim: string
  superAdminGroup: string
  scopes: string
}

export interface BootstrapPayload {
  user: UserSession
  settings: PlatformSettings
  tenants: Tenant[]
  clusters: Cluster[]
  vms: VM[]
  networks: VPCNetwork[]
  firewallRules: FirewallRule[]
  sshKeys: SSHKey[]
  images: OSImage[]
  tasks: TaskRecord[]
  auditLogs: AuditEvent[]
  authConfig: AuthConfigInfo
}

export type RouteId =
  | 'overview'
  | 'instances'
  | 'launch'
  | 'images'
  | 'snapshots'
  | 'networks'
  | 'firewall'
  | 'sshkeys'
  | 'tenants'
  | 'authentik'
  | 'clusters'
  | 'audit'
  | 'settings'
  | 'vm-detail'

export interface ChatToolResult {
  tool: string
  status: 'ok' | 'denied' | 'error' | 'confirmation_required'
  source: string
  role: string
  args?: Record<string, unknown>
  summary: string
  durationMs: number
}

export interface PendingChatAction {
  id: string
  tool: string
  description: string
  risk: string
  vmId: string
  vmName: string
  args?: Record<string, unknown>
  expiresAt: string
}

export interface MCPToolCatalogEntry {
  name: string
  category: string
  minRole: string
  destructive?: boolean
  description: string
}

export interface ChatStatus {
  enabled: boolean
  mcpConnected: boolean
  mcpState: string
  mcpServerUrl: string
  mcpRepo: string
  mcpSubmodule: string
  mcpVersion: string
  mcpTotalTools: number
  effectiveRole: 'read' | 'operator' | 'admin'
  allowedCoreTool: number
  assistantMode: 'llm' | 'builtin'
  llmModel: string
  catalog: MCPToolCatalogEntry[]
  suggestions: string[]
}

export interface ChatResponse {
  reply: string
  actions: ChatToolResult[]
  pendingConfirmation?: PendingChatAction | null
  mcpState: string
  mode: string
  assistantMode?: string
  timestamp: string
}

export interface SetupEnvConfig {
  clusterName: string
  defaultRegion: string
  defaultStorage: string
  backupStorage: string
  defaultBridge: string
  defaultSubnet: string
  authentikIssuer: string
  authentikClientId: string
  authentikRedirectUri: string
  authentikGroupsClaim: string
  superAdminGroup: string
}

export interface SetupStatus {
  setupRequired: boolean
  hasAdminAccount: boolean
  setupCompletedAt: string
  proxmoxMode: string
  proxmoxUrl: string
  proxmoxTokenId: string
  proxmoxTlsVerify: boolean
  mcpEnabled: boolean
  mcpServerUrl: string
  authMode: string
  environment: SetupEnvConfig
  settings: PlatformSettings
  tenants: Array<{ id: string; name: string; proxmoxPool: string; region: string }>
  detectedStorages: string[]
  detectedBackups: string[]
  detectedBridges: string[]
}

export interface SetupCompletePayload {
  adminName: string
  adminEmail: string
  adminPassword: string
  platformTitle: string
  platformSubtitle: string
  primaryDomain: string
  supportEmail: string
  sessionTimeoutHours: number
  clusterName: string
  defaultStorage: string
  backupStorage: string
  defaultBridge: string
  defaultSubnet: string
  allowLocalLogin: boolean
  allowLocalSignup: boolean
  authentikEnabled: boolean
  authentikIssuer: string
  authentikClientId: string
  authentikRedirectUri: string
  authentikGroupsClaim: string
  superAdminGroup: string
}
