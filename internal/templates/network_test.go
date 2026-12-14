package templates

import (
	"strings"
	"testing"
)

// TestNetworkBuiltin: elk network-blok in de ingebouwde templates rendert
// met de standaardwaarden, en de bekende vereisten van 7/12 staan erin.
func TestNetworkBuiltin(t *testing.T) {
	r := BuiltinRegistry()
	seen := 0
	for _, tpl := range r.All() {
		params := map[string]any{}
		for _, p := range tpl.Params {
			if p.Default != nil {
				params[p.Name] = p.Default
			}
		}
		for _, role := range tpl.Roles {
			if role.Network == nil {
				continue
			}
			seen++
			if _, err := role.Network.Render(params); err != nil {
				t.Errorf("%s %s rol %s: %v", tpl.Name, tpl.Version, role.Name, err)
			}
		}
	}
	if seen < 7 {
		t.Fatalf("maar %d rollen met network:", seen)
	}
	media := r.NetworkFor("media-platform", "1.0.0", "node")
	if media == nil {
		t.Fatal("media zonder network")
	}
	n, err := media.Render(map[string]any{"arr": false, "turn": true, "gaming": false, "gaming_poort": 8080.0})
	if err != nil {
		t.Fatal(err)
	}
	var fw []string
	for _, w := range n.WANForward {
		fw = append(fw, w.Proto+":"+string(w.Port))
	}
	if got := strings.Join(fw, ","); got != "tcp/udp:3478,udp:49160-49200" {
		t.Fatalf("media wan_forward zonder arr = %s", got)
	}
	if len(n.IngressLAN) != 2 || n.IngressLAN[0].Port != "22000" || n.IngressLAN[1].Proto != "udp" || n.IngressLAN[1].Port != "21027" || len(n.PublishNPM) != 1 || n.PublishNPM[0].Port != "80" {
		t.Fatalf("media Syncthing/Browser: %+v %+v", n.IngressLAN, n.PublishNPM)
	}
	// Gaming aan: 8080 naar het VIP, de WebRTC-reeks naar de nodes (LAN_ADDRESS is het node-IP).
	if n, err = media.Render(map[string]any{"arr": false, "turn": false, "gaming": true, "gaming_poort": 8080.0}); err != nil {
		t.Fatal(err)
	}
	if len(n.IngressLAN) != 4 || n.IngressLAN[0].Port != "8080" || n.IngressLAN[0].Target != "" ||
		n.IngressLAN[1].Proto != "udp" || n.IngressLAN[1].Port != "40000-40100" || n.IngressLAN[1].Target != "nodes" {
		t.Fatalf("media gaming: %+v", n.IngressLAN)
	}
	if len(n.PublishNPM) != 2 || n.PublishNPM[1].Port != "8080" {
		t.Fatalf("media gaming via NPM: %+v", n.PublishNPM)
	}
	if n, _ = media.Render(map[string]any{"arr": false, "turn": false}); len(n.WANForward) != 0 {
		t.Fatalf("zonder turn geen forwards: %+v", n.WANForward)
	}
	// De printserver (13/12): alleen met de parameter; een cluster zonder die
	// parameter (van vóór 13/12) leest gewoon zonder (de eerste Render hierboven).
	if n, err = media.Render(map[string]any{"arr": false, "turn": false, "gaming": false, "gaming_poort": 8080.0, "printserver": true}); err != nil || len(n.IngressLAN) != 5 ||
		n.IngressLAN[2].Port != "631" || n.IngressLAN[3].Port != "515" || n.IngressLAN[4].Port != "9100-9109" {
		t.Fatalf("media met printserver: %+v %v", n.IngressLAN, err)
	}
	if n, err = media.Render(map[string]any{"arr": false, "turn": false, "gaming": false, "gaming_poort": 8080.0, "printserver": false}); err != nil || len(n.IngressLAN) != 2 {
		t.Fatalf("media zonder printserver: %+v %v", n.IngressLAN, err)
	}
	cam := r.NetworkFor("media-platform", "1.0.0", "camera")
	if cam == nil {
		t.Fatal("camera zonder network")
	}
	if n, err = cam.Render(map[string]any{"camera_port": 8640.0}); err != nil || len(n.IngressLAN) != 1 || n.IngressLAN[0].Port != "8640" || n.IngressLAN[0].From != "role:node" || len(n.EgressPorts) != 2 {
		t.Fatalf("camera: %+v %v", n, err)
	}
	hp := r.NetworkFor("homepage", "1.0.0", "node")
	if n, err = hp.Render(map[string]any{}); err != nil || len(n.EgressFQDN) != 20 || len(n.EgressPorts) != 0 {
		t.Fatalf("homepage zonder LAPI: %d namen, %+v %v", len(n.EgressFQDN), n.EgressPorts, err)
	}
	if n, err = hp.Render(map[string]any{"crowdsec_lapi": "192.168.113.153"}); err != nil || len(n.EgressPorts) != 1 || n.EgressPorts[0].To != "192.168.113.153" || n.EgressPorts[0].Port != "8080" {
		t.Fatalf("homepage met LAPI: %+v %v", n.EgressPorts, err)
	}
	rd := r.NetworkFor("rustdesk", "1.0.0", "node") // oudere versie leest het blok van 1.1.0
	if rd == nil {
		t.Fatal("rustdesk 1.0.0 vindt het blok van 1.1.0 niet")
	}
	n, err = rd.Render(map[string]any{"moonlight": true, "moonlight_port": 8080.0, "moonlight_udp_min": 40000.0, "moonlight_udp_max": 40100.0})
	if err != nil {
		t.Fatal(err)
	}
	if len(n.IngressLAN) != 2 || n.IngressLAN[1].Port != "40000-40100" || n.IngressLAN[0].Port != "8080" {
		t.Fatalf("moonlight: %+v", n.IngressLAN)
	}
}

func TestNetworkCheck(t *testing.T) {
	bad := []string{
		"node: {egress_fqdn: [Niet_Geldig]}",
		"node: {egress_nets: [10.0.0.0/33]}",
		"node: {wan_forward: [{proto: any}]}",
		"node: {wan_forward: [{proto: tcp, port: 70000}]}",
		"node: {wan_forward: [{proto: tcp, port: 80, target: nodes}]}",
		"node: {ingress_lan: [{proto: tcp, port: 80, to: x.be}]}",
		"node: {egress_ports: [{proto: tcp, port: 587}]}",
		"node: {onbekend: 1}",
		"Rol: {}",
	}
	for _, b := range bad {
		if _, err := ParseNetwork([]byte(b)); err == nil {
			t.Errorf("%s: geen fout", b)
		}
	}
	got, err := ParseNetwork([]byte("\"*\": {egress_fqdn: [example.org], egress_nets: [1.2.3.0/24]}\nnode: {ingress_lan: [{proto: udp, port: 40000-40100, from: Prive_netten}]}"))
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
}

// TestNetworkParamsDefaults: een cluster dat een nieuwe parameter nog niet
// in zijn spec heeft (media zonder gaming, rustdesk 1.0.0 zonder
// moonlight), krijgt de standaardwaarde, zodat zijn firewall-vereisten
// niet verdwijnen.
func TestNetworkParamsDefaults(t *testing.T) {
	r := BuiltinRegistry()
	for _, c := range []struct {
		name, version string
		params        map[string]any
	}{
		{"media-platform", "1.0.0", map[string]any{"arr": true, "turn": true}},
		{"rustdesk", "1.0.0", map[string]any{"vip": "192.0.2.50"}},
	} {
		n := r.NetworkFor(c.name, c.version, "node")
		if n == nil {
			t.Fatalf("%s zonder network", c.name)
		}
		if _, err := n.Render(c.params); err == nil {
			t.Fatalf("%s: zonder aanvullen zou Render moeten falen", c.name)
		}
		if _, err := n.Render(r.NetworkParams(c.name, c.params)); err != nil {
			t.Fatalf("%s aangevuld: %v", c.name, err)
		}
	}
	if p := r.NetworkParams("media-platform", map[string]any{"gaming": true}); p["gaming"] != true || p["gaming_poort"] == nil {
		t.Fatalf("eigen waarde overschreven of standaard ontbreekt: %+v", p)
	}
}
