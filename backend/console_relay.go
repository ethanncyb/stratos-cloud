package main

import (
	"bytes"
	"crypto/des"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/bits"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const consoleTicketTTL = 45 * time.Second

// ConsoleTicket is a short-lived, single-use credential bound strictly to the
// requesting session, user identity, tenant, and VM — preventing cross-tenant
// replay or unauthorized VM screen viewing.
type ConsoleTicket struct {
	Token     string
	SessionID string
	UserSub   string
	UserEmail string
	TenantID  string
	VMID      string
	ExpiresAt time.Time
}

type ConsoleRelay struct {
	mu      sync.Mutex
	tickets map[string]ConsoleTicket
}

func NewConsoleRelay() *ConsoleRelay {
	return &ConsoleRelay{
		tickets: make(map[string]ConsoleTicket),
	}
}

func (c *ConsoleRelay) MintTicket(sess *UserSession, vm *VM) (ConsoleTicket, error) {
	tok, err := randomURLToken(24)
	if err != nil {
		return ConsoleTicket{}, err
	}
	now := time.Now()
	t := ConsoleTicket{
		Token:     tok,
		SessionID: sess.ID,
		UserSub:   sess.Sub,
		UserEmail: sess.Email,
		TenantID:  vm.TenantID,
		VMID:      vm.ID,
		ExpiresAt: now.Add(consoleTicketTTL),
	}

	c.mu.Lock()
	for k, existing := range c.tickets {
		if now.After(existing.ExpiresAt) {
			delete(c.tickets, k)
		}
	}
	c.tickets[tok] = t
	c.mu.Unlock()
	return t, nil
}

// ConsumeTicket atomically validates AND deletes a single-use console ticket.
func (c *ConsoleRelay) ConsumeTicket(token string, sess *UserSession, vmID string) (ConsoleTicket, error) {
	if token == "" {
		return ConsoleTicket{}, errors.New("missing console ticket")
	}
	c.mu.Lock()
	t, ok := c.tickets[token]
	if ok {
		delete(c.tickets, token)
	}
	c.mu.Unlock()

	if !ok {
		return ConsoleTicket{}, errors.New("invalid or already-used console ticket")
	}
	if time.Now().After(t.ExpiresAt) {
		return ConsoleTicket{}, errors.New("console ticket expired")
	}
	if t.SessionID != sess.ID || t.UserSub != sess.Sub {
		return ConsoleTicket{}, errors.New("console ticket belongs to another session")
	}
	if t.VMID != vmID {
		return ConsoleTicket{}, errors.New("console ticket is scoped to a different VM")
	}
	if sess.Role != "super_admin" {
		allowed := false
		for _, id := range sess.TenantIDs {
			if id == t.TenantID {
				allowed = true
				break
			}
		}
		if !allowed {
			return ConsoleTicket{}, errors.New("console ticket tenant access denied")
		}
	}
	return t, nil
}

// isWSOriginAllowed guards against Cross-Site WebSocket Hijacking (CSWSH).
func (s *Server) isWSOriginAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Allow non-browser CLI/test clients without Origin header
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return s.isOriginAllowed(origin)
}

func (s *Server) auditConsoleEvent(tenantID string, sess *UserSession, vm *VM, action, result, detail, ip string) {
	s.store.mu.Lock()
	s.store.AddAudit(AuditEvent{
		TenantID:     tenantID,
		ActorEmail:   sess.Email,
		ActorSub:     sess.Sub,
		Role:         sess.Role,
		Action:       action,
		ResourceType: "vm",
		ResourceID:   vm.ID,
		ResourceName: vm.Name,
		SourceIP:     ip,
		Result:       result,
		Detail:       detail,
	})
	_ = s.store.saveLocked()
	s.store.mu.Unlock()
}

// handleVNCWebSocket relays binary noVNC frames (in live mode) or authenticated interactive
// stream frames (in simulation mode) while enforcing strict per-tenant isolation:
//   1. Valid signed session cookie/Bearer token (401)
//   2. Same-origin / allowlisted Origin header to prevent CSWSH (403)
//   3. Tenant ownership check against active session (403 + Audit denied)
//   4. Single-use, short-lived console ticket bound to (session, user, tenant, vm) (403 + Audit denied)
//   5. Live Proxmox pool membership verification via GET /pools/{pool} before dialing (403 + Audit denied)
func (s *Server) handleVNCWebSocket(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	ip := clientIP(r)
	if !s.isWSOriginAllowed(r) {
		writeError(w, http.StatusForbidden, "Cross-origin WebSocket connection rejected")
		return
	}

	vmID := r.PathValue("id")
	s.store.mu.RLock()
	_, vmPtr := s.findVM(vmID)
	var vmCopy VM
	var poolName string
	if vmPtr != nil {
		vmCopy = *vmPtr
		if t := s.findTenantLocked(vmPtr.TenantID); t != nil {
			poolName = t.ProxmoxPool
		}
	}
	s.store.mu.RUnlock()

	if vmPtr == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}

	// Gate 1: Strict tenant isolation boundary
	if !s.canAccessTenant(sess, vmCopy.TenantID) {
		s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.denied", "denied",
			"Blocked cross-tenant WebSocket console attempt", ip)
		writeError(w, http.StatusForbidden, "Access denied: VM belongs to another project")
		return
	}

	// Gate 2: Single-use ticket bound to session + user + tenant + VM
	rawTicket := strings.TrimSpace(r.URL.Query().Get("ticket"))
	if _, err := s.relay.ConsumeTicket(rawTicket, sess, vmCopy.ID); err != nil {
		s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.denied", "denied",
			"Rejected WebSocket console ticket: "+err.Error(), ip)
		writeError(w, http.StatusForbidden, err.Error())
		return
	}

	// Gate 3: In live Proxmox mode, re-verify directly against Proxmox VE that VMID is
	// inside the tenant's assigned resource pool (guards against stale/tampered DB records).
	var pveTicket VNCProxyTicket
	if s.cfg.ProxmoxMode == "live" && s.cfg.ProxmoxTokenSecret != "" {
		if poolName == "" {
			writeError(w, http.StatusForbidden, "Tenant has no assigned Proxmox resource pool")
			return
		}
		inPool, err := s.pve.VerifyPoolContainsVM(poolName, vmCopy.VMID)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to verify pool membership: %v", err))
			return
		}
		if !inPool {
			s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.denied", "denied",
				fmt.Sprintf("Live pool check failed: VMID %d not in pool %s", vmCopy.VMID, poolName), ip)
			writeError(w, http.StatusForbidden, "Access denied: VM is not a member of your project pool")
			return
		}
		var terr error
		pveTicket, terr = s.pve.GetVNCProxy(vmCopy.Node, vmCopy.VMID)
		if terr != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox vncproxy failed: %v", terr))
			return
		}
	}

	var subprotocols []string
	for _, proto := range websocket.Subprotocols(r) {
		if proto == "binary" {
			subprotocols = []string{"binary"}
			break
		}
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  32 * 1024,
		WriteBufferSize: 32 * 1024,
		Subprotocols:    subprotocols,
		CheckOrigin:     s.isWSOriginAllowed,
	}
	clientConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade failed: %v", err)
		return
	}
	clientConn.SetReadLimit(16 << 20)
	defer clientConn.Close()

	startedAt := time.Now()
	s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.connect", "success",
		fmt.Sprintf("Opened authenticated console relay (mode=%s, pool=%s)", s.cfg.ProxmoxMode, poolName), ip)
	defer func() {
		dur := time.Since(startedAt).Round(time.Second)
		s.auditConsoleEvent(vmCopy.TenantID, sess, &vmCopy, "vm.console.disconnect", "success",
			fmt.Sprintf("Closed console relay (duration=%s)", dur), ip)
	}()

	// Live bidirectional binary frame proxy to Proxmox VE vncwebsocket
	if s.cfg.ProxmoxMode == "live" && s.cfg.ProxmoxTokenSecret != "" {
		pveConn, err := s.pve.DialVNCWebSocket(vmCopy.Node, vmCopy.VMID, pveTicket.Port, pveTicket.Ticket)
		if err != nil {
			_ = clientConn.WriteJSON(map[string]any{"type": "error", "message": fmt.Sprintf("Upstream Proxmox WS dial failed: %v", err)})
			return
		}
		defer pveConn.Close()

		// Complete Proxmox VNCAuth challenge server-side so browser never sees PVEVNC ticket.
		if err := bridgePVEVNCHandshake(clientConn, pveConn, pveTicket.Ticket); err != nil {
			log.Printf("vnc handshake failed for VM %d: %v", vmCopy.VMID, err)
			return
		}

		done := make(chan struct{}, 2)
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				mt, msg, err := clientConn.ReadMessage()
				if err != nil {
					return
				}
				if err := pveConn.WriteMessage(mt, msg); err != nil {
					return
				}
			}
		}()
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				mt, msg, err := pveConn.ReadMessage()
				if err != nil {
					return
				}
				if err := clientConn.WriteMessage(mt, msg); err != nil {
					return
				}
			}
		}()
		<-done
		return
	}

	// Simulation mode: authenticated JSON relay confirming real WebSocket connectivity + tenant lock
	welcome, _ := json.Marshal(map[string]any{
		"type":      "connected",
		"mode":      "mock",
		"vmId":      vmCopy.ID,
		"vmName":    vmCopy.Name,
		"vmid":      vmCopy.VMID,
		"pool":      poolName,
		"actor":     sess.Email,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
	if err := clientConn.WriteMessage(websocket.TextMessage, welcome); err != nil {
		return
	}

	for {
		_, msg, err := clientConn.ReadMessage()
		if err != nil {
			return
		}
		// Keep session validity enforced while socket stays open
		if time.Now().Unix() > sess.ExpiresAt {
			_ = clientConn.WriteJSON(map[string]any{"type": "error", "message": "Session expired"})
			return
		}
		ack, _ := json.Marshal(map[string]any{
			"type": "ack",
			"echo": string(msg),
			"time": time.Now().UTC().Format("15:04:05"),
		})
		if err := clientConn.WriteMessage(websocket.TextMessage, ack); err != nil {
			return
		}
	}
}

type wsByteReader struct {
	conn *websocket.Conn
	buf  []byte
}

func (r *wsByteReader) ReadN(n int) ([]byte, error) {
	for len(r.buf) < n {
		_, msg, err := r.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		r.buf = append(r.buf, msg...)
	}
	out := make([]byte, n)
	copy(out, r.buf[:n])
	r.buf = r.buf[n:]
	return out, nil
}

func (r *wsByteReader) Drain() []byte {
	out := r.buf
	r.buf = nil
	return out
}

func vncEncryptChallenge(password string, challenge []byte) ([]byte, error) {
	var key [8]byte
	for i := 0; i < 8 && i < len(password); i++ {
		key[i] = bits.Reverse8(password[i])
	}
	block, err := des.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	resp := make([]byte, 16)
	block.Encrypt(resp[0:8], challenge[0:8])
	block.Encrypt(resp[8:16], challenge[8:16])
	return resp, nil
}

// bridgePVEVNCHandshake completes Proxmox VE's RFB VNCAuth handshake server-side
// while exposing SecurityType=None (1) to the already-authenticated browser WebSocket.
// That way the browser never receives the PVEVNC ticket or any Proxmox credential.
func bridgePVEVNCHandshake(clientConn, pveConn *websocket.Conn, vncTicket string) error {
	pveR := &wsByteReader{conn: pveConn}
	cliR := &wsByteReader{conn: clientConn}

	// 1. Server -> Client RFB protocol version (12 bytes: "RFB 003.008\n")
	srvVer, err := pveR.ReadN(12)
	if err != nil {
		return fmt.Errorf("read pve RFB version: %w", err)
	}
	if !bytes.HasPrefix(srvVer, []byte("RFB ")) {
		return fmt.Errorf("unexpected pve RFB banner: %q", string(srvVer))
	}
	if err := clientConn.WriteMessage(websocket.BinaryMessage, srvVer); err != nil {
		return fmt.Errorf("write client RFB version: %w", err)
	}

	// 2. Client -> Server RFB protocol version
	cliVer, err := cliR.ReadN(12)
	if err != nil {
		return fmt.Errorf("read client RFB version: %w", err)
	}
	if err := pveConn.WriteMessage(websocket.BinaryMessage, cliVer); err != nil {
		return fmt.Errorf("write pve RFB version: %w", err)
	}

	// 3. Server -> security types list
	nTypesB, err := pveR.ReadN(1)
	if err != nil {
		return fmt.Errorf("read pve security type count: %w", err)
	}
	nTypes := int(nTypesB[0])
	if nTypes == 0 {
		reasonLenB, err := pveR.ReadN(4)
		if err != nil {
			return errors.New("pve rejected RFB handshake")
		}
		reasonLen := int(binary.BigEndian.Uint32(reasonLenB))
		reason, _ := pveR.ReadN(min(reasonLen, 512))
		return fmt.Errorf("pve rejected RFB handshake: %s", string(reason))
	}
	secTypes, err := pveR.ReadN(nTypes)
	if err != nil {
		return fmt.Errorf("read pve security types: %w", err)
	}

	hasVNCAuth := false
	hasNone := false
	for _, t := range secTypes {
		if t == 2 {
			hasVNCAuth = true
		}
		if t == 1 {
			hasNone = true
		}
	}

	// 4. Offer only SecurityType=None (1) to browser (already gated by 5 Stratos security checks)
	if err := clientConn.WriteMessage(websocket.BinaryMessage, []byte{1, 1}); err != nil {
		return fmt.Errorf("write client security types: %w", err)
	}
	cliChoice, err := cliR.ReadN(1)
	if err != nil {
		return fmt.Errorf("read client security choice: %w", err)
	}
	if cliChoice[0] != 1 {
		return fmt.Errorf("client chose unexpected security type: %d", cliChoice[0])
	}

	// 5. Authenticate to Proxmox VE server-side
	if hasVNCAuth {
		if err := pveConn.WriteMessage(websocket.BinaryMessage, []byte{2}); err != nil {
			return fmt.Errorf("select VNCAuth: %w", err)
		}
		challenge, err := pveR.ReadN(16)
		if err != nil {
			return fmt.Errorf("read VNCAuth challenge: %w", err)
		}
		resp, err := vncEncryptChallenge(vncTicket, challenge)
		if err != nil {
			return fmt.Errorf("encrypt VNCAuth challenge: %w", err)
		}
		if err := pveConn.WriteMessage(websocket.BinaryMessage, resp); err != nil {
			return fmt.Errorf("send VNCAuth response: %w", err)
		}
	} else if hasNone {
		if err := pveConn.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
			return fmt.Errorf("select None auth: %w", err)
		}
	} else {
		return fmt.Errorf("unsupported pve VNC security types: %v", secTypes)
	}

	// 6. Read SecurityResult from Proxmox VE (4 bytes, 0 == OK) and forward to client
	secRes, err := pveR.ReadN(4)
	if err != nil {
		return fmt.Errorf("read pve security result: %w", err)
	}
	if err := clientConn.WriteMessage(websocket.BinaryMessage, secRes); err != nil {
		return fmt.Errorf("write client security result: %w", err)
	}
	if binary.BigEndian.Uint32(secRes) != 0 {
		return fmt.Errorf("pve VNCAuth failed (code=%d)", binary.BigEndian.Uint32(secRes))
	}

	// Flush any already-buffered bytes before starting raw relay loops
	if leftover := pveR.Drain(); len(leftover) > 0 {
		if err := clientConn.WriteMessage(websocket.BinaryMessage, leftover); err != nil {
			return err
		}
	}
	if leftover := cliR.Drain(); len(leftover) > 0 {
		if err := pveConn.WriteMessage(websocket.BinaryMessage, leftover); err != nil {
			return err
		}
	}
	return nil
}
