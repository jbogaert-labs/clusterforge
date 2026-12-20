package templates

// Netwerkvereisten per rol (firewall-vereisten, 7/12): wat een rol op de
// firewall nodig heeft om meteen te werken na een uitrol. De plugin
// firewall-vereisten (internal/netreqs) maakt er aliassen en regels van op
// OPNsense of toont ze als checklist. Het blok verandert niets aan de nodes
// zelf; een cluster op een oudere templateversie leest het van de nieuwste
// versie die de rol heeft.
//
//	network:
//	  egress_fqdn: [api.rustdesk.com]          # TCP 80/443 naar deze namen
//	  egress_nets: [140.82.112.0/20]           # vaste reeksen (FQDN-valkuil)
//	  egress_fqdn_ports: [443]                 # standaard 80 en 443
//	  egress_ports: [{proto: tcp, port: 587, to: smtp-relay.brevo.com}]
//	  ingress_lan: [{proto: udp, port: 40000-40100, target: vip}]
//	  wan_forward: [{proto: udp, port: 3478}]
//	  publish_npm: [{port: 8086}]

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v3"
)

// Network is het blok network: van een rol.
type Network struct {
	// EgressFQDN zijn namen die de rol over TCP (EgressFQDNPorts, standaard
	// 80 en 443) mag bereiken.
	EgressFQDN []string `yaml:"egress_fqdn" json:"egress_fqdn,omitempty"`
	// EgressNets zijn vaste adressen en reeksen bij die namen: een
	// FQDN-alias mist roterende IP's van loadbalancers (CrowdSec op AWS,
	// GitHub, npm/Cloudflare).
	EgressNets      []string  `yaml:"egress_nets" json:"egress_nets,omitempty"`
	EgressFQDNPorts []Port    `yaml:"egress_fqdn_ports" json:"egress_fqdn_ports,omitempty"`
	EgressPorts     []NetRule `yaml:"egress_ports" json:"egress_ports,omitempty"`
	// IngressLAN gaat van het LAN (standaard de LAN-bron uit de
	// instellingen) naar het VIP of de nodes.
	IngressLAN []NetRule `yaml:"ingress_lan" json:"ingress_lan,omitempty"`
	// WANForward stuurt een poort op het WAN-adres door (port forward).
	WANForward []NetRule `yaml:"wan_forward" json:"wan_forward,omitempty"`
	// PublishNPM laat Nginx Proxy Manager deze poort van het VIP bereiken.
	PublishNPM []NetRule `yaml:"publish_npm" json:"publish_npm,omitempty"`
}

// NetRule is één regel van een Network.
type NetRule struct {
	// Proto is tcp, udp, tcp/udp of any (any alleen bij egress_ports).
	Proto string `yaml:"proto" json:"proto,omitempty"`
	// Port is een poort of een bereik (40000-40100); leeg bij proto any.
	Port Port `yaml:"port" json:"port,omitempty"`
	// To is bij egress_ports het doel: any, een adres, een net, een FQDN of
	// de naam van een bestaande alias.
	To string `yaml:"to" json:"to,omitempty"`
	// From is bij ingress_lan de bron: een net, een alias of role:<rol> (de
	// nodes van een andere rol van hetzelfde cluster); leeg is de LAN-bron
	// uit de instellingen. Meerdere netten mogen, gescheiden door spaties.
	From string `yaml:"from" json:"from,omitempty"`
	// Target is vip (standaard als het cluster een VIP heeft) of nodes.
	Target string `yaml:"target" json:"target,omitempty"`
	// When: de regel geldt alleen als dit (na invullen) true is, zoals
	// "{{ .params.moonlight }}".
	When string `yaml:"when" json:"when,omitempty"`
	Note string `yaml:"note" json:"note,omitempty"`
}

// Port is een poort of bereik; in YAML mag het een getal of tekst zijn.
type Port string

func (p *Port) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return errors.New("een poort is een getal of een bereik zoals 40000-40100")
	}
	*p = Port(strings.TrimSpace(n.Value))
	return nil
}

// Range geeft begin en einde; ok is false bij een ongeldige poort.
func (p Port) Range() (lo, hi int, ok bool) {
	a, b, isRange := strings.Cut(string(p), "-")
	lo, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil || lo < 1 || lo > 65535 {
		return 0, 0, false
	}
	hi = lo
	if isRange {
		if hi, err = strconv.Atoi(strings.TrimSpace(b)); err != nil || hi < lo || hi > 65535 {
			return 0, 0, false
		}
	}
	return lo, hi, true
}

// Empty zegt of het blok niets vraagt.
func (n Network) Empty() bool {
	return len(n.EgressFQDN) == 0 && len(n.EgressNets) == 0 && len(n.EgressPorts) == 0 &&
		len(n.IngressLAN) == 0 && len(n.WANForward) == 0 && len(n.PublishNPM) == 0
}

var (
	fqdnRe  = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)
	aliasRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)
)

// ValidFQDN zegt of s een geldige DNS-naam is.
func ValidFQDN(s string) bool { return len(s) <= 253 && fqdnRe.MatchString(s) }

// ValidNet zegt of s een adres of een net (CIDR) is.
func ValidNet(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

// ValidAliasName zegt of s een aliasnaam van OPNsense kan zijn.
func ValidAliasName(s string) bool { return aliasRe.MatchString(s) }

func hasTpl(s string) bool { return strings.Contains(s, "{{") }

// Check controleert het blok. Met loose slaat hij velden met {{ }} over (de
// template zelf); na Render is alles ingevuld.
func (n Network) Check(loose bool) error {
	for _, f := range n.EgressFQDN {
		if (!loose || !hasTpl(f)) && !ValidFQDN(f) {
			return fmt.Errorf("egress_fqdn: %q is geen geldige naam (kleine letters)", f)
		}
	}
	for _, f := range n.EgressNets {
		if (!loose || !hasTpl(f)) && !ValidNet(f) {
			return fmt.Errorf("egress_nets: %q is geen adres of net", f)
		}
	}
	for _, p := range n.EgressFQDNPorts {
		if !loose || !hasTpl(string(p)) {
			if _, _, ok := p.Range(); !ok {
				return fmt.Errorf("egress_fqdn_ports: ongeldige poort %q", p)
			}
		}
	}
	lists := []struct {
		name string
		l    []NetRule
	}{{"egress_ports", n.EgressPorts}, {"ingress_lan", n.IngressLAN}, {"wan_forward", n.WANForward}, {"publish_npm", n.PublishNPM}}
	for _, x := range lists {
		for i, r := range x.l {
			if err := r.check(x.name, loose); err != nil {
				return fmt.Errorf("%s %d: %w", x.name, i+1, err)
			}
		}
	}
	return nil
}

func (r NetRule) check(kind string, loose bool) error {
	skip := func(s string) bool { return loose && hasTpl(s) }
	proto := r.Proto
	if kind == "publish_npm" {
		if proto != "" && proto != "tcp" {
			return errors.New("publiceren via NPM is altijd tcp")
		}
		proto = "tcp"
	}
	switch proto {
	case "tcp", "udp", "tcp/udp":
		if !skip(string(r.Port)) {
			if _, _, ok := r.Port.Range(); !ok {
				return fmt.Errorf("ongeldige poort %q", r.Port)
			}
		}
	case "any":
		if kind != "egress_ports" {
			return errors.New("proto any mag alleen bij egress_ports")
		}
		if r.Port != "" {
			return errors.New("proto any heeft geen poort")
		}
	default:
		if !skip(proto) {
			return fmt.Errorf("proto %q: tcp, udp, tcp/udp of any", r.Proto)
		}
	}
	switch kind {
	case "egress_ports":
		if r.To == "" {
			return errors.New("to ontbreekt")
		}
		if !skip(r.To) && r.To != "any" && !ValidNet(r.To) && !ValidFQDN(r.To) && !ValidAliasName(r.To) {
			return fmt.Errorf("to %q: any, een adres, een net, een naam of een alias", r.To)
		}
	default:
		if r.To != "" {
			return errors.New("to hoort alleen bij egress_ports")
		}
	}
	if r.From != "" {
		if kind != "ingress_lan" {
			return errors.New("from hoort alleen bij ingress_lan")
		}
		// Meerdere netten gescheiden door spaties mag (uit een parameter
		// zoals ldap_allow); netreqs maakt er één alias van.
		froms := strings.Fields(r.From)
		for _, f := range froms {
			role, isRole := strings.CutPrefix(f, "role:")
			if !skip(r.From) && !ValidNet(f) && !ValidAliasName(f) && (!isRole || !roleRe.MatchString(role) || len(froms) > 1) {
				return fmt.Errorf("from %q: een net, een alias of role:<rol> (de nodes van een andere rol van hetzelfde cluster)", r.From)
			}
		}
	}
	if r.Target != "" && !skip(r.Target) && r.Target != "vip" && r.Target != "nodes" {
		return fmt.Errorf("target %q: vip of nodes", r.Target)
	}
	if r.Target == "nodes" && kind == "wan_forward" {
		return errors.New("een port forward gaat naar één adres: target vip")
	}
	if len(r.Note) > 200 {
		return errors.New("note is te lang")
	}
	return nil
}

// Render vult de parameters in en laat regels weg waarvan when niet true
// is. Het resultaat is gecontroleerd.
func (n Network) Render(params map[string]any) (Network, error) {
	data := map[string]any{"params": params}
	exp := func(s string) (string, error) {
		if !hasTpl(s) {
			return s, nil
		}
		tpl, err := template.New("").Funcs(funcs).Option("missingkey=error").Parse(s)
		if err != nil {
			return "", err
		}
		var b bytes.Buffer
		if err := tpl.Execute(&b, data); err != nil {
			return "", err
		}
		return strings.TrimSpace(b.String()), nil
	}
	list := func(in []string) ([]string, error) {
		var out []string
		for _, s := range in {
			v, err := exp(s)
			if err != nil {
				return nil, err
			}
			for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
				out = append(out, strings.ToLower(part))
			}
		}
		return out, nil
	}
	rules := func(in []NetRule) ([]NetRule, error) {
		var out []NetRule
		for _, r := range in {
			when, err := exp(r.When)
			if err != nil {
				return nil, err
			}
			if r.When != "" && when != "true" {
				continue
			}
			r.When = ""
			for _, f := range []*string{&r.Proto, &r.To, &r.From, &r.Target, &r.Note} {
				if *f, err = exp(*f); err != nil {
					return nil, err
				}
			}
			p, err := exp(string(r.Port))
			if err != nil {
				return nil, err
			}
			r.Port = Port(p)
			out = append(out, r)
		}
		return out, nil
	}
	var (
		out Network
		err error
	)
	if out.EgressFQDN, err = list(n.EgressFQDN); err != nil {
		return out, err
	}
	if out.EgressNets, err = list(n.EgressNets); err != nil {
		return out, err
	}
	for _, p := range n.EgressFQDNPorts {
		v, err := exp(string(p))
		if err != nil {
			return out, err
		}
		out.EgressFQDNPorts = append(out.EgressFQDNPorts, Port(v))
	}
	for _, x := range []struct {
		in  []NetRule
		out *[]NetRule
	}{{n.EgressPorts, &out.EgressPorts}, {n.IngressLAN, &out.IngressLAN}, {n.WANForward, &out.WANForward}, {n.PublishNPM, &out.PublishNPM}} {
		if *x.out, err = rules(x.in); err != nil {
			return out, err
		}
	}
	return out, out.Check(false)
}

// ParseNetwork leest een network-blok per rol uit YAML (de extra
// vereisten van een cluster in de plugin): rol → blok.
func ParseNetwork(b []byte) (map[string]Network, error) {
	out := map[string]Network{}
	if len(bytes.TrimSpace(b)) == 0 {
		return out, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	for role, n := range out {
		if role != "*" && !roleRe.MatchString(role) {
			return nil, fmt.Errorf("ongeldige rol %q (of * voor alle rollen)", role)
		}
		if err := n.Check(false); err != nil {
			return nil, fmt.Errorf("rol %s: %w", role, err)
		}
	}
	return out, nil
}

// NetworkOf geeft het network-blok van een rol, of nil.
func (t *Template) NetworkOf(role string) *Network {
	for _, r := range t.Roles {
		if r.Name == role {
			return r.Network
		}
	}
	return nil
}

// NetworkFor zoekt het network-blok van een rol: in de versie zelf, en
// anders in de nieuwste versie die het heeft (het blok raakt de nodes niet,
// dus een cluster op een oudere versie krijgt de vereisten ook). Een rol met
// Docker vraagt daarbij de registry-mirror (dockermirror.go).
func (r *Registry) NetworkFor(name, version, role string) *Network {
	n, docker := r.networkFor(name, version, role)
	if docker {
		return withMirrorEgress(n)
	}
	return n
}

func (r *Registry) networkFor(name, version, role string) (n *Network, docker bool) {
	if t, ok := r.Get(name, version); ok {
		docker = t.usesDocker(role)
		if n := t.NetworkOf(role); n != nil {
			return n, docker
		}
	}
	r.mu.RLock()
	l := r.byName[name]
	r.mu.RUnlock()
	for i := len(l) - 1; i >= 0; i-- {
		if n := l[i].NetworkOf(role); n != nil {
			return n, docker || l[i].usesDocker(role)
		}
	}
	return nil, docker
}

// usesDocker zegt of een rol van de template Docker installeert of gebruikt.
func (t *Template) usesDocker(role string) bool {
	for _, r := range t.Roles {
		if r.Name == role {
			return r.docker
		}
	}
	return false
}

// NetworkParams vult de parameters van een cluster aan met de
// standaardwaarden van parameters die het nog niet heeft. Een cluster op
// een oudere versie (of nog niet toegepast na een nieuwe parameter) leest
// het blok network: van de nieuwste versie, en dat kan naar een parameter
// verwijzen die zijn spec nog niet kent, zoals gaming of moonlight. Zonder
// standaard blijft de parameter weg (en geeft Render de fout).
func (r *Registry) NetworkParams(name string, params map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = v
	}
	r.mu.RLock()
	l := r.byName[name]
	r.mu.RUnlock()
	for i := len(l) - 1; i >= 0; i-- {
		for _, p := range l[i].Params {
			if _, ok := out[p.Name]; ok || p.Default == nil {
				continue
			}
			out[p.Name] = p.Default
		}
	}
	return out
}
