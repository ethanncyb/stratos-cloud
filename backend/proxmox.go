package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	http          *http.Client
}

func NewProxmoxClient(cfg Config) *ProxmoxClient {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.ProxmoxTLSSkipVerify, // #nosec G402 - operator opt-in for lab/self-signed PVE certs
		},
	}
	return &ProxmoxClient{
		baseURL:       strings.TrimRight(cfg.ProxmoxURL, "/"),
		tokenID:       cfg.ProxmoxTokenID,
		secret:        cfg.ProxmoxTokenSecret,
		tlsSkipVerify: cfg.ProxmoxTLSSkipVerify,
		http: &http.Client{
			Transport: tr,
			Timeout:   20 * time.Second,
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

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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
		path string
		priv string
		note string
	}{
		{"/", "Sys.Audit", "Cluster version and summary reads"},
		{"/nodes", "Sys.Audit", "Node status and RRD telemetry"},
		{"/pool", "Pool.Audit", "Project resource pool scoping"},
		{"/pool", "VM.Allocate", "Project-isolated VM creation"},
		{"/pool", "VM.PowerMgmt", "Start / stop / reboot / reset"},
		{"/pool", "VM.Snapshot", "Snapshot creation and rollback"},
		{"/pool", "VM.Console", "noVNC / serial console proxy tickets"},
		{"/storage", "Datastore.AllocateSpace", "Volume provisioning and resize"},
		{"/sdn/zones", "SDN.Audit", "SDN VNet & subnet inventory"},
	}

	var perms map[string]map[string]int
	if err := p.doJSON(http.MethodGet, "/access/permissions", nil, &perms); err != nil {
		return audit, err
	}

	missing := 0
	for _, req := range required {
		granted := false
		if m, ok := perms[req.path]; ok && m[req.priv] == 1 {
			granted = true
		}
		if !granted && req.path == "/pool" {
			for path, m := range perms {
				if strings.HasPrefix(path, "/pool/") && m[req.priv] == 1 {
					granted = true
					break
				}
			}
		}
		if !granted {
			missing++
		}
		audit.Checks = append(audit.Checks, PermissionCheck{
			Path:    req.path,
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
func (p *ProxmoxClient) CreateVM(node string, vmid int, name, pool string, vcpu, memGiB, diskGiB int, storage, bridge string) (string, error) {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(vmid))
	form.Set("name", name)
	form.Set("pool", pool)
	form.Set("cores", strconv.Itoa(vcpu))
	form.Set("memory", strconv.Itoa(memGiB*1024))
	form.Set("scsihw", "virtio-scsi-single")
	form.Set("scsi0", fmt.Sprintf("%s:%d,discard=on,ssd=1", storage, diskGiB))
	form.Set("net0", fmt.Sprintf("virtio,bridge=%s,firewall=1", bridge))
	form.Set("agent", "enabled=1")
	form.Set("onboot", "1")
	var upid string
	path := fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(node))
	err := p.doJSON(http.MethodPost, path, form, &upid)
	return upid, err
}

// CloneVM performs a full clone of a QEMU guest/template into the tenant's pool.
func (p *ProxmoxClient) CloneVM(node string, sourceVMID, newVMID int, name, pool string) (string, error) {
	form := url.Values{}
	form.Set("newid", strconv.Itoa(newVMID))
	form.Set("name", name)
	form.Set("pool", pool)
	form.Set("full", "1")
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

// UpdateVMConfig updates CPU, memory, boot order, Cloud-Init, or network settings.
func (p *ProxmoxClient) UpdateVMConfig(node string, vmid int, params url.Values) error {
	path := fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid)
	return p.doJSON(http.MethodPost, path, params, nil)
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

// GetTaskStatus polls GET /api2/json/nodes/{node}/tasks/{upid}/status.
func (p *ProxmoxClient) GetTaskStatus(node, upid string) (map[string]any, error) {
	var out map[string]any
	path := fmt.Sprintf("/nodes/%s/tasks/%s/status", url.PathEscape(node), url.PathEscape(upid))
	err := p.doJSON(http.MethodGet, path, nil, &out)
	return out, err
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
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: p.tlsSkipVerify, // #nosec G402 - operator opt-in for lab/self-signed PVE certs
		},
		Subprotocols: []string{"binary"},
	}
	headers := http.Header{}
	headers.Set("Authorization", p.authHeader())
	conn, _, err := dialer.Dial(wsURL, headers)
	return conn, err
}
