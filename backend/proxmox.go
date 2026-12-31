package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var allowedPowerActions = map[string]bool{
	"start":    true,
	"shutdown": true,
	"stop":     true,
	"reboot":   true,
	"reset":    true,
	"suspend":  true,
	"resume":   true,
}

// ProxmoxClient implements Proxmox VE REST API v2 using privilege-separated API tokens
// (PVEAPIToken=<user>@<realm>!<tokenid>=<secret>) following least-privilege pool scoping.
// No custom host daemon/agent is required on Proxmox VE nodes.
type ProxmoxClient struct {
	baseURL       string
	tokenID       string
	secret        string
	tlsSkipVerify bool
	tlsConfig     *tls.Config
	http          *http.Client
}

func buildProxmoxTLSConfig(cfg Config) *tls.Config {
	tc := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.ProxmoxTLSSkipVerify, // #nosec G402 - operator opt-in for lab/self-signed PVE certs
	}
	if cfg.ProxmoxCABundle != "" {
		pemBytes, err := os.ReadFile(cfg.ProxmoxCABundle)
		if err != nil {
			log.Printf("warning: failed to read PROXMOX_CA_BUNDLE %s: %v", cfg.ProxmoxCABundle, err)
		} else {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if pool.AppendCertsFromPEM(pemBytes) {
				tc.RootCAs = pool
				tc.InsecureSkipVerify = false
			} else {
				log.Printf("warning: PROXMOX_CA_BUNDLE %s contained no valid PEM certificates", cfg.ProxmoxCABundle)
			}
		}
	}
	return tc
}

func NewProxmoxClient(cfg Config) *ProxmoxClient {
	tc := buildProxmoxTLSConfig(cfg)
	tr := &http.Transport{
		TLSClientConfig: tc,
	}
	return &ProxmoxClient{
		baseURL:       strings.TrimRight(cfg.ProxmoxURL, "/"),
		tokenID:       cfg.ProxmoxTokenID,
		secret:        cfg.ProxmoxTokenSecret,
		tlsSkipVerify: tc.InsecureSkipVerify,
		tlsConfig:     tc,
		http: &http.Client{
			Transport: tr,
			Timeout:   30 * time.Second,
		},
	}
}

func (p *ProxmoxClient) authHeader() string {
	return fmt.Sprintf("PVEAPIToken=%s=%s", p.tokenID, p.secret)
}

func (p *ProxmoxClient) doJSON(method, path string, form url.Values, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, p.baseURL+"/api2/json"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", p.authHeader())
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("proxmox API %s %s returned HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return fmt.Errorf("decode proxmox envelope: %w", err)
		}
		if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
			return nil
		}
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			return fmt.Errorf("decode proxmox data: %w", err)
		}
	}
	return nil
}

// GetVersion checks reachability against GET /api2/json/version.
func (p *ProxmoxClient) GetVersion() (string, error) {
	var res struct {
		Version string `json:"version"`
		Release string `json:"release"`
	}
	if err := p.doJSON(http.MethodGet, "/version", nil, &res); err != nil {
		return "", err
	}
	return fmt.Sprintf("Proxmox VE %s (%s)", res.Version, res.Release), nil
}

// GetClusterStatus queries GET /api2/json/cluster/status.
func (p *ProxmoxClient) GetClusterStatus() ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, "/cluster/status", nil, &out)
	return out, err
}

// GetNodes queries GET /api2/json/nodes.
func (p *ProxmoxClient) GetNodes() ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, "/nodes", nil, &out)
	return out, err
}

// GetNodeStatus queries GET /api2/json/nodes/{node}/status.
func (p *ProxmoxClient) GetNodeStatus(node string) (map[string]any, error) {
	var out map[string]any
	err := p.doJSON(http.MethodGet, fmt.Sprintf("/nodes/%s/status", url.PathEscape(node)), nil, &out)
	return out, err
}

// GetClusterResources queries GET /api2/json/cluster/resources (optional type filter).
func (p *ProxmoxClient) GetClusterResources(resType string) ([]map[string]any, error) {
	path := "/cluster/resources"
	if resType != "" {
		path += "?type=" + url.QueryEscape(resType)
	}
	var out []map[string]any
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetPools queries GET /api2/json/pools.
func (p *ProxmoxClient) GetPools() ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, "/pools", nil, &out)
	return out, err
}

// GetPool queries GET /api2/json/pools/{pool}.
func (p *ProxmoxClient) GetPool(pool string) (map[string]any, error) {
	var out map[string]any
	err := p.doJSON(http.MethodGet, "/pools/"+url.PathEscape(pool), nil, &out)
	return out, err
}

// GetNodeStorage queries GET /api2/json/nodes/{node}/storage.
func (p *ProxmoxClient) GetNodeStorage(node string) ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, fmt.Sprintf("/nodes/%s/storage", url.PathEscape(node)), nil, &out)
	return out, err
}

// GetStorageContent lists volumes/ISOs/backups in a storage pool.
func (p *ProxmoxClient) GetStorageContent(node, storage, content string) ([]map[string]any, error) {
	path := fmt.Sprintf("/nodes/%s/storage/%s/content", url.PathEscape(node), url.PathEscape(storage))
	if content != "" {
		path += "?content=" + url.QueryEscape(content)
	}
	var out []map[string]any
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// DeleteStorageVolume deletes a backup or volume archive from storage.
func (p *ProxmoxClient) DeleteStorageVolume(node, storage, volid string) (string, error) {
	var upid string
	path := fmt.Sprintf("/nodes/%s/storage/%s/content/%s", url.PathEscape(node), url.PathEscape(storage), url.PathEscape(volid))
	err := p.doJSON(http.MethodDelete, path, nil, &upid)
	return upid, err
}

// GetNodeNetwork lists host network interfaces & bridges.
func (p *ProxmoxClient) GetNodeNetwork(node string) ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, fmt.Sprintf("/nodes/%s/network", url.PathEscape(node)), nil, &out)
	return out, err
}

// GetSDNZones lists configured Proxmox SDN zones.
func (p *ProxmoxClient) GetSDNZones() ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, "/cluster/sdn/zones", nil, &out)
	return out, err
}

// GetSDNVNets lists configured Proxmox SDN VNets.
func (p *ProxmoxClient) GetSDNVNets() ([]map[string]any, error) {
	var out []map[string]any
	err := p.doJSON(http.MethodGet, "/cluster/sdn/vnets", nil, &out)
	return out, err
}

// GetVMConfig fetches a QEMU guest's configuration.
func (p *ProxmoxClient) GetVMConfig(node string, vmid int) (map[string]any, error) {
	var out map[string]any
	path := fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetVMStatusCurrent fetches live QEMU runtime metrics.
func (p *ProxmoxClient) GetVMStatusCurrent(node string, vmid int) (map[string]any, error) {
	var out map[string]any
	path := fmt.Sprintf("/nodes/%s/qemu/%d/status/current", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetVMRRDData fetches real RRD telemetry series for a VM.
func (p *ProxmoxClient) GetVMRRDData(node string, vmid int, timeframe string) ([]map[string]any, error) {
	if timeframe == "" {
		timeframe = "hour"
	}
	var out []map[string]any
	path := fmt.Sprintf("/nodes/%s/qemu/%d/rrddata?timeframe=%s", url.PathEscape(node), vmid, url.QueryEscape(timeframe))
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetVMSnapshots fetches all snapshots for a VM.
func (p *ProxmoxClient) GetVMSnapshots(node string, vmid int) ([]map[string]any, error) {
	var out []map[string]any
	path := fmt.Sprintf("/nodes/%s/qemu/%d/snapshot", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetVMNetworkInterfaces queries the QEMU guest agent for live IPv4 addresses.
func (p *ProxmoxClient) GetVMNetworkInterfaces(node string, vmid int) ([]map[string]any, error) {
	var out struct {
		Result []map[string]any `json:"result"`
	}
	path := fmt.Sprintf("/nodes/%s/qemu/%d/agent/network-get-interfaces", url.PathEscape(node), vmid)
	if err := p.doJSON(http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Result, nil
}

// GetNodeTasks returns recent UPID tasks executed on a node.
func (p *ProxmoxClient) GetNodeTasks(node string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []map[string]any
	path := fmt.Sprintf("/nodes/%s/tasks?limit=%d", url.PathEscape(node), limit)
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// GetTaskLog fetches real log lines for a Proxmox UPID task.
func (p *ProxmoxClient) GetTaskLog(node, upid string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	var raw []struct {
		N int    `json:"n"`
		T string `json:"t"`
	}
	path := fmt.Sprintf("/nodes/%s/tasks/%s/log?limit=%d", url.PathEscape(node), url.PathEscape(upid), limit)
	if err := p.doJSON(http.MethodGet, path, nil, &raw); err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(raw))
	for _, entry := range raw {
		lines = append(lines, entry.T)
	}
	return lines, nil
}

// VerifyPoolContainsVM confirms directly against Proxmox VE that vmid resides inside
// the tenant's assigned resource pool — defense-in-depth against stale local DB mappings.
func (p *ProxmoxClient) VerifyPoolContainsVM(pool string, vmid int) (bool, error) {
	var poolInfo struct {
		Members []struct {
			VMID int    `json:"vmid"`
			Type string `json:"type"`
		} `json:"members"`
	}
	path := fmt.Sprintf("/pools/%s", url.PathEscape(pool))
	if err := p.doJSON(http.MethodGet, path, nil, &poolInfo); err != nil {
		return false, err
	}
	for _, m := range poolInfo.Members {
		if m.VMID == vmid {
			return true, nil
		}
	}
	return false, nil
}

// AuditTokenPermissions verifies least-privilege ACLs for the configured API token.
func (p *ProxmoxClient) AuditTokenPermissions() (TokenAudit, error) {
	audit := TokenAudit{
		TokenID:       p.tokenID,
		PrivSep:       true,
		IsRoot:        strings.HasPrefix(p.tokenID, "root@pam"),
		OverallStatus: "pass",
		CheckedAt:     time.Now().UTC().Format(time.RFC3339),
	}

	required := []struct {
		paths []string
		priv  string
		note  string
	}{
		{[]string{"/"}, "Sys.Audit", "Cluster version and summary reads"},
		{[]string{"/nodes"}, "Sys.Audit", "Node status and RRD telemetry"},
		{[]string{"/pool"}, "Pool.Audit", "Project resource pool scoping"},
		{[]string{"/pool"}, "Pool.Allocate", "Dynamic tenant pool provisioning"},
		{[]string{"/pool/"}, "VM.Allocate", "Project-isolated VM creation"},
		{[]string{"/pool/"}, "VM.Backup", "vzdump backup & restore"},
		{[]string{"/pool/"}, "VM.PowerMgmt", "Start / stop / reboot / reset"},
		{[]string{"/pool/"}, "VM.Snapshot", "Snapshot creation and rollback"},
		{[]string{"/pool/"}, "VM.Console", "noVNC / serial console proxy tickets"},
		{[]string{"/pool/"}, "VM.GuestAgent.Audit", "PVE 9 guest agent IP/info reads"},
		{[]string{"/storage"}, "Datastore.AllocateSpace", "Volume provisioning and resize"},
		{[]string{"/sdn", "/sdn/zones"}, "SDN.Audit", "SDN VNet & subnet inventory"},
		{[]string{"/sdn", "/sdn/zones"}, "SDN.Use", "Attach VMs to bridges & SDN VNets"},
	}

	var perms map[string]map[string]int
	if err := p.doJSON(http.MethodGet, "/access/permissions", nil, &perms); err != nil {
		return audit, err
	}

	missing := 0
	for _, req := range required {
		granted := false
		for _, candidate := range req.paths {
			if strings.HasSuffix(candidate, "/") {
				for path, m := range perms {
					if strings.HasPrefix(path, candidate) && m[req.priv] == 1 {
						granted = true
						break
					}
				}
			} else if m, ok := perms[candidate]; ok && m[req.priv] == 1 {
				granted = true
			}
			if granted {
				break
			}
		}
		if !granted {
			missing++
		}
		audit.Checks = append(audit.Checks, PermissionCheck{
			Path:    req.paths[0],
			Priv:    req.priv,
			Granted: granted,
			Note:    req.note,
		})
	}

	if audit.IsRoot || missing > 0 {
		audit.OverallStatus = "warn"
	}
	return audit, nil
}

// GetNextVMID queries GET /api2/json/cluster/nextid.
func (p *ProxmoxClient) GetNextVMID() (int, error) {
	var id int
	err := p.doJSON(http.MethodGet, "/cluster/nextid", nil, &id)
	return id, err
}

// EnsurePool creates a Proxmox resource pool if it does not already exist.
func (p *ProxmoxClient) EnsurePool(pool, comment string) error {
	var existing struct {
		PoolID string `json:"poolid"`
	}
	if err := p.doJSON(http.MethodGet, "/pools/"+url.PathEscape(pool), nil, &existing); err == nil {
		return nil
	}
	form := url.Values{}
	form.Set("poolid", pool)
	if comment != "" {
		form.Set("comment", comment)
	}
	return p.doJSON(http.MethodPost, "/pools", form, nil)
}

// CreateVM provisions a new QEMU guest inside the specified tenant resource pool.
func (p *ProxmoxClient) CreateVM(node string, vmid int, name, pool string, vcpu, memGiB, diskGiB int, storage, bridge string, extra url.Values) (string, error) {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(vmid))
	form.Set("name", name)
	if pool != "" {
		form.Set("pool", pool)
	}
	form.Set("cores", strconv.Itoa(vcpu))
	form.Set("sockets", "1")
	form.Set("memory", strconv.Itoa(memGiB*1024))
	form.Set("scsihw", "virtio-scsi-single")
	form.Set("ostype", "l26")
	form.Set("scsi0", fmt.Sprintf("%s:%d,discard=on,ssd=1", storage, diskGiB))
	form.Set("net0", fmt.Sprintf("virtio,bridge=%s,firewall=1", bridge))
	form.Set("agent", "enabled=1")
	form.Set("vga", "virtio")
	form.Set("onboot", "0")
	for k, vals := range extra {
		for _, v := range vals {
			form.Set(k, v)
		}
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(node))
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// CloneVM performs a full clone of a QEMU guest/template into the tenant's pool.
func (p *ProxmoxClient) CloneVM(node string, sourceVMID, newVMID int, name, pool, storage string) (string, error) {
	form := url.Values{}
	form.Set("newid", strconv.Itoa(newVMID))
	form.Set("name", name)
	if pool != "" {
		form.Set("pool", pool)
	}
	form.Set("full", "1")
	if storage != "" {
		form.Set("storage", storage)
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/clone", url.PathEscape(node), sourceVMID)
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// MigrateVM live-migrates a QEMU guest to targetNode.
func (p *ProxmoxClient) MigrateVM(node string, vmid int, targetNode string, online bool) (string, error) {
	form := url.Values{}
	form.Set("target", targetNode)
	if online {
		form.Set("online", "1")
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/migrate", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// DeleteVM destroys a QEMU guest and purges unreferenced disks.
func (p *ProxmoxClient) DeleteVM(node string, vmid int) (string, error) {
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d?purge=1&destroy-unreferenced-disks=1", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodDelete, path, nil, &upid)
	return upid, err
}

// UpdateVMConfig updates CPU, memory, boot order, Cloud-Init, or network settings
// and waits for the async Proxmox qmconfig task (if returned) so subsequent calls never race.
func (p *ProxmoxClient) UpdateVMConfig(node string, vmid int, params url.Values) error {
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid)
	if err := p.doJSON(http.MethodPost, path, params, &upid); err != nil {
		return err
	}
	if upid != "" && strings.HasPrefix(upid, "UPID:") {
		_, err := p.WaitForTask(node, upid, 45*time.Second)
		return err
	}
	return nil
}

// ResizeDisk expands a VM disk (e.g. disk="scsi0", size="+10G" or "80G").
func (p *ProxmoxClient) ResizeDisk(node string, vmid int, disk, size string) (string, error) {
	form := url.Values{}
	form.Set("disk", disk)
	form.Set("size", size)
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/resize", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodPut, path, form, &upid)
	return upid, err
}

// RegenerateCloudInit regenerates the VM's Cloud-Init ISO image.
func (p *ProxmoxClient) RegenerateCloudInit(node string, vmid int) error {
	path := fmt.Sprintf("/nodes/%s/qemu/%d/cloudinit", url.PathEscape(node), vmid)
	return p.doJSON(http.MethodPut, path, nil, nil)
}

// SendConsoleKey sends a key combination (e.g. "ctrl-alt-delete", "esc", "ctrl-c") to a running VM.
func (p *ProxmoxClient) SendConsoleKey(node string, vmid int, key string) error {
	form := url.Values{}
	form.Set("key", key)
	path := fmt.Sprintf("/nodes/%s/qemu/%d/sendkey", url.PathEscape(node), vmid)
	return p.doJSON(http.MethodPut, path, form, nil)
}

// VMPowerAction sends an allowlisted power command to a QEMU guest.
func (p *ProxmoxClient) VMPowerAction(node string, vmid int, action string) (string, error) {
	if !allowedPowerActions[action] {
		return "", fmt.Errorf("unsupported power action: %s", action)
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/status/%s", url.PathEscape(node), vmid, url.PathEscape(action))
	err := p.doJSON(http.MethodPost, path, nil, &upid)
	return upid, err
}

// CreateSnapshot calls POST /api2/json/nodes/{node}/qemu/{vmid}/snapshot.
func (p *ProxmoxClient) CreateSnapshot(node string, vmid int, name, description string, includeRAM bool) (string, error) {
	form := url.Values{}
	form.Set("snapname", name)
	if description != "" {
		form.Set("description", description)
	}
	if includeRAM {
		form.Set("vmstate", "1")
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/snapshot", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// RollbackSnapshot calls POST /api2/json/nodes/{node}/qemu/{vmid}/snapshot/{snap}/rollback.
func (p *ProxmoxClient) RollbackSnapshot(node string, vmid int, snapName string) (string, error) {
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/snapshot/%s/rollback", url.PathEscape(node), vmid, url.PathEscape(snapName))
	err := p.doJSON(http.MethodPost, path, nil, &upid)
	return upid, err
}

// DeleteSnapshot calls DELETE /api2/json/nodes/{node}/qemu/{vmid}/snapshot/{snap}.
func (p *ProxmoxClient) DeleteSnapshot(node string, vmid int, snapName string) (string, error) {
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu/%d/snapshot/%s", url.PathEscape(node), vmid, url.PathEscape(snapName))
	err := p.doJSON(http.MethodDelete, path, nil, &upid)
	return upid, err
}

// CreateBackup invokes vzdump on the target node.
func (p *ProxmoxClient) CreateBackup(node string, vmid int, storage, mode string) (string, error) {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(vmid))
	form.Set("storage", storage)
	form.Set("mode", mode)
	form.Set("compress", "zstd")
	var upid string
	path := fmt.Sprintf("/nodes/%s/vzdump", url.PathEscape(node))
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// RestoreBackup restores a VM from a vzdump archive (overwrite existing VM when force=true).
func (p *ProxmoxClient) RestoreBackup(node string, vmid int, archive, storage, pool string, force bool) (string, error) {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(vmid))
	form.Set("archive", archive)
	if storage != "" {
		form.Set("storage", storage)
	}
	if pool != "" {
		form.Set("pool", pool)
	}
	if force {
		form.Set("force", "1")
	}
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(node))
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// GetTaskStatus polls GET /api2/json/nodes/{node}/tasks/{upid}/status.
func (p *ProxmoxClient) GetTaskStatus(node, upid string) (map[string]any, error) {
	var out map[string]any
	path := fmt.Sprintf("/nodes/%s/tasks/%s/status", url.PathEscape(node), url.PathEscape(upid))
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
}

// WaitForTask polls a UPID until it finishes or timeout expires.
func (p *ProxmoxClient) WaitForTask(node, upid string, timeout time.Duration) (string, error) {
	if upid == "" || !strings.HasPrefix(upid, "UPID:") {
		return "OK", nil
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := p.GetTaskStatus(node, upid)
		if err != nil {
			return "", err
		}
		if s, _ := st["status"].(string); s == "stopped" {
			exit, _ := st["exitstatus"].(string)
			if exit == "OK" {
				return exit, nil
			}
			return exit, fmt.Errorf("proxmox task %s failed: %s", upid, exit)
		}
		time.Sleep(1 * time.Second)
	}
	return "running", fmt.Errorf("timed out waiting for task %s", upid)
}

// VNCProxyTicket represents the short-lived ticket returned by Proxmox vncproxy.
type VNCProxyTicket struct {
	Port   string `json:"port"`
	Ticket string `json:"ticket"`
	User   string `json:"user"`
}

// GetVNCProxy creates a short-lived noVNC ticket via POST .../vncproxy.
func (p *ProxmoxClient) GetVNCProxy(node string, vmid int) (VNCProxyTicket, error) {
	form := url.Values{}
	form.Set("websocket", "1")
	var out VNCProxyTicket
	path := fmt.Sprintf("/nodes/%s/qemu/%d/vncproxy", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodPost, path, form, &out)
	return out, err
}

// DialVNCWebSocket connects server-side to Proxmox's vncwebsocket using the configured API token.
// The browser NEVER receives PVEAPIToken or raw Proxmox credentials.
func (p *ProxmoxClient) DialVNCWebSocket(node string, vmid int, port, vncTicket string) (*websocket.Conn, error) {
	wsBase := strings.Replace(p.baseURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	q := url.Values{}
	q.Set("port", port)
	q.Set("vncticket", vncTicket)
	wsURL := fmt.Sprintf("%s/api2/json/nodes/%s/qemu/%d/vncwebsocket?%s", wsBase, url.PathEscape(node), vmid, q.Encode())

	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		TLSClientConfig:  p.tlsConfig,
		Subprotocols:     []string{"binary"},
	}
	headers := http.Header{}
	headers.Set("Authorization", p.authHeader())
	conn, _, err := dialer.Dial(wsURL, headers)
	return conn, err
}
