package opnsense

import (
	"context"
	"encoding/json"
	"net"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Neighbours (network discovery, step 11 of the monitoring plan): what the
// firewall knows of the devices in its networks. The ARP and NDP tables
// say who is there now; the DHCP leases add the name a device gave itself.
// Only reads; nothing on the firewall changes.

// Neighbour is one device the firewall saw.
type Neighbour struct {
	MAC       string `json:"mac"`
	IP        string `json:"ip"`
	Interface string `json:"interface"`
	Vendor    string `json:"vendor,omitempty"`
	Hostname  string `json:"hostname,omitempty"`
	// Source is arp, ndp or lease.
	Source    string `json:"source"`
	Permanent bool   `json:"permanent,omitempty"`
}

// NeighbourNet is one network of the firewall: interface, VLAN tag and
// subnet.
type NeighbourNet struct {
	Interface string `json:"interface"`
	Descr     string `json:"descr,omitempty"`
	VLAN      *int   `json:"vlan,omitempty"`
	CIDR      string `json:"cidr"`
}

// NeighbourSet is what one firewall (cluster) reported.
type NeighbourSet struct {
	Firewall string         `json:"firewall"`
	NodeID   uuid.UUID      `json:"node_id"`
	Nets     []NeighbourNet `json:"nets"`
	Devices  []Neighbour    `json:"devices"`
	// Own are the MAC addresses of the firewall itself.
	Own []string `json:"own,omitempty"`
	// Error is set when the ARP table could not be read; the set is then
	// empty.
	Error string `json:"error,omitempty"`
}

// leasePaths are the lease searches of the three DHCP servers OPNsense
// ships (dnsmasq, Kea, ISC); the ones that are not installed fail and are
// skipped.
var leasePaths = []string{"dnsmasq/leases/search", "kea/leases4/search", "dhcpv4/leases/searchLease"}

// Neighbours reads the neighbours of every firewall cluster, from the node
// ClusterForge reads from (the CARP master).
func (s *Service) Neighbours(ctx context.Context) ([]NeighbourSet, error) {
	cs, err := s.Clusters(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NeighbourSet, 0, len(cs))
	for _, c := range cs {
		fw, ok := readable(c)
		if !ok {
			continue
		}
		set := NeighbourSet{Firewall: c.Name, NodeID: fw.NodeID, Nets: []NeighbourNet{}, Devices: []Neighbour{}}
		if fw.Facts != nil {
			for _, i := range fw.Facts.Interfaces {
				if !i.Enabled {
					continue
				}
				for _, a := range i.Addresses {
					if _, n, err := net.ParseCIDR(a); err == nil {
						set.Nets = append(set.Nets, NeighbourNet{Interface: i.Device, Descr: i.Descr, VLAN: i.VLAN, CIDR: n.String()})
					}
				}
			}
		}
		data, err := s.request(ctx, fw.NodeID, protocol.PVERequest{Op: protocol.OPNOpGet, Path: "diagnostics/interface/getArp"}, false)
		if err != nil {
			set.Error = err.Error()
			out = append(out, set)
			continue
		}
		set.Devices = append(set.Devices, parseNeighbours(data, "arp")...)
		if data, err := s.request(ctx, fw.NodeID, protocol.PVERequest{Op: protocol.OPNOpGet, Path: "diagnostics/interface/getNdp"}, false); err == nil {
			set.Devices = append(set.Devices, parseNeighbours(data, "ndp")...)
		}
		for _, p := range leasePaths {
			data, err := s.request(ctx, fw.NodeID, protocol.PVERequest{Op: protocol.OPNOpPost, Path: p, Params: map[string]string{"rowCount": "-1"}}, false)
			if err != nil {
				continue
			}
			set.Devices = append(set.Devices, parseNeighbours(data, "lease")...)
		}
		for _, d := range set.Devices {
			if d.Permanent && d.Source == "arp" {
				set.Own = append(set.Own, d.MAC)
			}
		}
		out = append(out, set)
	}
	return out, nil
}

// readable is the node to read from: the master, else the first one
// ClusterForge can read.
func readable(c Cluster) (Firewall, bool) {
	for _, n := range c.Nodes {
		if c.Master != nil && n.NodeID == *c.Master && n.Why == "" {
			return n, true
		}
	}
	for _, n := range c.Nodes {
		if n.Why == "" {
			return n, true
		}
	}
	return Firewall{}, false
}

// parseNeighbours reads a list or {"rows": [...]} with the field names of
// getArp/getNdp (mac, ip, intf, manufacturer, hostname, permanent) or of
// the lease searches (hwaddr/mac, address, if/interface/if_name, hostname,
// man).
func parseNeighbours(data json.RawMessage, source string) []Neighbour {
	var rows []map[string]any
	if err := json.Unmarshal(data, &rows); err != nil {
		var wrap struct {
			Rows []map[string]any `json:"rows"`
		}
		if json.Unmarshal(data, &wrap) != nil {
			return nil
		}
		rows = wrap.Rows
	}
	str := func(r map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := r[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	out := make([]Neighbour, 0, len(rows))
	for _, r := range rows {
		mac := normMAC(strings.ReplaceAll(str(r, "mac", "hwaddr"), "-", ":"))
		ip := str(r, "ip", "address")
		if mac == "" || net.ParseIP(ip) == nil {
			continue
		}
		n := Neighbour{MAC: mac, IP: ip, Source: source,
			Interface: str(r, "intf", "if", "interface", "if_name"),
			Vendor:    str(r, "manufacturer", "man"),
			Hostname:  strings.Trim(str(r, "hostname", "client-hostname"), "?*"),
		}
		switch p := r["permanent"].(type) {
		case bool:
			n.Permanent = p
		case string:
			n.Permanent = p == "1" || p == "true"
		}
		if source == "lease" {
			// A lease without a live ARP entry may be old; it only adds the
			// name.
			if st := str(r, "state", "status"); st != "" && st != "active" && st != "0" {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}
