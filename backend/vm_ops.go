package main

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reNetIface = regexp.MustCompile(`^net([0-7])$`)
	allowedNICModels = map[string]bool{
		"virtio":  true,
		"e1000":   true,
		"rtl8139": true,
		"vmxnet3": true,
	}
)

func buildNet0Spec(model, bridge string, vlanTag int, firewall, linkUp bool, rateLimit string) string {
	if !allowedNICModels[model] {
		model = "virtio"
	}
	parts := []string{model, "bridge=" + bridge}
	if vlanTag > 0 && vlanTag <= 4094 {
		parts = append(parts, "tag="+strconv.Itoa(vlanTag))
	}
	if firewall {
		parts = append(parts, "firewall=1")
	} else {
		parts = append(parts, "firewall=0")
	}
	if !linkUp {
		parts = append(parts, "link_down=1")
	}
	if rateLimit != "" && rateLimit != "unlimited" {
		if val := strings.Fields(rateLimit); len(val) > 0 {
			if _, err := strconv.ParseFloat(val[0], 64); err == nil {
				parts = append(parts, "rate="+val[0])
			}
		}
	}
	return strings.Join(parts, ",")
}

func formatNetVNet(bridge string, vlanTag int) string {
	if vlanTag > 0 {
		return fmt.Sprintf("%s (vlan %d)", bridge, vlanTag)
	}
	return bridge
}

func (s *Server) handleAddVMNIC(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	var req struct {
		Bridge    string `json:"bridge"`
		VLANTag   int    `json:"vlanTag"`
		Model     string `json:"model"`
		Firewall  *bool  `json:"firewall"`
		LinkUp    *bool  `json:"linkUp"`
		RateLimit string `json:"rateLimit"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid NIC payload")
		return
	}
	req.Bridge = strings.TrimSpace(req.Bridge)
	if req.Bridge == "" {
		req.Bridge = s.cfg.ProxmoxDefaultBridge
	}
	if req.VLANTag < 0 || req.VLANTag > 4094 {
		writeError(w, http.StatusBadRequest, "VLAN tag must be 0 (untagged) or 1–4094")
		return
	}
	if req.Model == "" {
		req.Model = "virtio"
	}
	if !allowedNICModels[req.Model] {
		writeError(w, http.StatusBadRequest, "Unsupported NIC model (use virtio, e1000, rtl8139, or vmxnet3)")
		return
	}
	fw := true
	if req.Firewall != nil {
		fw = *req.Firewall
	}
	linkUp := true
	if req.LinkUp != nil {
		linkUp = *req.LinkUp
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}

	used := map[string]bool{}
	for _, n := range vm.Networks {
		used[n.Interface] = true
	}
	var pveCfg map[string]any
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		if cfgMap, err := s.pve.GetVMConfig(vm.Node, vm.VMID); err == nil {
			pveCfg = cfgMap
			for i := 0; i < 8; i++ {
				k := fmt.Sprintf("net%d", i)
				if asString(cfgMap, k) != "" {
					used[k] = true
				}
			}
		}
	}

	slot := ""
	for i := 0; i < 8; i++ {
		cand := fmt.Sprintf("net%d", i)
		if !used[cand] {
			slot = cand
			break
		}
	}
	if slot == "" {
		writeError(w, http.StatusUnprocessableEntity, "Maximum of 8 NICs (net0–net7) reached")
		return
	}

	rateLabel := req.RateLimit
	if rateLabel == "" {
		rateLabel = "unlimited"
	}
	var newNIC VMNetwork
	if s.isLiveProxmox() {
		spec := buildNet0Spec(req.Model, req.Bridge, req.VLANTag, fw, linkUp, rateLabel)
		params := url.Values{}
		params.Set(slot, spec)
		if err := s.pve.UpdateVMConfig(vm.Node, vm.VMID, params); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox add NIC %s failed: %v", slot, err))
			return
		}
		// Read back assigned MAC address from Proxmox
		_ = pveCfg
		if updatedCfg, err := s.pve.GetVMConfig(vm.Node, vm.VMID); err == nil {
			newNIC = parseNetSpec(slot, asString(updatedCfg, slot))
		} else {
			newNIC = VMNetwork{
				Interface: slot, Bridge: req.Bridge, VNet: formatNetVNet(req.Bridge, req.VLANTag),
				VLANTag: req.VLANTag, Model: req.Model, RateLimit: rateLabel, Firewall: fw, LinkUp: linkUp,
			}
		}
	} else {
		slotIdx, _ := strconv.Atoi(strings.TrimPrefix(slot, "net"))
		newNIC = VMNetwork{
			Interface: slot,
			Bridge:    req.Bridge,
			VNet:      formatNetVNet(req.Bridge, req.VLANTag),
			VLANTag:   req.VLANTag,
			Model:     req.Model,
			MAC:       fmt.Sprintf("BC:24:11:%02X:%02X:%02X", (vm.VMID>>8)&0xff, vm.VMID&0xff, slotIdx+0x10),
			RateLimit: rateLabel,
			Firewall:  fw,
			LinkUp:    linkUp,
		}
	}

	vm.Networks = append(vm.Networks, newNIC)
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.nic.add", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Added %s (%s, bridge=%s, vlan=%d, fw=%v)", slot, req.Model, req.Bridge, req.VLANTag, fw),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusCreated, vm)
}

func (s *Server) handleDeleteVMNIC(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	vmID := r.PathValue("id")
	iface := strings.TrimSpace(r.PathValue("iface"))
	if !reNetIface.MatchString(iface) {
		writeError(w, http.StatusBadRequest, "Invalid network interface name (expected net0–net7)")
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	_, vm := s.findVM(vmID)
	if vm == nil {
		writeError(w, http.StatusNotFound, "VM not found")
		return
	}
	if !s.canAccessTenant(sess, vm.TenantID) || !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Permission denied")
		return
	}
	if s.isLiveProxmox() {
		if !s.verifyLivePoolLocked(w, r, sess, vm) {
			return
		}
		params := url.Values{}
		params.Set("delete", iface)
		if err := s.pve.UpdateVMConfig(vm.Node, vm.VMID, params); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Proxmox remove NIC %s failed: %v", iface, err))
			return
		}
	}

	next := make([]VMNetwork, 0, len(vm.Networks))
	removed := false
	for _, n := range vm.Networks {
		if n.Interface == iface {
			removed = true
			continue
		}
		next = append(next, n)
	}
	if !removed && !s.isLiveProxmox() {
		writeError(w, http.StatusNotFound, "Network interface not found")
		return
	}
	vm.Networks = next
	s.store.AddAudit(AuditEvent{
		TenantID: vm.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.nic.delete", ResourceType: "vm", ResourceID: vm.ID, ResourceName: vm.Name,
		SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Removed network interface %s", iface),
	})
	if !s.saveOrError(w) {
		return
	}
	writeJSON(w, http.StatusOK, vm)
}

func (s *Server) handleBulkCreateVMs(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canWrite(sess) {
		writeError(w, http.StatusForbidden, "Read-only role cannot create virtual machines")
		return
	}
	var req struct {
		NamePrefix      string   `json:"namePrefix"`
		Count           int      `json:"count"`
		StartIndex      int      `json:"startIndex"`
		ClusterID       string   `json:"clusterId"`
		Node            string   `json:"node"`
		ImageID         string   `json:"imageId"`
		Flavor          string   `json:"flavor"`
		VCPU            int      `json:"vcpu"`
		MemoryGiB       int      `json:"memoryGiB"`
		DiskGiB         int      `json:"diskGiB"`
		Storage         string   `json:"storage"`
		NetworkID       string   `json:"networkId"`
		VLANTag         int      `json:"vlanTag"`
		FirewallGroupID string   `json:"firewallGroupId"`
		SSHKeyIDs       []string `json:"sshKeyIds"`
		CloudInitUser   string   `json:"cloudInitUser"`
		CloudInitYAML   string   `json:"cloudInitYaml"`
		Tags            []string `json:"tags"`
		Notes           string   `json:"notes"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid bulk create payload")
		return
	}
	req.NamePrefix = strings.TrimSpace(req.NamePrefix)
	if req.NamePrefix == "" || len(req.NamePrefix) > 54 {
		writeError(w, http.StatusBadRequest, "Name prefix must be 1–54 characters")
		return
	}
	if req.Count < 1 || req.Count > 10 {
		writeError(w, http.StatusBadRequest, "Count must be between 1 and 10")
		return
	}
	if req.StartIndex <= 0 {
		req.StartIndex = 1
	}
	if req.VLANTag < 0 || req.VLANTag > 4094 {
		writeError(w, http.StatusBadRequest, "VLAN tag must be 0 (untagged) or 1–4094")
		return
	}
	if req.VCPU < 1 || req.VCPU > 256 || req.MemoryGiB < 1 || req.MemoryGiB > 2048 || req.DiskGiB < 8 || req.DiskGiB > 16384 {
		writeError(w, http.StatusBadRequest, "Specs out of allowed bounds")
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()

	tenant := s.findTenantLocked(sess.ActiveTenantID)
	if tenant == nil {
		writeError(w, http.StatusNotFound, "Active project not found")
		return
	}
	if err := s.checkQuotaLocked(tenant.ID, req.Count, req.VCPU*req.Count, req.MemoryGiB*req.Count, req.DiskGiB*req.Count); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if len(s.store.data.Clusters) == 0 {
		writeError(w, http.StatusServiceUnavailable, "No hypervisor clusters synced yet")
		return
	}

	osName := "Ubuntu 24.04 LTS"
	var selectedImage *OSImage
	for i := range s.store.data.Images {
		if s.store.data.Images[i].ID == req.ImageID {
			img := &s.store.data.Images[i]
			if img.Visibility != "public" && img.TenantID != tenant.ID && sess.Role != "super_admin" {
				writeError(w, http.StatusForbidden, "Access denied: image belongs to another project")
				return
			}
			selectedImage = img
			osName = selectedImage.Name
			break
		}
	}
	if s.isLiveProxmox() && tenant.ProxmoxPool == "" {
		writeError(w, http.StatusBadRequest, "Cannot create instances in a project without an assigned Proxmox resource pool")
		return
	}

	vnet, bridge, cidrPrefix := s.cfg.ProxmoxDefaultBridge, s.cfg.ProxmoxDefaultBridge, "10.10.0"
	for _, n := range s.store.data.Networks {
		if n.ID == req.NetworkID && (n.TenantID == tenant.ID || strings.HasPrefix(n.ID, "bridge-") || strings.HasPrefix(n.ID, "sdn-")) {
			vnet = n.VNet
			if strings.HasPrefix(n.VNet, "vmbr") {
				bridge = n.VNet
			} else if n.VLANTag > 0 {
				bridge = fmt.Sprintf("vmbr%d", n.VLANTag)
			}
			parts := strings.Split(n.Gateway, ".")
			if len(parts) == 4 {
				cidrPrefix = strings.Join(parts[:3], ".")
			}
			break
		}
	}
	if req.VLANTag > 0 {
		vnet = formatNetVNet(bridge, req.VLANTag)
	}

	cluster := &s.store.data.Clusters[0]
	if req.ClusterID != "" {
		for i := range s.store.data.Clusters {
			if s.store.data.Clusters[i].ID == req.ClusterID {
				cluster = &s.store.data.Clusters[i]
				break
			}
		}
	}
	if req.Node == "" && len(cluster.Nodes) > 0 {
		req.Node = cluster.Nodes[0].Name
	}
	if req.Storage == "" {
		if s.isLiveProxmox() {
			req.Storage = s.findImageStorageLocked()
		} else if len(cluster.StoragePools) > 0 {
			req.Storage = cluster.StoragePools[0].Name
		}
	}
	if req.CloudInitUser == "" {
		req.CloudInitUser = "ubuntu"
	}
	if req.Flavor == "" {
		req.Flavor = fmt.Sprintf("c%d.m%d", req.VCPU, req.MemoryGiB)
	}

	// Pre-allocate distinct sequential VMIDs avoiding collisions with existing PVE guests.
	baseVMID := s.store.data.NextVMID
	usedVMIDs := map[int]bool{}
	for _, ev := range s.store.data.VMs {
		usedVMIDs[ev.VMID] = true
	}
	if s.isLiveProxmox() {
		if err := s.pve.EnsurePool(tenant.ProxmoxPool, tenant.Name); err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("Failed to ensure Proxmox pool: %v", err))
			return
		}
		if nextID, err := s.pve.GetNextVMID(); err == nil && nextID > 0 {
			baseVMID = nextID
		}
		if rawRes, err := s.pve.GetClusterResources("vm"); err == nil {
			for _, res := range rawRes {
				usedVMIDs[asInt(res, "vmid")] = true
			}
		}
	}

	var pubKeys []string
	for _, kid := range req.SSHKeyIDs {
		for _, k := range s.store.data.SSHKeys {
			if k.ID == kid && k.TenantID == tenant.ID {
				pubKeys = append(pubKeys, k.PublicKey)
			}
		}
	}

	type bulkJob struct {
		vmid int
		name string
	}
	jobs := make([]bulkJob, 0, req.Count)
	created := make([]VM, 0, req.Count)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	cursor := baseVMID
	for i := 0; i < req.Count; i++ {
		for usedVMIDs[cursor] {
			cursor++
		}
		vmid := cursor
		usedVMIDs[vmid] = true
		cursor++

		vmName := fmt.Sprintf("%s-%02d", req.NamePrefix, req.StartIndex+i)
		initialStatus := "running"
		if s.isLiveProxmox() {
			initialStatus = "provisioning"
		}
		ipAddr := fmt.Sprintf("%s.%d", cidrPrefix, 20+(vmid%200))
		mac := fmt.Sprintf("BC:24:11:%02X:%02X:%02X", (vmid>>8)&0xff, vmid&0xff, 0x42)
		vm := VM{
			ID: fmt.Sprintf("vm-%d", vmid), VMID: vmid, Name: vmName,
			TenantID: tenant.ID, ClusterID: cluster.ID, Node: req.Node, Status: initialStatus,
			OS: osName, ImageID: req.ImageID, Flavor: req.Flavor, VCPU: req.VCPU,
			Sockets: 1, Cores: req.VCPU, CPUType: "host", MemoryGiB: req.MemoryGiB,
			BootOrder: "scsi0;ide2;net0", MountedISO: "none",
			Disks: []VMDisk{{ID: fmt.Sprintf("d-%d-0", vmid), Name: "scsi0", Storage: req.Storage, SizeGiB: req.DiskGiB, Interface: "scsi", Boot: true, SSD: true}},
			Networks: []VMNetwork{{
				Interface: "net0", VNet: vnet, Bridge: bridge, VLANTag: req.VLANTag,
				Model: "virtio", MAC: mac, IPv4: ipAddr, RateLimit: "unlimited", Firewall: true, LinkUp: true,
			}},
			IPAddress: ipAddr, Tags: req.Tags, FirewallGroupID: req.FirewallGroupID, SSHKeyIDs: req.SSHKeyIDs,
			CloudInitUser: req.CloudInitUser, CloudInitYAML: req.CloudInitYAML, HAState: "disabled", QEMUAgent: true,
			Notes: req.Notes, RRDSeries: makeSeries(0, 0, 0, 0, 0, !s.isLiveProxmox()), CreatedAt: nowStr,
		}
		s.store.data.VMs = append([]VM{vm}, s.store.data.VMs...)
		created = append(created, vm)
		jobs = append(jobs, bulkJob{vmid: vmid, name: vmName})
	}
	if cursor > s.store.data.NextVMID {
		s.store.data.NextVMID = cursor
	}

	s.store.AddAudit(AuditEvent{
		TenantID: tenant.ID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
		Action: "vm.bulk.create", ResourceType: "vm", ResourceID: fmt.Sprintf("bulk-%d", len(jobs)),
		ResourceName: req.NamePrefix, SourceIP: clientIP(r), Result: "success",
		Detail: fmt.Sprintf("Queued bulk creation of %d VMs from %s (bridge=%s, vlan=%d, pool=%s)", len(jobs), osName, bridge, req.VLANTag, tenant.ProxmoxPool),
	})
	if !s.saveOrError(w) {
		return
	}

	if s.isLiveProxmox() {
		poolName := tenant.ProxmoxPool
		node := req.Node
		storage := req.Storage
		vcpu, memGiB, diskGiB := req.VCPU, req.MemoryGiB, req.DiskGiB
		vlanTag := req.VLANTag
		ciUser := req.CloudInitUser
		notes := req.Notes
		isTpl := selectedImage != nil && selectedImage.Format == "template" && selectedImage.TemplateVMID > 0
		tplVMID := 0
		tplDisk := 0
		isoVol := ""
		if selectedImage != nil {
			tplVMID = selectedImage.TemplateVMID
			tplDisk = int(selectedImage.SizeGiB)
			if selectedImage.Format == "iso" {
				isoVol = selectedImage.VolID
			}
		}

		go func() {
			for _, job := range jobs {
				if isTpl {
					liveUPID, err := s.pve.CloneVM(node, tplVMID, job.vmid, job.name, poolName, storage)
					if err != nil {
						log.Printf("bulk clone failed for %s (%d): %v", job.name, job.vmid, err)
						continue
					}
					if _, err := s.pve.WaitForTask(node, liveUPID, 300*time.Second); err != nil {
						log.Printf("bulk clone task failed for %s (%d): %v", job.name, job.vmid, err)
						continue
					}
					cfgParams := url.Values{}
					cfgParams.Set("cores", strconv.Itoa(vcpu))
					cfgParams.Set("sockets", "1")
					cfgParams.Set("memory", strconv.Itoa(memGiB*1024))
					cfgParams.Set("net0", buildNet0Spec("virtio", bridge, vlanTag, true, true, "unlimited"))
					if ciUser != "" {
						cfgParams.Set("ciuser", ciUser)
					}
					if len(pubKeys) > 0 {
						cfgParams.Set("sshkeys", url.QueryEscape(strings.Join(pubKeys, "\n")))
					}
					if notes != "" {
						cfgParams.Set("description", notes)
					}
					if err := s.pve.UpdateVMConfig(node, job.vmid, cfgParams); err != nil {
						log.Printf("bulk config failed for %d: %v", job.vmid, err)
					}
					if diskGiB > tplDisk && tplDisk > 0 {
						_, _ = s.pve.ResizeDisk(node, job.vmid, "scsi0", fmt.Sprintf("%dG", diskGiB))
					}
					if startUPID, err := s.pve.VMPowerAction(node, job.vmid, "start"); err == nil {
						_, _ = s.pve.WaitForTask(node, startUPID, 60*time.Second)
					}
				} else {
					extra := url.Values{}
					extra.Set("net0", buildNet0Spec("virtio", bridge, vlanTag, true, true, "unlimited"))
					if isoVol != "" {
						extra.Set("ide2", isoVol+",media=cdrom")
						extra.Set("boot", "order=ide2;scsi0;net0")
					}
					if notes != "" {
						extra.Set("description", notes)
					}
					liveUPID, err := s.pve.CreateVM(node, job.vmid, job.name, poolName, vcpu, memGiB, diskGiB, storage, bridge, extra)
					if err != nil {
						log.Printf("bulk create failed for %s (%d): %v", job.name, job.vmid, err)
						continue
					}
					_, _ = s.pve.WaitForTask(node, liveUPID, 120*time.Second)
					_, _ = s.pve.VMPowerAction(node, job.vmid, "start")
				}
			}
			_ = s.SyncLiveState(true)
		}()
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"count":   len(created),
		"created": created,
	})
}

func (s *Server) handleBulkDeleteVMs(w http.ResponseWriter, r *http.Request, sess *UserSession) {
	if !canAdminTenant(sess) {
		writeError(w, http.StatusForbidden, "Admin permission required to delete instances")
		return
	}
	var req struct {
		VMIDs []string `json:"vmIds"`
		Force *bool    `json:"force"`
	}
	if err := decodeBody(w, r, &req); err != nil || len(req.VMIDs) == 0 {
		writeError(w, http.StatusBadRequest, "vmIds array is required")
		return
	}
	forceStop := true
	if req.Force != nil {
		forceStop = *req.Force
	}

	type target struct {
		ID       string
		VMID     int
		Name     string
		Node     string
		TenantID string
		Status   string
		Pool     string
	}
	targets := make([]target, 0, len(req.VMIDs))
	errs := []map[string]string{}

	// Phase 1: Validate existence, tenant access, and capture snapshots under lock.
	s.store.mu.RLock()
	for _, id := range req.VMIDs {
		_, vm := s.findVM(id)
		if vm == nil {
			errs = append(errs, map[string]string{"vmId": id, "error": "VM not found"})
			continue
		}
		if !s.canAccessTenant(sess, vm.TenantID) {
			errs = append(errs, map[string]string{"vmId": id, "error": "Access denied: cross-tenant VM"})
			continue
		}
		pool := ""
		if t := s.findTenantLocked(vm.TenantID); t != nil {
			pool = t.ProxmoxPool
		}
		targets = append(targets, target{
			ID: vm.ID, VMID: vm.VMID, Name: vm.Name, Node: vm.Node,
			TenantID: vm.TenantID, Status: vm.Status, Pool: pool,
		})
	}
	s.store.mu.RUnlock()

	deleted := []string{}
	for _, tgt := range targets {
		if s.isLiveProxmox() {
			if tgt.Pool == "" {
				errs = append(errs, map[string]string{"vmId": tgt.ID, "error": "Project has no assigned Proxmox resource pool"})
				continue
			}
			inPool, err := s.pve.VerifyPoolContainsVM(tgt.Pool, tgt.VMID)
			if err != nil {
				errs = append(errs, map[string]string{"vmId": tgt.ID, "error": fmt.Sprintf("Pool verification failed: %v", err)})
				continue
			}
			if !inPool {
				errs = append(errs, map[string]string{"vmId": tgt.ID, "error": "VM is not a member of your project pool"})
				continue
			}
			// Stop running VM before deleting (Proxmox refuses DELETE on running guests).
			if forceStop {
				if stMap, err := s.pve.GetVMStatusCurrent(tgt.Node, tgt.VMID); err == nil {
					if asString(stMap, "status") == "running" || asString(stMap, "status") == "paused" {
						if stopUPID, err := s.pve.VMPowerAction(tgt.Node, tgt.VMID, "stop"); err == nil {
							_, _ = s.pve.WaitForTask(tgt.Node, stopUPID, 60*time.Second)
						}
					}
				}
			}
			delUPID, err := s.pve.DeleteVM(tgt.Node, tgt.VMID)
			if err != nil {
				errs = append(errs, map[string]string{"vmId": tgt.ID, "error": err.Error()})
				continue
			}
			if _, err := s.pve.WaitForTask(tgt.Node, delUPID, 120*time.Second); err != nil {
				errs = append(errs, map[string]string{"vmId": tgt.ID, "error": err.Error()})
				continue
			}
		}

		s.store.mu.Lock()
		if idx, _ := s.findVM(tgt.ID); idx >= 0 {
			s.store.data.VMs = append(s.store.data.VMs[:idx], s.store.data.VMs[idx+1:]...)
		}
		s.store.AddAudit(AuditEvent{
			TenantID: tgt.TenantID, ActorEmail: sess.Email, ActorSub: sess.Sub, Role: sess.Role,
			Action: "vm.bulk.delete", ResourceType: "vm", ResourceID: tgt.ID, ResourceName: tgt.Name,
			SourceIP: clientIP(r), Result: "success", Detail: "Destroyed VM in bulk removal",
		})
		_ = s.store.saveLocked()
		s.store.mu.Unlock()
		deleted = append(deleted, tgt.ID)
	}

	if s.isLiveProxmox() && len(deleted) > 0 {
		go func() { _ = s.SyncLiveState(true) }()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": deleted,
		"errors":  errs,
	})
}
