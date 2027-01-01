package main

type PlatformSettings struct {
	PlatformTitle       string `json:"platformTitle"`
	PlatformSubtitle    string `json:"platformSubtitle"`
	LogoDataURL         string `json:"logoDataUrl"`
	LoginHeadline       string `json:"loginHeadline"`
	LoginDescription    string `json:"loginDescription"`
	PrimaryDomain       string `json:"primaryDomain"`
	SupportEmail        string `json:"supportEmail"`
	MaintenanceBanner   string `json:"maintenanceBanner"`
	SessionTimeoutHours int    `json:"sessionTimeoutHours"`
	AllowLocalLogin     bool   `json:"allowLocalLogin"`
	AllowLocalSignup    bool   `json:"allowLocalSignup"`
	AuthentikEnabled    bool   `json:"authentikEnabled"`
	UpdatedAt           string `json:"updatedAt"`
	UpdatedBy           string `json:"updatedBy"`
}

type LocalUser struct {
	ID           string   `json:"id"`
	Email        string   `json:"email"`
	Name         string   `json:"name"`
	PasswordHash string   `json:"-"` // never expose hash in API responses
	Role         string   `json:"role"`
	TenantIDs    []string `json:"tenantIds"`
	AuthProvider string   `json:"authProvider"` // "local" | "authentik"
	Status       string   `json:"status"`       // "active" | "disabled"
	CreatedAt    string   `json:"createdAt"`
	LastLoginAt  string   `json:"lastLoginAt"`
}

type ResourceQuota struct {
	VCPU       int `json:"vcpu"`
	MemoryGiB  int `json:"memoryGiB"`
	StorageGiB int `json:"storageGiB"`
	VMs        int `json:"vms"`
	VPCs       int `json:"vpcs"`
}

type TenantMember struct {
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role"`   // tenant_admin | operator | viewer
	Source      string `json:"source"` // authentik | local
	LastLoginAt string `json:"lastLoginAt"`
}

type Tenant struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Slug           string         `json:"slug"`
	Description    string         `json:"description"`
	ProxmoxPool    string         `json:"proxmoxPool"`
	AuthentikGroup string         `json:"authentikGroup"`
	Region         string         `json:"region"`
	Status         string         `json:"status"` // active | suspended
	Quota          ResourceQuota  `json:"quota"`
	Members        []TenantMember `json:"members"`
	CreatedAt      string         `json:"createdAt"`
}

type StoragePool struct {
	Name      string `json:"name"`
	Type      string `json:"type"` // ceph-rbd | zfspool | lvmthin | dir | nfs
	TotalGiB  int    `json:"totalGiB"`
	UsedGiB   int    `json:"usedGiB"`
	Content   string `json:"content"`
	Shared    bool   `json:"shared"`
	Available bool   `json:"available"`
}

type ClusterNode struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"` // online | maintenance | offline
	Role       string  `json:"role"`
	CPUCores   int     `json:"cpuCores"`
	CPUUsage   float64 `json:"cpuUsage"`
	MemTotalGB int     `json:"memTotalGB"`
	MemUsedGB  int     `json:"memUsedGB"`
	UptimeSec  int64   `json:"uptimeSec"`
	LoadAvg    string  `json:"loadAvg"`
	Kernel     string  `json:"kernel"`
	IPAddress  string  `json:"ipAddress"`
	VMCount    int     `json:"vmCount"`
}

type PermissionCheck struct {
	Path    string `json:"path"`
	Priv    string `json:"priv"`
	Granted bool   `json:"granted"`
	Note    string `json:"note"`
}

type TokenAudit struct {
	TokenID       string            `json:"tokenId"`
	PrivSep       bool              `json:"privSep"`
	IsRoot        bool              `json:"isRoot"`
	OverallStatus string            `json:"overallStatus"` // pass | warn | fail
	CheckedAt     string            `json:"checkedAt"`
	Checks        []PermissionCheck `json:"checks"`
}

type Cluster struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Region       string        `json:"region"`
	Zone         string        `json:"zone"`
	Endpoint     string        `json:"endpoint"`
	Version      string        `json:"version"`
	Status       string        `json:"status"` // online | degraded | offline
	Mode         string        `json:"mode"`   // mock | live
	Quorum       bool          `json:"quorum"`
	Nodes        []ClusterNode `json:"nodes"`
	StoragePools []StoragePool `json:"storagePools"`
	TokenAudit   TokenAudit    `json:"tokenAudit"`
	LastSyncAt   string        `json:"lastSyncAt"`
}

type VMDisk struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Storage   string `json:"storage"`
	SizeGiB   int    `json:"sizeGiB"`
	Interface string `json:"interface"` // scsi | virtio | sata
	Boot      bool   `json:"boot"`
	SSD       bool   `json:"ssd"`
}

type VMNetwork struct {
	Interface string `json:"interface"`
	VNet      string `json:"vnet"`
	Bridge    string `json:"bridge"`
	MAC       string `json:"mac"`
	IPv4      string `json:"ipv4"`
	IPv6      string `json:"ipv6,omitempty"`
	VLANTag   int    `json:"vlanTag,omitempty"`
	Model     string `json:"model,omitempty"`
	RateLimit string `json:"rateLimit"`
	Firewall  bool   `json:"firewall"`
	LinkUp    bool   `json:"linkUp"`
}

type VMSnapshot struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	IncludeRAM  bool    `json:"includeRam"`
	SizeGiB     float64 `json:"sizeGiB"`
	CreatedAt   string  `json:"createdAt"`
	CreatedBy   string  `json:"createdBy"`
}

type VMBackup struct {
	ID        string  `json:"id"`
	Archive   string  `json:"archive"`
	VolID     string  `json:"volId,omitempty"`
	Storage   string  `json:"storage"`
	Mode      string  `json:"mode"` // snapshot | suspend | stop
	SizeGiB   float64 `json:"sizeGiB"`
	CreatedAt string  `json:"createdAt"`
	Status    string  `json:"status"`
}

type TelemetryPoint struct {
	Time      string  `json:"time"`
	CPU       float64 `json:"cpu"`
	Memory    float64 `json:"memory"`
	NetRxMbps float64 `json:"netRxMbps"`
	NetTxMbps float64 `json:"netTxMbps"`
	DiskIOPS  int     `json:"diskIops"`
}

type VM struct {
	ID              string           `json:"id"`
	VMID            int              `json:"vmid"`
	Name            string           `json:"name"`
	TenantID        string           `json:"tenantId"`
	ClusterID       string           `json:"clusterId"`
	Node            string           `json:"node"`
	Status          string           `json:"status"` // running | stopped | suspended | provisioning | migrating | error
	OS              string           `json:"os"`
	ImageID         string           `json:"imageId"`
	Flavor          string           `json:"flavor"`
	VCPU            int              `json:"vcpu"`
	Sockets         int              `json:"sockets"`
	Cores           int              `json:"cores"`
	CPUType         string           `json:"cpuType"`
	MemoryGiB       int              `json:"memoryGiB"`
	BootOrder       string           `json:"bootOrder"`
	MountedISO      string           `json:"mountedIso"`
	Disks           []VMDisk         `json:"disks"`
	Networks        []VMNetwork      `json:"networks"`
	IPAddress       string           `json:"ipAddress"`
	PublicIP        string           `json:"publicIp,omitempty"`
	Tags            []string         `json:"tags"`
	FirewallGroupID string           `json:"firewallGroupId"`
	SSHKeyIDs       []string         `json:"sshKeyIds"`
	CloudInitUser   string           `json:"cloudInitUser"`
	CloudInitYAML   string           `json:"cloudInitYaml,omitempty"`
	HAState         string           `json:"haState"`
	QEMUAgent       bool             `json:"qemuAgent"`
	UptimeSec       int64            `json:"uptimeSec"`
	CPUUsagePct     float64          `json:"cpuUsagePct"`
	MemUsagePct     float64          `json:"memUsagePct"`
	DiskReadIOPS    int              `json:"diskReadIops"`
	DiskWriteIOPS   int              `json:"diskWriteIops"`
	NetRxMbps       float64          `json:"netRxMbps"`
	NetTxMbps       float64          `json:"netTxMbps"`
	Notes           string           `json:"notes"`
	Snapshots       []VMSnapshot     `json:"snapshots"`
	Backups         []VMBackup       `json:"backups"`
	RRDSeries       []TelemetryPoint `json:"rrdSeries"`
	CreatedAt       string           `json:"createdAt"`
}

type VPCNetwork struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TenantID    string   `json:"tenantId"`
	ClusterID   string   `json:"clusterId"`
	Zone        string   `json:"zone"`
	VNet        string   `json:"vnet"`
	Type        string   `json:"type"` // vlan | vxlan | evpn
	CIDR        string   `json:"cidr"`
	Gateway     string   `json:"gateway"`
	VLANTag     int      `json:"vlanTag"`
	DHCPEnabled bool     `json:"dhcpEnabled"`
	DNSServers  []string `json:"dnsServers"`
	Status      string   `json:"status"`
	CreatedAt   string   `json:"createdAt"`
}

type FirewallRule struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenantId"`
	GroupName   string `json:"groupName"`
	Direction   string `json:"direction"` // ingress | egress
	Action      string `json:"action"`    // ACCEPT | DROP
	Protocol    string `json:"protocol"`  // tcp | udp | icmp | any
	PortRange   string `json:"portRange"`
	SourceCIDR  string `json:"sourceCidr"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

type SSHKey struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenantId"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
	CreatedAt   string `json:"createdAt"`
}

type OSImage struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	OSFamily       string  `json:"osFamily"`
	Version        string  `json:"version"`
	Arch           string  `json:"arch"`
	Format         string  `json:"format"` // qcow2 | iso | template
	SizeGiB        float64 `json:"sizeGiB"`
	Storage        string  `json:"storage"`
	VolID          string  `json:"volId,omitempty"`
	TemplateVMID   int     `json:"templateVmid"`
	Visibility     string  `json:"visibility"` // public | tenant
	TenantID       string  `json:"tenantId"`
	CloudInitReady bool    `json:"cloudInitReady"`
	MinVCPU        int     `json:"minVcpu"`
	MinRAMGiB      int     `json:"minRamGiB"`
	MinDiskGiB     int     `json:"minDiskGiB"`
}

type TaskRecord struct {
	ID         string   `json:"id"`
	UPID       string   `json:"upid"`
	TenantID   string   `json:"tenantId"`
	ClusterID  string   `json:"clusterId"`
	Node       string   `json:"node"`
	VMID       string   `json:"vmId"`
	VMName     string   `json:"vmName"`
	Action     string   `json:"action"`
	Status     string   `json:"status"` // running | ok | error
	Progress   int      `json:"progress"`
	ActorEmail string   `json:"actorEmail"`
	StartedAt  string   `json:"startedAt"`
	FinishedAt string   `json:"finishedAt"`
	Log        []string `json:"log"`
}

type AuditEvent struct {
	ID           string `json:"id"`
	Timestamp    string `json:"timestamp"`
	TenantID     string `json:"tenantId"`
	ActorEmail   string `json:"actorEmail"`
	ActorSub     string `json:"actorSub"`
	Role         string `json:"role"`
	Action       string `json:"action"`
	ResourceType string `json:"resourceType"`
	ResourceID   string `json:"resourceId"`
	ResourceName string `json:"resourceName"`
	UPID         string `json:"upid"`
	SourceIP     string `json:"sourceIp"`
	Result       string `json:"result"` // success | denied | error
	Detail       string `json:"detail"`
}

type UserSession struct {
	ID             string   `json:"id"`
	Sub            string   `json:"sub"`
	Email          string   `json:"email"`
	Name           string   `json:"name"`
	Role           string   `json:"role"` // super_admin | tenant_admin | operator | viewer
	TenantIDs      []string `json:"tenantIds"`
	ActiveTenantID string   `json:"activeTenantId"`
	AuthProvider   string   `json:"authProvider"` // authentik | demo
	Groups         []string `json:"groups"`
	ExpiresAt      int64    `json:"expiresAt"`
}

type StateData struct {
	Settings      PlatformSettings `json:"settings"`
	Users         []LocalUser      `json:"users"`
	Tenants       []Tenant         `json:"tenants"`
	Clusters      []Cluster        `json:"clusters"`
	VMs           []VM             `json:"vms"`
	Networks      []VPCNetwork     `json:"networks"`
	FirewallRules []FirewallRule   `json:"firewallRules"`
	SSHKeys       []SSHKey         `json:"sshKeys"`
	Images        []OSImage        `json:"images"`
	Tasks         []TaskRecord     `json:"tasks"`
	AuditLogs     []AuditEvent     `json:"auditLogs"`
	NextVMID      int              `json:"nextVmid"`
}

type UsageSummary struct {
	VCPU       int `json:"vcpu"`
	MemoryGiB  int `json:"memoryGiB"`
	StorageGiB int `json:"storageGiB"`
	VMs        int `json:"vms"`
	RunningVMs int `json:"runningVMs"`
	VPCs       int `json:"vpcs"`
}

// SetupEnvConfig persists non-secret environment defaults entered during first-time setup.
// Secrets (PROXMOX_TOKEN_SECRET, SESSION_SECRET, MCP tokens) are never stored here or returned.
type SetupEnvConfig struct {
	ClusterName          string `json:"clusterName"`
	DefaultRegion        string `json:"defaultRegion"`
	DefaultStorage       string `json:"defaultStorage"`
	BackupStorage        string `json:"backupStorage"`
	DefaultBridge        string `json:"defaultBridge"`
	DefaultSubnet        string `json:"defaultSubnet"`
	AuthentikIssuer      string `json:"authentikIssuer"`
	AuthentikClientID    string `json:"authentikClientId"`
	AuthentikRedirectURI string `json:"authentikRedirectUri"`
	AuthentikGroupsClaim string `json:"authentikGroupsClaim"`
	SuperAdminGroup      string `json:"superAdminGroup"`
}

type SetupTenantSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ProxmoxPool string `json:"proxmoxPool"`
	Region      string `json:"region"`
}
