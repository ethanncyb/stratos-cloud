package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const unassignedTenantID = "ten-pve-unassigned"

func asString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', 2, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprintf("%v", t)
	}
}

func asFloat(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		return f
	default:
		return 0
	}
}

func asInt(m map[string]any, key string) int {
	return int(math.Round(asFloat(m, key)))
}

func asInt64(m map[string]any, key string) int64 {
	return int64(math.Round(asFloat(m, key)))
}

func bytesToGiB(b float64) float64 {
	if b <= 0 {
		return 0
	}
	return round1(b / (1024 * 1024 * 1024))
}

var reSizeVal = regexp.MustCompile(`(?i)size=([0-9]+(?:\.[0-9]+)?)([KMGTP]?)`)

func parseDiskSizeGiB(spec string) int {
	m := reSizeVal.FindStringSubmatch(spec)
	if len(m) != 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(m[2]) {
	case "T":
		return int(math.Round(val * 1024))
	case "G", "":
		return int(math.Round(val))
	case "M":
		return int(math.Max(1, math.Round(val/1024)))
	default:
		return int(math.Max(1, math.Round(val/(1024*1024))))
	}
}

func parseNetSpec(iface, spec string) VMNetwork {
	net := VMNetwork{
		Interface: iface,
		Model:     "virtio",
		RateLimit: "unlimited",
		Firewall:  false,
		LinkUp:    true,
	}
	parts := strings.Split(spec, ",")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if i == 0 && strings.Contains(part, "=") {
			kv := strings.SplitN(part, "=", 2)
			if len(kv) == 2 && strings.Contains(kv[1], ":") {
				net.Model = kv[0]
				net.MAC = kv[1]
			}
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "bridge":
			net.Bridge = kv[1]
			net.VNet = kv[1]
		case "macaddr":
			net.MAC = kv[1]
		case "firewall":
			net.Firewall = kv[1] == "1"
		case "link_down":
			net.LinkUp = kv[1] != "1"
		case "rate":
			net.RateLimit = kv[1] + " MB/s"
		case "tag":
			if tag, err := strconv.Atoi(kv[1]); err == nil && tag > 0 {
				net.VLANTag = tag
			}
		}
	}
	if net.VNet != "" && net.VLANTag > 0 {
		net.VNet = fmt.Sprintf("%s (vlan %d)", net.Bridge, net.VLANTag)
	}
	return net
}

func guessOSFamily(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "ubuntu") || strings.Contains(low, "ubt"):
		return "ubuntu"
	case strings.Contains(low, "debian"):
		return "debian"
	case strings.Contains(low, "rocky"):
		return "rocky"
	case strings.Contains(low, "talos"):
		return "talos"
	case strings.Contains(low, "win"):
		return "windows"
	case strings.Contains(low, "alpine"):
		return "alpine"
	case strings.Contains(low, "kali"):
		return "kali"
	case strings.Contains(low, "mint"):
		return "linuxmint"
	case strings.Contains(low, "opnsense"):
		return "opnsense"
	case strings.Contains(low, "truenas"):
		return "truenas"
	case strings.Contains(low, "proxmox"):
		return "proxmox"
	default:
		return "linux"
	}
}

func guessOSArch(name string) string {
	low := strings.ToLower(name)
	if strings.Contains(low, "arm64") || strings.Contains(low, "aarch64") {
		return "arm64"
	}
	return "amd64"
}

func extractGuestIPv4(ifaces []map[string]any) string {
	for _, iface := range ifaces {
		name := asString(iface, "name")
		if name == "lo" || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") {
			continue
		}
		rawAddrs, ok := iface["ip-addresses"].([]any)
		if !ok {
			continue
		}
		for _, item := range rawAddrs {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if asString(m, "ip-address-type") == "ipv4" {
				ip := asString(m, "ip-address")
				if ip != "" && !strings.HasPrefix(ip, "127.") {
					return ip
				}
			}
		}
	}
	return ""
}

func formatRRDSeries(points []map[string]any) []TelemetryPoint {
	out := make([]TelemetryPoint, 0, len(points))
	for _, p := range points {
		tSec := asInt64(p, "time")
		if tSec == 0 {
			continue
		}
		maxMem := asFloat(p, "maxmem")
		memPct := 0.0
		if maxMem > 0 {
			memPct = round1((asFloat(p, "mem") / maxMem) * 100)
		}
		cpuPct := round1(asFloat(p, "cpu") * 100)
		netInMbps := round1((asFloat(p, "netin") * 8) / 1_000_000)
		netOutMbps := round1((asFloat(p, "netout") * 8) / 1_000_000)
		diskOps := int(math.Round((asFloat(p, "diskread") + asFloat(p, "diskwrite")) / 4096))
		out = append(out, TelemetryPoint{
			Time:      time.Unix(tSec, 0).UTC().Format("15:04"),
			CPU:       clampFloat(cpuPct, 0, 100),
			Memory:    clampFloat(memPct, 0, 100),
			NetRxMbps: math.Max(0, netInMbps),
			NetTxMbps: math.Max(0, netOutMbps),
			DiskIOPS:  int(math.Max(0, float64(diskOps))),
		})
	}
	if len(out) > 24 {
		out = out[len(out)-24:]
	}
	return out
}

func (s *Server) findBackupStorageLocked() string {
	if s.cfg.ProxmoxBackupStorage != "" {
		return s.cfg.ProxmoxBackupStorage
	}
	for _, c := range s.store.data.Clusters {
		// Prefer dedicated non-root backup directory (e.g. hdd-ext4-5tb) over small local root.
		for _, sp := range c.StoragePools {
			if strings.Contains(sp.Content, "backup") && sp.Name != "local" && sp.Available {
				return sp.Name
			}
		}
		for _, sp := range c.StoragePools {
			if strings.Contains(sp.Content, "backup") && sp.Available {
				return sp.Name
			}
		}
	}
	return "local"
}

func (s *Server) findImageStorageLocked() string {
	if s.cfg.ProxmoxDefaultStorage != "" {
		return s.cfg.ProxmoxDefaultStorage
	}
	for _, c := range s.store.data.Clusters {
		for _, sp := range c.StoragePools {
			if strings.Contains(sp.Content, "images") && sp.Available && sp.Type == "lvmthin" {
				return sp.Name
			}
		}
		for _, sp := range c.StoragePools {
			if strings.Contains(sp.Content, "images") && sp.Available {
				return sp.Name
			}
		}
	}
	return "local-lvm"
}

func (s *Server) primaryNodeLocked() string {
	for _, c := range s.store.data.Clusters {
		for _, n := range c.Nodes {
			if n.Status == "online" {
				return n.Name
			}
		}
		if len(c.Nodes) > 0 {
			return c.Nodes[0].Name
		}
	}
	return "pve"
}

func (s *Server) ensureBaseLiveTenantsLocked() {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	hasPool := map[string]bool{}
	for _, t := range s.store.data.Tenants {
		if t.ProxmoxPool != "" {
			hasPool[t.ProxmoxPool] = true
		}
		if t.ID == unassignedTenantID {
			hasPool[unassignedTenantID] = true
		}
	}

	// Ensure default live tenant pools exist in SQLite matching pve-bootstrap.sh
	defaults := []Tenant{
		{
			ID: "ten-prod-core", Name: "Production Core", Slug: "prod-core",
			Description: "Isolated Proxmox resource pool for production workloads.",
			ProxmoxPool: "pool-prod-core", AuthentikGroup: "cloud-prod-admins",
			Region: s.cfg.ProxmoxClusterName, Status: "active",
			Quota: ResourceQuota{VCPU: 64, MemoryGiB: 128, StorageGiB: 2000, VMs: 16, VPCs: 4},
			CreatedAt: nowStr,
		},
		{
			ID: "ten-eng-platform", Name: "Engineering Platform", Slug: "eng-platform",
			Description: "Isolated Proxmox resource pool for engineering and CI/CD workloads.",
			ProxmoxPool: "pool-eng-platform", AuthentikGroup: "cloud-eng-ops",
			Region: s.cfg.ProxmoxClusterName, Status: "active",
			Quota: ResourceQuota{VCPU: 32, MemoryGiB: 64, StorageGiB: 1000, VMs: 12, VPCs: 4},
			CreatedAt: nowStr,
		},
		{
			ID: "ten-analytics", Name: "Analytics & Staging", Slug: "analytics-stage",
			Description: "Isolated Proxmox resource pool for analytics and staging workloads.",
			ProxmoxPool: "pool-analytics-stage", AuthentikGroup: "cloud-analytics-viewers",
			Region: s.cfg.ProxmoxClusterName, Status: "active",
			Quota: ResourceQuota{VCPU: 32, MemoryGiB: 64, StorageGiB: 2000, VMs: 10, VPCs: 4},
			CreatedAt: nowStr,
		},
	}
	for _, dt := range defaults {
		if !hasPool[dt.ProxmoxPool] && s.findTenantLocked(dt.ID) == nil {
			s.store.data.Tenants = append(s.store.data.Tenants, dt)
			hasPool[dt.ProxmoxPool] = true
		}
	}
}

// SyncLiveState queries the real Proxmox VE API v2 and replaces cached state with live data
// while preserving tenant definitions, local user accounts, settings, and audit logs.
func (s *Server) SyncLiveState(includeHeavy bool) error {
	if !s.isLiveProxmox() {
		return nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	versionStr, err := s.pve.GetVersion()
	if err != nil {
		return fmt.Errorf("connect to Proxmox VE: %w", err)
	}
	rawNodes, err := s.pve.GetNodes()
	if err != nil {
		return fmt.Errorf("list Proxmox nodes: %w", err)
	}
	rawRes, err := s.pve.GetClusterResources("")
	if err != nil {
		return fmt.Errorf("list Proxmox cluster resources: %w", err)
	}
	rawPools, _ := s.pve.GetPools()
	clusterStatus, _ := s.pve.GetClusterStatus()

	clusterName := s.cfg.ProxmoxClusterName
	quorum := true
	for _, cs := range clusterStatus {
		if asString(cs, "type") == "cluster" {
			if n := asString(cs, "name"); n != "" {
				clusterName = n
			}
			quorum = asInt(cs, "quorate") == 1
		}
	}

	// Count VMs per node from cluster resources
	nodeVMCount := map[string]int{}
	for _, res := range rawRes {
		if asString(res, "type") == "qemu" && asInt(res, "template") == 0 {
			nodeVMCount[asString(res, "node")]++
		}
	}

	// Build nodes & storage pools
	nodes := make([]ClusterNode, 0, len(rawNodes))
	storagePools := []StoragePool{}
	seenStorage := map[string]bool{}
	backupStorages := map[string][]string{} // storage -> nodes
	isoStorages := map[string]string{}      // storage -> node
	nodeIPMap := map[string]string{}
	hostNetworks := []VPCNetwork{}

	for _, rn := range rawNodes {
		nName := asString(rn, "node")
		nStatus := asString(rn, "status")
		if nStatus == "" {
			nStatus = "offline"
		}
		cn := ClusterNode{
			Name:       nName,
			Status:     nStatus,
			Role:       "Hypervisor / Standalone",
			CPUCores:   asInt(rn, "maxcpu"),
			CPUUsage:   round1(asFloat(rn, "cpu") * 100),
			MemTotalGB: int(math.Round(bytesToGiB(asFloat(rn, "maxmem")))),
			MemUsedGB:  int(math.Round(bytesToGiB(asFloat(rn, "mem")))),
			UptimeSec:  asInt64(rn, "uptime"),
			VMCount:    nodeVMCount[nName],
		}
		if len(rawNodes) > 1 {
			cn.Role = "Cluster Member"
		}
		if nStatus == "online" {
			if ns, err := s.pve.GetNodeStatus(nName); err == nil {
				cn.Kernel = asString(ns, "kversion")
				if parts := strings.Fields(cn.Kernel); len(parts) >= 2 && parts[0] == "Linux" {
					cn.Kernel = parts[1]
				}
				if la, ok := ns["loadavg"].([]any); ok && len(la) >= 3 {
					cn.LoadAvg = fmt.Sprintf("%v / %v / %v", la[0], la[1], la[2])
				}
			}
			if rawIfaces, err := s.pve.GetNodeNetwork(nName); err == nil {
				for _, iface := range rawIfaces {
					if asString(iface, "type") == "bridge" {
						br := asString(iface, "iface")
						addr := asString(iface, "address")
						cidr := asString(iface, "cidr")
						gw := asString(iface, "gateway")
						if addr != "" && nodeIPMap[nName] == "" {
							nodeIPMap[nName] = addr
						}
						if cidr != "" {
							// Normalize host IP CIDR (10.10.0.10/24) to network CIDR (10.10.0.0/24)
							parts := strings.Split(cidr, "/")
							if len(parts) == 2 {
								octets := strings.Split(parts[0], ".")
								if len(octets) == 4 && parts[1] == "24" {
									cidr = fmt.Sprintf("%s.%s.%s.0/24", octets[0], octets[1], octets[2])
								}
							}
						}
						hostNetworks = append(hostNetworks, VPCNetwork{
							ID:          fmt.Sprintf("bridge-%s-%s", nName, br),
							Name:        fmt.Sprintf("%s (%s)", br, nName),
							TenantID:    unassignedTenantID,
							ClusterID:   "cls-live",
							Zone:        "host-bridge",
							VNet:        br,
							Type:        "vlan",
							CIDR:        cidr,
							Gateway:     gw,
							VLANTag:     0,
							DHCPEnabled: true,
							Status:      "active",
							CreatedAt:   nowStr,
						})
					}
				}
			}
			if rawSt, err := s.pve.GetNodeStorage(nName); err == nil {
				for _, st := range rawSt {
					stName := asString(st, "storage")
					content := asString(st, "content")
					if strings.Contains(content, "backup") && asInt(st, "active") == 1 {
						backupStorages[stName] = append(backupStorages[stName], nName)
					}
					if strings.Contains(content, "iso") && asInt(st, "active") == 1 {
						if _, exists := isoStorages[stName]; !exists {
							isoStorages[stName] = nName
						}
					}
					if seenStorage[stName] {
						continue
					}
					seenStorage[stName] = true
					storagePools = append(storagePools, StoragePool{
						Name:      stName,
						Type:      asString(st, "type"),
						TotalGiB:  int(math.Round(bytesToGiB(asFloat(st, "total")))),
						UsedGiB:   int(math.Round(bytesToGiB(asFloat(st, "used")))),
						Content:   content,
						Shared:    asInt(st, "shared") == 1,
						Available: asInt(st, "active") == 1,
					})
				}
			}
		}
		if ip := nodeIPMap[nName]; ip != "" {
			cn.IPAddress = ip
		} else if u, err := url.Parse(s.cfg.ProxmoxURL); err == nil {
			cn.IPAddress = u.Hostname()
		}
		nodes = append(nodes, cn)
	}
	sort.Slice(storagePools, func(i, j int) bool { return storagePools[i].Name < storagePools[j].Name })

	// Discover real Token ACL Audit on heavy sync or if missing
	var tokenAudit TokenAudit
	s.store.mu.RLock()
	hasExistingAudit := len(s.store.data.Clusters) > 0 && len(s.store.data.Clusters[0].TokenAudit.Checks) > 0
	if hasExistingAudit {
		tokenAudit = s.store.data.Clusters[0].TokenAudit
	}
	s.store.mu.RUnlock()
	if includeHeavy || !hasExistingAudit {
		if a, err := s.pve.AuditTokenPermissions(); err == nil {
			tokenAudit = a
		}
	}

	liveCluster := Cluster{
		ID:           "cls-live",
		Name:         clusterName,
		Region:       s.cfg.ProxmoxClusterName,
		Zone:         nodes[0].Name,
		Endpoint:     s.cfg.ProxmoxURL,
		Version:      versionStr,
		Status:       "online",
		Mode:         "live",
		Quorum:       quorum,
		Nodes:        nodes,
		StoragePools: storagePools,
		TokenAudit:   tokenAudit,
		LastSyncAt:   nowStr,
	}

	// Build pool -> tenant mapping from SQLite + live pools
	s.store.mu.Lock()
	s.ensureBaseLiveTenantsLocked()
	poolToTenant := map[string]string{}
	for _, t := range s.store.data.Tenants {
		if t.ProxmoxPool != "" {
			poolToTenant[t.ProxmoxPool] = t.ID
		}
	}
	for _, rp := range rawPools {
		pid := asString(rp, "poolid")
		if pid == "" {
			continue
		}
		if _, ok := poolToTenant[pid]; !ok {
			tid := "ten-" + slugify(pid)
			s.store.data.Tenants = append(s.store.data.Tenants, Tenant{
				ID: tid, Name: pid, Slug: slugify(pid),
				Description:    "Discovered from Proxmox VE resource pool " + pid,
				ProxmoxPool:    pid,
				AuthentikGroup: "cloud-" + slugify(pid) + "-admins",
				Region:         s.cfg.ProxmoxClusterName,
				Status:         "active",
				Quota:          ResourceQuota{VCPU: 32, MemoryGiB: 64, StorageGiB: 2000, VMs: 12, VPCs: 4},
				CreatedAt:      nowStr,
			})
			poolToTenant[pid] = tid
		}
	}
	existingVMs := map[string]VM{}
	for _, ev := range s.store.data.VMs {
		existingVMs[ev.ID] = ev
	}
	existingImages := append([]OSImage(nil), s.store.data.Images...)
	s.store.mu.Unlock()

	// Collect real backups per VMID on heavy sync
	backupsByVMID := map[int][]VMBackup{}
	if includeHeavy {
		for stName, stNodes := range backupStorages {
			if len(stNodes) == 0 {
				continue
			}
			contents, err := s.pve.GetStorageContent(stNodes[0], stName, "backup")
			if err != nil {
				continue
			}
			for _, item := range contents {
				vmid := asInt(item, "vmid")
				if vmid <= 0 {
					continue
				}
				volid := asString(item, "volid")
				archive := volid
				if idx := strings.LastIndex(volid, "/"); idx >= 0 {
					archive = volid[idx+1:]
				}
				ctime := asInt64(item, "ctime")
				createdAt := nowStr
				if ctime > 0 {
					createdAt = time.Unix(ctime, 0).UTC().Format(time.RFC3339)
				}
				backupsByVMID[vmid] = append(backupsByVMID[vmid], VMBackup{
					ID:        fmt.Sprintf("bkp-%d-%d", vmid, ctime),
					Archive:   archive,
					VolID:     volid,
					Storage:   stName,
					Mode:      "vzdump",
					SizeGiB:   bytesToGiB(asFloat(item, "size")),
					CreatedAt: createdAt,
					Status:    "verified",
				})
			}
		}
	}

	// Build real OSImage catalog from templates + ISOs on heavy sync
	images := existingImages
	if includeHeavy || len(existingImages) == 0 {
		newImages := []OSImage{}
		for _, res := range rawRes {
			if asString(res, "type") != "qemu" || asInt(res, "template") != 1 {
				continue
			}
			vmid := asInt(res, "vmid")
			node := asString(res, "node")
			name := asString(res, "name")
			if name == "" {
				name = fmt.Sprintf("template-%d", vmid)
			}
			storage := ""
			ciReady := false
			diskGiB := bytesToGiB(asFloat(res, "maxdisk"))
			if cfgMap, err := s.pve.GetVMConfig(node, vmid); err == nil {
				if ci := asString(cfgMap, "ciuser"); ci != "" {
					ciReady = true
				}
				for _, k := range []string{"ide0", "ide1", "ide2", "scsi0", "virtio0"} {
					val := asString(cfgMap, k)
					if strings.Contains(val, "cloudinit") {
						ciReady = true
					}
					if (k == "scsi0" || k == "virtio0") && val != "" {
						if i := strings.Index(val, ":"); i > 0 {
							storage = val[:i]
						}
						if sz := parseDiskSizeGiB(val); sz > 0 {
							diskGiB = float64(sz)
						}
					}
				}
			}
			newImages = append(newImages, OSImage{
				ID:             fmt.Sprintf("tpl-%d", vmid),
				Name:           name,
				OSFamily:       guessOSFamily(name),
				Version:        fmt.Sprintf("template #%d", vmid),
				Arch:           guessOSArch(name),
				Format:         "template",
				SizeGiB:        diskGiB,
				Storage:        storage,
				TemplateVMID:   vmid,
				Visibility:     "public",
				CloudInitReady: ciReady,
				MinVCPU:        max(1, asInt(res, "maxcpu")),
				MinRAMGiB:      max(1, int(math.Round(bytesToGiB(asFloat(res, "maxmem"))))),
				MinDiskGiB:     max(8, int(math.Round(diskGiB))),
			})
		}
		for stName, node := range isoStorages {
			contents, err := s.pve.GetStorageContent(node, stName, "iso")
			if err != nil {
				continue
			}
			for _, item := range contents {
				volid := asString(item, "volid")
				fname := volid
				if idx := strings.LastIndex(volid, "/"); idx >= 0 {
					fname = volid[idx+1:]
				}
				newImages = append(newImages, OSImage{
					ID:             "iso-" + slugify(fname),
					Name:           fname,
					OSFamily:       guessOSFamily(fname),
					Version:        "ISO",
					Arch:           guessOSArch(fname),
					Format:         "iso",
					SizeGiB:        bytesToGiB(asFloat(item, "size")),
					Storage:        stName,
					VolID:          volid,
					TemplateVMID:   0,
					Visibility:     "public",
					CloudInitReady: false,
					MinVCPU:        1,
					MinRAMGiB:      2,
					MinDiskGiB:     16,
				})
			}
		}
		sort.Slice(newImages, func(i, j int) bool {
			if newImages[i].Format != newImages[j].Format {
				return newImages[i].Format == "template"
			}
			return newImages[i].Name < newImages[j].Name
		})
		images = newImages
	}

	// Build real VMs list (excluding templates)
	hasUnassigned := false
	vms := make([]VM, 0, len(rawRes))
	for _, res := range rawRes {
		if asString(res, "type") != "qemu" || asInt(res, "template") == 1 {
			continue
		}
		vmid := asInt(res, "vmid")
		node := asString(res, "node")
		name := asString(res, "name")
		pool := asString(res, "pool")
		status := asString(res, "status")
		if status == "" {
			status = "stopped"
		}

		tenantID := unassignedTenantID
		if pool != "" {
			if tid, ok := poolToTenant[pool]; ok {
				tenantID = tid
			}
		}
		if tenantID == unassignedTenantID {
			hasUnassigned = true
		}

		id := fmt.Sprintf("vm-%d", vmid)
		prev, hadPrev := existingVMs[id]

		maxCPU := max(1, asInt(res, "maxcpu"))
		maxMemGiB := max(1, int(math.Round(bytesToGiB(asFloat(res, "maxmem")))))
		cpuPct := round1(asFloat(res, "cpu") * 100)
		memPct := 0.0
		if maxMem := asFloat(res, "maxmem"); maxMem > 0 {
			memPct = round1((asFloat(res, "mem") / maxMem) * 100)
		}

		vm := VM{
			ID:            id,
			VMID:          vmid,
			Name:          name,
			TenantID:      tenantID,
			ClusterID:     "cls-live",
			Node:          node,
			Status:        status,
			OS:            prev.OS,
			ImageID:       prev.ImageID,
			Flavor:        fmt.Sprintf("c%d.m%d", maxCPU, maxMemGiB),
			VCPU:          maxCPU,
			Sockets:       max(1, prev.Sockets),
			Cores:         maxCPU,
			CPUType:       prev.CPUType,
			MemoryGiB:     maxMemGiB,
			BootOrder:     prev.BootOrder,
			MountedISO:    prev.MountedISO,
			Disks:         prev.Disks,
			Networks:      prev.Networks,
			IPAddress:     prev.IPAddress,
			Tags:          prev.Tags,
			FirewallGroupID: prev.FirewallGroupID,
			SSHKeyIDs:     prev.SSHKeyIDs,
			CloudInitUser: prev.CloudInitUser,
			CloudInitYAML: prev.CloudInitYAML,
			HAState:       "disabled",
			QEMUAgent:     prev.QEMUAgent,
			UptimeSec:     asInt64(res, "uptime"),
			CPUUsagePct:   clampFloat(cpuPct, 0, 100),
			MemUsagePct:   clampFloat(memPct, 0, 100),
			DiskReadIOPS:  int(math.Round(asFloat(res, "diskread") / (1024 * 1024))),
			DiskWriteIOPS: int(math.Round(asFloat(res, "diskwrite") / (1024 * 1024))),
			NetRxMbps:     round1((asFloat(res, "netin") * 8) / 1_000_000),
			NetTxMbps:     round1((asFloat(res, "netout") * 8) / 1_000_000),
			Notes:         prev.Notes,
			Snapshots:     prev.Snapshots,
			Backups:       prev.Backups,
			RRDSeries:     prev.RRDSeries,
			CreatedAt:     prev.CreatedAt,
		}
		if vm.CreatedAt == "" {
			vm.CreatedAt = nowStr
		}
		if vm.OS == "" {
			vm.OS = "Linux (QEMU)"
		}
		if vm.Tags == nil {
			vm.Tags = []string{}
		}
		if vm.Disks == nil {
			vm.Disks = []VMDisk{}
		}
		if vm.Networks == nil {
			vm.Networks = []VMNetwork{}
		}
		if vm.Snapshots == nil {
			vm.Snapshots = []VMSnapshot{}
		}
		if vm.Backups == nil {
			vm.Backups = []VMBackup{}
		}
		if vm.RRDSeries == nil {
			vm.RRDSeries = []TelemetryPoint{}
		}
		if vm.SSHKeyIDs == nil {
			vm.SSHKeyIDs = []string{}
		}

		// Detailed config, snapshots, RRD, and guest IP on heavy sync or new VM
		if includeHeavy || !hadPrev {
			if cfgMap, err := s.pve.GetVMConfig(node, vmid); err == nil {
				vm.Sockets = max(1, asInt(cfgMap, "sockets"))
				vm.Cores = max(1, asInt(cfgMap, "cores"))
				vm.VCPU = vm.Sockets * vm.Cores
				vm.CPUType = asString(cfgMap, "cpu")
				if vm.CPUType == "" {
					vm.CPUType = "host"
				}
				if memMB := asInt(cfgMap, "memory"); memMB > 0 {
					vm.MemoryGiB = max(1, int(math.Round(float64(memMB)/1024)))
				}
				vm.BootOrder = strings.TrimPrefix(asString(cfgMap, "boot"), "order=")
				if ide2 := asString(cfgMap, "ide2"); ide2 != "" && !strings.HasPrefix(ide2, "none") {
					vm.MountedISO = strings.Split(ide2, ",")[0]
				} else {
					vm.MountedISO = "none"
				}
				if ag := asString(cfgMap, "agent"); ag != "" {
					vm.QEMUAgent = strings.Contains(ag, "1") || strings.Contains(ag, "enabled=1")
				}
				if desc := asString(cfgMap, "description"); desc != "" {
					vm.Notes = desc
				}
				if ci := asString(cfgMap, "ciuser"); ci != "" {
					vm.CloudInitUser = ci
				}
				if rawTags := asString(cfgMap, "tags"); rawTags != "" {
					vm.Tags = strings.Split(strings.ReplaceAll(rawTags, ",", ";"), ";")
				} else if pool != "" {
					vm.Tags = []string{pool}
				}
				if osType := asString(cfgMap, "ostype"); osType != "" {
					switch {
					case strings.HasPrefix(osType, "win"):
						vm.OS = "Windows (" + osType + ")"
					case osType == "l26":
						if strings.Contains(strings.ToLower(name), "ubt") || strings.Contains(strings.ToLower(name), "ubuntu") {
							vm.OS = "Ubuntu Linux"
						} else if strings.Contains(strings.ToLower(name), "truenas") {
							vm.OS = "TrueNAS SCALE"
						} else {
							vm.OS = "Linux 6.x (l26)"
						}
					}
				}
				// Disks
				disks := []VMDisk{}
				for _, bus := range []string{"scsi", "virtio", "sata"} {
					for i := 0; i < 8; i++ {
						key := fmt.Sprintf("%s%d", bus, i)
						spec := asString(cfgMap, key)
						if spec == "" || strings.Contains(spec, "media=cdrom") || strings.Contains(spec, "cloudinit") {
							continue
						}
						st := ""
						if idx := strings.Index(spec, ":"); idx > 0 {
							st = spec[:idx]
						}
						disks = append(disks, VMDisk{
							ID:        fmt.Sprintf("d-%d-%s", vmid, key),
							Name:      key,
							Storage:   st,
							SizeGiB:   parseDiskSizeGiB(spec),
							Interface: bus,
							Boot:      strings.HasPrefix(vm.BootOrder, key),
							SSD:       strings.Contains(spec, "ssd=1"),
						})
					}
				}
				if len(disks) > 0 {
					vm.Disks = disks
				}
				// Networks
				nets := []VMNetwork{}
				for i := 0; i < 8; i++ {
					key := fmt.Sprintf("net%d", i)
					spec := asString(cfgMap, key)
					if spec == "" {
						continue
					}
					n := parseNetSpec(key, spec)
					if i == 0 && vm.IPAddress != "" {
						n.IPv4 = vm.IPAddress
					}
					nets = append(nets, n)
				}
				vm.Networks = nets
				vm.Flavor = fmt.Sprintf("c%d.m%d", vm.VCPU, vm.MemoryGiB)
			}

			// Live snapshots
			if rawSnaps, err := s.pve.GetVMSnapshots(node, vmid); err == nil {
				snaps := []VMSnapshot{}
				for _, rs := range rawSnaps {
					sname := asString(rs, "name")
					if sname == "" || sname == "current" {
						continue
					}
					st := asInt64(rs, "snaptime")
					createdAt := nowStr
					if st > 0 {
						createdAt = time.Unix(st, 0).UTC().Format(time.RFC3339)
					}
					snaps = append(snaps, VMSnapshot{
						ID:          sname,
						Name:        sname,
						Description: asString(rs, "description"),
						IncludeRAM:  asInt(rs, "vmstate") == 1,
						SizeGiB:     0,
						CreatedAt:   createdAt,
						CreatedBy:   "proxmox",
					})
				}
				vm.Snapshots = snaps
			}

			// Live RRD series
			if rrd, err := s.pve.GetVMRRDData(node, vmid, "hour"); err == nil && len(rrd) > 0 {
				vm.RRDSeries = formatRRDSeries(rrd)
			}

			// Live guest agent IPv4
			if status == "running" && vm.QEMUAgent {
				if ifaces, err := s.pve.GetVMNetworkInterfaces(node, vmid); err == nil {
					if ip := extractGuestIPv4(ifaces); ip != "" {
						vm.IPAddress = ip
						if len(vm.Networks) > 0 {
							vm.Networks[0].IPv4 = ip
						}
					}
				}
			}

			// Live backups
			if bkps, ok := backupsByVMID[vmid]; ok {
				sort.Slice(bkps, func(i, j int) bool { return bkps[i].CreatedAt > bkps[j].CreatedAt })
				vm.Backups = bkps
			} else {
				vm.Backups = []VMBackup{}
			}
		} else if status == "running" {
			// Append real current telemetry point between heavy syncs
			pt := TelemetryPoint{
				Time:      now.Format("15:04"),
				CPU:       vm.CPUUsagePct,
				Memory:    vm.MemUsagePct,
				NetRxMbps: vm.NetRxMbps,
				NetTxMbps: vm.NetTxMbps,
				DiskIOPS:  vm.DiskReadIOPS + vm.DiskWriteIOPS,
			}
			vm.RRDSeries = append(vm.RRDSeries, pt)
			if len(vm.RRDSeries) > 24 {
				vm.RRDSeries = vm.RRDSeries[len(vm.RRDSeries)-24:]
			}
		}

		if vm.IPAddress == "" {
			if status == "running" {
				vm.IPAddress = "agent-unavailable"
			} else {
				vm.IPAddress = "—"
			}
		}
		vms = append(vms, vm)
	}
	sort.Slice(vms, func(i, j int) bool { return vms[i].VMID < vms[j].VMID })

	// Fetch recent real tasks on heavy sync
	var liveTasks []TaskRecord
	if includeHeavy {
		for _, n := range nodes {
			if n.Status != "online" {
				continue
			}
			rawTasks, err := s.pve.GetNodeTasks(n.Name, 30)
			if err != nil {
				continue
			}
			for _, rt := range rawTasks {
				upid := asString(rt, "upid")
				if upid == "" {
					continue
				}
				tStatus := "ok"
				progress := 100
				exit := asString(rt, "status")
				if exit == "" {
					tStatus = "running"
					progress = 50
				} else if exit != "OK" {
					tStatus = "error"
				}
				startSec := asInt64(rt, "starttime")
				endSec := asInt64(rt, "endtime")
				startedAt := nowStr
				if startSec > 0 {
					startedAt = time.Unix(startSec, 0).UTC().Format(time.RFC3339)
				}
				finishedAt := ""
				if endSec > 0 {
					finishedAt = time.Unix(endSec, 0).UTC().Format(time.RFC3339)
				}
				vmidStr := asString(rt, "id")
				vmID := ""
				vmName := vmidStr
				tenantID := unassignedTenantID
				if vmidNum, err := strconv.Atoi(vmidStr); err == nil {
					vmID = fmt.Sprintf("vm-%d", vmidNum)
					for _, vm := range vms {
						if vm.VMID == vmidNum {
							vmName = vm.Name
							tenantID = vm.TenantID
							break
						}
					}
				}
				sum := sha256.Sum256([]byte(upid))
				liveTasks = append(liveTasks, TaskRecord{
					ID:         "pve-" + hex.EncodeToString(sum[:8]),
					UPID:       upid,
					TenantID:   tenantID,
					ClusterID:  "cls-live",
					Node:       n.Name,
					VMID:       vmID,
					VMName:     vmName,
					Action:     asString(rt, "type"),
					Status:     tStatus,
					Progress:   progress,
					ActorEmail: asString(rt, "user"),
					StartedAt:  startedAt,
					FinishedAt: finishedAt,
				})
			}
		}
	}

	// Query SDN VNets if enabled
	if sdns, err := s.pve.GetSDNVNets(); err == nil {
		for _, vnet := range sdns {
			vn := asString(vnet, "vnet")
			if vn == "" {
				continue
			}
			hostNetworks = append(hostNetworks, VPCNetwork{
				ID:        "sdn-" + vn,
				Name:      firstNonEmpty(asString(vnet, "alias"), vn),
				TenantID:  unassignedTenantID,
				ClusterID: "cls-live",
				Zone:      asString(vnet, "zone"),
				VNet:      vn,
				Type:      "vxlan",
				VLANTag:   asInt(vnet, "tag"),
				Status:    "active",
				CreatedAt: nowStr,
			})
		}
	}

	// Commit updated live state atomically
	s.store.mu.Lock()
	if (hasUnassigned || len(hostNetworks) > 0) && s.findTenantLocked(unassignedTenantID) == nil {
		s.store.data.Tenants = append(s.store.data.Tenants, Tenant{
			ID: unassignedTenantID, Name: "Host VMs (Unassigned)", Slug: "host-unassigned",
			Description:    "Existing Proxmox VE guests without a tenant pool (visible to Super Admin only; read-only protection).",
			ProxmoxPool:    "",
			AuthentikGroup: s.cfg.AuthentikSuperAdminGrp,
			Region:         s.cfg.ProxmoxClusterName,
			Status:         "active",
			Quota:          ResourceQuota{VCPU: 128, MemoryGiB: 256, StorageGiB: 8000, VMs: 64, VPCs: 8},
			CreatedAt:      nowStr,
		})
	}
	s.store.data.Clusters = []Cluster{liveCluster}
	s.store.data.VMs = vms
	if includeHeavy || len(s.store.data.Images) == 0 {
		s.store.data.Images = images
	}
	// Merge host bridges/SDN into tenant networks without losing tenant-scoped custom VPCs
	if len(hostNetworks) > 0 {
		kept := []VPCNetwork{}
		for _, n := range s.store.data.Networks {
			if !strings.HasPrefix(n.ID, "bridge-") && !strings.HasPrefix(n.ID, "sdn-") {
				kept = append(kept, n)
			}
		}
		s.store.data.Networks = append(hostNetworks, kept...)
	}
	// Merge real PVE tasks into recent tasks
	if len(liveTasks) > 0 {
		seenUPID := map[string]bool{}
		merged := make([]TaskRecord, 0, len(liveTasks)+len(s.store.data.Tasks))
		for _, t := range liveTasks {
			seenUPID[t.UPID] = true
			merged = append(merged, t)
		}
		for _, t := range s.store.data.Tasks {
			if !seenUPID[t.UPID] && !strings.HasPrefix(t.ID, "pve-") {
				merged = append(merged, t)
			}
		}
		sort.Slice(merged, func(i, j int) bool { return merged[i].StartedAt > merged[j].StartedAt })
		if len(merged) > 100 {
			merged = merged[:100]
		}
		s.store.data.Tasks = merged
	}
	if err := s.store.saveLocked(); err != nil {
		log.Printf("live sync persist error: %v", err)
	}
	s.store.mu.Unlock()
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
