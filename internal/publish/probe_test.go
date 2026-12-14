package publish

import (
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestOtherApps(t *testing.T) {
	mk := func(id int, name, svc string) HostView {
		return HostView{ID: id, Enabled: true, Domains: []string{name + ".jbogaert.be"}, ForwardScheme: "http", ForwardHost: "192.168.114.160", ForwardPort: 80, ServiceName: svc}
	}
	hosts := []HostView{mk(1, "cssthema", "cssthema"), mk(2, "wordpress", "cssthema"), mk(3, "media", "cssthema"),
		{ID: 4, Enabled: true, Domains: []string{"home.jbogaert.be"}, ForwardHost: "10.0.0.1", ForwardPort: 80}}
	otherApps(hosts, Probes{"http://192.168.114.160:80/": {Status: 200, Title: "cssthema", At: time.Now()}})
	if hosts[0].OtherApp != "" || hosts[1].OtherApp != "cssthema" || hosts[2].OtherApp != "cssthema" || hosts[3].OtherApp != "" {
		t.Fatalf("andere dienst: %q %q %q %q", hosts[0].OtherApp, hosts[1].OtherApp, hosts[2].OtherApp, hosts[3].OtherApp)
	}
	// Geen enkele naam past (algemene titel): niets markeren.
	hosts = []HostView{mk(1, "a1", ""), mk(2, "b2", "")}
	otherApps(hosts, Probes{"http://192.168.114.160:80/": {Status: 200, Title: "Login", At: time.Now()}})
	if hosts[0].OtherApp != "" || hosts[1].OtherApp != "" {
		t.Fatal("algemene titel gaf toch een melding")
	}
}

// TestWrongPage: één host waarvan het doel de pagina van een andere host
// toont (testronde 30/11, punt 6: fittrackee).
func TestWrongPage(t *testing.T) {
	mk := func(id int, name, host string, port int) HostView {
		return HostView{ID: id, Enabled: true, Domains: []string{name + ".jbogaert.be"}, ForwardScheme: "http", ForwardHost: host, ForwardPort: port}
	}
	hosts := []HostView{mk(1, "fittrackee", "192.168.105.10", 5000), mk(2, "jellyfin", "192.168.113.144", 8096), mk(3, "home", "10.0.0.5", 80),
		mk(4, "wiki", "192.168.103.240", 9000)}
	now := time.Now()
	wrongPage(hosts, Probes{
		"http://192.168.105.10:5000/":  {Status: 200, Title: "Jellyfin", At: now},
		"http://192.168.113.144:8096/": {Status: 200, Title: "Jellyfin", At: now},
		"http://10.0.0.5:80/":          {Status: 200, Title: "Login", At: now},
		"http://192.168.103.240:9000/": {Status: 302, Title: "jellyfin", At: now},
	}, "http://192.168.103.240:9000")
	if hosts[0].OtherApp != "Jellyfin" || len(hosts[0].Problems) != 1 || hosts[1].OtherApp != "" || hosts[2].OtherApp != "" || hosts[3].OtherApp != "" {
		t.Fatalf("%q %q %q %q %+v", hosts[0].OtherApp, hosts[1].OtherApp, hosts[2].OtherApp, hosts[3].OtherApp, hosts[0].Problems)
	}
}

// 8/12, media host 106: een IP-doel gaat als de naam van de host met Connect
// naar het IP, want de agent weigert een IP in het adres.
func TestProbeCheckIP(t *testing.T) {
	c := probeCheck("http://192.168.10.145:80/", "media.jbogaert.be")
	if c.URL != "http://media.jbogaert.be:80/" || c.Connect != "192.168.10.145" {
		t.Errorf("IP-doel: %+v", c)
	}
	if err := (&protocol.WebRequest{Op: protocol.WebOpCheckURL, Check: c}).Validate(); err != nil {
		t.Errorf("de agent weigert: %v", err)
	}
	c = probeCheck("https://[fd00::5]:8443/", "Media.jbogaert.be")
	if c.URL != "https://media.jbogaert.be:8443/" || c.Connect != "fd00::5" {
		t.Errorf("IPv6: %+v", c)
	}
	if c := probeCheck("http://app.lan.jbogaert.be:80/", "media.jbogaert.be"); c.URL != "http://app.lan.jbogaert.be:80/" || c.Connect != "" {
		t.Errorf("naam als doel: %+v", c)
	}
	if c := probeCheck("http://192.168.10.145:80/", ""); c.Connect != "" {
		t.Errorf("zonder naam: %+v", c)
	}
}

// Een geweigerde probe (ongeldig adres) zegt niets over het doel.
func TestProbeConclusive(t *testing.T) {
	if (Probe{Error: `nginx-extern-failover: ongeldig adres "http://192.168.10.145:80/"`}).Conclusive() {
		t.Error("oude ongeldig-adres-probe telt")
	}
	if (Probe{Error: "x", Refused: true}).Conclusive() {
		t.Error("geweigerd telt")
	}
	if !(Probe{Error: "dial tcp 192.168.10.145:80: connect: connection refused"}).Conclusive() {
		t.Error("echte fout telt niet")
	}
}

// 8/12, media host 106: SSL afdwingen en websockets aan in NPM zijn geen
// drift, en een geweigerde probe geeft geen doel_weg, doel_dood of opruimen.
func TestBuildHostsMedia106(t *testing.T) {
	st := Settings{Domain: "jbogaert.be", Defaults: DefaultDefaults()}
	npm := NPMRead{Hosts: []NPMHost{{ID: 106, DomainNames: []string{"media.jbogaert.be"}, ForwardScheme: "http", ForwardHost: "192.168.10.145",
		ForwardPort: 80, SSLForced: true, AllowWebsocketUpgrade: true, HTTP2Support: true}}}
	desired := npm.Hosts[0].fields()
	desired["ssl_forced"], desired["allow_websocket_upgrade"], desired["http2_support"] = false, false, false
	managed := map[int]managedHost{106: {NPMHostID: 106, Desired: desired}}
	probes := Probes{"http://192.168.10.145:80/": {Error: `nginx-extern-failover: ongeldig adres "http://192.168.10.145:80/"`, At: time.Now()}}
	hosts := buildHosts(st, nil, nil, nil, npm, AKRead{}, false, managed, time.Now(), "", probes)
	if len(hosts) != 1 {
		t.Fatalf("hosts: %d", len(hosts))
	}
	h := hosts[0]
	if len(h.Drift) > 0 {
		t.Errorf("drift: %v", h.Drift)
	}
	if h.Cleanup || hasProblem(h, "doel_weg", "doel_dood") {
		t.Errorf("valse probe telt: cleanup=%v problemen=%+v", h.Cleanup, h.Problems)
	}
}

// 8/12: .145:80 is het VIP van het media-cluster. Zonder ontdekte dienst op
// die poort is dat geen doel_weg, en twee hosts naar dat VIP zijn alleen info.
func TestBuildHostsClusterVIP(t *testing.T) {
	st := Settings{Domain: "jbogaert.be", Defaults: DefaultDefaults()}
	npm := NPMRead{Hosts: []NPMHost{
		{ID: 106, DomainNames: []string{"media.jbogaert.be"}, ForwardScheme: "http", ForwardHost: "192.168.10.145", ForwardPort: 80},
		{ID: 120, DomainNames: []string{"browser.jbogaert.be"}, ForwardScheme: "http", ForwardHost: "192.168.10.145", ForwardPort: 80},
	}}
	clusters := []clusterRow{{Name: "media", VIPs: []vipRow{{Address: "192.168.10.145"}}}}
	for _, probes := range []Probes{{}, {"http://192.168.10.145:80/": {Status: 200, At: time.Now()}}} {
		hosts := buildHosts(st, nil, clusters, nil, npm, AKRead{}, false, nil, time.Now(), "", probes)
		for _, h := range hosts {
			if h.Cleanup || hasProblem(h, "doel_weg", "doel_dood") || realProblems(h.Problems) {
				t.Errorf("%v: %+v", h.Domains, h.Problems)
			}
			if h.ClusterName != "media" || !hasProblem(h, "doel_vip", "zelfde_doel") {
				t.Errorf("%v: cluster %q, %+v", h.Domains, h.ClusterName, h.Problems)
			}
		}
		if ns := notices(&Overview{Hosts: hosts}); len(ns) > 0 {
			t.Errorf("meldingen: %+v", ns)
		}
	}
	// Een echte storing op het VIP blijft doel_weg, maar nooit opruimen.
	probes := Probes{"http://192.168.10.145:80/": {Error: "dial tcp 192.168.10.145:80: connect: connection refused", At: time.Now()}}
	hosts := buildHosts(st, nil, clusters, nil, npm, AKRead{}, false, nil, time.Now(), "", probes)
	if !hasProblem(hosts[0], "doel_weg") || hosts[0].Cleanup || hasProblem(hosts[0], "doel_dood") {
		t.Errorf("storing: cleanup=%v %+v", hosts[0].Cleanup, hosts[0].Problems)
	}
}

// Webcheck 14/12: dubbele beveiligingsheaders aan de voorkant (media
// stuurde HSTS twee keer).
func TestDupHeaders(t *testing.T) {
	hosts := []HostView{
		{ID: 1, Enabled: true, Domains: []string{"Media.jbogaert.be"}, Problems: []Problem{}},
		{ID: 2, Enabled: true, Domains: []string{"home.jbogaert.be"}, Problems: []Problem{}},
		{ID: 3, Enabled: false, Domains: []string{"oud.jbogaert.be"}, Problems: []Problem{}},
	}
	now := time.Now()
	dupHeaders(hosts, Probes{
		"hdr:media.jbogaert.be": {Status: 200, Dup: []string{"Strict-Transport-Security"}, At: now},
		"hdr:home.jbogaert.be":  {Status: 200, At: now},
		"hdr:oud.jbogaert.be":   {Status: 200, Dup: []string{"Permissions-Policy"}, At: now},
	})
	if len(hosts[0].Problems) != 1 || hosts[0].Problems[0].Code != "dubbele_header" || len(hosts[1].Problems) != 0 || len(hosts[2].Problems) != 0 {
		t.Fatalf("%+v", hosts)
	}
}
