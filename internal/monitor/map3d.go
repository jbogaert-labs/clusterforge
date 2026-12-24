package monitor

import (
	"context"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// The 3D network map: everything monitoring knows about the network as
// one graph, for a view with a plane per network. Each network (VLAN or
// subnet) is a layer with a hub in the middle; monitored hosts, devices
// found by network discovery or a subnet rule, the monitoring proxies and
// the firewalls sit on or between the layers. Hosts and clusters carry
// the worst open problem. The browser places and draws everything.

// Map3D node kinds.
const (
	Map3DNetwork  = "network"
	Map3DHost     = "host"
	Map3DDevice   = "device"
	Map3DCluster  = "cluster"
	Map3DProxy    = "proxy"
	Map3DFirewall = "firewall"
)

const maxMap3DNodes = 3000

// Map3D is the graph.
type Map3D struct {
	Layers []Map3DLayer `json:"layers"`
	Nodes  []Map3DNode  `json:"nodes"`
	Links  []Map3DLink  `json:"links"`
	// Truncated says devices were left out to stay under the limit.
	Truncated bool `json:"truncated"`
}

// Map3DLayer is one network.
type Map3DLayer struct {
	ID    string `json:"id"`
	CIDR  string `json:"cidr"`
	VLAN  *int   `json:"vlan,omitempty"`
	Label string `json:"label"`
	// Hosts and Devices count what sits on the layer.
	Hosts   int `json:"hosts"`
	Devices int `json:"devices"`
	// Severity is the worst open problem of the hosts on it (-1 = none).
	Severity int `json:"severity"`
}

// Map3DNode is one thing on the map. Layer is empty for things between
// layers (clusters, proxies, firewalls).
type Map3DNode struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Label   string     `json:"label"`
	Address string     `json:"address"`
	Layer   string     `json:"layer"`
	Ref     *uuid.UUID `json:"ref,omitempty"`
	// Severity is the worst open problem (-1 = none); Problems how many.
	Severity int  `json:"severity"`
	Problems int  `json:"problems"`
	Enabled  bool `json:"enabled"`
	// Detail is a short extra line: the vendor or SNMP name of a device,
	// the cluster of a host, the version of a proxy.
	Detail string `json:"detail"`
}

// Map3DLink connects two nodes.
type Map3DLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Kind is member (host in a network), cluster (host in a cluster),
	// proxy (proxy checks the network) or gateway (firewall serves it).
	Kind string `json:"kind"`
}

// map3dNet is a known network with its VLAN.
type map3dNet struct {
	prefix netip.Prefix
	vlan   *int
	label  string
}

// Map3D builds the graph within the hosts the scope allows. Devices,
// proxies and firewalls are only shown to users who see every host.
func (s *Service) Map3D(ctx context.Context, sc *Scope) (Map3D, error) {
	out := Map3D{Layers: []Map3DLayer{}, Nodes: []Map3DNode{}, Links: []Map3DLink{}}
	hosts, err := s.HostsIn(ctx, sc)
	if err != nil {
		return out, err
	}
	full := !sc.Restricted()

	// Known networks: the firewall interfaces seen by network discovery,
	// the subnet rules and the proxy networks.
	var nets []map3dNet
	addNet := func(cidr string, vlan *int, label string) {
		p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
		if err != nil || !p.Addr().Is4() {
			return
		}
		p = p.Masked()
		for i := range nets {
			if nets[i].prefix == p {
				if nets[i].vlan == nil {
					nets[i].vlan = vlan
				}
				if nets[i].label == "" {
					nets[i].label = label
				}
				return
			}
		}
		nets = append(nets, map3dNet{p, vlan, label})
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT cidr, vlan, interface FROM mon_net_devices WHERE cidr <> ''`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var cidr, iface string
		var vlan *int
		if err := rows.Scan(&cidr, &vlan, &iface); err != nil {
			rows.Close()
			return out, err
		}
		addNet(cidr, vlan, iface)
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT cidr, name FROM mon_subnet_rules`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var cidr, name string
		if err := rows.Scan(&cidr, &name); err != nil {
			rows.Close()
			return out, err
		}
		addNet(cidr, nil, name)
	}
	rows.Close()
	proxies, err := s.ListProxies(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range proxies {
		for _, n := range p.Networks {
			addNet(n, nil, "")
		}
	}

	layers := map[string]*Map3DLayer{}
	// layerOf gives the layer of an address: the smallest known network
	// that holds it, else its /24; "" for names and IPv6.
	layerOf := func(address string) string {
		a, err := netip.ParseAddr(strings.TrimSpace(address))
		if err != nil || !a.Unmap().Is4() {
			return ""
		}
		a = a.Unmap()
		best := -1
		for i, n := range nets {
			if n.prefix.Contains(a) && (best < 0 || n.prefix.Bits() > nets[best].prefix.Bits()) {
				best = i
			}
		}
		var n map3dNet
		if best >= 0 {
			n = nets[best]
		} else {
			p, _ := a.Prefix(24)
			n = map3dNet{prefix: p}
		}
		id := "net:" + n.prefix.String()
		if layers[id] == nil {
			label := n.prefix.String()
			if n.vlan != nil {
				label = "VLAN " + strconv.Itoa(*n.vlan) + " · " + label
			}
			if n.label != "" {
				label += " (" + n.label + ")"
			}
			layers[id] = &Map3DLayer{ID: id, CIDR: n.prefix.String(), VLAN: n.vlan, Label: label, Severity: -1}
		}
		return id
	}

	sev, err := s.openSeverities(ctx)
	if err != nil {
		return out, err
	}
	nodeIDs := map[string]bool{}
	add := func(n Map3DNode) bool {
		if nodeIDs[n.ID] {
			return false
		}
		nodeIDs[n.ID] = true
		out.Nodes = append(out.Nodes, n)
		return true
	}
	link := func(from, to, kind string) {
		out.Links = append(out.Links, Map3DLink{From: from, To: to, Kind: kind})
	}

	// Node hosts have no address of their own: take the node's.
	nodeIP := map[uuid.UUID]string{}
	rows, err = s.pool.Query(ctx, `SELECT h.id, host(n.primary_ip) FROM mon_hosts h JOIN nodes n ON n.id = h.node_id WHERE n.primary_ip IS NOT NULL`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id uuid.UUID
		var ip string
		if err := rows.Scan(&id, &ip); err != nil {
			rows.Close()
			return out, err
		}
		nodeIP[id] = ip
	}
	rows.Close()

	byIP := map[string]bool{}
	clusters := map[uuid.UUID]string{}
	for _, h := range hosts {
		st := stateOf(sev, "h:"+h.ID.String())
		id := "host:" + h.ID.String()
		ref := h.ID
		if h.Address == "" {
			h.Address = nodeIP[h.ID]
		}
		layer := layerOf(h.Address)
		add(Map3DNode{ID: id, Kind: Map3DHost, Label: h.Name, Address: h.Address, Layer: layer, Ref: &ref,
			Severity: st.severity, Problems: st.count, Enabled: h.Enabled, Detail: h.ClusterName})
		if layer != "" {
			l := layers[layer]
			l.Hosts++
			if h.Enabled && st.severity > l.Severity {
				l.Severity = st.severity
			}
			link(id, layer, "member")
		}
		if a, err := netip.ParseAddr(h.Address); err == nil {
			byIP[a.Unmap().String()] = true
		}
		if h.ClusterID != nil {
			clusters[*h.ClusterID] = h.ClusterName
			link(id, "cluster:"+h.ClusterID.String(), "cluster")
		}
	}
	cids := make([]uuid.UUID, 0, len(clusters))
	for cid := range clusters {
		cids = append(cids, cid)
	}
	sort.Slice(cids, func(i, j int) bool { return clusters[cids[i]] < clusters[cids[j]] })
	for _, cid := range cids {
		name := clusters[cid]
		st := openState{severity: -1}
		if sc.allowsCluster(cid) {
			st = stateOf(sev, "c:"+cid.String())
		}
		ref := cid
		add(Map3DNode{ID: "cluster:" + cid.String(), Kind: Map3DCluster, Label: name, Ref: &ref,
			Severity: st.severity, Problems: st.count, Enabled: true})
	}

	if full {
		for _, p := range proxies {
			id := "proxy:" + p.Name
			add(Map3DNode{ID: id, Kind: Map3DProxy, Label: p.Name, Address: p.Address, Severity: -1, Enabled: p.Alive, Detail: p.Version})
			for _, n := range p.Networks {
				if pr, err := netip.ParsePrefix(n); err == nil {
					if layer := layerOf(pr.Masked().Addr().String()); layer != "" {
						link(id, layer, "proxy")
					}
				}
			}
		}
		// Firewalls serve the networks their interfaces are in.
		rows, err := s.pool.Query(ctx, `SELECT DISTINCT firewall, cidr FROM mon_net_devices WHERE cidr <> '' ORDER BY 1, 2`)
		if err != nil {
			return out, err
		}
		var fwLinks [][2]string
		for rows.Next() {
			var fw, cidr string
			if err := rows.Scan(&fw, &cidr); err != nil {
				rows.Close()
				return out, err
			}
			fwLinks = append(fwLinks, [2]string{fw, cidr})
		}
		rows.Close()
		for _, fl := range fwLinks {
			id := "firewall:" + fl[0]
			add(Map3DNode{ID: id, Kind: Map3DFirewall, Label: fl[0], Severity: -1, Enabled: true})
			if pr, err := netip.ParsePrefix(fl[1]); err == nil {
				if layer := layerOf(pr.Masked().Addr().String()); layer != "" {
					link(id, layer, "gateway")
				}
			}
		}
		if err := s.map3dDevices(ctx, &out, byIP, layerOf, layers, add, link); err != nil {
			return out, err
		}
	}

	for _, l := range layers {
		out.Layers = append(out.Layers, *l)
	}
	sort.Slice(out.Layers, func(i, j int) bool {
		a, _ := netip.ParsePrefix(out.Layers[i].CIDR)
		b, _ := netip.ParsePrefix(out.Layers[j].CIDR)
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c < 0
		}
		return a.Bits() < b.Bits()
	})
	for _, l := range out.Layers {
		add(Map3DNode{ID: l.ID, Kind: Map3DNetwork, Label: l.Label, Address: l.CIDR, Layer: l.ID, Severity: l.Severity, Enabled: true})
	}
	return out, nil
}

// map3dDevices adds the addresses that answer on the network but are no
// host: from network discovery (last 7 days) and from subnet rules.
func (s *Service) map3dDevices(ctx context.Context, out *Map3D, byIP map[string]bool, layerOf func(string) string,
	layers map[string]*Map3DLayer, add func(Map3DNode) bool, link func(from, to, kind string)) error {
	type dev struct{ ip, label, detail string }
	var devs []dev
	rows, err := s.pool.Query(ctx, `SELECT ip, coalesce(nullif(name, ''), nullif(hostname, ''), mac), vendor FROM mon_net_devices
		WHERE ip <> '' AND node_id IS NULL AND last_seen > now() - interval '7 days' ORDER BY ip`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d dev
		if err := rows.Scan(&d.ip, &d.label, &d.detail); err != nil {
			rows.Close()
			return err
		}
		devs = append(devs, d)
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT ip, coalesce(nullif(snmp_name, ''), nullif(dns, ''), ip), snmp_descr FROM mon_subnet_found
		WHERE host_id IS NULL AND up ORDER BY ip`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d dev
		if err := rows.Scan(&d.ip, &d.label, &d.detail); err != nil {
			rows.Close()
			return err
		}
		devs = append(devs, d)
	}
	rows.Close()
	for _, d := range devs {
		a, err := netip.ParseAddr(d.ip)
		if err != nil {
			continue
		}
		ip := a.Unmap().String()
		if byIP[ip] {
			continue
		}
		if len(out.Nodes) >= maxMap3DNodes {
			out.Truncated = true
			return nil
		}
		layer := layerOf(ip)
		id := "device:" + ip
		if !add(Map3DNode{ID: id, Kind: Map3DDevice, Label: d.label, Address: ip, Layer: layer, Severity: -1, Enabled: true,
			Detail: clipText(d.detail, 120)}) {
			continue
		}
		byIP[ip] = true
		if layer != "" {
			layers[layer].Devices++
			link(id, layer, "member")
		}
	}
	return nil
}

type openState struct{ severity, count int }

// openSeverities gives the worst open problem and the number of open
// problems per host ("h:<id>") and per cluster ("c:<id>").
func (s *Service) openSeverities(ctx context.Context) (map[string]openState, error) {
	rows, err := s.pool.Query(ctx, `SELECT coalesce('h:' || host_id::text, 'c:' || cluster_id::text), max(severity), count(*)
		FROM mon_problems WHERE resolved_at IS NULL AND (host_id IS NOT NULL OR cluster_id IS NOT NULL) GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]openState{}
	for rows.Next() {
		var k string
		var sev int16
		var n int
		if err := rows.Scan(&k, &sev, &n); err != nil {
			return nil, err
		}
		out[k] = openState{int(sev), n}
	}
	return out, rows.Err()
}

// stateOf gives the open problems under a key; severity -1 when none.
func stateOf(m map[string]openState, key string) openState {
	if st, ok := m[key]; ok {
		return st
	}
	return openState{severity: -1}
}
