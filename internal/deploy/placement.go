package deploy

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

var hostRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,62}$`)

func placementKey(role string, index int) string { return fmt.Sprintf("%s/%d", role, index) }

func placementIndex(list []Placement) map[string]Placement {
	out := map[string]Placement{}
	for _, pl := range list {
		out[placementKey(pl.Role, pl.Index)] = pl
	}
	return out
}

// checkPlacement controleert de vorm van de keuzes per node; of host en
// storage bestaan, controleert placeNodes.
func checkPlacement(t *Target) error {
	if len(t.Placement) > 100 {
		return invalid("target.placement", "te veel nodes in de plaatsing")
	}
	seen := map[string]bool{}
	var keep []Placement
	for _, pl := range t.Placement {
		pl.Role, pl.Host, pl.Storage = strings.TrimSpace(pl.Role), strings.TrimSpace(pl.Host), strings.TrimSpace(pl.Storage)
		if pl.Host == "" && pl.Storage == "" && pl.VMID == 0 && strings.TrimSpace(pl.Address) == "" && pl.CPU == 0 && pl.MemoryMiB == 0 && pl.DiskGiB == 0 {
			continue
		}
		pl.Address = strings.TrimSpace(pl.Address)
		switch {
		case pl.CPU < 0 || pl.CPU > 512:
			return invalid("target.placement", "%s/%d: CPU moet tussen 1 en 512 liggen", pl.Role, pl.Index)
		case pl.MemoryMiB != 0 && (pl.MemoryMiB < 256 || pl.MemoryMiB > 16<<20):
			return invalid("target.placement", "%s/%d: geheugen moet minstens 256 MB zijn", pl.Role, pl.Index)
		case pl.DiskGiB < 0 || pl.DiskGiB > 65536:
			return invalid("target.placement", "%s/%d: ongeldige schijf %d GB", pl.Role, pl.Index, pl.DiskGiB)
		case pl.VMID < 0:
			return invalid("target.placement", "%s/%d: ongeldig nummer %d", pl.Role, pl.Index, pl.VMID)
		}
		if pl.Role == "" || pl.Index < 1 {
			return invalid("target.placement", "elke keuze per node noemt een rol en een volgnummer")
		}
		if pl.Host != "" && !hostRe.MatchString(pl.Host) {
			return invalid("target.placement", "ongeldige Proxmox-host %q", pl.Host)
		}
		if pl.Storage != "" && !storageRe.MatchString(pl.Storage) {
			return invalid("target.placement", "ongeldige storage %q", pl.Storage)
		}
		k := placementKey(pl.Role, pl.Index)
		if seen[k] {
			return invalid("target.placement", "%s staat twee keer in de plaatsing", k)
		}
		seen[k] = true
		keep = append(keep, pl)
	}
	t.Placement = keep
	return nil
}

// unknownPlacement weigert een keuze per node voor een rol of volgnummer
// die de template niet maakt (7/12: rol "node" in plaats van "relay" werd
// stil genegeerd, en ClusterForge koos dan zelf hosts en VIP-plaatsing).
func unknownPlacement(list []Placement, nodes []plannedNode) error {
	have := map[string]bool{}
	roles := map[string]int{}
	var order []string
	for _, n := range nodes {
		have[placementKey(n.Role, n.Index)] = true
		if _, ok := roles[n.Role]; !ok {
			order = append(order, n.Role)
		}
		roles[n.Role] = max(roles[n.Role], n.Index)
	}
	for _, pl := range list {
		if have[placementKey(pl.Role, pl.Index)] {
			continue
		}
		var known []string
		for _, r := range order {
			known = append(known, fmt.Sprintf("%s (1-%d)", r, roles[r]))
		}
		if _, ok := roles[pl.Role]; ok {
			return invalid("target.placement", "%s/%d: de rol %s heeft maar %d node(s)", pl.Role, pl.Index, pl.Role, roles[pl.Role])
		}
		return invalid("target.placement", "%s/%d: de template kent de rol %q niet; kies uit %s", pl.Role, pl.Index, pl.Role, strings.Join(known, ", "))
	}
	return nil
}

// hostUnusable zegt waarom een gekozen Proxmox-host niet kan (7/12: een
// host die alleen degraded was door een crashende bouncer kreeg "offline of
// heeft geen agent", wat de echte reden verborg).
func hostUnusable(name string, hosts []proxmox.HostInfo, agents map[string]pvehost.Host, newCT bool) string {
	i := slices.IndexFunc(hosts, func(h proxmox.HostInfo) bool { return h.Name == name })
	switch {
	case i < 0:
		return fmt.Sprintf("Proxmox-host %s bestaat niet in deze Proxmox-koppeling", name)
	case !hosts[i].Online:
		return fmt.Sprintf("Proxmox meldt host %s als offline", name)
	case !newCT:
		return fmt.Sprintf("Proxmox-host %s is niet bruikbaar", name)
	}
	h, ok := agents[name]
	if !ok {
		return fmt.Sprintf("Proxmox-host %s heeft geen agent die bij deze koppeling hoort (Nodes → Agent installeren)", name)
	}
	if why := h.Ready(); why != "" {
		return why
	}
	return fmt.Sprintf("Proxmox-host %s is niet bruikbaar", name)
}

// placeNodes kiest per VM of CT de Proxmox-host en de storage. Wat in
// Target.Placement gekozen is, blijft; de rest verdeelt ClusterForge over
// de online hosts, zodat twee nodes van een cluster niet op dezelfde host
// staan als het kan. Staat de template niet op gedeelde storage, dan kloont
// de uitrol op de host van de template en verhuist de kopie daarna.
func (s *Service) placeNodes(ctx context.Context, p *params) error {
	// Eigen CT's (vm.net, 8/12) staan vast op hun host, in elke koppeling.
	chosenOwn := placementIndex(p.Target.Placement)
	rest := 0
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.VM.Own == nil {
			rest++
			continue
		}
		if s.Hosts == nil {
			return invalid("target.placement", "deze server kan geen CT's maken via een Proxmox-host")
		}
		h, err := s.Hosts.Find(ctx, n.VM.Host)
		if err != nil {
			return invalid("target.placement", "%s: %s", n.Hostname, err.Error())
		}
		if why := h.Ready(); why != "" {
			return invalid("target.placement", "%s: %s", n.Hostname, why)
		}
		n.Host, n.Storage = h.PVENode, or(chosenOwn[placementKey(n.Role, n.Index)].Storage, n.VM.Own.Storage)
	}
	if rest == 0 {
		return nil
	}
	hosts, err := s.pve.Hosts(ctx, p.Target.ProxmoxID)
	if err != nil {
		return err
	}
	storages, err := s.pve.Storages(ctx, p.Target.ProxmoxID)
	if err != nil {
		return err
	}
	var img store.ProxmoxResource
	agentHosts := map[string]bool{}
	var allAgents map[string]pvehost.Host
	if p.Target.NewCT() {
		// Nieuwe CT's kunnen alleen op een host met een agent.
		if s.Hosts == nil {
			return invalid("target.create", "deze server kan geen CT's maken via een Proxmox-host")
		}
		if allAgents, err = s.Hosts.ForConnection(ctx, p.Target.ProxmoxID); err != nil {
			return err
		}
		for name, h := range allAgents {
			if h.Ready() == "" {
				agentHosts[name] = true
			}
		}
	} else {
		var err error
		img, err = s.q.GetProxmoxGuest(ctx, store.GetProxmoxGuestParams{ConnectionID: p.Target.ProxmoxID, Vmid: int32p(p.Target.ImageVMID)})
		if err != nil {
			return err
		}
	}
	guestType := p.Target.ImageType
	if guestType == "" {
		guestType = img.Type
	}
	kind := "VM's"
	if guestType == "lxc" {
		kind = "CT's"
	}
	online := map[string]proxmox.HostInfo{}
	var names []string
	for _, h := range hosts {
		if h.Online && (!p.Target.NewCT() || agentHosts[h.Name]) {
			online[h.Name] = h
			names = append(names, h.Name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		if p.Target.NewCT() {
			return invalid("target.placement", "er is geen Proxmox-host online met een agent die CT's kan maken")
		}
		return invalid("target.placement", "er is geen Proxmox-host online")
	}
	find := func(name, host string) (proxmox.StorageInfo, bool) {
		for _, st := range storages {
			if st.Name == name && st.On(host) {
				return st, true
			}
		}
		return proxmox.StorageInfo{}, false
	}
	// fits zegt waarom een node niet op host kan, of leeg als het kan.
	fits := func(n *plannedNode, host string) string {
		name := or(n.Storage, p.ImageStorage)
		if name == "" && p.Target.NewCT() {
			if _, ok := bestStorage(storages, host); !ok {
				return fmt.Sprintf("op %s is geen actieve storage waar containers op mogen", host)
			}
			return ""
		}
		if name == "" {
			return ""
		}
		st, ok := find(name, host)
		switch {
		case !ok:
			return fmt.Sprintf("storage %s bestaat niet op %s", name, host)
		case !st.Holds(guestType):
			return fmt.Sprintf("op storage %s mogen geen %s (zet in Proxmox bij de storage %s aan)", name, kind, map[bool]string{true: "Container", false: "Disk image"}[guestType == "lxc"])
		case !st.Active:
			return fmt.Sprintf("storage %s is niet actief op %s", name, host)
		}
		return ""
	}

	chosen := placementIndex(p.Target.Placement)
	count := map[string]int{}
	needMem := map[string]int64{}
	place := func(n *plannedNode, host string) {
		n.Host = host
		count[host]++
		needMem[host] += int64(n.VM.MemoryMiB) << 20
	}
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.VM.Own != nil {
			continue
		}
		pl := chosen[placementKey(n.Role, n.Index)]
		n.Storage = or(pl.Storage, p.Target.Storage)
		n.Host = ""
		if pl.Host == "" {
			// De template vraagt een host voor deze rol (vm.host, 7/12).
			pl.Host = n.VM.Host
		}
		if pl.Host == "" {
			continue
		}
		if _, ok := online[pl.Host]; !ok {
			return invalid("target.placement", "%s: %s", n.Hostname, hostUnusable(pl.Host, hosts, allAgents, p.Target.NewCT()))
		}
		if why := fits(n, pl.Host); why != "" {
			return invalid("target.placement", "%s: %s", n.Hostname, why)
		}
		place(n, pl.Host)
	}
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.Host != "" || n.VM.Own != nil {
			continue
		}
		best := ""
		var why string
		for _, h := range names {
			if w := fits(n, h); w != "" {
				why = w
				continue
			}
			if best == "" {
				best = h
				continue
			}
			// Eerst de host met de minste nodes van dit cluster, dan die
			// met het meeste vrije geheugen, dan zonder verhuizing.
			bh, hh := online[best], online[h]
			bf, hf := bh.FreeMem-needMem[best], hh.FreeMem-needMem[h]
			switch {
			case count[h] != count[best]:
				if count[h] < count[best] {
					best = h
				}
			case hf != bf:
				if hf > bf {
					best = h
				}
			case !p.ImageShared && h == img.PveNode:
				best = h
			}
		}
		if best == "" {
			field := "target.placement"
			if p.Target.Storage != "" && n.Storage == p.Target.Storage {
				field = "target.storage"
			}
			return invalid(field, "%s: geen online Proxmox-host past (%s)", n.Hostname, why)
		}
		place(n, best)
	}

	if p.Target.NewCT() {
		// De storage per CT: gekozen, of de beste op zijn host.
		for i := range p.Nodes {
			n := &p.Nodes[i]
			if n.Storage == "" && n.VM.Own == nil {
				n.Storage, _ = bestStorage(storages, n.Host)
			}
		}
	}
	for _, h := range names {
		if needMem[h] > online[h].FreeMem {
			// Het veld met het geheugen van de eerste rol, zoals memory of
			// server_memory.
			field := "params.memory"
			if tpl, ok := s.Templates.Get(p.Template, p.Version); ok {
				if name := tpl.MemoryParam(); name != "" {
					field = "params." + name
				}
			}
			return invalid(field, "op %s is maar %d MB geheugen vrij; de nieuwe %s vragen %d MB",
				h, online[h].FreeMem>>20, kind, needMem[h]>>20)
		}
	}

	// Vrije ruimte per storage: een gedeelde storage telt één keer.
	type slot struct{ name, node string }
	needDisk := map[slot]int64{}
	chosenStorage := map[slot]bool{}
	for _, n := range p.Nodes {
		name := or(n.Storage, p.ImageStorage)
		st, ok := find(name, n.Host)
		if !ok {
			continue
		}
		k := slot{st.Name, st.Node}
		if st.Shared {
			k.node = ""
		}
		needDisk[k] += int64(max(n.VM.DiskGiB, p.ImageSizeGiB)) << 30
		if chosen[placementKey(n.Role, n.Index)].Storage != "" {
			chosenStorage[k] = true
		}
	}
	for _, st := range storages {
		k := slot{st.Name, st.Node}
		if st.Shared {
			k.node = ""
		}
		need := needDisk[k]
		if need == 0 || st.Total == 0 || need <= st.Free {
			continue
		}
		where := st.Name
		if !st.Shared {
			where += " op " + st.Node
		}
		field := "target.storage"
		if chosenStorage[k] || p.Target.Storage == "" {
			field = "target.placement"
		}
		return invalid(field, "op storage %s is maar %d GB vrij; de nieuwe %s vragen %d GB", where, st.Free>>30, kind, need>>30)
	}
	return nil
}
