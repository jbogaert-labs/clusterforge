// Package netreqs is de plugin firewall-vereisten (7/12): elke rol van een
// cluster zegt in zijn template (network:) of in de extra vereisten van het
// cluster wat hij op de firewall nodig heeft (uitgaande namen en poorten,
// LAN-toegang, port forwards op WAN, publiceren via NPM). ClusterForge maakt
// daar aliassen en regels van op OPNsense, toont het verschil eerst als
// voorbeeld en als checklist, en past alleen toe wat een beheerder kiest:
// als één wijziging via opnsense.change (herstelpunt, terugdraaitimer,
// proeven, naam overtikken, op prod code of wachtwoord) met auditlog.
//
// ClusterForge raakt alleen wat van hem is: aliassen die met cfr_ beginnen
// en regels en port forwards met een omschrijving die met cf-req: begint.
// Het maakt alleen pass-regels, nooit op een beschermd net (standaard VLAN
// 90, beheer) en nooit een port forward van een beheerpoort; anti-lockout,
// Proxmox, ClusterForge zelf en SSH blijven zoals ze zijn.
package netreqs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// Mark staat voor de omschrijving van elke regel van ClusterForge.
	Mark = "cf-req:"
	// AliasPrefix: aliassen van deze plugin. Niet cf_: die zijn van het
	// automatisch beheer van de OPNsense-module, dat onbekende cf_-aliassen
	// voorstelt om weg te halen.
	AliasPrefix = "cfr_"
	// MaxCalls past in één opnsense.change.
	MaxCalls = 50
)

// Settings zijn de instellingen van de plugin.
type Settings struct {
	// LANSource is de bron van ingress_lan zonder from: een alias of net.
	LANSource string `json:"lan_source"`
	// Protected zijn netten die ClusterForge nooit raakt: geen regels op hun
	// interface en geen port forward naar een adres erin.
	Protected []string `json:"protected"`
	// NoForward zijn poorten die nooit van WAN doorgestuurd worden.
	NoForward []int `json:"no_forward"`
	// BaseOn: de basis geldt voor elke rol (CT_basis_extern bij de beheerder).
	BaseOn bool              `json:"base_on"`
	Base   templates.Network `json:"base"`
	// BaseFrom is een bestaande alias op de firewall (bij de beheerder
	// CT_basis_extern) waarvan ClusterForge bij elke controle de adressen,
	// netten en namen overneemt in de basis: wie daar roterende IP's
	// bijzet (Docker Hub op AWS, CrowdSec, GitHub), hoeft dat niet ook in
	// ClusterForge te doen. Leeg = niets overnemen.
	BaseFrom string `json:"base_from"`
	// Extern publiceren: WAN 80/443 naar NPM mag alleen nog
	// van Cloudflare komen (alias CloudflareAlias, bij de beheerder Cloudflare_IPs:
	// cloudflare.com/ips-v4 + ips-v6, dagelijks bijgewerkt). ClusterForge
	// zet die regel niet (80/443 stuurt het nooit door) maar controleert hem
	// en zet hem op de checklist.
	ExternCloudflare bool   `json:"extern_cloudflare"`
	CloudflareAlias  string `json:"cloudflare_alias"`
	// Notify: ontbrekende vereisten in Aandacht nodig.
	Notify  bool     `json:"notify"`
	Ignored []string `json:"ignored"`
}

// DefaultSettings: VLAN 90 beschermd, basis zoals CT_basis_extern van 7/12.
func DefaultSettings() Settings {
	return Settings{
		LANSource: "Prive_netten",
		Protected: []string{"192.168.90.0/24"},
		NoForward: []int{22, 53, 80, 443, 4222, 8006, 8007, 8080, 8443, 10050, 10051},
		BaseOn:    true,
		BaseFrom:  "CT_basis_extern",
		Base: templates.Network{
			EgressFQDN: []string{
				"api.crowdsec.net", "hub-data.crowdsec.net", "version.crowdsec.net", "blocklists.api.crowdsec.net",
				"database.clamav.net",
				"github.com", "api.github.com", "codeload.github.com", "objects.githubusercontent.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com",
				"ghcr.io", "pkg-containers.githubusercontent.com",
				"registry-1.docker.io", "index.docker.io", "auth.docker.io", "production.cloudflare.docker.com",
				"lscr.io", "quay.io", "cdn01.quay.io", "cdn02.quay.io", "cdn03.quay.io",
				"pypi.org", "files.pythonhosted.org", "registry.npmjs.org",
			},
			// GitHub (meta) en npm op Cloudflare: roterende adressen die een
			// FQDN-alias mist.
			EgressNets: []string{"140.82.112.0/20", "143.55.64.0/20", "185.199.108.0/22", "192.30.252.0/22", "104.16.0.0/19"},
		},
		ExternCloudflare: true,
		CloudflareAlias:  "Cloudflare_IPs",
		Notify:           true,
		Ignored:          []string{},
	}
}

// Host is een node van een rol.
type Host struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

// Role is een rol van een cluster met zijn vereisten.
type Role struct {
	Name  string            `json:"name"`
	Hosts []Host            `json:"hosts"`
	Net   templates.Network `json:"network"`
	// Source: template, extra of beide.
	Source string `json:"source"`
}

// App is een cluster met vereisten.
type App struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Slug     string    `json:"slug"`
	Template string    `json:"template,omitempty"`
	VIPs     []string  `json:"vips"`
	Roles    []Role    `json:"roles"`
	// NPM: dit is het cluster van Nginx Proxy Manager.
	NPM bool `json:"-"`
	// Error: de vereisten konden niet gelezen worden.
	Error string `json:"error,omitempty"`
}

// Iface is een interface van de firewall met haar netten.
type Iface struct {
	Name  string
	Descr string
	Nets  []*net.IPNet
}

func (i Iface) label() string {
	if i.Descr != "" {
		return i.Descr + " (" + i.Name + ")"
	}
	return i.Name
}

// Have is wat er op de firewall staat.
type Have struct {
	Aliases []Obj
	Filter  []Obj
	DNAT    []Obj
	// FilterOK en DNATOK: de API kon gelezen worden.
	FilterOK bool
	DNATOK   bool
}

// Obj is een rij van de firewall.
type Obj struct {
	UUID string
	F    map[string]string
}

// Item is één voorstel of punt van de checklist.
type Item struct {
	Key     string `json:"key"`
	Cluster string `json:"cluster"`
	Role    string `json:"role,omitempty"`
	// Kind is alias, filter of dnat.
	Kind string `json:"kind"`
	// Op is ok, add, set, del, skip (niet nodig of niet toegestaan) of
	// manual (zelf doen, bv. zonder NPM-cluster in ClusterForge).
	Op     string `json:"op"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	// Check is de regel voor de checklist.
	Check   string `json:"check"`
	Ignored bool   `json:"ignored"`
	// Manual: alleen als je het zelf kiest (weghalen).
	Manual bool `json:"manual,omitempty"`
	call   *protocol.OPNCall
	phase  int
}

// Plan is de uitkomst voor één firewall.
type Plan struct {
	Items []Item   `json:"items"`
	Notes []string `json:"notes"`
	// Pending telt wat Toepassen zou doen (niet genegeerd, niet handmatig).
	Pending int `json:"pending"`
	// PerCluster: openstaande punten per cluster.
	PerCluster map[string]int `json:"per_cluster"`
}

// Input is alles wat de planner nodig heeft.
type Input struct {
	Apps     []App
	Ifaces   []Iface
	Settings Settings
	Have     Have
}

var nameBad = regexp.MustCompile(`[^a-z0-9_]+`)

// aliasName maakt een aliasnaam van hoogstens 32 tekens met cfr_ ervoor.
func aliasName(parts ...string) string {
	s := strings.Trim(nameBad.ReplaceAllString(strings.ToLower(strings.Join(parts, "_")), "_"), "_")
	n := AliasPrefix + s
	if len(n) <= 32 {
		return n
	}
	h := sha256.Sum256([]byte(s))
	return strings.TrimRight(n[:26], "_") + "_" + hex.EncodeToString(h[:])[:5]
}

func short(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:8]
}

// descr is de omschrijving van een regel: merk, sleutel, vingerafdruk van
// de gewenste velden en uitleg.
func descr(key, hash, text string) string {
	d := Mark + key + " " + hash + " " + text
	if len(d) > 250 {
		d = d[:250]
	}
	return d
}

// parseDescr haalt sleutel en vingerafdruk uit een omschrijving.
func parseDescr(d string) (key, hash string, ok bool) {
	if !strings.HasPrefix(d, Mark) {
		return "", "", false
	}
	f := strings.Fields(strings.TrimPrefix(d, Mark))
	if len(f) < 2 {
		return "", "", false
	}
	return f[0], f[1], true
}

func fingerprint(body map[string]any) string {
	keys := make([]string, 0, len(body))
	for k := range body {
		if k != "description" && k != "descr" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%v;", k, body[k])
	}
	return short(b.String())
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

type planner struct {
	in      Input
	items   []Item
	notes   []string
	aliases map[string]wantAlias
	order   []string
	prot    []*net.IPNet
	wan     *Iface
	npm     *App
}

type wantAlias struct {
	name, typ, descr, cluster string
	content                   []string
}

func (p *planner) alias(cluster, name, typ, d string, content []string) string {
	content = splitList(strings.Join(content, "\n"))
	if a, ok := p.aliases[name]; ok {
		a.content = splitList(strings.Join(append(a.content, content...), "\n"))
		p.aliases[name] = a
		return name
	}
	p.aliases[name] = wantAlias{name: name, typ: typ, descr: Mark + " " + d, cluster: cluster, content: content}
	p.order = append(p.order, name)
	return name
}

func (p *planner) protected(ip net.IP) bool {
	for _, n := range p.prot {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ifaceOf is de interface met het net van ip.
func (p *planner) ifaceOf(ip net.IP) *Iface {
	for i := range p.in.Ifaces {
		for _, n := range p.in.Ifaces[i].Nets {
			if n.Contains(ip) {
				return &p.in.Ifaces[i]
			}
		}
	}
	return nil
}

func (p *planner) ifaceProtected(i *Iface) bool {
	for _, n := range i.Nets {
		for _, pn := range p.prot {
			if pn.Contains(n.IP) || n.Contains(pn.IP) {
				return true
			}
		}
	}
	return false
}

// portValue geeft een poort voor een regel: één poort letterlijk, een
// bereik als poortalias (lo:hi), want het formaat van bereiken verschilt per
// OPNsense-versie.
func (p *planner) portValue(cluster string, ports ...templates.Port) string {
	if len(ports) == 1 {
		lo, hi, _ := ports[0].Range()
		if lo == hi {
			return strconv.Itoa(lo)
		}
	}
	var content, parts []string
	for _, pt := range ports {
		lo, hi, _ := pt.Range()
		if lo == hi {
			content = append(content, strconv.Itoa(lo))
			parts = append(parts, strconv.Itoa(lo))
		} else {
			content = append(content, fmt.Sprintf("%d:%d", lo, hi))
			parts = append(parts, fmt.Sprintf("%d_%d", lo, hi))
		}
	}
	return p.alias(cluster, aliasName(append([]string{"p"}, parts...)...), "port", "poorten "+strings.Join(content, ", "), content)
}

func protoValue(proto string) string {
	switch proto {
	case "tcp":
		return "TCP"
	case "udp":
		return "UDP"
	case "tcp/udp":
		return "TCP/UDP"
	}
	return "any"
}

// rule zet een filterregel in het plan.
func (p *planner) rule(app *App, role, key string, ifaces []*Iface, proto, src, dst, port, text string) {
	names := make([]string, 0, len(ifaces))
	labels := make([]string, 0, len(ifaces))
	for _, i := range ifaces {
		if !slices.Contains(names, i.Name) {
			names = append(names, i.Name)
			labels = append(labels, i.label())
		}
	}
	sort.Strings(names)
	body := map[string]any{
		"enabled": "1", "action": "pass", "quick": "1", "interface": strings.Join(names, ","), "direction": "in",
		"ipprotocol": "inet", "protocol": protoValue(proto), "source_net": src, "destination_net": dst,
		"destination_port": port, "log": "0",
	}
	hash := fingerprint(body)
	body["description"] = descr(key, hash, app.Name+"/"+role+": "+text)
	pp := ""
	if port != "" {
		pp = " poort " + port
	}
	check := fmt.Sprintf("Regel op %s: pass %s van %s naar %s%s (%s)", strings.Join(labels, ", "), strings.ToUpper(proto), src, dst, pp, text)
	p.items = append(p.items, Item{Key: key, Cluster: app.Name, Role: role, Kind: "filter", Title: text, Check: check,
		Detail: fmt.Sprintf("%s · %s → %s%s", strings.Join(labels, ", "), src, dst, pp),
		call:   &protocol.OPNCall{Path: "firewall/filter/addRule", Body: map[string]any{"rule": body}}, phase: 2})
}

func (p *planner) skip(app *App, role, key, kind, title, why string) {
	p.items = append(p.items, Item{Key: key, Cluster: app.Name, Role: role, Kind: kind, Op: "skip", Title: title, Detail: why, Check: title + ": " + why})
}

// targets zijn de adressen van een rol voor ingress en forwards: het VIP
// (standaard als het cluster er een heeft) of de nodes.
func targets(app *App, r *Role, target string) []string {
	if target != "nodes" && len(app.VIPs) > 0 {
		return app.VIPs[:1]
	}
	out := []string{}
	for _, h := range r.Hosts {
		out = append(out, h.IP)
	}
	return out
}

// Build is puur: wat moet er op de firewall om elke vereiste te laten
// kloppen.
func Build(in Input) Plan {
	p := &planner{in: in, aliases: map[string]wantAlias{}}
	for _, s := range in.Settings.Protected {
		if _, n, err := net.ParseCIDR(s); err == nil {
			p.prot = append(p.prot, n)
		} else if ip := net.ParseIP(s); ip != nil {
			p.prot = append(p.prot, &net.IPNet{IP: ip, Mask: net.CIDRMask(len(ip)*8, len(ip)*8)})
		}
	}
	for i := range in.Ifaces {
		if in.Ifaces[i].Name == "wan" {
			p.wan = &in.Ifaces[i]
		}
	}
	for i := range in.Apps {
		if in.Apps[i].NPM {
			p.npm = &in.Apps[i]
		}
	}
	if in.Settings.BaseOn && in.Settings.BaseFrom != "" {
		p.in.Settings.Base, p.notes = mirrorBase(in.Settings.Base, in.Settings.BaseFrom, in.Have.Aliases, p.notes)
	}
	apps := slices.Clone(in.Apps)
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	for i := range apps {
		p.app(&apps[i])
	}
	if in.Settings.ExternCloudflare && p.npm != nil {
		p.externCloudflare()
	}
	return p.finish()
}

// mirrorBase neemt de inhoud van een bestaande alias over in de basis:
// adressen en netten bij de vaste reeksen, namen bij de namen, en geneste
// aliassen (zoals GitHub_netten) als naam in de netwerkalias.
func mirrorBase(base templates.Network, from string, aliases []Obj, notes []string) (templates.Network, []string) {
	byName := map[string]Obj{}
	for _, a := range aliases {
		byName[a.F["name"]] = a
	}
	src, ok := byName[from]
	if !ok {
		return base, append(notes, "De alias "+from+" (basis overnemen) bestaat niet op deze firewall; alleen de basis uit de instellingen geldt.")
	}
	base.EgressFQDN = slices.Clone(base.EgressFQDN)
	base.EgressNets = slices.Clone(base.EgressNets)
	n := 0
	for _, v := range splitList(src.F["content"]) {
		switch {
		case templates.ValidNet(v):
			if !slices.Contains(base.EgressNets, v) {
				base.EgressNets = append(base.EgressNets, v)
				n++
			}
		case templates.ValidFQDN(strings.ToLower(v)):
			if !slices.Contains(base.EgressFQDN, strings.ToLower(v)) {
				base.EgressFQDN = append(base.EgressFQDN, strings.ToLower(v))
				n++
			}
		default:
			if _, exists := byName[v]; exists && !strings.HasPrefix(v, AliasPrefix) && !slices.Contains(base.EgressNets, v) {
				base.EgressNets = append(base.EgressNets, v)
				n++
			}
		}
	}
	if n > 0 {
		notes = append(notes, fmt.Sprintf("De basis neemt %d adressen, netten en namen over uit de alias %s.", n, from))
	}
	return base, notes
}

func (p *planner) app(app *App) {
	if app.Error != "" {
		p.notes = append(p.notes, app.Name+": "+app.Error)
		return
	}
	for ri := range app.Roles {
		r := &app.Roles[ri]
		if len(r.Hosts) == 0 {
			continue
		}
		// Interfaces van de nodes; nodes buiten deze firewall tellen niet.
		var ifs []*Iface
		var hostIPs []string
		for _, h := range r.Hosts {
			ip := net.ParseIP(h.IP)
			if ip == nil {
				continue
			}
			i := p.ifaceOf(ip)
			if i == nil || i == p.wan {
				continue
			}
			if p.ifaceProtected(i) || p.protected(ip) {
				p.skip(app, r.Name, "prot:"+app.Slug+"/"+r.Name+"/"+h.IP, "filter", h.Name+" zit op een beschermd net", "ClusterForge raakt de regels van dit net nooit")
				continue
			}
			if !slices.Contains(ifs, i) {
				ifs = append(ifs, i)
			}
			hostIPs = append(hostIPs, h.IP)
		}
		if len(hostIPs) == 0 {
			continue
		}
		base := app.Slug + "/" + r.Name
		src := p.alias(app.Name, aliasName(app.Slug, r.Name), "host", "nodes van "+app.Name+" rol "+r.Name, append(slices.Clone(hostIPs), app.VIPs...))
		n := r.Net
		if p.in.Settings.BaseOn && !p.in.Settings.Base.Empty() {
			p.egressWeb(app, r.Name, base+"/basis", ifs, src, "basis", p.in.Settings.Base, aliasName("basis"))
		}
		p.egressWeb(app, r.Name, base, ifs, src, "uitgaand", n, aliasName(app.Slug, r.Name, "ext"))
		for _, e := range n.EgressPorts {
			p.egressPort(app, r.Name, base, ifs, src, e)
		}
		for _, e := range n.IngressLAN {
			p.ingress(app, r, base, e)
		}
		for _, e := range n.WANForward {
			p.forward(app, r, base, e)
		}
		for _, e := range n.PublishNPM {
			p.publish(app, r, base, e)
		}
	}
}

// egressWeb: TCP (80/443 of egress_fqdn_ports) naar de namen en de vaste
// reeksen, elk met een eigen alias en regel.
func (p *planner) egressWeb(app *App, role, base string, ifs []*Iface, src, what string, n templates.Network, name string) {
	ports := n.EgressFQDNPorts
	if len(ports) == 0 {
		ports = []templates.Port{"80", "443"}
	}
	port := ""
	if len(n.EgressFQDN) > 0 || len(n.EgressNets) > 0 {
		port = p.portValue(app.Name, ports...)
	}
	if len(n.EgressFQDN) > 0 {
		a := p.alias(app.Name, name, "host", what+" (namen)", n.EgressFQDN)
		p.rule(app, role, "out:"+base+"/"+what+"-namen", ifs, "tcp", src, a, port, what+" naar "+strings.Join(n.EgressFQDN, ", "))
	}
	if len(n.EgressNets) > 0 {
		a := p.alias(app.Name, aliasName(strings.TrimPrefix(name, AliasPrefix), "net"), "network", what+" (vaste reeksen)", n.EgressNets)
		p.rule(app, role, "out:"+base+"/"+what+"-netten", ifs, "tcp", src, a, port, what+" naar vaste reeksen "+strings.Join(n.EgressNets, ", "))
	}
}

func (p *planner) egressPort(app *App, role, base string, ifs []*Iface, src string, e templates.NetRule) {
	key := "out:" + base + "/" + e.Proto + "-" + string(e.Port) + "-" + e.To
	text := strings.TrimSpace(e.Note)
	if text == "" {
		text = "uitgaand " + e.Proto + " " + string(e.Port) + " naar " + e.To
	}
	dst := e.To
	switch {
	case e.To == "any":
	case templates.ValidNet(e.To):
		ip, _, _ := net.ParseCIDR(e.To)
		if ip == nil {
			ip = net.ParseIP(e.To)
		}
		same := true
		for _, i := range ifs {
			if !slices.ContainsFunc(i.Nets, func(n *net.IPNet) bool { return n.Contains(ip) }) {
				same = false
			}
		}
		if same {
			p.skip(app, role, key, "filter", text, "geen regel nodig: het doel zit in hetzelfde net als de nodes")
			return
		}
	case templates.ValidFQDN(e.To):
		dst = p.alias(app.Name, aliasName("f", e.To), "host", e.To, []string{e.To})
	}
	port := ""
	if e.Proto != "any" {
		port = p.portValue(app.Name, e.Port)
	}
	p.rule(app, role, key, ifs, e.Proto, src, dst, port, text)
}

// ingress: van de LAN-bron naar het VIP of de nodes, op elke interface
// behalve WAN, de beschermde en die van het doel zelf.
func (p *planner) ingress(app *App, r *Role, base string, e templates.NetRule) {
	from := e.From
	if from == "" {
		from = p.in.Settings.LANSource
	}
	text := strings.TrimSpace(e.Note)
	if text == "" {
		text = "LAN naar " + e.Proto + " " + string(e.Port)
	}
	key := "in:" + base + "/" + e.Proto + "-" + string(e.Port)
	if f := strings.Fields(from); len(f) > 1 {
		from = p.alias(app.Name, aliasName(app.Slug, r.Name, "van", e.Proto, string(e.Port)), "network", text+" (bronnen)", f)
	}
	tg := targets(app, r, e.Target)
	var dstIf *Iface
	if len(tg) > 0 {
		dstIf = p.ifaceOf(net.ParseIP(tg[0]))
	}
	// role:<rol>: de nodes van een andere rol van dit cluster, op hun eigen
	// interfaces (camera-opnemer: de medianodes naar de API).
	var srcIfs []*Iface
	if rn, ok := strings.CutPrefix(from, "role:"); ok {
		var ips []string
		for _, rr := range app.Roles {
			if rr.Name != rn {
				continue
			}
			for _, h := range rr.Hosts {
				if ip := net.ParseIP(h.IP); ip != nil {
					if i := p.ifaceOf(ip); i != nil && !slices.Contains(srcIfs, i) {
						srcIfs = append(srcIfs, i)
					}
					ips = append(ips, h.IP)
				}
			}
		}
		if len(ips) == 0 {
			p.skip(app, r.Name, key, "filter", text, "de rol "+rn+" heeft geen nodes achter deze firewall")
			return
		}
		from = p.alias(app.Name, aliasName(app.Slug, rn), "host", "nodes van "+app.Name+" rol "+rn, append(ips, app.VIPs...))
	}
	var ifs []*Iface
	for i := range p.in.Ifaces {
		x := &p.in.Ifaces[i]
		if x == p.wan || x == dstIf || len(x.Nets) == 0 || p.ifaceProtected(x) {
			continue
		}
		if srcIfs != nil && !slices.Contains(srcIfs, x) {
			continue
		}
		if fromIP, fromNet, err := net.ParseCIDR(from); err == nil {
			// Alleen de interfaces van dat net.
			if !slices.ContainsFunc(x.Nets, func(n *net.IPNet) bool { return fromNet.Contains(n.IP) || n.Contains(fromIP) }) {
				continue
			}
		}
		ifs = append(ifs, x)
	}
	if len(ifs) == 0 {
		p.skip(app, r.Name, key, "filter", text, "geen regel nodig: de bron zit in hetzelfde net als het doel (of alleen op beschermde netten)")
		return
	}
	dst := tg[0]
	if len(tg) > 1 {
		dst = aliasName(app.Slug, r.Name)
	}
	p.rule(app, r.Name, key, ifs, e.Proto, from, dst, p.portValue(app.Name, e.Port), text)
}

func (p *planner) forward(app *App, r *Role, base string, e templates.NetRule) {
	text := strings.TrimSpace(e.Note)
	if text == "" {
		text = "port forward " + e.Proto + " " + string(e.Port)
	}
	key := "wan:" + base + "/" + e.Proto + "-" + string(e.Port)
	if p.wan == nil {
		p.skip(app, r.Name, key, "dnat", text, "de firewall heeft geen interface wan")
		return
	}
	lo, hi, _ := e.Port.Range()
	for _, np := range p.in.Settings.NoForward {
		if np >= lo && np <= hi {
			p.skip(app, r.Name, key, "dnat", text, fmt.Sprintf("poort %d stuurt ClusterForge nooit door (instelling Nooit doorsturen)", np))
			return
		}
	}
	tg := targets(app, r, "vip")
	if len(tg) == 0 {
		return
	}
	ip := net.ParseIP(tg[0])
	if ip == nil || p.protected(ip) {
		p.skip(app, r.Name, key, "dnat", text, tg[0]+" zit op een beschermd net")
		return
	}
	port := p.portValue(app.Name, e.Port)
	nat := map[string]any{"interface": "wan", "protocol": strings.ToLower(e.Proto), "target": tg[0], "local-port": strconv.Itoa(lo),
		"destination": map[string]any{"network": "wanip", "port": port}}
	nat["descr"] = descr(key, fingerprint(nat), app.Name+"/"+r.Name+": "+text)
	p.items = append(p.items, Item{Key: key, Cluster: app.Name, Role: r.Name, Kind: "dnat", Title: text,
		Detail: fmt.Sprintf("WAN %s %s → %s", strings.ToUpper(e.Proto), port, tg[0]),
		Check:  fmt.Sprintf("Port forward op WAN: %s %s naar %s (%s), met pass-regel op WAN", strings.ToUpper(e.Proto), string(e.Port), tg[0], text),
		call:   &protocol.OPNCall{Path: "firewall/d_nat/addRule", Body: map[string]any{"rule": nat}}, phase: 2})
	// De filterregel op WAN laat het vertaalde verkeer door; los van de
	// koppeling in de NAT-regel, die per versie verschilt.
	p.rule(app, r.Name, "wanpass:"+base+"/"+e.Proto+"-"+string(e.Port), []*Iface{p.wan}, e.Proto, "any", tg[0], port, text+" (WAN)")
}

func (p *planner) publish(app *App, r *Role, base string, e templates.NetRule) {
	text := "NPM naar " + app.Name + " poort " + string(e.Port)
	key := "npm:" + base + "/" + string(e.Port)
	tg := targets(app, r, e.Target)
	if len(tg) == 0 {
		return
	}
	if p.npm == nil || len(p.npm.Roles) == 0 {
		p.items = append(p.items, Item{Key: key, Cluster: app.Name, Role: r.Name, Kind: "filter", Op: "manual", Title: text,
			Detail: "geen NPM-cluster in ClusterForge",
			Check:  fmt.Sprintf("Zet %s in Nginx_backend_hosts en poort %s in Nginx_backend_poorten", tg[0], string(e.Port))})
		return
	}
	var ifs []*Iface
	var src []string
	for _, rr := range p.npm.Roles {
		for _, h := range rr.Hosts {
			if ip := net.ParseIP(h.IP); ip != nil {
				if i := p.ifaceOf(ip); i != nil && i != p.wan && !p.ifaceProtected(i) && !slices.Contains(ifs, i) {
					ifs = append(ifs, i)
				}
				src = append(src, h.IP)
			}
		}
	}
	src = append(src, p.npm.VIPs...)
	if len(ifs) == 0 {
		p.skip(app, r.Name, key, "filter", text, "de nodes van NPM zitten niet achter deze firewall")
		return
	}
	dstIP := net.ParseIP(tg[0])
	if dstIP != nil && slices.ContainsFunc(ifs, func(i *Iface) bool {
		return slices.ContainsFunc(i.Nets, func(n *net.IPNet) bool { return n.Contains(dstIP) })
	}) {
		p.skip(app, r.Name, key, "filter", text, "geen regel nodig: NPM en de app zitten in hetzelfde net")
		return
	}
	a := p.alias(p.npm.Name, aliasName("npm"), "host", "Nginx Proxy Manager", src)
	dst := tg[0]
	if len(tg) > 1 {
		dst = aliasName(app.Slug, r.Name)
	}
	p.rule(app, r.Name, key, ifs, "tcp", a, dst, p.portValue(app.Name, e.Port), text)
}

// finish vergelijkt met wat er staat en zet de aanroepen in volgorde:
// aliassen eerst, dan regels, dan weghalen.
func (p *planner) finish() Plan {
	out := Plan{Notes: append([]string{}, p.notes...), PerCluster: map[string]int{}}
	have := p.in.Have
	byName := map[string]Obj{}
	for _, a := range have.Aliases {
		byName[strings.ToLower(a.F["name"])] = a
	}
	var items []Item
	for _, name := range p.order {
		w := p.aliases[name]
		body := map[string]any{"alias": map[string]any{
			"enabled": "1", "name": w.name, "type": w.typ, "content": strings.Join(w.content, "\n"), "description": w.descr,
		}}
		it := Item{Key: "alias:" + name, Cluster: w.cluster, Kind: "alias", Title: "alias " + name,
			Check: fmt.Sprintf("Alias %s (%s): %s", name, w.typ, strings.Join(w.content, ", ")), phase: 1}
		h, ok := byName[name]
		switch {
		case !ok:
			it.Op, it.Detail = "add", strings.Join(w.content, ", ")
			it.call = &protocol.OPNCall{Path: "firewall/alias/addItem", Body: body}
		case strings.HasPrefix(strings.ToLower(h.F["type"]), w.typ) && slices.Equal(splitList(h.F["content"]), w.content) && h.F["enabled"] != "0":
			it.Op = "ok"
		default:
			it.Op, it.Detail = "set", diff(splitList(h.F["content"]), w.content)
			it.call = &protocol.OPNCall{Path: "firewall/alias/setItem/" + h.UUID, Body: body}
		}
		items = append(items, it)
	}
	wantAliases := map[string]bool{}
	for _, n := range p.order {
		wantAliases[n] = true
	}
	// Regels: per sleutel vergelijken met de eigen regels op de firewall.
	owned := func(list []Obj, field string) map[string]Obj {
		m := map[string]Obj{}
		for _, o := range list {
			if k, _, ok := parseDescr(o.F[field]); ok {
				m[k] = o
			}
		}
		return m
	}
	filter := owned(have.Filter, "description")
	dnat := owned(have.DNAT, "descr")
	seen := map[string]bool{}
	for _, it := range p.items {
		if it.call == nil {
			items = append(items, it)
			continue
		}
		seen[it.Key] = true
		list, field, ctrl, readable := filter, "description", "filter", have.FilterOK
		root := it.call.Body["rule"].(map[string]any)
		if it.Kind == "dnat" {
			list, field, ctrl, readable = dnat, "descr", "d_nat", have.DNATOK
		}
		_, want, _ := parseDescr(fmt.Sprint(root[field]))
		h, ok := list[it.Key]
		switch {
		case !readable:
			it.Op, it.call = "manual", nil
			it.Detail = "de " + ctrl + "-regels van deze firewall zijn niet te lezen via de API (OPNsense te oud?); zet dit zelf"
		case !ok:
			it.Op = "add"
		default:
			_, got, _ := parseDescr(h.F[field])
			if got == want && h.F["enabled"] != "0" {
				it.Op, it.call = "ok", nil
			} else {
				it.Op = "set"
				it.call = &protocol.OPNCall{Path: "firewall/" + ctrl + "/setRule/" + h.UUID, Body: it.call.Body}
			}
		}
		items = append(items, it)
	}
	// Eigen regels en aliassen die niet meer nodig zijn: alleen op keuze.
	for _, x := range []struct {
		m    map[string]Obj
		kind string
		ctrl string
	}{{filter, "filter", "filter"}, {dnat, "dnat", "d_nat"}} {
		keys := make([]string, 0, len(x.m))
		for k := range x.m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if seen[k] {
				continue
			}
			o := x.m[k]
			items = append(items, Item{Key: k, Kind: x.kind, Op: "del", Manual: true, Title: "regel van ClusterForge die niet meer nodig is",
				Detail: o.F["description"] + o.F["descr"], Check: "Weghalen: " + o.F["description"] + o.F["descr"],
				call: &protocol.OPNCall{Path: "firewall/" + x.ctrl + "/delRule/" + o.UUID}, phase: 3})
		}
	}
	for _, a := range have.Aliases {
		n := strings.ToLower(a.F["name"])
		if strings.HasPrefix(n, AliasPrefix) && !wantAliases[n] && a.UUID != "" {
			items = append(items, Item{Key: "alias:" + n, Kind: "alias", Op: "del", Manual: true, Title: "alias " + n + " is niet meer nodig",
				Detail: "Haal eerst de regels weg die hem gebruiken.", Check: "Weghalen: alias " + n,
				call: &protocol.OPNCall{Path: "firewall/alias/delItem/" + a.UUID}, phase: 4})
		}
	}
	for i := range items {
		it := &items[i]
		it.Ignored = slices.Contains(p.in.Settings.Ignored, it.Key)
		if (it.Op == "add" || it.Op == "set") && !it.Ignored {
			out.Pending++
			if it.Cluster != "" {
				out.PerCluster[it.Cluster]++
			}
		}
		if it.Op == "manual" && !it.Ignored && it.Cluster != "" {
			out.PerCluster[it.Cluster]++
		}
	}
	out.Items = items
	return out
}

func diff(cur, want []string) string {
	var plus, minus []string
	for _, w := range want {
		if !slices.Contains(cur, w) {
			plus = append(plus, "+"+w)
		}
	}
	for _, c := range cur {
		if !slices.Contains(want, c) {
			minus = append(minus, "-"+c)
		}
	}
	return strings.Join(append(plus, minus...), " ")
}

// Calls geeft de aanroepen van de gekozen sleutels, in een veilige
// volgorde: aliassen, regels, regels weg, aliassen weg.
func (pl Plan) Calls(keys []string) ([]protocol.OPNCall, []string) {
	var picked []Item
	for _, it := range pl.Items {
		if it.call != nil && slices.Contains(keys, it.Key) {
			picked = append(picked, it)
		}
	}
	sort.SliceStable(picked, func(i, j int) bool { return picked[i].phase < picked[j].phase })
	// Een gekozen regel heeft zijn aliassen nodig: die gaan mee als ze
	// ontbreken of afwijken.
	need := map[string]bool{}
	for _, it := range picked {
		if it.Kind == "filter" || it.Kind == "dnat" {
			b, _ := it.call.Body["rule"].(map[string]any)
			for _, v := range b {
				collect(v, need)
			}
		}
	}
	var extra []Item
	for _, it := range pl.Items {
		if it.Kind == "alias" && it.call != nil && (it.Op == "add" || it.Op == "set") && need[strings.TrimPrefix(it.Key, "alias:")] &&
			!slices.ContainsFunc(picked, func(x Item) bool { return x.Key == it.Key }) {
			extra = append(extra, it)
		}
	}
	all := append(extra, picked...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].phase < all[j].phase })
	calls := make([]protocol.OPNCall, 0, len(all))
	names := make([]string, 0, len(all))
	for _, it := range all {
		calls = append(calls, *it.call)
		names = append(names, it.Key)
	}
	return calls, names
}

func collect(v any, need map[string]bool) {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, AliasPrefix) {
			need[t] = true
		}
	case map[string]any:
		for _, x := range t {
			collect(x, need)
		}
	}
}

// Checklist is de lijst in Markdown voor wie de firewall zelf bijwerkt.
func (pl Plan) Checklist(firewall string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Firewall-vereisten voor %s\n\n", firewall)
	cluster := "\x00"
	n := 0
	for _, it := range pl.Items {
		if it.Op == "ok" || it.Ignored {
			continue
		}
		if it.Cluster != cluster {
			cluster = it.Cluster
			name := cluster
			if name == "" {
				name = "Opruimen"
			}
			fmt.Fprintf(&b, "\n## %s\n\n", name)
		}
		box := "[ ]"
		if it.Op == "skip" {
			box = "[-]"
		}
		fmt.Fprintf(&b, "- %s %s\n", box, it.Check)
		n++
	}
	if n == 0 {
		b.WriteString("Alles staat er al.\n")
	}
	return b.String()
}

// --- Extern publiceren (13/12) --------------------------------------------------

// ExternKey is de sleutel van het punt Extern publiceren.
const ExternKey = "extern:cloudflare"

func firstOf(f map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(f[k]); v != "" {
			return v
		}
	}
	return ""
}

// webPort zegt of een poortveld 80 of 443 raakt (getal, bereik, http/https).
func webPort(v string) bool {
	if v == "" {
		return false
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return r == ',' || r == ' ' }) {
		switch part {
		case "http", "https", "80", "443":
			return true
		}
		if lo, hi, ok := strings.Cut(strings.ReplaceAll(part, ":", "-"), "-"); ok {
			l, e1 := strconv.Atoi(lo)
			h, e2 := strconv.Atoi(hi)
			if e1 == nil && e2 == nil && ((l <= 80 && 80 <= h) || (l <= 443 && 443 <= h)) {
				return true
			}
		}
	}
	return false
}

// externCloudflare controleert dat WAN 80/443 naar NPM alleen van de alias
// van Cloudflare komt. ClusterForge zet die regel nooit zelf.
func (p *planner) externCloudflare() {
	app := p.npm
	alias := p.in.Settings.CloudflareAlias
	if alias == "" {
		alias = "Cloudflare_IPs"
	}
	var npmIPs []string
	npmIPs = append(npmIPs, app.VIPs...)
	for _, r := range app.Roles {
		for _, h := range r.Hosts {
			npmIPs = append(npmIPs, h.IP)
		}
	}
	dst := strings.Join(app.VIPs, ", ")
	if dst == "" {
		dst = strings.Join(npmIPs, ", ")
	}
	title := "Extern publiceren: WAN 80/443 naar NPM alleen vanaf Cloudflare"
	check := fmt.Sprintf("WAN TCP 80 en 443 naar NPM (%s) alleen met bron alias %s (URL-tabel cloudflare.com/ips-v4 + ips-v6, dagelijks bijgewerkt), nergens met bron any. "+
		"Een app gaat alleen online via een proxied naam (oranje wolk) in Cloudflare; NPM haalt het echte client-IP uit CF-Connecting-IP. RustDesk, TURN en torrent blijven rechtstreeks.", dst, alias)
	it := Item{Key: ExternKey, Cluster: app.Name, Kind: "filter", Title: title, Check: check}
	if p.wan == nil {
		it.Op, it.Detail = "skip", "de firewall heeft geen interface wan"
		p.items = append(p.items, it)
		return
	}
	if !slices.ContainsFunc(p.in.Have.Aliases, func(o Obj) bool { return strings.EqualFold(o.F["name"], alias) }) {
		it.Op, it.Detail = "manual", fmt.Sprintf("de alias %s bestaat niet op deze firewall; maak hem (type URL Table (IPs), cloudflare.com/ips-v4 en ips-v6, elke dag)", alias)
		p.items = append(p.items, it)
		return
	}
	isNPM := func(v string) bool {
		for _, x := range splitList(v) {
			if slices.Contains(npmIPs, x) {
				return true
			}
		}
		return false
	}
	var good, open []string
	look := func(src, srcNot, name string) {
		if src == "" || strings.EqualFold(src, "any") || srcNot == "1" || !strings.EqualFold(src, alias) {
			if src == "" {
				src = "any"
			}
			open = append(open, fmt.Sprintf("%s (bron %s)", name, src))
			return
		}
		good = append(good, name)
	}
	if p.in.Have.DNATOK {
		for _, o := range p.in.Have.DNAT {
			if o.F["enabled"] == "0" || o.F["disabled"] == "1" || !strings.Contains(strings.ToLower(o.F["interface"]), "wan") {
				continue
			}
			if !isNPM(o.F["target"]) || !webPort(firstOf(o.F, "destination.port", "destination_port", "dstport", "local-port")) {
				continue
			}
			look(firstOf(o.F, "source.network", "source_net", "source"), firstOf(o.F, "source.not", "source_not"),
				"port forward "+firstOf(o.F, "descr", "description", "target"))
		}
	}
	if p.in.Have.FilterOK {
		for _, o := range p.in.Have.Filter {
			if o.F["enabled"] == "0" || (o.F["action"] != "" && o.F["action"] != "pass") || !strings.Contains(strings.ToLower(o.F["interface"]), "wan") {
				continue
			}
			if !isNPM(o.F["destination_net"]) || !webPort(o.F["destination_port"]) {
				continue
			}
			look(o.F["source_net"], o.F["source_not"], "regel "+firstOf(o.F, "description", "descr", "destination_net"))
		}
	}
	switch {
	case len(open) > 0:
		it.Op = "manual"
		it.Detail = "staat open voor meer dan Cloudflare: " + strings.Join(open, "; ") + ". Zet de bron op " + alias
	case len(good) > 0:
		it.Op, it.Detail = "ok", "bron "+alias+": "+strings.Join(good, "; ")
	default:
		it.Op = "skip"
		it.Detail = "geen regel naar NPM op WAN 80/443 te zien via de API (staat hij in de oude regelset?); controleer hem zelf"
	}
	p.items = append(p.items, it)
}
