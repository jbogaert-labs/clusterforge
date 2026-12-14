package publish

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Testlijst 3 (23/11): ClusterForge kijkt zelf of een doel antwoordt, vóór
// het iets meldt of voorstelt.
//   - Een doel dat ClusterForge niet ontdekte maar wel antwoordt (Authentik
//     op .103.244:9000 gaf 302) is geen "draait niets".
//   - Een gok (zelfde poort, naam die erop lijkt) wordt alleen getoond als
//     de <title> van het nieuwe doel bij de naam van de host past
//     (adguard → "Web Check" valt weg).
//   - Een doel dat niet antwoordt en geen dienst met dezelfde naam heeft,
//     krijgt "opruimen?" in plaats van een gegokt nieuw doel; een heel net
//     dat niet meer antwoordt (192.168.0.x) is één melding.

// Probe is het antwoord van één adres, gezien vanaf de NPM-node.
type Probe struct {
	Status int    `json:"status,omitempty"`
	Title  string `json:"title,omitempty"`
	Error  string `json:"error,omitempty"`
	// Refused: de agent weigerde de vraag zelf (zoals "ongeldig adres");
	// dat zegt niets over het doel (8/12, media host 106).
	Refused bool `json:"refused,omitempty"`
	// Dup: de beveiligingsheaders die meer dan één keer kwamen (alleen bij
	// een headerprobe, webcheck 14/12).
	Dup []string  `json:"dup,omitempty"`
	At  time.Time `json:"at"`
}

// Alive: het adres gaf een HTTP-antwoord (welke code ook).
func (p Probe) Alive() bool { return p.Error == "" && p.Status > 0 }

// Conclusive: de probe zegt echt iets over het doel. Een geweigerde vraag
// (ook een oude opgeslagen "ongeldig adres") telt niet, en mag dus nooit tot
// doel_weg of opruimen leiden.
func (p Probe) Conclusive() bool {
	return !p.Refused && !strings.Contains(p.Error, "ongeldig adres")
}

// probeCheck maakt de vraag voor een doel. De agent aanvaardt alleen een
// domeinnaam in het adres; een IP-doel gaat daarom als de naam van de host
// (zoals NPM het ook doorgeeft) met Connect naar het IP (8/12: "ongeldig
// adres http://192.168.10.145:80/").
func probeCheck(u, domain string) *protocol.WebCheck {
	pu, err := url.Parse(u)
	if err != nil || domain == "" {
		return &protocol.WebCheck{URL: u}
	}
	ip := net.ParseIP(pu.Hostname())
	if ip == nil || !protocol.ValidDomain(strings.ToLower(domain)) || strings.HasPrefix(domain, "*") {
		return &protocol.WebCheck{URL: u}
	}
	port := pu.Port()
	pu.Host = net.JoinHostPort(strings.ToLower(domain), port)
	if port == "" {
		pu.Host = strings.ToLower(domain)
	}
	return &protocol.WebCheck{URL: pu.String(), Connect: ip.String()}
}

// Probes zijn de laatste antwoorden per URL.
type Probes map[string]Probe

const (
	probeFresh   = 10 * time.Minute
	probePerTurn = 40
	// Headerprobes: de voorkant van een host (https://<domein>/ via NPM),
	// elk uur, hoogstens 20 per ronde.
	headerFresh   = time.Hour
	headerPerTurn = 20
)

// headerProbeKey is de sleutel van de headerprobe van een domein.
func headerProbeKey(domain string) string { return "hdr:" + strings.ToLower(domain) }

func targetURL(scheme, host string, port int) string {
	if scheme == "" {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s/", scheme, net.JoinHostPort(host, fmt.Sprint(port)))
}

func (s *Service) probes(ctx context.Context) Probes {
	out := Probes{}
	_, _, _ = s.read(ctx, "probes", &out)
	return out
}

// ProbeTargets bekijkt de doelen die ClusterForge niet kent en de gokken.
// Het loopt na elke leesronde; een adres wordt hoogstens om de tien minuten
// opnieuw bekeken.
func (s *Service) ProbeTargets(ctx context.Context, st Settings) {
	if !st.NPMLinked() {
		return
	}
	ov, err := s.Overview(ctx)
	if err != nil {
		return
	}
	old := s.probes(ctx)
	want := map[string]bool{}
	// N29: doelen waar meerdere hosts naar wijzen, om te zien welke app
	// daar echt draait.
	shared := map[string]int{}
	for _, h := range ov.Hosts {
		if h.Enabled && h.ForwardHost != "" {
			shared[targetURL(h.ForwardScheme, h.ForwardHost, h.ForwardPort)]++
		}
	}
	// Per adres een naam van een host die ernaar wijst, voor probeCheck.
	names := map[string]string{}
	name := func(u string, h HostView) {
		if _, ok := names[u]; !ok && len(h.Domains) > 0 {
			names[u] = h.Domains[0]
		}
	}
	for _, h := range ov.Hosts {
		if h.Enabled && h.ForwardHost != "" {
			name(targetURL(h.ForwardScheme, h.ForwardHost, h.ForwardPort), h)
			if h.guess != nil {
				name(targetURL(h.guess.Scheme, h.guess.Host, h.guess.Port), h)
			}
		}
	}
	for u, n := range shared {
		if n > 1 {
			want[u] = true
		}
	}
	for _, h := range ov.Hosts {
		if !h.Enabled || h.ForwardHost == "" {
			continue
		}
		// Testronde 30/11, punt 6: ook bekende doelen, om te zien of ze de
		// pagina van een andere host tonen.
		want[targetURL(h.ForwardScheme, h.ForwardHost, h.ForwardPort)] = true
		if h.ServiceKey != "" {
			continue
		}
		if h.guess != nil {
			want[targetURL(h.guess.Scheme, h.guess.Host, h.guess.Port)] = true
		}
	}
	// Headerprobes: elke host met een certificaat, op zijn eerste domein.
	headers := map[string]string{}
	for _, h := range ov.Hosts {
		if !h.Enabled || h.CertID == 0 || len(h.Domains) == 0 {
			continue
		}
		d := strings.ToLower(h.Domains[0])
		if protocol.ValidDomain(d) && !strings.HasPrefix(d, "*") {
			k := headerProbeKey(d)
			want[k], headers[k] = true, d
		}
	}
	now := s.Now()
	var todo, todoHdr []string
	for u := range want {
		p, ok := old[u]
		switch {
		case headers[u] != "":
			if !ok || now.Sub(p.At) > headerFresh {
				todoHdr = append(todoHdr, u)
			}
		case !ok || now.Sub(p.At) > probeFresh:
			todo = append(todo, u)
		}
	}
	sort.Strings(todo)
	if len(todo) > probePerTurn {
		todo = todo[:probePerTurn]
	}
	sort.Strings(todoHdr)
	if len(todoHdr) > headerPerTurn {
		todoHdr = todoHdr[:headerPerTurn]
	}
	next := Probes{}
	for u := range want {
		if p, ok := old[u]; ok {
			next[u] = p
		}
	}
	if len(todo)+len(todoHdr) > 0 {
		node, err := s.npmNode(ctx, st)
		if err != nil {
			return
		}
		probe := func(u string, c *protocol.WebCheck) {
			res, err := s.web(ctx, node, protocol.WebRequest{Op: protocol.WebOpCheckURL, Check: c})
			p := Probe{At: now}
			switch {
			case err != nil && res.Check == nil:
				p.Error, p.Refused = trimText(err.Error(), 160), true
			case res.Check != nil:
				p.Status, p.Title, p.Error = res.Check.Status, trimText(res.Check.Title, 120), trimText(res.Check.Error, 160)
				p.Dup = res.Check.DupHeaders
			}
			next[u] = p
		}
		for _, u := range todo {
			probe(u, probeCheck(u, names[u]))
		}
		// De voorkant via NPM zelf (127.0.0.1 op de NPM-node).
		for _, k := range todoHdr {
			probe(k, &protocol.WebCheck{URL: "https://" + headers[k] + "/", Connect: "127.0.0.1"})
		}
	}
	s.saveRead(ctx, "probes", next, nil)
}

// titleFits zegt of de titel van een pagina bij de naam van de host past.
func titleFits(title, domain, service string) bool {
	t := norm(title)
	if t == "" {
		return false
	}
	label := strings.ToLower(domain)
	if i := strings.Index(label, "."); i > 0 {
		label = label[:i]
	}
	for _, w := range []string{norm(label), norm(service)} {
		if len(w) >= 3 && (strings.Contains(t, w) || len(t) >= 4 && strings.Contains(w, t)) {
			return true
		}
	}
	return false
}

// DeadNet is een net waar alle doelen van hosts niet meer antwoorden.
type DeadNet struct {
	Prefix string   `json:"prefix"`
	Hosts  []int    `json:"hosts"`
	Names  []string `json:"names"`
}

// net24 geeft 192.168.0.x voor een IPv4-adres; leeg voor een naam.
func net24(host string) string {
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.x", ip[0], ip[1], ip[2])
}

// deadNets groepeert de hosts met een dood doel per /24. Een net telt als
// verdwenen als er minstens drie hosts naar wijzen, geen enkele node van
// ClusterForge erin zit en niets in dat net antwoordt.
func deadNets(hosts []HostView, nodes []nodeRow) []DeadNet {
	live := map[string]bool{}
	for _, n := range nodes {
		if p := net24(n.PrimaryIP); p != "" {
			live[p] = true
		}
	}
	by := map[string]*DeadNet{}
	alive := map[string]bool{}
	for _, h := range hosts {
		p := net24(h.ForwardHost)
		if p == "" || !h.Enabled {
			continue
		}
		if !h.Cleanup {
			if h.ServiceKey != "" || h.TargetAlive {
				alive[p] = true
			}
			continue
		}
		d := by[p]
		if d == nil {
			d = &DeadNet{Prefix: p}
			by[p] = d
		}
		d.Hosts = append(d.Hosts, h.ID)
		if len(h.Domains) > 0 {
			d.Names = append(d.Names, h.Domains[0])
		}
	}
	var out []DeadNet
	for p, d := range by {
		if len(d.Hosts) < 3 || live[p] || alive[p] {
			continue
		}
		sort.Strings(d.Names)
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Prefix < out[j].Prefix })
	return out
}
