package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestBulkVMsAndNICVLANLifecycle(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ops.db")
	cfg := LoadConfig()
	cfg.DatabaseURL = dbFile
	cfg.AuthMode = "demo"
	cfg.AuthAllowDemoFallback = true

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

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"prod_admin"}`))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("login failed: %d", rr.Code)
	}
	cookies := rr.Result().Cookies()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	// 1. Bulk create 3 VMs with VLAN 120
	rr = doReq(http.MethodPost, "/api/v1/vms/bulk", `{"namePrefix":"bulk-node","count":3,"vcpu":2,"memoryGiB":4,"diskGiB":20,"vlanTag":120}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("bulk create failed: %d %s", rr.Code, rr.Body.String())
	}
	var bulkRes struct {
		Count   int  `json:"count"`
		Created []VM `json:"created"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &bulkRes); err != nil {
		t.Fatalf("decode bulk create: %v", err)
	}
	if bulkRes.Count != 3 || len(bulkRes.Created) != 3 {
		t.Fatalf("expected 3 VMs created, got %d", bulkRes.Count)
	}
	if bulkRes.Created[0].Networks[0].VLANTag != 120 {
		t.Fatalf("expected vlanTag 120, got %d", bulkRes.Created[0].Networks[0].VLANTag)
	}

	// 2. Add NIC with VLAN 200 (net1) and NIC with VLAN 300 (net2)
	targetID := bulkRes.Created[0].ID
	rr = doReq(http.MethodPost, "/api/v1/vms/"+targetID+"/network/nics", `{"bridge":"vmbr0","vlanTag":200,"model":"e1000","firewall":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("add net1 failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(http.MethodPost, "/api/v1/vms/"+targetID+"/network/nics", `{"bridge":"vmbr0","vlanTag":300,"model":"virtio","firewall":false}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("add net2 failed: %d %s", rr.Code, rr.Body.String())
	}
	var vmAfterAdd VM
	_ = json.Unmarshal(rr.Body.Bytes(), &vmAfterAdd)
	if len(vmAfterAdd.Networks) != 3 {
		t.Fatalf("expected 3 NICs, got %d", len(vmAfterAdd.Networks))
	}

	// 3. Invalid VLAN tag rejected
	rr = doReq(http.MethodPatch, "/api/v1/vms/"+targetID+"/network", `{"interface":"net1","vlanTag":5000}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid VLAN 400, got %d", rr.Code)
	}

	// 4. Update net1 VLAN from 200 -> 250
	rr = doReq(http.MethodPatch, "/api/v1/vms/"+targetID+"/network", `{"interface":"net1","vlanTag":250}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update net1 VLAN failed: %d %s", rr.Code, rr.Body.String())
	}
	var vmAfterPatch VM
	_ = json.Unmarshal(rr.Body.Bytes(), &vmAfterPatch)
	if vmAfterPatch.Networks[1].VLANTag != 250 {
		t.Fatalf("expected net1 vlanTag 250, got %d", vmAfterPatch.Networks[1].VLANTag)
	}

	// 5. Remove net2
	rr = doReq(http.MethodDelete, "/api/v1/vms/"+targetID+"/network/nics/net2", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete net2 failed: %d %s", rr.Code, rr.Body.String())
	}
	var vmAfterDel VM
	_ = json.Unmarshal(rr.Body.Bytes(), &vmAfterDel)
	if len(vmAfterDel.Networks) != 2 {
		t.Fatalf("expected 2 NICs after remove, got %d", len(vmAfterDel.Networks))
	}

	// 6. Bulk delete all 3 created VMs (plus verify cross-tenant VM 301 rejected)
	idsJSON, _ := json.Marshal(map[string]any{
		"vmIds": []string{bulkRes.Created[0].ID, bulkRes.Created[1].ID, bulkRes.Created[2].ID, "vm-301"},
	})
	rr = doReq(http.MethodPost, "/api/v1/vms/bulk-delete", string(idsJSON))
	if rr.Code != http.StatusOK {
		t.Fatalf("bulk delete failed: %d %s", rr.Code, rr.Body.String())
	}
	var delRes struct {
		Deleted []string            `json:"deleted"`
		Errors  []map[string]string `json:"errors"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &delRes)
	if len(delRes.Deleted) != 3 || len(delRes.Errors) != 1 {
		t.Fatalf("expected 3 deleted & 1 cross-tenant error, got deleted=%v errors=%v", delRes.Deleted, delRes.Errors)
	}
}
