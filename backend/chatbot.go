package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	mcpSubmodulePath = "integrations/proxmox-mcp-server"
	mcpSubmoduleRepo = "https://github.com/ethanncyb/proxmox-mcp-server"
	mcpServerVersion = "3.1.3"
	confirmTokenTTL  = 2 * time.Minute
)

// ChatToolResult describes a single MCP tool execution (or refusal) surfaced to the UI.
type ChatToolResult struct {
	Tool       string         `json:"tool"`
	Status     string         `json:"status"` // "ok", "denied", "error", "confirmation_required"
	Source     string         `json:"source"` // "mcp-http" or "builtin-bridge"
	Role       string         `json:"role"`
	Args       map[string]any `json:"args,omitempty"`
	Summary    string         `json:"summary"`
	DurationMs int64          `json:"durationMs"`
}

// PendingChatAction represents a destructive action awaiting explicit user confirmation.
type PendingChatAction struct {
	ID          string         `json:"id"`
	Tool        string         `json:"tool"`
	Description string         `json:"description"`
	Risk        string         `json:"risk"` // "high" or "medium"
	VMID        string         `json:"vmId"`
	VMName      string         `json:"vmName"`
	Args        map[string]any `json:"args,omitempty"`
	ExpiresAt   time.Time      `json:"expiresAt"`

	sessionID string
	userSub   string
	tenantID  string
	intent    string
	extra     string
}

type ChatConfirmStore struct {
	mu      sync.Mutex
	actions map[string]PendingChatAction
}

func NewChatConfirmStore() *ChatConfirmStore {
	return &ChatConfirmStore{actions: make(map[string]PendingChatAction)}
}

func (cs *ChatConfirmStore) Put(sess *UserSession, tenantID, intent, vmID, vmName, extra, tool, desc, risk string, args map[string]any) (PendingChatAction, error) {
	tok, err := randomURLToken(16)
	if err != nil {
		return PendingChatAction{}, err
	}
	now := time.Now()
	act := PendingChatAction{
		ID:          tok,
		Tool:        tool,
		Description: desc,
		Risk:        risk,
		VMID:        vmID,
		VMName:      vmName,
		Args:        args,
		ExpiresAt:   now.Add(confirmTokenTTL),
		sessionID:   sess.ID,
		userSub:     sess.Sub,
		tenantID:    tenantID,
		intent:      intent,
		extra:       extra,
	}
	cs.mu.Lock()
	for k, existing := range cs.actions {
		if now.After(existing.ExpiresAt) {
			delete(cs.actions, k)
		}
	}
	cs.actions[tok] = act
	cs.mu.Unlock()
	return act, nil
}

func (cs *ChatConfirmStore) Consume(id string, sess *UserSession) (PendingChatAction, error) {
	cs.mu.Lock()
	act, ok := cs.actions[id]
	if ok {
		delete(cs.actions, id)
	}
	cs.mu.Unlock()
	if !ok {
		return PendingChatAction{}, errors.New("confirmation expired or already executed")
	}
	if time.Now().After(act.ExpiresAt) {
		return PendingChatAction{}, errors.New("confirmation token expired")
	}
	if act.sessionID != sess.ID || act.userSub != sess.Sub {
		return PendingChatAction{}, errors.New("confirmation belongs to another session")
	}
	return act, nil
}

// MCPToolCatalogEntry is the tenant-safe subset of ethanncyb/proxmox-mcp-server tools surfaced to users.
type MCPToolCatalogEntry struct {
	Name        string `json:"name"`
	Category    string `json:"category"`
	MinRole     string `json:"minRole"` // "read", "operator", "admin"
	Destructive bool   `json:"destructive,omitempty"`
	Description string `json:"description"`
}

var coreMCPToolCatalog = []MCPToolCatalogEntry{
	{Name: "list_vms", Category: "qemu", MinRole: "read", Description: "List QEMU VMs scoped to your active project pool"},
	{Name: "get_vm_status", Category: "qemu", MinRole: "read", Description: "Get CPU, memory, uptime, and state of a VM"},
	{Name: "list_vm_snapshots", Category: "qemu", MinRole: "read", Description: "List snapshots for a VM"},
	{Name: "get_cluster_status", Category: "cluster", MinRole: "read", Description: "Check Proxmox cluster quorum and node health"},
	{Name: "list_nodes", Category: "nodes", MinRole: "read", Description: "List hypervisor nodes and load metrics"},
	{Name: "list_storage", Category: "storage", MinRole: "read", Description: "List storage pools and capacity usage"},
	{Name: "list_cluster_tasks", Category: "cluster", MinRole: "read", Description: "List recent Proxmox UPID tasks for your project"},
	{Name: "list_pools", Category: "pools", MinRole: "read", Description: "Inspect assigned Proxmox resource pool"},
	{Name: "start_vm", Category: "qemu", MinRole: "operator", Description: "Power on a stopped virtual machine"},
	{Name: "resume_vm", Category: "qemu", MinRole: "operator", Description: "Resume a paused virtual machine"},
	{Name: "suspend_vm", Category: "qemu", MinRole: "operator", Description: "Suspend/pause a running virtual machine"},
	{Name: "shutdown_vm", Category: "qemu", MinRole: "operator", Description: "Gracefully shut down a VM via ACPI"},
	{Name: "reboot_vm", Category: "qemu", MinRole: "operator", Description: "Gracefully reboot a VM via ACPI"},
	{Name: "clone_vm", Category: "qemu", MinRole: "operator", Description: "Clone a VM inside your project pool"},
	{Name: "migrate_vm", Category: "qemu", MinRole: "operator", Description: "Migrate a VM to another cluster node"},
	{Name: "create_vm_snapshot", Category: "qemu", MinRole: "operator", Description: "Create a snapshot of a VM"},
	{Name: "backup_vm", Category: "storage", MinRole: "operator", Description: "Create a compressed vzdump backup"},
	{Name: "stop_vm", Category: "qemu", MinRole: "operator", Destructive: true, Description: "Force-stop (hard power off) a VM"},
	{Name: "reset_vm", Category: "qemu", MinRole: "operator", Destructive: true, Description: "Hard-reset a VM"},
	{Name: "rollback_vm_snapshot", Category: "qemu", MinRole: "operator", Destructive: true, Description: "Roll back a VM to an earlier snapshot"},
	{Name: "delete_vm", Category: "qemu", MinRole: "admin", Destructive: true, Description: "Permanently delete a VM and its disks"},
}

// MCPClient talks to ethanncyb/proxmox-mcp-server over Streamable HTTP (/mcp).
type MCPClient struct {
	enabled       bool
	serverURL     string
	tokenDefault  string
	tokenRead     string
	tokenOperator string
	tokenAdmin    string
	httpClient    *http.Client
	reqSeq        atomic.Int64
}

func NewMCPClient(cfg Config) *MCPClient {
	return &MCPClient{
		enabled:       cfg.MCPEnabled,
		serverURL:     strings.TrimRight(cfg.MCPServerURL, "/"),
		tokenDefault:  cfg.MCPAuthToken,
		tokenRead:     cfg.MCPAuthTokenRead,
		tokenOperator: cfg.MCPAuthTokenOperator,
		tokenAdmin:    cfg.MCPAuthTokenAdmin,
		httpClient:    &http.Client{Timeout: 60 * time.Second},
	}
}

func mcpRoleForSession(sess *UserSession) string {
	switch sess.Role {
	case "super_admin", "tenant_admin":
		return "admin"
	case "operator":
		return "operator"
	default:
		return "read"
	}
}

func (m *MCPClient) tokenForRole(role string) string {
	switch role {
	case "admin":
		if m.tokenAdmin != "" {
			return m.tokenAdmin
		}
	case "operator":
		if m.tokenOperator != "" {
			return m.tokenOperator
		}
	case "read":
		if m.tokenRead != "" {
			return m.tokenRead
		}
	}
	return m.tokenDefault
}

func (m *MCPClient) HealthCheck(ctx context.Context) (bool, string) {
	if !m.enabled || m.serverURL == "" {
		return false, "unconfigured"
	}
	u, err := url.Parse(m.serverURL)
	if err != nil {
		return false, "invalid_url"
	}
	u.Path = "/healthz"
	u.RawQuery = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false, "error"
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return false, "unreachable"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, "connected"
	}
	return false, fmt.Sprintf("http_%d", resp.StatusCode)
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (m *MCPClient) rpcPost(ctx context.Context, role, sessionID string, payload map[string]any) (mcpRPCResponse, string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return mcpRPCResponse{}, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.serverURL, bytes.NewReader(body))
	if err != nil {
		return mcpRPCResponse{}, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if tok := m.tokenForRole(role); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return mcpRPCResponse{}, "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return mcpRPCResponse{}, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mcpRPCResponse{}, "", fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	nextSess := resp.Header.Get("Mcp-Session-Id")
	if nextSess == "" {
		nextSess = sessionID
	}

	// Support both plain JSON responses and Streamable HTTP SSE ("data: {...}") frames.
	jsonPayload := bytes.TrimSpace(raw)
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") || bytes.HasPrefix(jsonPayload, []byte("event:")) || bytes.HasPrefix(jsonPayload, []byte("data:")) {
		lines := strings.Split(string(raw), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			ln := strings.TrimSpace(lines[i])
			if strings.HasPrefix(ln, "data:") {
				cand := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
				if cand != "" && cand != "[DONE]" {
					jsonPayload = []byte(cand)
					break
				}
			}
		}
	}

	var out mcpRPCResponse
	if err := json.Unmarshal(jsonPayload, &out); err != nil {
		return mcpRPCResponse{}, nextSess, fmt.Errorf("invalid MCP JSON-RPC response: %w", err)
	}
	if out.Error != nil {
		return out, nextSess, fmt.Errorf("MCP error %d: %s", out.Error.Code, out.Error.Message)
	}
	return out, nextSess, nil
}

// closeSession sends a best-effort DELETE /mcp to release server-side session state.
func (m *MCPClient) closeSession(ctx context.Context, role, sessionID string) {
	if sessionID == "" || m.serverURL == "" {
		return
	}
	delCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, m.serverURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Mcp-Session-Id", sessionID)
	if tok := m.tokenForRole(role); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if resp, err := m.httpClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// CallTool performs an MCP Streamable HTTP session handshake and calls a single tool using
// the bearer token scoped to the caller's role (read, operator, or admin).
func (m *MCPClient) CallTool(ctx context.Context, role, toolName string, args map[string]any) (string, error) {
	if !m.enabled || m.serverURL == "" {
		return "", errors.New("MCP_SERVER_URL is not configured")
	}
	if args == nil {
		args = map[string]any{}
	}
	initID := m.reqSeq.Add(1)
	_, sessID, err := m.rpcPost(ctx, role, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      initID,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "stratos-cloud-copilot", "version": "1.0.0"},
		},
	})
	if err != nil {
		return "", err
	}
	defer m.closeSession(ctx, role, sessID)

	// Best-effort initialized notification
	_, _, _ = m.rpcPost(ctx, role, sessID, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})

	callID := m.reqSeq.Add(1)
	resp, _, err := m.rpcPost(ctx, role, sessID, map[string]any{
		"jsonrpc": "2.0",
		"id":      callID,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if err != nil {
		return "", err
	}

	var toolRes struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(resp.Result, &toolRes); err != nil {
		return string(resp.Result), nil
	}
	var parts []string
	for _, c := range toolRes.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if toolRes.IsError {
		if text == "" {
			text = "tool returned error"
		}
		return "", errors.New(text)
	}
	return text, nil
}

// ListTools fetches the tool list from the live MCP server using the caller's role token.
func (m *MCPClient) ListTools(ctx context.Context, role string) ([]string, error) {
	if !m.enabled || m.serverURL == "" {
		return nil, errors.New("MCP_SERVER_URL is not configured")
	}
	initID := m.reqSeq.Add(1)
	_, sessID, err := m.rpcPost(ctx, role, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      initID,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "stratos-cloud-copilot", "version": "1.0.0"},
		},
	})
	if err != nil {
		return nil, err
	}
	defer m.closeSession(ctx, role, sessID)
	_, _, _ = m.rpcPost(ctx, role, sessID, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	listID := m.reqSeq.Add(1)
	resp, _, err := m.rpcPost(ctx, role, sessID, map[string]any{
		"jsonrpc": "2.0",
		"id":      listID,
		"method":  "tools/list",
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Tools))
	for _, t := range out.Tools {
		names = append(names, t.Name)
	}
	return names, nil
}

func (s *Server) handleChatStatus(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	mcpConnected, mcpState := s.mcp.HealthCheck(ctx)
	llmConfigured := s.cfg.ChatLLMBaseURL != "" && s.cfg.ChatLLMAPIKey != ""
	mode := "builtin"
	if llmConfigured {
		mode = "llm"
	}
	role := mcpRoleForSession(sess)

	allowedTools := 0
	for _, t := range coreMCPToolCatalog {
		if roleAllowsTool(role, t.MinRole) {
			allowedTools++
		}
	}
	totalTools := 374
	if mcpConnected {
		if liveTools, err := s.mcp.ListTools(ctx, role); err == nil && len(liveTools) > 0 {
			totalTools = len(liveTools)
			allowedTools = len(liveTools)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":         s.cfg.MCPEnabled,
		"mcpConnected":    mcpConnected,
		"mcpState":        mcpState,
		"mcpServerUrl":    s.cfg.MCPServerURL,
		"mcpRepo":         mcpSubmoduleRepo,
		"mcpSubmodule":    mcpSubmodulePath,
		"mcpVersion":      mcpServerVersion,
		"mcpTotalTools":   totalTools,
		"effectiveRole":   role,
		"allowedCoreTool": allowedTools,
		"assistantMode":   mode,
		"llmModel":        s.cfg.ChatLLMModel,
		"catalog":         coreMCPToolCatalog,
		"suggestions": []string{
			"List my VMs",
			"Check cluster status",
			"Check quota usage",
			"List recent tasks",
			"List MCP tools",
		},
	})
}

func roleAllowsTool(effectiveRole, minRole string) bool {
	rank := map[string]int{"read": 1, "operator": 2, "admin": 3}
	return rank[effectiveRole] >= rank[minRole]
}

type parsedIntent struct {
	Intent string
	Target string // VM name, ID, or VMID text
	Extra  string // snapshot name, clone name, or target node
}

var (
	reSnapAs     = regexp.MustCompile(`(?i)snapshot\s+([a-z0-9._-]+)\s+(?:as|named|called)\s+([a-z0-9._-]+)`)
	reSnapOn     = regexp.MustCompile(`(?i)snapshot\s+([a-z0-9._-]+)\s+(?:on|for|of)\s+([a-z0-9._-]+)`)
	reRollback   = regexp.MustCompile(`(?i)rollback\s+([a-z0-9._-]+)\s+to\s+([a-z0-9._-]+)`)
	reClone      = regexp.MustCompile(`(?i)clone\s+([a-z0-9._-]+)(?:\s+(?:as|to|named)\s+([a-z0-9._-]+))?`)
	reMigrate    = regexp.MustCompile(`(?i)migrate\s+([a-z0-9._-]+)\s+to\s+([a-z0-9._-]+)`)
	rePower      = regexp.MustCompile(`(?i)\b(start|stop|force[- ]stop|shutdown|shut\s+down|reboot|restart|reset|pause|suspend|resume|delete|destroy|remove|backup|status\s+of|inspect|snapshots\s+(?:of|for)|list\s+snapshots\s+(?:of|for))\s+(?:vm\s+|instance\s+)?([a-z0-9._-]+)`)
	reBackupOnly = regexp.MustCompile(`(?i)\bbackup\s+(?:vm\s+|instance\s+)?([a-z0-9._-]+)`)
	reTokenWord  = regexp.MustCompile(`[^a-z0-9._-]+`)
)

func parseNaturalLanguageIntent(msg string) parsedIntent {
	text := strings.TrimSpace(msg)
	low := strings.ToLower(text)

	if low == "help" || strings.Contains(low, "what can you do") || strings.Contains(low, "commands") {
		return parsedIntent{Intent: "help"}
	}
	if strings.Contains(low, "mcp tool") || strings.Contains(low, "list tool") || strings.Contains(low, "available tool") {
		return parsedIntent{Intent: "list_mcp_tools"}
	}
	if strings.Contains(low, "quota") || strings.Contains(low, "usage") && !strings.Contains(low, "vm ") {
		return parsedIntent{Intent: "check_quotas"}
	}
	if strings.Contains(low, "cluster") || strings.Contains(low, "nodes") || strings.Contains(low, "health") {
		return parsedIntent{Intent: "get_cluster_status"}
	}
	if strings.Contains(low, "storage") {
		return parsedIntent{Intent: "list_storage"}
	}
	if strings.Contains(low, "task") || strings.Contains(low, "upid") {
		return parsedIntent{Intent: "list_tasks"}
	}
	if m := reSnapAs.FindStringSubmatch(text); len(m) == 3 {
		return parsedIntent{Intent: "create_vm_snapshot", Target: m[1], Extra: m[2]}
	}
	if m := reSnapOn.FindStringSubmatch(text); len(m) == 3 {
		return parsedIntent{Intent: "create_vm_snapshot", Target: m[2], Extra: m[1]}
	}
	if m := reRollback.FindStringSubmatch(text); len(m) == 3 {
		return parsedIntent{Intent: "rollback_vm_snapshot", Target: m[1], Extra: m[2]}
	}
	if m := reMigrate.FindStringSubmatch(text); len(m) == 3 {
		return parsedIntent{Intent: "migrate_vm", Target: m[1], Extra: m[2]}
	}
	if m := reClone.FindStringSubmatch(text); len(m) >= 2 {
		return parsedIntent{Intent: "clone_vm", Target: m[1], Extra: m[2]}
	}
	if m := reBackupOnly.FindStringSubmatch(text); len(m) == 2 && m[1] != "list" && m[1] != "jobs" {
		return parsedIntent{Intent: "backup_vm", Target: m[1]}
	}
	if m := rePower.FindStringSubmatch(text); len(m) == 3 {
		verb := strings.ToLower(m[1])
		target := m[2]
		if target == "my" || target == "all" || target == "the" || target == "vms" {
			return parsedIntent{Intent: "list_vms"}
		}
		switch {
		case verb == "start":
			return parsedIntent{Intent: "start_vm", Target: target}
		case verb == "stop" || verb == "force-stop" || verb == "force stop":
			return parsedIntent{Intent: "stop_vm", Target: target}
		case verb == "shutdown" || verb == "shut down":
			return parsedIntent{Intent: "shutdown_vm", Target: target}
		case verb == "reboot" || verb == "restart":
			return parsedIntent{Intent: "reboot_vm", Target: target}
		case verb == "reset":
			return parsedIntent{Intent: "reset_vm", Target: target}
		case verb == "pause" || verb == "suspend":
			return parsedIntent{Intent: "suspend_vm", Target: target}
		case verb == "resume":
			return parsedIntent{Intent: "resume_vm", Target: target}
		case verb == "delete" || verb == "destroy" || verb == "remove":
			return parsedIntent{Intent: "delete_vm", Target: target}
		case strings.HasPrefix(verb, "status") || verb == "inspect":
			return parsedIntent{Intent: "get_vm_status", Target: target}
		case strings.Contains(verb, "snapshot"):
			return parsedIntent{Intent: "list_vm_snapshots", Target: target}
		}
	}
	if strings.Contains(low, "list") || strings.Contains(low, "show") || strings.Contains(low, "my vm") || strings.Contains(low, "instances") || strings.Contains(low, "running") {
		return parsedIntent{Intent: "list_vms"}
	}
	return parsedIntent{Intent: "help"}
}

// resolveIntentWithLLM optionally uses an OpenAI-compatible chat/tools endpoint to parse
// freeform requests into a structured intent that STILL passes through our RBAC + tenant gates.
func (s *Server) resolveIntentWithLLM(ctx context.Context, msg string, tenantVMs []VM) (parsedIntent, bool) {
	if s.cfg.ChatLLMBaseURL == "" || s.cfg.ChatLLMAPIKey == "" {
		return parsedIntent{}, false
	}
	vmNames := make([]string, 0, len(tenantVMs))
	for _, v := range tenantVMs {
		vmNames = append(vmNames, fmt.Sprintf("%s (vmid=%d, status=%s, node=%s)", v.Name, v.VMID, v.Status, v.Node))
	}
	sysPrompt := fmt.Sprintf(
		"You are a Proxmox cloud intent router. Classify the user request into STRICT JSON with keys: intent, target, extra. "+
			"Allowed intents: list_vms, get_vm_status, list_vm_snapshots, get_cluster_status, list_storage, check_quotas, list_tasks, list_mcp_tools, "+
			"start_vm, stop_vm, shutdown_vm, reboot_vm, reset_vm, suspend_vm, resume_vm, create_vm_snapshot, rollback_vm_snapshot, backup_vm, clone_vm, migrate_vm, delete_vm, help. "+
			"Active tenant VMs: [%s]. Return ONLY raw JSON.",
		strings.Join(vmNames, "; "),
	)
	reqBody, _ := json.Marshal(map[string]any{
		"model":       s.cfg.ChatLLMModel,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": msg},
		},
	})
	endpoint := s.cfg.ChatLLMBaseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return parsedIntent{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.ChatLLMAPIKey)
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return parsedIntent{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return parsedIntent{}, false
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
		return parsedIntent{}, false
	}
	raw := strings.TrimSpace(out.Choices[0].Message.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)
	var pi parsedIntent
	if err := json.Unmarshal([]byte(raw), &pi); err != nil || pi.Intent == "" {
		return parsedIntent{}, false
	}
	return pi, true
}

func sanitizeSnapName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = reTokenWord.ReplaceAllString(s, "-")
	return strings.Trim(s, "-.")
}

func (s *Server) findVMAnyTenantLocked(target string) *VM {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		return nil
	}
	num, isNum := strconv.Atoi(t)
	for i := range s.store.data.VMs {
		vm := &s.store.data.VMs[i]
		if strings.ToLower(vm.ID) == t || strings.ToLower(vm.Name) == t {
			return vm
		}
		if isNum == nil && vm.VMID == num {
			return vm
		}
	}
	// Prefix match for convenience (e.g., "ml-gpu")
	for i := range s.store.data.VMs {
		vm := &s.store.data.VMs[i]
		if strings.Contains(strings.ToLower(vm.Name), t) {
			return vm
		}
	}
	return nil
}

func (s *Server) auditChat(tenantID string, sess *UserSession, action, resID, resName, result, detail, ip string) {
	s.store.AddAudit(AuditEvent{
		TenantID:     tenantID,
		ActorEmail:   sess.Email,
		ActorSub:     sess.Sub,
		Role:         sess.Role,
		Action:       action,
		ResourceType: "mcp_chat",
		ResourceID:   resID,
		ResourceName: resName,
		SourceIP:     ip,
		Result:       result,
		Detail:       detail,
	})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !s.cfg.MCPEnabled {
		writeError(w, http.StatusForbidden, "MCP Copilot is disabled on this server")
		return
	}
	var req struct {
		Message         string `json:"message"`
		ConfirmActionID string `json:"confirmActionId"`
		CancelActionID  string `json:"cancelActionId"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid chat request")
		return
	}
	ip := clientIP(r)
	effRole := mcpRoleForSession(sess)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	mcpConnected, mcpState := s.mcp.HealthCheck(ctx)
	source := "builtin-bridge"
	if mcpConnected {
		source = "mcp-http"
	}

	if req.CancelActionID != "" {
		_, _ = s.chatConfirm.Consume(req.CancelActionID, sess)
		writeJSON(w, http.StatusOK, map[string]any{
			"reply":     "Cancelled pending action. No changes were made to your Proxmox resources.",
			"actions":   []ChatToolResult{},
			"mcpState":  mcpState,
			"mode":      source,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
		return
	}

	var intent parsedIntent
	confirmed := false
	assistantMode := "builtin"

	if req.ConfirmActionID != "" {
		act, err := s.chatConfirm.Consume(req.ConfirmActionID, sess)
		if err != nil {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		if !s.canAccessTenant(sess, act.tenantID) {
			writeError(w, http.StatusForbidden, "Project access denied for confirmed action")
			return
		}
		intent = parsedIntent{Intent: act.intent, Target: act.VMID, Extra: act.extra}
		confirmed = true
	} else {
		msg := strings.TrimSpace(req.Message)
		if msg == "" {
			writeError(w, http.StatusBadRequest, "Message cannot be empty")
			return
		}
		s.store.mu.RLock()
		var tenantVMs []VM
		for _, v := range s.store.data.VMs {
			if v.TenantID == sess.ActiveTenantID {
				tenantVMs = append(tenantVMs, v)
			}
		}
		s.store.mu.RUnlock()

		if llmIntent, ok := s.resolveIntentWithLLM(ctx, msg, tenantVMs); ok {
			intent = llmIntent
			assistantMode = "llm"
		} else {
			intent = parseNaturalLanguageIntent(msg)
		}
	}

	start := time.Now()
	actions := []ChatToolResult{}
	var pending *PendingChatAction
	var reply string

	callLiveMCP := func(tool string, args map[string]any) (string, bool) {
		if !mcpConnected {
			return "", false
		}
		out, err := s.mcp.CallTool(ctx, effRole, tool, args)
		if err != nil {
			actions = append(actions, ChatToolResult{
				Tool: tool, Status: "error", Source: "mcp-http", Role: effRole,
				Args: args, Summary: err.Error(), DurationMs: time.Since(start).Milliseconds(),
			})
			return err.Error(), false
		}
		return out, true
	}

	switch intent.Intent {
	case "help":
		reply = fmt.Sprintf(
			"**Stratos Copilot** is powered by `ethanncyb/proxmox-mcp-server` (v%s, 374 tools).\n\n"+
				"Your effective MCP role: `%s` (project pool scoped).\n\n"+
				"Try commands like:\n"+
				"- `List my VMs` or `Status of <vm>`\n"+
				"- `Check cluster status` or `Check quota usage` or `List storage`\n"+
				"- `Start <vm>`, `Shutdown <vm>`, `Reboot <vm>`, `Pause <vm>`, `Resume <vm>`\n"+
				"- `Snapshot <vm> as pre-upgrade` or `List snapshots of <vm>`\n"+
				"- `Backup <vm>` or `Clone <vm> as <new-name>` or `Migrate <vm> to <node>`\n"+
				"- `Delete <vm>` (requires confirmation card, Admin role only)\n"+
				"- `List MCP tools`",
			mcpServerVersion, effRole,
		)
	case "list_mcp_tools":
		if mcpConnected {
			if names, err := s.mcp.ListTools(ctx, effRole); err == nil {
				preview := names
				if len(preview) > 24 {
					preview = preview[:24]
				}
				actions = append(actions, ChatToolResult{
					Tool: "tools/list", Status: "ok", Source: "mcp-http", Role: effRole,
					Summary: fmt.Sprintf("Retrieved %d live tools for role '%s'", len(names), effRole), DurationMs: time.Since(start).Milliseconds(),
				})
				reply = fmt.Sprintf("Live **`proxmox-mcp-server`** reports **%d tools** permitted for role `%s`.\n\nSample: `%s`", len(names), effRole, strings.Join(preview, "`, `"))
				break
			}
		}
		var allowed []string
		for _, t := range coreMCPToolCatalog {
			if roleAllowsTool(effRole, t.MinRole) {
				allowed = append(allowed, fmt.Sprintf("- `%s` (%s) — %s", t.Name, t.Category, t.Description))
			}
		}
		actions = append(actions, ChatToolResult{
			Tool: "tools/list", Status: "ok", Source: "builtin-bridge", Role: effRole,
			Summary: fmt.Sprintf("%d core tools mapped (374 total in submodule)", len(allowed)), DurationMs: time.Since(start).Milliseconds(),
		})
		reply = fmt.Sprintf("**Available MCP Tools for role `%s`** (from `%s`):\n%s", effRole, mcpSubmodulePath, strings.Join(allowed, "\n"))

	case "list_vms":
		s.store.mu.RLock()
		var lines []string
		for _, vm := range s.store.data.VMs {
			if vm.TenantID == sess.ActiveTenantID {
				lines = append(lines, fmt.Sprintf("- **%s** (`#%d`, `%s`) — `%s` · %d vCPU / %d GiB · %s", vm.Name, vm.VMID, vm.Node, vm.Status, vm.VCPU, vm.MemoryGiB, vm.IPAddress))
			}
		}
		tenant := s.findTenantLocked(sess.ActiveTenantID)
		poolName := "active-pool"
		if tenant != nil {
			poolName = tenant.ProxmoxPool
		}
		s.store.mu.RUnlock()

		args := map[string]any{"pool": poolName}
		if mcpConnected {
			if raw, ok := callLiveMCP("get_cluster_resources", map[string]any{"type": "vm"}); ok {
				var env struct {
					Data []map[string]any `json:"data"`
				}
				if json.Unmarshal([]byte(raw), &env) == nil && len(env.Data) > 0 {
					liveLines := []string{}
					for _, item := range env.Data {
						if asInt(item, "template") == 1 {
							continue
						}
						itemPool := asString(item, "pool")
						if poolName != "" && itemPool != poolName {
							continue
						}
						if poolName == "" && itemPool != "" {
							continue
						}
						liveLines = append(liveLines, fmt.Sprintf("- **%s** (`#%d`, `%s`) — `%s` · %d vCPU / %d GiB · CPU %.1f%%",
							asString(item, "name"), asInt(item, "vmid"), asString(item, "node"), asString(item, "status"),
							asInt(item, "maxcpu"), int(bytesToGiB(asFloat(item, "maxmem"))), asFloat(item, "cpu")*100))
					}
					lines = liveLines
				}
			}
		}
		actions = append(actions, ChatToolResult{
			Tool: "list_vms", Status: "ok", Source: source, Role: effRole, Args: args,
			Summary: fmt.Sprintf("Listed %d VMs in %s", len(lines), poolName), DurationMs: time.Since(start).Milliseconds(),
		})
		if len(lines) == 0 {
			reply = fmt.Sprintf("No virtual machines found in project pool `%s`.", poolName)
		} else {
			reply = fmt.Sprintf("**%d Virtual Machine(s)** in `%s`:\n%s", len(lines), poolName, strings.Join(lines, "\n"))
		}

	case "check_quotas":
		s.store.mu.RLock()
		tenant := s.findTenantLocked(sess.ActiveTenantID)
		if tenant == nil {
			s.store.mu.RUnlock()
			reply = "Active project not found."
			break
		}
		usage := s.store.ComputeUsage(tenant.ID)
		q := tenant.Quota
		tName, pool := tenant.Name, tenant.ProxmoxPool
		s.store.mu.RUnlock()

		actions = append(actions, ChatToolResult{
			Tool: "get_pool", Status: "ok", Source: source, Role: effRole, Args: map[string]any{"poolid": pool},
			Summary: fmt.Sprintf("Read quota & utilization for %s", pool), DurationMs: time.Since(start).Milliseconds(),
		})
		reply = fmt.Sprintf(
			"**Quota Utilization — %s** (`%s`):\n"+
				"- **VMs**: %d / %d (%d running)\n"+
				"- **vCPU**: %d / %d\n"+
				"- **Memory**: %d / %d GiB\n"+
				"- **Storage**: %d / %d GiB\n"+
				"- **VPCs**: %d / %d",
			tName, pool, usage.VMs, q.VMs, usage.RunningVMs, usage.VCPU, q.VCPU, usage.MemoryGiB, q.MemoryGiB, usage.StorageGiB, q.StorageGiB, usage.VPCs, q.VPCs,
		)

	case "get_cluster_status":
		s.store.mu.RLock()
		var lines []string
		for _, c := range s.store.data.Clusters {
			lines = append(lines, fmt.Sprintf("- **%s** (`%s`, `%s`) — status: `%s`, quorum: `%v`, nodes: %d", c.Name, c.Version, c.Region, c.Status, c.Quorum, len(c.Nodes)))
			for _, n := range c.Nodes {
				lines = append(lines, fmt.Sprintf("  - `%s`: `%s` · CPU %.1f%% · RAM %d/%d GB · %d VMs", n.Name, n.Status, n.CPUUsage, n.MemUsedGB, n.MemTotalGB, n.VMCount))
			}
		}
		s.store.mu.RUnlock()
		if mcpConnected {
			if raw, ok := callLiveMCP("list_nodes", map[string]any{}); ok {
				var env struct {
					Data []map[string]any `json:"data"`
				}
				if json.Unmarshal([]byte(raw), &env) == nil && len(env.Data) > 0 {
					liveLines := []string{}
					for _, n := range env.Data {
						liveLines = append(liveLines, fmt.Sprintf("- **%s** — `%s` · CPU %.1f%% (%d cores) · RAM %.1f/%.1f GB",
							asString(n, "node"), asString(n, "status"), asFloat(n, "cpu")*100, asInt(n, "maxcpu"),
							bytesToGiB(asFloat(n, "mem")), bytesToGiB(asFloat(n, "maxmem"))))
					}
					lines = liveLines
				}
			}
		}
		actions = append(actions, ChatToolResult{
			Tool: "get_cluster_status", Status: "ok", Source: source, Role: effRole,
			Summary: "Inspected cluster quorum and hypervisor nodes", DurationMs: time.Since(start).Milliseconds(),
		})
		reply = "**Cluster Health:**\n" + strings.Join(lines, "\n")

	case "list_storage":
		s.store.mu.RLock()
		var lines []string
		for _, c := range s.store.data.Clusters {
			for _, sp := range c.StoragePools {
				pct := 0
				if sp.TotalGiB > 0 {
					pct = int((float64(sp.UsedGiB) / float64(sp.TotalGiB)) * 100)
				}
				lines = append(lines, fmt.Sprintf("- **%s** (`%s`, %s) — %d / %d GiB (%d%%)", sp.Name, sp.Type, sp.Content, sp.UsedGiB, sp.TotalGiB, pct))
			}
		}
		s.store.mu.RUnlock()
		if mcpConnected {
			if raw, ok := callLiveMCP("list_storage", map[string]any{}); ok {
				var env struct {
					Data []map[string]any `json:"data"`
				}
				if json.Unmarshal([]byte(raw), &env) == nil && len(env.Data) > 0 {
					liveLines := []string{}
					for _, sp := range env.Data {
						liveLines = append(liveLines, fmt.Sprintf("- **%s** (`%s`, %s)",
							asString(sp, "storage"), asString(sp, "type"), asString(sp, "content")))
					}
					lines = liveLines
				}
			}
		}
		actions = append(actions, ChatToolResult{
			Tool: "list_storage", Status: "ok", Source: source, Role: effRole,
			Summary: fmt.Sprintf("Listed %d storage pools", len(lines)), DurationMs: time.Since(start).Milliseconds(),
		})
		reply = "**Storage Pools:**\n" + strings.Join(lines, "\n")

	case "list_tasks":
		s.store.mu.RLock()
		var lines []string
		for _, t := range s.store.data.Tasks {
			if t.TenantID == sess.ActiveTenantID {
				lines = append(lines, fmt.Sprintf("- `%s` on **%s** — `%s` (%s)", t.Action, t.VMName, t.Status, t.ActorEmail))
				if len(lines) >= 8 {
					break
				}
			}
		}
		s.store.mu.RUnlock()
		actions = append(actions, ChatToolResult{
			Tool: "list_cluster_tasks", Status: "ok", Source: source, Role: effRole,
			Summary: fmt.Sprintf("Fetched %d recent project tasks", len(lines)), DurationMs: time.Since(start).Milliseconds(),
		})
		if len(lines) == 0 {
			reply = "No recent tasks recorded in your active project."
		} else {
			reply = "**Recent Tasks (UPID):**\n" + strings.Join(lines, "\n")
		}

	default:
		// All VM-targeted intents go through STRICT tenant isolation + RBAC gates first!
		s.store.mu.Lock()
		vm := s.findVMAnyTenantLocked(intent.Target)
		if vm == nil {
			s.store.mu.Unlock()
			reply = fmt.Sprintf("I couldn't find a virtual machine matching `%s` in your active project. Try `List my VMs` to see exact names and VMIDs.", intent.Target)
			break
		}
		if !s.canAccessTenant(sess, vm.TenantID) {
			s.auditChat(vm.TenantID, sess, "chat.tool.denied", vm.ID, vm.Name, "denied",
				fmt.Sprintf("Blocked cross-tenant chatbot command '%s' targeting %s", intent.Intent, vm.Name), ip)
			_ = s.store.saveLocked()
			s.store.mu.Unlock()
			actions = append(actions, ChatToolResult{
				Tool: intent.Intent, Status: "denied", Source: source, Role: effRole,
				Args: map[string]any{"vm": intent.Target}, Summary: "Cross-tenant project boundary violation blocked", DurationMs: time.Since(start).Milliseconds(),
			})
			reply = fmt.Sprintf("Access denied: `%s` belongs to another project pool. Stratos Copilot strictly enforces tenant isolation and logged this attempt.", intent.Target)
			break
		}
		if vm.TenantID != sess.ActiveTenantID && sess.Role != "super_admin" {
			s.auditChat(vm.TenantID, sess, "chat.tool.denied", vm.ID, vm.Name, "denied", "Target VM outside active tenant context", ip)
			_ = s.store.saveLocked()
			s.store.mu.Unlock()
			reply = "Please switch to the project containing that VM first."
			break
		}

		// Read-only VM intents
		if intent.Intent == "get_vm_status" {
			vCopy := *vm
			s.store.mu.Unlock()
			args := map[string]any{"node": vCopy.Node, "vmid": vCopy.VMID}
			if mcpConnected {
				if raw, ok := callLiveMCP("get_vm_status", args); ok {
					var env struct {
						Data map[string]any `json:"data"`
					}
					if json.Unmarshal([]byte(raw), &env) == nil && env.Data != nil {
						vCopy.Status = firstNonEmpty(asString(env.Data, "status"), vCopy.Status)
						vCopy.CPUUsagePct = round1(asFloat(env.Data, "cpu") * 100)
						if mm := asFloat(env.Data, "maxmem"); mm > 0 {
							vCopy.MemUsagePct = round1((asFloat(env.Data, "mem") / mm) * 100)
						}
						vCopy.UptimeSec = asInt64(env.Data, "uptime")
					}
				}
			}
			actions = append(actions, ChatToolResult{
				Tool: "get_vm_status", Status: "ok", Source: source, Role: effRole, Args: args,
				Summary: fmt.Sprintf("VM %s is %s", vCopy.Name, vCopy.Status), DurationMs: time.Since(start).Milliseconds(),
			})
			reply = fmt.Sprintf(
				"**%s** (`#%d`, `%s`)\n- **State**: `%s` · **OS**: %s\n- **CPU / RAM**: %.1f%% (%d vCPU) / %.1f%% (%d GiB)\n- **IP**: `%s` · **Snapshots**: %d · **Backups**: %d",
				vCopy.Name, vCopy.VMID, vCopy.Node, vCopy.Status, vCopy.OS, vCopy.CPUUsagePct, vCopy.VCPU, vCopy.MemUsagePct, vCopy.MemoryGiB, vCopy.IPAddress, len(vCopy.Snapshots), len(vCopy.Backups),
			)
			break
		}
		if intent.Intent == "list_vm_snapshots" {
			vCopy := *vm
			s.store.mu.Unlock()
			args := map[string]any{"node": vCopy.Node, "vmid": vCopy.VMID}
			if mcpConnected {
				if raw, ok := callLiveMCP("list_vm_snapshots", args); ok {
					var env struct {
						Data []map[string]any `json:"data"`
					}
					if json.Unmarshal([]byte(raw), &env) == nil {
						liveSnaps := []VMSnapshot{}
						for _, rs := range env.Data {
							snName := asString(rs, "name")
							if snName == "" || snName == "current" {
								continue
							}
							liveSnaps = append(liveSnaps, VMSnapshot{
								ID: snName, Name: snName, Description: asString(rs, "description"),
								IncludeRAM: asInt(rs, "vmstate") == 1, CreatedBy: "proxmox",
							})
						}
						vCopy.Snapshots = liveSnaps
					}
				}
			}
			actions = append(actions, ChatToolResult{
				Tool: "list_vm_snapshots", Status: "ok", Source: source, Role: effRole, Args: args,
				Summary: fmt.Sprintf("Found %d snapshots", len(vCopy.Snapshots)), DurationMs: time.Since(start).Milliseconds(),
			})
			if len(vCopy.Snapshots) == 0 {
				reply = fmt.Sprintf("VM **%s** has no snapshots yet. Try `Snapshot %s as pre-upgrade`.", vCopy.Name, vCopy.Name)
			} else {
				var lines []string
				for _, sn := range vCopy.Snapshots {
					lines = append(lines, fmt.Sprintf("- **%s** (%.1f GiB) — %s", sn.Name, sn.SizeGiB, sn.CreatedBy))
				}
				reply = fmt.Sprintf("**Snapshots for %s (`#%d`):**\n%s", vCopy.Name, vCopy.VMID, strings.Join(lines, "\n"))
			}
			break
		}

		// Check RBAC for mutating / destructive intents
		minRole := "operator"
		isDestructive := false
		switch intent.Intent {
		case "delete_vm":
			minRole = "admin"
			isDestructive = true
		case "stop_vm", "reset_vm", "rollback_vm_snapshot":
			isDestructive = true
		}

		if !roleAllowsTool(effRole, minRole) {
			s.auditChat(vm.TenantID, sess, "chat.tool.denied", vm.ID, vm.Name, "denied",
				fmt.Sprintf("Role '%s' denied MCP tool '%s' (requires '%s')", effRole, intent.Intent, minRole), ip)
			_ = s.store.saveLocked()
			s.store.mu.Unlock()
			actions = append(actions, ChatToolResult{
				Tool: intent.Intent, Status: "denied", Source: source, Role: effRole,
				Args: map[string]any{"node": vm.Node, "vmid": vm.VMID},
				Summary: fmt.Sprintf("Requires '%s' role (you have '%s')", minRole, effRole), DurationMs: time.Since(start).Milliseconds(),
			})
			reply = fmt.Sprintf("Permission denied: `%s` requires the **%s** role, while your account has **%s** access.", intent.Intent, minRole, effRole)
			break
		}

		// Destructive actions ALWAYS require explicit confirmation before executing
		if isDestructive && !confirmed {
			args := map[string]any{"node": vm.Node, "vmid": vm.VMID}
			if intent.Extra != "" {
				args["snapname"] = intent.Extra
			}
			desc := fmt.Sprintf("Execute `%s` on **%s** (VMID %d, node `%s`)", intent.Intent, vm.Name, vm.VMID, vm.Node)
			if intent.Intent == "delete_vm" {
				desc = fmt.Sprintf("Permanently destroy **%s** (VMID %d) and purge all attached disks", vm.Name, vm.VMID)
			} else if intent.Intent == "rollback_vm_snapshot" {
				desc = fmt.Sprintf("Roll back **%s** (VMID %d) to snapshot `%s` (unsaved disk state will be lost)", vm.Name, vm.VMID, intent.Extra)
			}
			vID, vName, vTenant := vm.ID, vm.Name, vm.TenantID
			s.store.mu.Unlock()
			act, err := s.chatConfirm.Put(sess, vTenant, intent.Intent, vID, vName, intent.Extra, intent.Intent, desc, "high", args)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to create confirmation token")
				return
			}
			pending = &act
			actions = append(actions, ChatToolResult{
				Tool: intent.Intent, Status: "confirmation_required", Source: source, Role: effRole,
				Args: args, Summary: "Awaiting explicit user confirmation", DurationMs: time.Since(start).Milliseconds(),
			})
			reply = fmt.Sprintf("Please confirm before I run **`%s`** on **%s**:", intent.Intent, vName)
			break
		}

		// Defense-in-depth: in live Proxmox mode, re-verify VMID belongs to tenant's pool
		// directly against Proxmox VE before dispatching ANY mutating MCP tool.
		if s.isLiveProxmox() {
			tenant := s.findTenantLocked(vm.TenantID)
			if tenant == nil || tenant.ProxmoxPool == "" {
				s.auditChat(vm.TenantID, sess, "chat.tool.denied", vm.ID, vm.Name, "denied",
					"Project has no assigned Proxmox resource pool", ip)
				_ = s.store.saveLocked()
				s.store.mu.Unlock()
				actions = append(actions, ChatToolResult{
					Tool: intent.Intent, Status: "denied", Source: source, Role: effRole,
					Summary: "No Proxmox resource pool assigned to project", DurationMs: time.Since(start).Milliseconds(),
				})
				reply = "Access denied: this project has no assigned Proxmox resource pool."
				break
			}
			inPool, err := s.pve.VerifyPoolContainsVM(tenant.ProxmoxPool, vm.VMID)
			if err != nil || !inPool {
				s.auditChat(vm.TenantID, sess, "chat.tool.denied", vm.ID, vm.Name, "denied",
					fmt.Sprintf("Live pool check failed before MCP '%s': VMID %d not in %s", intent.Intent, vm.VMID, tenant.ProxmoxPool), ip)
				_ = s.store.saveLocked()
				s.store.mu.Unlock()
				actions = append(actions, ChatToolResult{
					Tool: intent.Intent, Status: "denied", Source: source, Role: effRole,
					Summary: "Live Proxmox pool verification failed", DurationMs: time.Since(start).Milliseconds(),
				})
				reply = "Access denied: VM is not a member of your project's Proxmox resource pool."
				break
			}
		}

		// Execute the approved tool against live MCP (if connected) + Proxmox/Store
		nowStr := time.Now().UTC().Format(time.RFC3339)
		args := map[string]any{"node": vm.Node, "vmid": vm.VMID}
		executed := true
		switch intent.Intent {
		case "start_vm", "resume_vm":
			if mcpConnected {
				_, executed = callLiveMCP(intent.Intent, args)
			}
			if !executed {
				reply = fmt.Sprintf("Failed to run `%s` via MCP server.", intent.Intent)
				break
			}
			vm.Status = "running"
			if vm.UptimeSec == 0 {
				vm.UptimeSec = 10
			}
			vm.CPUUsagePct, vm.MemUsagePct = 14.2, 34.8
			reply = fmt.Sprintf("Started **%s** (`#%d`) via `%s`.", vm.Name, vm.VMID, intent.Intent)
		case "shutdown_vm", "stop_vm":
			if mcpConnected {
				_, executed = callLiveMCP(intent.Intent, args)
			}
			if !executed {
				reply = fmt.Sprintf("Failed to run `%s` via MCP server.", intent.Intent)
				break
			}
			vm.Status = "stopped"
			vm.UptimeSec, vm.CPUUsagePct, vm.MemUsagePct, vm.NetRxMbps, vm.NetTxMbps = 0, 0, 0, 0, 0
			reply = fmt.Sprintf("Stopped **%s** (`#%d`) via `%s`.", vm.Name, vm.VMID, intent.Intent)
		case "reboot_vm", "reset_vm":
			if mcpConnected {
				_, executed = callLiveMCP(intent.Intent, args)
			}
			if !executed {
				reply = fmt.Sprintf("Failed to run `%s` via MCP server.", intent.Intent)
				break
			}
			vm.Status = "running"
			vm.UptimeSec = 4
			reply = fmt.Sprintf("Rebooted **%s** (`#%d`) via `%s`.", vm.Name, vm.VMID, intent.Intent)
		case "suspend_vm":
			if mcpConnected {
				_, executed = callLiveMCP(intent.Intent, args)
			}
			if !executed {
				reply = fmt.Sprintf("Failed to run `%s` via MCP server.", intent.Intent)
				break
			}
			vm.Status = "suspended"
			vm.CPUUsagePct, vm.NetRxMbps, vm.NetTxMbps = 0, 0, 0
			reply = fmt.Sprintf("Paused **%s** (`#%d`) via `%s`.", vm.Name, vm.VMID, intent.Intent)
		case "create_vm_snapshot":
			snapName := sanitizeSnapName(intent.Extra)
			if snapName == "" {
				snapName = "chat-snap-" + time.Now().UTC().Format("0102-1504")
			}
			args["snapname"] = snapName
			if mcpConnected {
				_, executed = callLiveMCP("create_vm_snapshot", args)
			}
			if !executed {
				reply = "Failed to create snapshot via MCP server."
				break
			}
			vm.Snapshots = append([]VMSnapshot{{
				ID: fmt.Sprintf("snp-%d", time.Now().UnixNano()), Name: snapName,
				Description: "Created via Stratos Copilot (MCP)", SizeGiB: round1(float64(vm.MemoryGiB)*0.3 + 4.0),
				CreatedAt: nowStr, CreatedBy: sess.Email,
			}}, vm.Snapshots...)
			reply = fmt.Sprintf("Created snapshot **`%s`** on **%s** (`#%d`).", snapName, vm.Name, vm.VMID)
		case "rollback_vm_snapshot":
			args["snapname"] = intent.Extra
			found := false
			for _, sn := range vm.Snapshots {
				if sn.Name == intent.Extra {
					found = true
					break
				}
			}
			if !found {
				executed = false
				reply = fmt.Sprintf("Snapshot `%s` not found on **%s**.", intent.Extra, vm.Name)
				break
			}
			if mcpConnected {
				_, executed = callLiveMCP("rollback_vm_snapshot", args)
			}
			if !executed {
				reply = "Failed to roll back snapshot via MCP server."
				break
			}
			reply = fmt.Sprintf("Rolled back **%s** (`#%d`) to snapshot **`%s`**.", vm.Name, vm.VMID, intent.Extra)
		case "backup_vm":
			bkpStorage := s.findBackupStorageLocked()
			args["storage"] = bkpStorage
			args["mode"] = "snapshot"
			args["compress"] = "zstd"
			if mcpConnected {
				_, executed = callLiveMCP("backup_vm", args)
			}
			if !executed {
				reply = "Failed to create backup via MCP server."
				break
			}
			archive := fmt.Sprintf("vzdump-qemu-%d-%s.vma.zst", vm.VMID, time.Now().UTC().Format("2006_01_02-15_04"))
			vm.Backups = append([]VMBackup{{
				ID: fmt.Sprintf("bkp-%d", time.Now().UnixNano()), Archive: archive,
				Storage: bkpStorage, Mode: "snapshot", SizeGiB: round1(float64(totalDiskGiB(vm))*0.4 + 2.0),
				CreatedAt: nowStr, Status: "verified",
			}}, vm.Backups...)
			reply = fmt.Sprintf("Started backup of **%s** to `%s` (`%s`).", vm.Name, bkpStorage, archive)
		case "clone_vm":
			if err := s.checkQuotaLocked(vm.TenantID, 1, vm.VCPU, vm.MemoryGiB, totalDiskGiB(vm)); err != nil {
				executed = false
				reply = fmt.Sprintf("Quota exceeded: %s", err.Error())
				break
			}
			newID := s.store.data.NextVMID
			if s.isLiveProxmox() {
				if nextID, err := s.pve.GetNextVMID(); err == nil && nextID > 0 {
					newID = nextID
				}
			}
			cloneName := sanitizeSnapName(intent.Extra)
			if cloneName == "" {
				cloneName = fmt.Sprintf("%s-clone-%d", vm.Name, newID)
			}
			args["newid"] = newID
			args["name"] = cloneName
			args["full"] = true
			if t := s.findTenantLocked(vm.TenantID); t != nil && t.ProxmoxPool != "" {
				args["pool"] = t.ProxmoxPool
			}
			if mcpConnected {
				_, executed = callLiveMCP("clone_vm", args)
			}
			if !executed {
				reply = "Failed to clone VM via MCP server."
				break
			}
			s.store.data.NextVMID++
			cp := *vm
			cp.ID = fmt.Sprintf("vm-%d", newID)
			cp.VMID = newID
			cp.Name = cloneName
			cp.Status = "stopped"
			cp.UptimeSec, cp.CPUUsagePct, cp.MemUsagePct = 0, 0, 0
			cp.Snapshots, cp.Backups = nil, nil
			cp.CreatedAt = nowStr
			cp.Disks = append([]VMDisk(nil), vm.Disks...)
			cp.Networks = append([]VMNetwork(nil), vm.Networks...)
			cp.RRDSeries = makeSeries(0, 0, 0, 0, 0, false)
			s.store.data.VMs = append([]VM{cp}, s.store.data.VMs...)
			reply = fmt.Sprintf("Cloned **%s** → **`%s`** (`#%d`).", vm.Name, cp.Name, cp.VMID)
		case "migrate_vm":
			targetNode := strings.TrimSpace(intent.Extra)
			if targetNode == "" {
				executed = false
				reply = "Please specify a target node (e.g., `Migrate web-01 to pve-usw-02`)."
				break
			}
			args["target"] = targetNode
			args["online"] = vm.Status == "running"
			if mcpConnected {
				_, executed = callLiveMCP("migrate_vm", args)
			}
			if !executed {
				reply = "Failed to migrate VM via MCP server."
				break
			}
			oldNode := vm.Node
			vm.Node = targetNode
			reply = fmt.Sprintf("Migrated **%s** (`#%d`) from `%s` → **`%s`**.", vm.Name, vm.VMID, oldNode, targetNode)
		case "delete_vm":
			if mcpConnected {
				args["purge"] = true
				args["destroy-unreferenced-disks"] = true
				_, executed = callLiveMCP("delete_vm", args)
			}
			if !executed {
				reply = "Failed to delete VM via MCP server."
				break
			}
			idx, _ := s.findVM(vm.ID)
			vName, vID, vNum, vTenant, vNode := vm.Name, vm.ID, vm.VMID, vm.TenantID, vm.Node
			if idx >= 0 {
				s.store.data.VMs = append(s.store.data.VMs[:idx], s.store.data.VMs[idx+1:]...)
			}
			s.auditChat(vTenant, sess, "chat.tool.exec", vID, vName, "success",
				fmt.Sprintf("Executed MCP tool delete_vm on #%d (%s)", vNum, vNode), ip)
			if err := s.store.saveLocked(); err != nil {
				s.store.mu.Unlock()
				writeError(w, http.StatusInternalServerError, "Failed to persist state")
				return
			}
			s.store.mu.Unlock()
			if s.isLiveProxmox() {
				go func() { _ = s.SyncLiveState(true) }()
			}
			actions = append(actions, ChatToolResult{
				Tool: "delete_vm", Status: "ok", Source: source, Role: effRole, Args: args,
				Summary: fmt.Sprintf("Destroyed %s (#%d)", vName, vNum), DurationMs: time.Since(start).Milliseconds(),
			})
			reply = fmt.Sprintf("Permanently deleted **%s** (`#%d`).", vName, vNum)
			writeJSON(w, http.StatusOK, map[string]any{
				"reply": reply, "actions": actions, "mcpState": mcpState, "mode": source,
				"assistantMode": assistantMode, "timestamp": nowStr,
			})
			return
		}

		if executed && reply != "" {
			s.auditChat(vm.TenantID, sess, "chat.tool.exec", vm.ID, vm.Name, "success",
				fmt.Sprintf("Executed MCP tool %s (confirmed=%v, source=%s)", intent.Intent, confirmed, source), ip)
			upid := makeUPID(vm.Node, intent.Intent, vm.VMID)
			s.store.AddTask(TaskRecord{
				UPID: upid, TenantID: vm.TenantID, ClusterID: vm.ClusterID, Node: vm.Node,
				VMID: vm.ID, VMName: vm.Name, Action: "mcp." + intent.Intent, Status: "ok", Progress: 100,
				ActorEmail: sess.Email, StartedAt: nowStr, FinishedAt: nowStr,
				Log: []string{fmt.Sprintf("Dispatched via Stratos Copilot (%s, tool=%s)", source, intent.Intent), "TASK OK"},
			})
			_ = s.store.saveLocked()
			actions = append(actions, ChatToolResult{
				Tool: intent.Intent, Status: "ok", Source: source, Role: effRole, Args: args,
				Summary: fmt.Sprintf("Executed %s on %s", intent.Intent, vm.Name), DurationMs: time.Since(start).Milliseconds(),
			})
			if s.isLiveProxmox() {
				go func() { _ = s.SyncLiveState(true) }()
			}
		}
		s.store.mu.Unlock()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"reply":               reply,
		"actions":             actions,
		"pendingConfirmation": pending,
		"mcpState":            mcpState,
		"mode":                source,
		"assistantMode":       assistantMode,
		"timestamp":           time.Now().UTC().Format(time.RFC3339),
	})
}
