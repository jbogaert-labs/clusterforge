package firewall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Settings zijn de instellingen die het plan raken.
type PlanSettings struct {
	LAN     []string `json:"lan"`
	Admin   []string `json:"admin"`
	SSHFrom string   `json:"ssh_from"`
	// Unknown is de klasse voor poorten van onbekende software: lan of
	// closed.
	Unknown string `json:"unknown"`
	Strict  bool   `json:"strict"`
	// Zabbix: de adressen van de Zabbix-server en -proxy's (ClassZabbix).
	Zabbix []string `json:"zabbix,omitempty"`
}

// Port is een poort die op de node gezien is (nu of binnen de wachttijd).
type Port struct {
	Proto     string `json:"proto"`
	Port      int    `json:"port"`
	Addr      string `json:"addr,omitempty"`
	Process   string `json:"process,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Container string `json:"container,omitempty"`
	Image     string `json:"image,omitempty"`
	// Listening: nu te zien; anders onthouden.
	Listening bool `json:"listening"`
}

// Custom is een eigen regel die voor de node geldt.
type Custom struct {
	ID string `json:"id"`
	// Action is open of close.
	Action string `json:"action"`
	Proto  string `json:"proto"`
	Port   string `json:"port"`
	// Source is een klasse of een adres/netwerk (bij open).
	Source  string `json:"source"`
	Comment string `json:"comment"`
}

// Input is alles wat het plan van een node nodig heeft.
type Input struct {
	Template string
	Status   *protocol.FirewallStatus
	// Units zijn de systemd-units die enabled of actief zijn.
	Units []string
	// Keepalived: keepalived staat op de node; Unicast zijn zijn
	// unicast_peer-adressen.
	Keepalived bool
	Unicast    []string
	Ports      []Port
	Peers      []string
	VIPs       []string
	Settings   PlanSettings
	Custom     []Custom
	// Params zijn de adressen per parameter van het cluster voor
	// "param:<naam>" (ClassParamPrefix); ontbreekt er een, dan het LAN.
	Params map[string][]string
}

// Entry is één regel van het plan zoals de pagina ze toont.
type Entry struct {
	Proto string `json:"proto"`
	Port  string `json:"port"`
	// Software is de naam uit de catalogus, of leeg.
	Software string `json:"software"`
	Label    string `json:"label,omitempty"`
	Process  string `json:"process,omitempty"`
	// Class is de bronklasse, of een adres bij een eigen regel.
	Class string `json:"class"`
	// Origin: ssh, listening, remembered, unit, template, vrrp, custom,
	// docker.
	Origin string `json:"origin"`
	// State: open, closed, docker of ignored.
	State string   `json:"state"`
	From  []string `json:"from"`
	// Unknown: software die de catalogus niet kent.
	Unknown bool   `json:"unknown,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Plan is wat ClusterForge op een node wil.
type Plan struct {
	Hash     string                  `json:"hash"`
	Strict   bool                    `json:"strict"`
	Rules    []protocol.FirewallRule `json:"rules"`
	Entries  []Entry                 `json:"entries"`
	Warnings []string                `json:"warnings"`
	// VRRPMissing zijn de clusterleden waarvan ufw nu geen VRRP (protocol
	// 112) binnenlaat terwijl keepalived hier draait: split-brain-gevaar
	// (testlijst 2, 1.4).
	VRRPMissing []string `json:"vrrp_missing,omitempty"`
}

// Build rekent het plan uit.
func Build(in Input) Plan {
	b := builder{in: in, seen: map[string]int{}, tmpl: map[string]int{}}
	b.ssh()
	b.template()
	b.units()
	b.listening()
	b.docker()
	b.vrrp()
	b.custom()
	return b.finish()
}

type builder struct {
	in      Input
	entries []Entry
	seen    map[string]int // proto/port/class → index
	// tmpl: proto/poort die het template vastlegt → index (zie add).
	tmpl     map[string]int
	warnings []string
	closed   map[string]string // proto/port → reden
	// vrrpMissing: zie Plan.VRRPMissing.
	vrrpMissing []string
}

func (b *builder) resolve(class string) ([]string, string) {
	s := b.in.Settings
	switch class {
	case ClassAny:
		return []string{"any"}, ""
	case ClassLAN:
		return s.LAN, ""
	case ClassAdmin:
		if len(s.Admin) > 0 {
			return s.Admin, ""
		}
		return s.LAN, ""
	case ClassContainers:
		return ContainerNets, ""
	case ClassCluster:
		out := slices.Concat(b.in.Peers, b.in.VIPs)
		if len(out) == 0 {
			return nil, "geen andere clusterleden"
		}
		return out, ""
	case ClassPeers:
		if out := slices.Concat(b.in.Peers, b.in.VIPs); len(out) > 0 {
			return out, ""
		}
		return s.LAN, ""
	case ClassZabbix:
		if len(s.Zabbix) > 0 {
			return s.Zabbix, ""
		}
		return s.LAN, ""
	case ClassSSH:
		switch s.SSHFrom {
		case ClassAny, ClassAdmin:
			return b.resolve(s.SSHFrom)
		}
		return b.resolve(ClassLAN)
	}
	name, ok := strings.CutPrefix(class, ClassParamPrefix)
	only := false
	if !ok {
		name, ok = strings.CutPrefix(class, ClassParamOnlyPrefix)
		only = ok
	}
	if ok {
		if from := b.in.Params[name]; len(from) > 0 {
			for _, f := range from {
				if pf, err := netip.ParsePrefix(f); err == nil && pf.Addr().Is4() && pf.Bits() <= 16 {
					w := fmt.Sprintf("parameter %s laat %s toe (een /16 of ruimer): zet alleen de netwerken die het echt nodig hebben", name, f)
					if !slices.Contains(b.warnings, w) {
						b.warnings = append(b.warnings, w)
					}
				}
			}
			// De clusternodes en het VIP horen er altijd bij (checks, sync).
			out := slices.Clone(from)
			for _, a := range slices.Concat(b.in.Peers, b.in.VIPs) {
				if !slices.Contains(out, a) {
					out = append(out, a)
				}
			}
			return out, ""
		}
		if only {
			return nil, "parameter " + name + " is leeg"
		}
		return s.LAN, ""
	}
	if protocol.ValidSource(class) == nil {
		return []string{class}, ""
	}
	return nil, "onbekende bron " + class
}

// add zet een poort open (of noteert waarom niet). Een poort met dezelfde
// klasse komt één keer.
func (b *builder) add(e Entry) {
	// Een poort die het template vastlegt, houdt de klasse van het
	// template: Patroni en een luisterende postgres zouden 5432 anders
	// alsnog voor het hele LAN openzetten (pentest 13/12: 5432 bereikbaar
	// vanaf VLAN 10 op authentik, homepage, cssthema en Vault-X). Alleen
	// een eigen regel (custom) mag er nog iets bij zetten.
	if e.Origin == "unit" || e.Origin == "listening" || e.Origin == "remembered" {
		if i, ok := b.tmpl[e.Proto+"/"+e.Port]; ok {
			cur := &b.entries[i]
			if e.Software != "" && cur.Origin == "template" {
				cur.Software, cur.Unknown = e.Software, false
			}
			if cur.Process == "" {
				cur.Process = e.Process
			}
			if e.Origin == "listening" {
				cur.Origin = "listening"
			}
			return
		}
	}
	key := e.Proto + "/" + e.Port + "/" + e.Class
	if i, ok := b.seen[key]; ok {
		cur := &b.entries[i]
		if e.Software != "" && (cur.Software == "" || cur.Origin == "template" && e.Origin == "listening") {
			cur.Software, cur.Unknown = e.Software, false
		}
		if cur.Process == "" {
			cur.Process = e.Process
		}
		if e.Origin == "listening" && cur.Origin != "ssh" {
			cur.Origin = "listening"
		}
		return
	}
	if e.State == "" {
		e.State = "open"
		if e.Class == ClassIgnore {
			e.State = "ignored"
		} else if from, why := b.resolve(e.Class); len(from) == 0 {
			e.State, e.Note = "closed", why
		} else {
			e.From = from
		}
	}
	if e.From == nil {
		e.From = []string{}
	}
	b.seen[key] = len(b.entries)
	if e.Origin == "template" {
		if _, ok := b.tmpl[e.Proto+"/"+e.Port]; !ok {
			b.tmpl[e.Proto+"/"+e.Port] = len(b.entries)
		}
	}
	b.entries = append(b.entries, e)
}

func (b *builder) ssh() {
	sshPorts := []int{}
	if b.in.Status != nil {
		for _, l := range b.in.Status.Listeners {
			if l.Proto == "tcp" && l.Process == "sshd" && !l.Local() && !slices.Contains(sshPorts, l.Port) {
				sshPorts = append(sshPorts, l.Port)
			}
		}
	}
	if len(sshPorts) == 0 {
		sshPorts = []int{22}
	}
	for _, p := range sshPorts {
		b.add(Entry{Proto: "tcp", Port: strconv.Itoa(p), Software: "SSH", Process: "sshd", Class: ClassSSH, Origin: "ssh", Note: "altijd open"})
	}
}

func (b *builder) template() {
	for _, p := range Templates[b.in.Template] {
		b.add(Entry{Proto: p.Proto, Port: p.Port, Software: "template " + b.in.Template, Label: p.Label, Class: p.Class, Origin: "template"})
	}
}

func (b *builder) hasUnit(name string) bool {
	return slices.Contains(b.in.Units, name)
}

func (b *builder) units() {
	for _, u := range b.in.Units {
		for _, s := range Catalog {
			if !s.Fixed || !s.matchUnit(u) {
				continue
			}
			for _, p := range s.Ports {
				b.add(Entry{Proto: p.Proto, Port: p.Port, Software: s.Name, Label: p.Label, Class: p.Class, Origin: "unit", Note: "unit " + u})
			}
		}
	}
}

func (b *builder) listening() {
	// A full order (not only by port), so the plan does not depend on the
	// order the ports come in.
	ports := slices.Clone(b.in.Ports)
	sort.Slice(ports, func(i, j int) bool {
		a, c := ports[i], ports[j]
		switch {
		case a.Port != c.Port:
			return a.Port < c.Port
		case a.Proto != c.Proto:
			return a.Proto < c.Proto
		case a.Addr != c.Addr:
			return a.Addr < c.Addr
		case a.Process != c.Process:
			return a.Process < c.Process
		case a.Unit != c.Unit:
			return a.Unit < c.Unit
		case a.Container != c.Container:
			return a.Container < c.Container
		}
		return a.Listening && !c.Listening
	})
	for _, p := range ports {
		if a, err := netip.ParseAddr(p.Addr); err == nil && a.Unmap().IsLoopback() {
			continue
		}
		origin := "listening"
		if !p.Listening {
			origin = "remembered"
		}
		port := strconv.Itoa(p.Port)
		s, ok := identify(p.Process, p.Unit, p.Image)
		if !ok {
			s, ok = identifyPort(p.Process, p.Proto, port)
		}
		if ok && s.Key == "corosync" && len(b.in.Peers) == 0 {
			w := "corosync (Proxmox-cluster) staat open voor het hele LAN omdat deze host in geen cluster zit: zet de Proxmox-hosts in hun clustergroep (Proxmox → Hosts), dan laat de firewall corosync en rpcbind alleen van de leden toe"
			if !slices.Contains(b.warnings, w) {
				b.warnings = append(b.warnings, w)
			}
		}
		if ok && s.Key == "rpcbind" && b.hasUnit("nfs-server") {
			// On an NFS server the clients need the portmapper too, so 111
			// follows the NFS rule (LAN) instead of the cluster members.
			s = catalogEntry("nfs")
		}
		if p.Process == "docker-proxy" {
			// Het hoort bij een gepubliceerde poort; docker() toont die.
			continue
		}
		if transientClient(p.Process) {
			// An RPC client's own source port, not a service: it changes on
			// every run and kept the plan changing (see transientClients).
			continue
		}
		e := Entry{Proto: p.Proto, Port: port, Process: p.Process, Origin: origin}
		if !ok && p.Proto == "udp" && p.Port >= ephemeralLow && p.Process != "" {
			// A UDP socket of unknown software in the ephemeral range is a
			// client (a resolver, an RPC or NTP client): the kernel gives it
			// a new port every time, and opening it kept the plan changing.
			// Kernel sockets (no process, such as WireGuard) stay as they are.
			e.Class, e.Note = ClassIgnore, "kortstondige clientpoort (UDP vanaf 32768)"
			b.add(e)
			continue
		}
		switch {
		case !ok:
			e.Unknown = true
			e.Class = ClassLAN
			if b.in.Settings.Unknown == "closed" {
				e.State, e.Note = "closed", "onbekende software"
				e.Class = "closed"
			}
		default:
			e.Software = s.Name
			e.Class = s.Default
			for _, sp := range s.Ports {
				if sp.Proto == p.Proto && sp.Port == port {
					e.Class, e.Label = sp.Class, sp.Label
					break
				}
			}
			if e.Class == "" {
				e.Class, e.Unknown = ClassLAN, true
			}
		}
		if p.Container != "" {
			e.Note = strings.TrimSpace(e.Note + " container " + p.Container)
		}
		b.add(e)
	}
}

func (b *builder) docker() {
	if b.in.Status == nil {
		return
	}
	for _, c := range b.in.Status.Containers {
		s, _ := identify("", "", c.Image)
		for _, p := range c.Ports {
			if a, err := netip.ParseAddr(p.HostIP); err == nil && a.Unmap().IsLoopback() {
				continue
			}
			name := s.Name
			if name == "" {
				name = c.Image
			}
			b.add(Entry{Proto: p.Proto, Port: strconv.Itoa(p.HostPort), Software: name, Class: "docker", Origin: "docker", State: "docker",
				From: []string{}, Note: "gepubliceerd door container " + c.Name + "; Docker zet deze poort zelf open, buiten ufw om"})
		}
	}
}

func (b *builder) vrrp() {
	if !b.in.Keepalived && !slices.Contains(b.in.Units, "keepalived") {
		return
	}
	peers := slices.Clone(b.in.Unicast)
	for _, p := range b.in.Peers {
		if !slices.Contains(peers, p) {
			peers = append(peers, p)
		}
	}
	if miss := MissingVRRP(b.in.Status, peers); len(miss) > 0 {
		b.vrrpMissing = miss
		b.warnings = append(b.warnings, fmt.Sprintf("ufw laat VRRP (protocol 112) van %s niet binnen: keepalived hoort de andere node niet en neemt het VIP ook (split-brain, dubbel IP). Oplossing: VRRP toelaten",
			strings.Join(miss, ", ")))
	}
	b.add(Entry{Proto: "vrrp", Port: "", Software: "Keepalived (VRRP)", Class: ClassCluster, Origin: "vrrp"})
	for _, p := range b.in.Unicast {
		if !slices.Contains(b.in.Peers, p) {
			b.add(Entry{Proto: "vrrp", Port: "", Software: "Keepalived (VRRP)", Label: "unicast_peer", Class: p, Origin: "vrrp"})
		}
	}
}

func (b *builder) custom() {
	b.closed = map[string]string{}
	for _, c := range b.in.Custom {
		switch c.Action {
		case "close":
			b.closed[c.Proto+"/"+c.Port] = c.Comment
		case "open":
			b.add(Entry{Proto: c.Proto, Port: c.Port, Software: "eigen regel", Label: c.Comment, Class: c.Source, Origin: "custom"})
		}
	}
}

func (b *builder) finish() Plan {
	p := Plan{Strict: b.in.Settings.Strict, Rules: []protocol.FirewallRule{}, Warnings: []string{}}
	p.VRRPMissing = b.vrrpMissing
	for i := range b.entries {
		e := &b.entries[i]
		if why, ok := b.closed[e.Proto+"/"+e.Port]; ok && e.State == "open" && e.Origin != "ssh" && e.Origin != "custom" {
			e.State, e.From, e.Note = "closed", []string{}, strings.TrimSpace("eigen regel: dicht "+why)
		}
		if e.Unknown && e.State == "open" && e.Origin == "listening" {
			b.warnings = append(b.warnings, fmt.Sprintf("%s/%s (%s): onbekende software, open voor het LAN", e.Port, e.Proto, orDash(e.Process)))
		}
	}
	// Zonder beheernetwerk valt "beheer" terug op het hele LAN: dan is
	// bv. de NPM-beheer-UI op 81 vanaf elk VLAN bereikbaar (pentest 13/12).
	if len(b.in.Settings.Admin) == 0 {
		var admin []string
		for _, e := range b.entries {
			if e.Class == ClassAdmin && e.State == "open" && !slices.Contains(admin, e.Port+"/"+e.Proto) {
				admin = append(admin, e.Port+"/"+e.Proto)
			}
		}
		if len(admin) > 0 {
			b.warnings = append(b.warnings, fmt.Sprintf("geen beheernetwerk ingesteld: de beheerpoorten %s staan open voor het hele LAN. Stel het beheer-VLAN in bij Firewall → Instellingen → Beheernetwerken (admin)", strings.Join(admin, ", ")))
		}
	}
	// Regels per proto/poort: een bron die binnen een andere valt, vervalt.
	type group struct {
		proto, port string
		froms       []string
		labels      []string
	}
	var order []string
	groups := map[string]*group{}
	for _, e := range b.entries {
		if e.State != "open" {
			continue
		}
		k := e.Proto + "/" + e.Port
		g, ok := groups[k]
		if !ok {
			g = &group{proto: e.Proto, port: e.Port}
			groups[k] = g
			order = append(order, k)
		}
		g.froms = append(g.froms, e.From...)
		name := e.Software
		if name == "" {
			name = orDash(e.Process)
		}
		if old, ok := commentNames[name]; ok {
			name = old
		}
		if !slices.Contains(g.labels, name) {
			g.labels = append(g.labels, name)
		}
	}
	// Rules in a fixed order, with sorted names in the comment: the same
	// ports and sources always give the same plan and hash, whatever the
	// order of units, peers or listeners (they kept the plan changing).
	sort.Slice(order, func(i, j int) bool {
		return ruleLess(groups[order[i]].proto, groups[order[i]].port, groups[order[j]].proto, groups[order[j]].port)
	})
	for _, k := range order {
		g := groups[k]
		slices.Sort(g.labels)
		comment := commentText(strings.Join(g.labels, ", "))
		froms := minimal(g.froms)
		slices.Sort(froms)
		for _, f := range froms {
			p.Rules = append(p.Rules, protocol.FirewallRule{Action: "allow", Proto: g.proto, Port: g.port, From: f, Comment: comment})
		}
	}
	p.Entries, p.Warnings = b.entries, append(p.Warnings, b.warnings...)
	if p.Entries == nil {
		p.Entries = []Entry{}
	}
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(struct {
		R []protocol.FirewallRule
		S bool
	}{p.Rules, p.Strict})
	p.Hash = hex.EncodeToString(h.Sum(nil))[:16]
	return p
}

// ruleLess orders rules by port (numerically, ranges by their start),
// then protocol.
func ruleLess(protoA, portA, protoB, portB string) bool {
	na, nb := portStart(portA), portStart(portB)
	switch {
	case na != nb:
		return na < nb
	case portA != portB:
		return portA < portB
	}
	return protoA < protoB
}

func portStart(p string) int {
	if i := strings.IndexAny(p, ":,"); i >= 0 {
		p = p[:i]
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		return -1
	}
	return n
}

func orDash(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// commentNames keeps the old names of renamed apps in the comments of the ufw
// rules. The comment counts in the hash of the plan: with the new name every
// node with such an app would show a changed plan that opens nothing new.
var commentNames = map[string]string{"Vault-X": "VaultX", "LookForge": "cssthema", "LabBeacon": "Homepage"}

// commentText maakt een geldig ufw-commentaar.
func commentText(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" ._/:+()-", r):
			sb.WriteRune(r)
		case r == ',':
			sb.WriteString(" +")
		}
	}
	out := protocol.FirewallCommentPrefix + sb.String()
	if len(out) > 80 {
		out = out[:80]
	}
	return strings.TrimSpace(out)
}

// minimal haalt dubbele bronnen weg en bronnen die binnen een andere vallen.
func minimal(froms []string) []string {
	type src struct {
		raw string
		p   netip.Prefix
	}
	var list []src
	for _, f := range froms {
		if f == "any" {
			return []string{"any"}
		}
		if a, err := netip.ParseAddr(f); err == nil {
			list = append(list, src{raw: a.String(), p: netip.PrefixFrom(a, a.BitLen())})
			continue
		}
		if pr, err := netip.ParsePrefix(f); err == nil {
			list = append(list, src{raw: pr.Masked().String(), p: pr.Masked()})
		}
	}
	var out []string
	for i, s := range list {
		covered := false
		for j, o := range list {
			if i == j {
				continue
			}
			if o.p.Bits() < s.p.Bits() && o.p.Contains(s.p.Addr()) || o.p == s.p && j < i {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, s.raw)
		}
	}
	return out
}

// MissingVRRP geeft de peers waarvan een actieve ufw met standaard deny
// geen VRRP binnenlaat. Een regel telt als hij allow is, voor vrrp of elk
// protocol, zonder poort, en van any, het adres of een netwerk erom.
func MissingVRRP(st *protocol.FirewallStatus, peers []string) []string {
	if st == nil || !st.Active || (st.Incoming != "deny" && st.Incoming != "reject") {
		return nil
	}
	var out []string
	for _, p := range peers {
		ip, err := netip.ParseAddr(p)
		if err != nil || !ip.Is4() {
			continue
		}
		ok := false
		for _, r := range st.Rules {
			if r.Action != "allow" || (r.Direction != "" && r.Direction != "in") || r.Port != "" {
				continue
			}
			if r.Proto != "vrrp" && r.Proto != "any" && r.Proto != "" && r.Proto != "112" {
				continue
			}
			if fromCovers(r.From, ip) {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, p)
		}
	}
	return out
}

func fromCovers(from string, ip netip.Addr) bool {
	from = strings.TrimSpace(strings.ToLower(from))
	switch from {
	case "", "any", "anywhere", "0.0.0.0/0":
		return true
	}
	if a, err := netip.ParseAddr(from); err == nil {
		return a == ip
	}
	if p, err := netip.ParsePrefix(from); err == nil {
		return p.Contains(ip)
	}
	return false
}

// VRRPScript is het eenmalige commando dat VRRP van de peers toelaat.
func VRRPScript(peers []string) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, p := range peers {
		if _, err := netip.ParseAddr(p); err != nil {
			continue
		}
		fmt.Fprintf(&b, "ufw allow proto vrrp from %s comment '%sVRRP keepalived'\n", p, protocol.FirewallCommentPrefix)
	}
	b.WriteString("ufw status | grep -i vrrp\n")
	return b.String()
}

// transientClients are short-lived RPC client programs. Each run binds a
// random privileged UDP source port that shows up as a listening socket.
// Proxmox runs showmount every few seconds for NFS storage, so a host saw a
// new "port" on every status round; those ports were remembered for the
// grace period, the plan kept changing and automatic apply looped until the
// brake stopped it.
var transientClients = map[string]bool{
	"showmount":  true,
	"rpcinfo":    true,
	"mount.nfs":  true,
	"mount.nfs4": true,
	"umount.nfs": true,
}

func transientClient(proc string) bool { return transientClients[proc] }

// ephemeralLow is the start of the ephemeral port range of Linux
// (net.ipv4.ip_local_port_range, 32768-60999 by default).
const ephemeralLow = 32768
