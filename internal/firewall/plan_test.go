package firewall

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var testSettings = PlanSettings{LAN: []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}, SSHFrom: ClassLAN, Unknown: ClassLAN, Strict: true}

func ruleStrings(p Plan) []string {
	var out []string
	for _, r := range p.Rules {
		out = append(out, strings.Join(r.Args(), " "))
	}
	return out
}

func findEntry(p Plan, proto, port string) *Entry {
	for i := range p.Entries {
		if p.Entries[i].Proto == proto && p.Entries[i].Port == port {
			return &p.Entries[i]
		}
	}
	return nil
}

// De Authentik-node .243 van Morgan: etcd en Patroni alleen voor de andere
// nodes, VRRP van elk clusterlid in plaats van 192.168.0.0/24.
func TestBuildAuthentik(t *testing.T) {
	st := &protocol.FirewallStatus{Listeners: []protocol.FirewallListener{
		{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Unit: "ssh"},
		{Proto: "tcp", Addr: "127.0.0.1", Port: 8080, Process: "crowdsec", Unit: "crowdsec"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 9000, Process: "authentik", Container: "authentik-server-1", Image: "ghcr.io/goauthentik/server:2025.6.2"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 6379, Process: "redis-server", Image: "docker.io/library/redis:7-alpine"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 5432, Process: "postgres", Unit: "patroni"},
	}}
	in := Input{Template: "authentik", Status: st, Units: []string{"patroni", "etcd", "keepalived", "cf-authentik", "ssh"},
		Keepalived: true, Peers: []string{"192.168.103.242", "192.168.103.241"}, VIPs: []string{"192.168.103.244"}, Settings: testSettings}
	for _, l := range st.Listeners {
		in.Ports = append(in.Ports, Port{Proto: l.Proto, Port: l.Port, Addr: l.Addr, Process: l.Process, Image: l.Image, Listening: true})
	}
	p := Build(in)
	rules := ruleStrings(p)
	for _, want := range []string{
		"allow proto tcp from 192.168.0.0/16 to any port 22",
		"allow proto tcp from 192.168.103.242 to any port 2379",
		"allow proto tcp from 192.168.103.244 to any port 2380",
		"allow proto tcp from 192.168.103.241 to any port 8008",
		"allow proto tcp from 192.168.103.242 to any port 5432",
		"allow proto tcp from 192.168.103.242 to any port 6379",
		"allow proto tcp from 192.168.0.0/16 to any port 9000",
		"allow proto vrrp from 192.168.103.241 to any",
	} {
		if !slices.Contains(rules, want) {
			t.Errorf("geen %q in\n%s", want, strings.Join(rules, "\n"))
		}
	}
	for _, r := range rules {
		if strings.Contains(r, "8080") || strings.Contains(r, "192.168.0.0/24") {
			t.Errorf("onverwacht: %s", r)
		}
		if strings.Contains(r, "port 2379") && strings.Contains(r, "192.168.0.0/16") {
			t.Errorf("etcd voor het hele LAN: %s", r)
		}
		// Pentest 13/12: Patroni (unit) en postgres zetten 5432 niet meer
		// voor het LAN open; het template houdt het bij de clusternodes.
		if strings.HasSuffix(r, "port 5432") && strings.Contains(r, "192.168.0.0/16") {
			t.Errorf("PostgreSQL voor het hele LAN: %s", r)
		}
	}
	// 172.16.0.0/12 voor PostgreSQL vanuit de containers valt al onder het LAN.
	if slices.Contains(rules, "allow proto tcp from 172.16.0.0/12 to any port 5432") && slices.Contains(rules, "allow proto tcp from 10.0.0.0/8 to any port 5432") {
		n := 0
		for _, r := range rules {
			if r == "allow proto tcp from 172.16.0.0/12 to any port 5432" {
				n++
			}
		}
		if n > 1 {
			t.Errorf("dubbel")
		}
	}
	for _, r := range p.Rules {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", r, err)
		}
	}
	if e := findEntry(p, "tcp", "6379"); e == nil || e.Software != "Redis" || e.Class != ClassCluster {
		t.Errorf("redis: %+v", e)
	}
	if e := findEntry(p, "tcp", "5432"); e == nil || e.Class != ClassCluster || e.Origin != "listening" || e.Process != "postgres" {
		t.Errorf("postgresql: %+v", e)
	}
	// Zonder beheernetwerk: de beheerpoort (metrics 9300) staat open voor
	// het hele LAN, en dat zegt het plan (pentest 13/12).
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "geen beheernetwerk ingesteld: de beheerpoorten 9300/tcp") || p.Hash == "" {
		t.Errorf("waarschuwingen %v, hash %q", p.Warnings, p.Hash)
	}
	withAdmin := in
	withAdmin.Settings.Admin = []string{"192.168.90.0/24"}
	if w := Build(withAdmin).Warnings; len(w) != 0 {
		t.Errorf("met beheernetwerk: %v", w)
	}
	if Build(in).Hash != p.Hash {
		t.Error("hash niet stabiel")
	}
}

func TestBuildDockerAndUnknown(t *testing.T) {
	st := &protocol.FirewallStatus{
		Listeners: []protocol.FirewallListener{
			{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd"},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 81, Process: "docker-proxy"},
			{Proto: "tcp", Addr: "::", Port: 5555, Process: "mystery"},
		},
		Containers: []protocol.FirewallContainer{{Name: "npm", Image: "jc21/nginx-proxy-manager:2.12.3",
			Ports: []protocol.FirewallPublished{{Proto: "tcp", HostIP: "0.0.0.0", HostPort: 81, ContainerPort: 81}}}},
	}
	in := Input{Status: st, Settings: testSettings}
	for _, l := range st.Listeners {
		in.Ports = append(in.Ports, Port{Proto: l.Proto, Port: l.Port, Addr: l.Addr, Process: l.Process, Listening: true})
	}
	p := Build(in)
	if e := findEntry(p, "tcp", "81"); e == nil || e.State != "docker" || e.Software != "Nginx Proxy Manager" {
		t.Errorf("docker: %+v", e)
	}
	if e := findEntry(p, "tcp", "5555"); e == nil || !e.Unknown || e.State != "open" || len(p.Warnings) != 1 {
		t.Errorf("onbekend: %+v %v", e, p.Warnings)
	}
	if len(p.Rules) != 6 { // ssh en 5555, elk voor drie netwerken
		t.Errorf("regels: %v", ruleStrings(p))
	}
	in.Settings.Unknown = "closed"
	in.Custom = []Custom{{Action: "open", Proto: "tcp", Port: "8443", Source: "203.0.113.0/24", Comment: "partner"}, {Action: "close", Proto: "tcp", Port: "22"}}
	p = Build(in)
	if e := findEntry(p, "tcp", "5555"); e.State != "closed" {
		t.Errorf("onbekend dicht: %+v", e)
	}
	rules := ruleStrings(p)
	if !slices.Contains(rules, "allow proto tcp from 203.0.113.0/24 to any port 8443") || !slices.Contains(rules, "allow proto tcp from 10.0.0.0/8 to any port 22") {
		t.Errorf("eigen regels (SSH blijft): %v", rules)
	}
}

func TestBuildLoneNodeClusterPort(t *testing.T) {
	p := Build(Input{Units: []string{"etcd"}, Settings: testSettings})
	if e := findEntry(p, "tcp", "2379"); e == nil || e.State != "closed" || e.Note == "" {
		t.Errorf("etcd zonder cluster: %+v", e)
	}
}

func TestMinimal(t *testing.T) {
	got := minimal([]string{"192.168.103.242", "192.168.0.0/16", "192.168.103.242", "10.0.0.5", "fd00::1"})
	if strings.Join(got, ",") != "192.168.0.0/16,10.0.0.5,fd00::1" {
		t.Errorf("%v", got)
	}
	if strings.Join(minimal([]string{"10.0.0.0/8", "any"}), ",") != "any" {
		t.Error("any")
	}
}

// TestPlanMediaPlatformNasPorts: de poorten van de NAS-plugins van het
// platform staan open voor het eigen netwerk, niet voor iedereen.
func TestPlanMediaPlatformNasPorts(t *testing.T) {
	want := map[string]bool{"2222": false, "2121": false, "30000:30009": false, "2049": false, "445": false}
	for _, p := range Templates["media-platform"] {
		if _, ok := want[p.Port]; ok && p.Proto == "tcp" {
			if p.Class != ClassLAN {
				t.Errorf("poort %s: klasse %s, wil %s", p.Port, p.Class, ClassLAN)
			}
			want[p.Port] = true
		}
	}
	for port, seen := range want {
		if !seen {
			t.Errorf("poort %s ontbreekt in de template media-platform", port)
		}
		if err := protocol.ValidPort(port); err != nil {
			t.Errorf("poort %s: %v", port, err)
		}
	}
}

// TestPlanMediaPlatformPrintPorts: de poorten van de printserver (plugin
// printserver) staan open voor het eigen netwerk, niet voor iedereen.
func TestPlanMediaPlatformPrintPorts(t *testing.T) {
	want := map[string]bool{"tcp 631": false, "tcp 515": false, "tcp 9100:9109": false, "udp 5353": false}
	for _, p := range Templates["media-platform"] {
		key := p.Proto + " " + p.Port
		if _, ok := want[key]; ok {
			if p.Class != ClassLAN {
				t.Errorf("poort %s: klasse %s, wil %s", key, p.Class, ClassLAN)
			}
			want[key] = true
		}
	}
	for key, seen := range want {
		if !seen {
			t.Errorf("poort %s ontbreekt in de template media-platform", key)
		}
		if err := protocol.ValidPort(strings.Fields(key)[1]); err != nil {
			t.Errorf("poort %s: %v", key, err)
		}
	}
}

// clamd (plugin virusscan) is er alleen voor de app op de eigen node: nooit open voor het LAN.
func TestPlanMediaPlatformClamd(t *testing.T) {
	seen := false
	for _, p := range Templates["media-platform"] {
		if p.Port == "3310" {
			seen = true
			if p.Class != ClassContainers || p.Proto != "tcp" {
				t.Errorf("poort 3310: %s/%s, wil tcp/%s", p.Proto, p.Class, ClassContainers)
			}
		}
	}
	if !seen {
		t.Error("poort 3310 (clamd) ontbreekt in de template media-platform")
	}
}

// Security 13/12: op een node van het mediaplatform staat PostgreSQL (Patroni)
// alleen open voor de clusterleden en de containers, niet voor het LAN, ook
// al luistert postgres op alle adressen en draait de unit patroni.
func TestBuildMediaPlatformPostgres(t *testing.T) {
	st := &protocol.FirewallStatus{Listeners: []protocol.FirewallListener{
		{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Unit: "ssh"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 5432, Process: "postgres", Unit: "patroni"},
		{Proto: "tcp", Addr: "0.0.0.0", Port: 8008, Process: "patroni", Unit: "patroni"},
	}}
	in := Input{Template: "media-platform", Status: st, Units: []string{"patroni", "etcd", "keepalived", "cf-platform", "ssh"},
		Keepalived: true, Peers: []string{"192.168.10.147", "192.168.10.148"}, VIPs: []string{"192.168.10.145", "192.168.10.149"}, Settings: testSettings}
	for _, l := range st.Listeners {
		in.Ports = append(in.Ports, Port{Proto: l.Proto, Port: l.Port, Addr: l.Addr, Process: l.Process, Unit: l.Unit, Listening: true})
	}
	p := Build(in)
	rules := ruleStrings(p)
	for _, want := range []string{
		"allow proto tcp from 192.168.10.147 to any port 5432",
		"allow proto tcp from 192.168.10.149 to any port 5432",
		"allow proto tcp from 172.16.0.0/12 to any port 5432",
		"allow proto tcp from 192.168.0.0/16 to any port 80",
	} {
		if !slices.Contains(rules, want) {
			t.Errorf("geen %q in\n%s", want, strings.Join(rules, "\n"))
		}
	}
	for _, r := range rules {
		for _, port := range []string{"port 5432", "port 8008", "port 2379"} {
			if strings.HasSuffix(r, port) && (strings.Contains(r, "192.168.0.0/16") || strings.Contains(r, "10.0.0.0/8")) {
				t.Errorf("voor het hele LAN: %s", r)
			}
		}
	}
	if e := findEntry(p, "tcp", "5432"); e == nil || e.Software != "PostgreSQL" && e.Software != "Patroni" {
		t.Errorf("5432 hoort bij PostgreSQL/Patroni: %+v", e)
	}
}

func TestBuildIgnoresTransientRPCClients(t *testing.T) {
	in := Input{Settings: testSettings, Ports: []Port{
		{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Listening: true},
		{Proto: "udp", Addr: "0.0.0.0", Port: 619, Process: "showmount", Listening: true},
		{Proto: "udp", Addr: "0.0.0.0", Port: 750, Process: "showmount"},
		{Proto: "udp", Addr: "0.0.0.0", Port: 812, Process: "rpcinfo", Listening: true},
	}}
	p := Build(in)
	for _, port := range []string{"619", "750", "812"} {
		if e := findEntry(p, "udp", port); e != nil {
			t.Errorf("udp/%s from an RPC client must not be in the plan: %+v", port, e)
		}
	}
	before := p.Hash
	in.Ports[1].Port = 633 // the next showmount run picks another source port
	if Build(in).Hash != before {
		t.Error("a new showmount source port changed the plan hash")
	}
}

// A renamed app shows its new name, but the comment of the ufw rule keeps
// the old one: it counts in the hash of the plan, and a rename must not ask
// every node to apply the firewall again.
func TestRenamedAppKeepsRuleComment(t *testing.T) {
	for _, c := range []struct{ key, unit, name, comment string }{
		{"vaultx", "cf-vaultx", "Vault-X", "cf:VaultX"},
		{"cssthema", "cf-cssthema-api", "LookForge", "cf:cssthema"},
		{"homepage", "cf-homepage-api", "LabBeacon", "cf:Homepage"},
	} {
		p := Build(Input{Status: &protocol.FirewallStatus{}, Units: []string{c.unit}, Settings: testSettings})
		e := findEntry(p, "tcp", "80")
		if e == nil || e.Software != c.name {
			t.Errorf("%s: entry %+v", c.key, e)
		}
		found := false
		for _, r := range p.Rules {
			if r.Port == "80" {
				found = true
				if r.Comment != c.comment {
					t.Errorf("%s: comment %q, want %q", c.key, r.Comment, c.comment)
				}
			}
		}
		if !found {
			t.Errorf("%s: no rule for port 80", c.key)
		}
	}
}
