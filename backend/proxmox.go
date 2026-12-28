package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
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
type ProxmoxClient struct {
	baseURL string
	tokenID string
	secret  string
	http    *http.Client
}

func NewProxmoxClient(cfg Config) *ProxmoxClient {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.ProxmoxTLSSkipVerify, // #nosec G402 - operator opt-in for lab/self-signed PVE certs
		},
	}
	return &ProxmoxClient{
		baseURL: strings.TrimRight(cfg.ProxmoxURL, "/"),
		tokenID: cfg.ProxmoxTokenID,
		secret:  cfg.ProxmoxTokenSecret,
		http: &http.Client{
			Transport: tr,
			Timeout:   15 * time.Second,
		},
	}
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
	req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", p.tokenID, p.secret))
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

// GetVNCProxy creates a short-lived noVNC ticket via POST .../vncproxy.
func (p *ProxmoxClient) GetVNCProxy(node string, vmid int) (map[string]any, error) {
	form := url.Values{}
	form.Set("websocket", "1")
	var out map[string]any
	path := fmt.Sprintf("/nodes/%s/qemu/%d/vncproxy", url.PathEscape(node), vmid)
	err := p.doJSON(http.MethodPost, path, form, &out)
	return out, err
}
