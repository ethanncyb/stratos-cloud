package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestChatbotRBACIsolationAndConfirmation(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "chat.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowDemoFallback = true
	cfg.MCPEnabled = true

	store := NewStore(dbFile, cfg)
	defer func() { _ = store.Close() }()
	auth := NewAuthManager(cfg)
	srv := &Server{
		cfg:         cfg,
		store:       store,
		auth:        auth,
		pve:         NewProxmoxClient(cfg),
		relay:       NewConsoleRelay(),
		mcp:         NewMCPClient(cfg),
		chatConfirm: NewChatConfirmStore(),
	}
	handler := srv.routes()

	loginAs := func(persona string) []*http.Cookie {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"`+persona+`"}`))
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("demo login %s failed: %d %s", persona, rr.Code, rr.Body.String())
		}
		return rr.Result().Cookies()
	}

	sendChat := func(cookies []*http.Cookie, body string) ChatResponseForTest {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/chat", bytes.NewBufferString(body))
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("chat request failed: %d %s", rr.Code, rr.Body.String())
		}
		var out ChatResponseForTest
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode chat response: %v", err)
		}
		return out
	}

	// 1. Viewer can list own VMs, CANNOT stop own VM, CANNOT access another tenant's VM
	viewerCookies := loginAs("analytics_viewer")

	statusReq := httptest.NewRequest(http.MethodGet, "/api/v1/chat/status", nil)
	for _, c := range viewerCookies {
		statusReq.AddCookie(c)
	}
	statusRR := httptest.NewRecorder()
	handler.ServeHTTP(statusRR, statusReq)
	if statusRR.Code != http.StatusOK || !bytes.Contains(statusRR.Body.Bytes(), []byte(`"effectiveRole":"read"`)) {
		t.Fatalf("expected viewer effectiveRole=read, got %d %s", statusRR.Code, statusRR.Body.String())
	}

	listRes := sendChat(viewerCookies, `{"message":"List my VMs"}`)
	if len(listRes.Actions) == 0 || listRes.Actions[0].Tool != "list_vms" || listRes.Actions[0].Status != "ok" {
		t.Fatalf("expected list_vms ok, got %+v", listRes.Actions)
	}

	stopOwnRes := sendChat(viewerCookies, `{"message":"stop vm-301"}`)
	if len(stopOwnRes.Actions) == 0 || stopOwnRes.Actions[0].Status != "denied" {
		t.Fatalf("expected viewer stop own VM denied, got %+v", stopOwnRes.Actions)
	}

	crossRes := sendChat(viewerCookies, `{"message":"stop vm-101"}`)
	if len(crossRes.Actions) == 0 || crossRes.Actions[0].Status != "denied" {
		t.Fatalf("expected cross-tenant chat stop denied, got %+v", crossRes.Actions)
	}
	if !strings.Contains(strings.ToLower(crossRes.Reply), "another project") {
		t.Fatalf("expected tenant isolation message, got %q", crossRes.Reply)
	}

	// 2. Operator can snapshot own VM (and state updates), CANNOT delete VM
	opCookies := loginAs("eng_operator")
	snapRes := sendChat(opCookies, `{"message":"snapshot vm-201 as pre-mcp-test"}`)
	if len(snapRes.Actions) == 0 || snapRes.Actions[0].Status != "ok" || snapRes.Actions[0].Tool != "create_vm_snapshot" {
		t.Fatalf("expected operator snapshot ok, got %+v (%s)", snapRes.Actions, snapRes.Reply)
	}
	store.mu.RLock()
	_, vm201 := srv.findVM("vm-201")
	hasSnap := false
	if vm201 != nil {
		for _, sn := range vm201.Snapshots {
			if sn.Name == "pre-mcp-test" {
				hasSnap = true
			}
		}
	}
	store.mu.RUnlock()
	if !hasSnap {
		t.Fatal("expected snapshot pre-mcp-test persisted on vm-201")
	}

	delDeny := sendChat(opCookies, `{"message":"delete vm-201"}`)
	if len(delDeny.Actions) == 0 || delDeny.Actions[0].Status != "denied" {
		t.Fatalf("expected operator delete denied, got %+v", delDeny.Actions)
	}

	// 3. Project Admin deleting own VM requires explicit confirmation token (single-use)
	adminCookies := loginAs("prod_admin")
	delReq := sendChat(adminCookies, `{"message":"delete vm-105"}`)
	if delReq.PendingConfirmation == nil || delReq.PendingConfirmation.ID == "" {
		t.Fatalf("expected destructive delete to require confirmation, got %+v (%s)", delReq, delReq.Reply)
	}
	// Verify VM still exists before confirmation
	store.mu.RLock()
	_, stillThere := srv.findVM("vm-105")
	store.mu.RUnlock()
	if stillThere == nil {
		t.Fatal("vm-105 must not be deleted prior to confirmation")
	}

	confirmID := delReq.PendingConfirmation.ID
	delDone := sendChat(adminCookies, `{"confirmActionId":"`+confirmID+`"}`)
	if len(delDone.Actions) == 0 || delDone.Actions[0].Status != "ok" || delDone.Actions[0].Tool != "delete_vm" {
		t.Fatalf("expected confirmed delete_vm ok, got %+v (%s)", delDone.Actions, delDone.Reply)
	}
	store.mu.RLock()
	_, gone := srv.findVM("vm-105")
	store.mu.RUnlock()
	if gone != nil {
		t.Fatal("expected vm-105 deleted after confirmation")
	}

	// Replay of single-use confirmation token must return 403
	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/chat", bytes.NewBufferString(`{"confirmActionId":"`+confirmID+`"}`))
	for _, c := range adminCookies {
		replayReq.AddCookie(c)
	}
	replayRR := httptest.NewRecorder()
	handler.ServeHTTP(replayRR, replayReq)
	if replayRR.Code != http.StatusForbidden {
		t.Fatalf("expected confirmation replay 403, got %d", replayRR.Code)
	}
}

type ChatResponseForTest struct {
	Reply               string             `json:"reply"`
	Actions             []ChatToolResult   `json:"actions"`
	PendingConfirmation *PendingChatAction `json:"pendingConfirmation"`
}

func TestMCPStreamableHTTPClient(t *testing.T) {
	var mu sync.Mutex
	var gotAuth []string
	var gotMethods []string

	mockMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		mu.Unlock()

		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		mu.Lock()
		gotMethods = append(gotMethods, rpc.Method)
		mu.Unlock()

		w.Header().Set("Mcp-Session-Id", "sess-test-123")
		if rpc.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch rpc.Method {
		case "initialize":
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-11-25\",\"capabilities\":{\"tools\":{}}}}\n\n"))
		case "tools/list":
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"list_vms\"},{\"name\":\"get_cluster_status\"}]}}\n\n"))
		case "tools/call":
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok-from-mcp\"}]}}\n\n"))
		}
	}))
	defer mockMCP.Close()

	cfg := LoadConfig()
	cfg.MCPEnabled = true
	cfg.MCPServerURL = mockMCP.URL + "/mcp"
	cfg.MCPAuthTokenRead = "tok-read-secret"
	cfg.MCPAuthTokenOperator = "tok-op-secret"
	cfg.MCPAuthTokenAdmin = "tok-admin-secret"

	client := NewMCPClient(cfg)
	ok, state := client.HealthCheck(context.Background())
	if !ok || state != "connected" {
		t.Fatalf("expected MCP connected, got ok=%v state=%s", ok, state)
	}

	tools, err := client.ListTools(context.Background(), "read")
	if err != nil || len(tools) != 2 || tools[0] != "list_vms" {
		t.Fatalf("unexpected tools list: tools=%v err=%v", tools, err)
	}

	out, err := client.CallTool(context.Background(), "operator", "start_vm", map[string]any{"node": "pve1", "vmid": 100})
	if err != nil || out != "ok-from-mcp" {
		t.Fatalf("unexpected CallTool result: out=%q err=%v", out, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotAuth) < 4 || gotAuth[0] != "Bearer tok-read-secret" {
		t.Fatalf("expected read bearer token on ListTools, got %v", gotAuth)
	}
	foundOp := false
	for _, a := range gotAuth {
		if a == "Bearer tok-op-secret" {
			foundOp = true
		}
	}
	if !foundOp {
		t.Fatalf("expected operator bearer token on CallTool, got %v", gotAuth)
	}
}
