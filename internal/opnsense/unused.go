package opnsense

// Testronde 30/11, punt 16: ongebruikte regels en VLAN's voorstellen uit de
// logs. Regels zonder treffer in 30 dagen stonden al in het regeladvies
// (fase 40 M3), maar alleen voor regels die loggen; nu zegt het advies ook
// welke regels niet loggen (daarvan kan ClusterForge het niet weten). Een
// VLAN-interface zonder verkeer in het filterlog, zonder apparaten in de
// ARP-tabel en zonder node van ClusterForge in zijn net staat erbij als
// "lijkt ongebruikt". ClusterForge verwijdert niets: een VLAN weghalen doe
// je zelf in OPNsense.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// vlanQuietDays: zo lang moet het filterlog al lopen voor een VLAN als
// ongebruikt telt.
const vlanQuietDays = 14

var vlanDevice = regexp.MustCompile(`(?i)(^vlan|_vlan|\.\d+$)`)

// vlanIface is een VLAN-interface met wat ClusterForge erover weet.
type vlanIface struct {
	Name, Device, Descr string
	Nets                []*net.IPNet
	// Flows telt het verkeer in het filterlog over 30 dagen.
	Flows int64
	// ARP telt de apparaten in de ARP-tabel (zonder de firewalls zelf).
	ARP int
	// Node is een node van ClusterForge in zijn net.
	Node string
}

func (v vlanIface) label() string {
	if v.Descr != "" {
		return v.Descr + " (" + v.Device + ")"
	}
	return v.Name + " (" + v.Device + ")"
}

// arpEntry is een regel uit diagnostics/interface/getArp.
type arpEntry struct {
	IP        string `json:"ip"`
	Intf      string `json:"intf"`
	Permanent bool   `json:"permanent"`
}

// readVLANs vult de VLAN-interfaces van de firewall: verkeer, ARP en nodes.
// known is false als het filterlog te kort loopt of de ARP-tabel niet te
// lezen is; dan komen er geen VLAN-voorstellen.
func (s *Service) readVLANs(ctx context.Context, c Cluster, fw Firewall, ids []uuid.UUID, since *time.Time, owner map[string]string) ([]vlanIface, bool, string) {
	if fw.Facts == nil {
		return nil, false, ""
	}
	var out []vlanIface
	own := map[string]bool{}
	for _, n := range c.Nodes {
		if n.Facts == nil {
			continue
		}
		for _, i := range n.Facts.Interfaces {
			for _, a := range i.Addresses {
				ip, _, _ := strings.Cut(a, "/")
				own[ip] = true
			}
		}
		for _, v := range n.Facts.VIPs {
			ip, _, _ := strings.Cut(v.Address, "/")
			own[ip] = true
		}
	}
	for _, i := range fw.Facts.Interfaces {
		if !i.Enabled || i.Device == "" || !vlanDevice.MatchString(i.Device) {
			continue
		}
		v := vlanIface{Name: i.Name, Device: i.Device, Descr: i.Descr}
		for _, a := range i.Addresses {
			if _, n, err := net.ParseCIDR(a); err == nil {
				v.Nets = append(v.Nets, n)
			}
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, false, ""
	}
	if since == nil || s.Now().Sub(*since) < vlanQuietDays*24*time.Hour {
		return out, false, fmt.Sprintf("VLAN's zonder verkeer worden pas gemeld als het filterlog %d dagen loopt.", vlanQuietDays)
	}
	flows := map[string]int64{}
	rows, err := s.pool.Query(ctx, `SELECT iface, sum(count)::bigint FROM opnsense_flows WHERE node_id = ANY($1) AND hour >= $2 GROUP BY iface`,
		ids, s.Now().Add(-FlowsKeep))
	if err != nil {
		return out, false, ""
	}
	for rows.Next() {
		var dev string
		var n int64
		if rows.Scan(&dev, &n) == nil {
			flows[dev] = n
		}
	}
	if err := rows.Err(); err != nil {
		return out, false, ""
	}
	rows.Close()
	data, err := s.request(ctx, fw.NodeID, protocol.PVERequest{Op: protocol.OPNOpGet, Path: "diagnostics/interface/getArp"}, true)
	if err != nil {
		return out, false, "De ARP-tabel kon niet gelezen worden (" + err.Error() + "); ongebruikte VLAN's worden niet gemeld."
	}
	arp, err := parseARP(data)
	if err != nil {
		return out, false, "De ARP-tabel kon niet gelezen worden; ongebruikte VLAN's worden niet gemeld."
	}
	for i := range out {
		v := &out[i]
		v.Flows = flows[v.Device]
		for _, e := range arp {
			if e.Intf == v.Device && !e.Permanent && !own[e.IP] {
				v.ARP++
			}
		}
		for ip, host := range owner {
			p := net.ParseIP(ip)
			for _, n := range v.Nets {
				if p != nil && n.Contains(p) {
					v.Node = host
				}
			}
		}
	}
	return out, true, ""
}

// parseARP leest getArp: een lijst, of {"rows": [...]}.
func parseARP(data json.RawMessage) ([]arpEntry, error) {
	var list []arpEntry
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}
	var wrap struct {
		Rows []arpEntry `json:"rows"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, err
	}
	return wrap.Rows, nil
}

// planUnused geeft de VLAN-voorstellen en de opmerking over regels die
// niet loggen. Puur.
func planUnused(in adviceInput) ([]AutoItem, []string) {
	var out []AutoItem
	var notes []string
	if in.VLANsKnown {
		for _, v := range in.VLANs {
			if v.Flows > 0 || v.ARP > 0 || v.Node != "" {
				continue
			}
			var rules []string
			for _, r := range in.Rules {
				if r.F["interface"] == v.Name || strings.Contains(","+r.F["interface"]+",", ","+v.Name+",") {
					rules = append(rules, ruleName(r))
				}
			}
			nets := make([]string, 0, len(v.Nets))
			for _, n := range v.Nets {
				nets = append(nets, n.String())
			}
			detail := "Geen verkeer in het filterlog van 30 dagen, geen apparaten in de ARP-tabel"
			if len(nets) > 0 {
				detail += " en geen node van ClusterForge in " + strings.Join(nets, ", ")
			}
			detail += "."
			if len(rules) > 0 {
				detail += fmt.Sprintf(" Er staan %d regels op: %s.", len(rules), strings.Join(rules, ", "))
			}
			detail += " Is het echt niet meer nodig, haal dan de regels en de interface weg in OPNsense (Interfaces → Toewijzingen); ClusterForge verwijdert niets vanzelf."
			out = append(out, AutoItem{Key: "vlan:" + v.Device, Kind: "vlan", Op: "conflict", Manual: true,
				Title: "VLAN " + v.label() + " lijkt ongebruikt", Detail: detail})
		}
	}
	var nolog []string
	for _, r := range in.Rules {
		if r.F["enabled"] != "0" && r.F["action"] == "pass" && r.F["log"] != "1" {
			nolog = append(nolog, ruleName(r))
		}
	}
	if len(nolog) > 0 {
		sort.Strings(nolog)
		list := nolog
		more := ""
		if len(list) > 5 {
			list, more = list[:5], fmt.Sprintf(" en %d andere", len(nolog)-5)
		}
		notes = append(notes, fmt.Sprintf("%d doorlaatregels loggen niet (%s%s): of die gebruikt worden, kan ClusterForge niet zien. Zet Loggen aan in die regels om het te weten.",
			len(nolog), strings.Join(list, ", "), more))
	}
	return out, notes
}
