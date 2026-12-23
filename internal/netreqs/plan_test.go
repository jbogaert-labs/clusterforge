package netreqs

import (
	"net"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

func cidr(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }

func testIfaces() []Iface {
	return []Iface{
		{Name: "wan", Nets: []*net.IPNet{cidr("81.0.0.2/24")}},
		{Name: "opt1", Descr: "VLAN10", Nets: []*net.IPNet{cidr("192.168.10.1/24")}},
		{Name: "opt2", Descr: "VLAN102", Nets: []*net.IPNet{cidr("192.168.102.1/24")}},
		{Name: "opt3", Descr: "VLAN104", Nets: []*net.IPNet{cidr("192.168.104.1/24")}},
		{Name: "opt9", Descr: "VLAN90", Nets: []*net.IPNet{cidr("192.168.90.1/24")}},
	}
}

func media() App {
	return App{ID: uuid.New(), Name: "media", Slug: "media", VIPs: []string{"192.168.10.145"}, Roles: []Role{{
		Name: "node", Hosts: []Host{{"media1", "192.168.10.146"}, {"media2", "192.168.10.147"}},
		Net: templates.Network{
			EgressPorts: []templates.NetRule{
				{Proto: "tcp", Port: "443", To: "any"},
				{Proto: "tcp", Port: "11434", To: "192.168.10.151", Note: "Ollama"},
			},
			WANForward: []templates.NetRule{
				{Proto: "tcp/udp", Port: "3478", Note: "TURN"},
				{Proto: "udp", Port: "49160-49200", Note: "TURN-relay"},
				{Proto: "tcp", Port: "22", Note: "ssh mag nooit"},
			},
		},
	}}}
}

func byKey(p Plan) map[string]Item {
	m := map[string]Item{}
	for _, it := range p.Items {
		m[it.Key] = it
	}
	return m
}

func TestBuildMedia(t *testing.T) {
	st := DefaultSettings()
	st.BaseOn = false
	p := Build(Input{Apps: []App{media()}, Ifaces: testIfaces(), Settings: st, Have: Have{FilterOK: true, DNATOK: true}})
	m := byKey(p)
	if it := m["out:media/node/tcp-11434-192.168.10.151"]; it.Op != "skip" {
		t.Errorf("Ollama in hetzelfde net moet skip zijn: %+v", it)
	}
	if it := m["wan:media/node/tcp-22"]; it.Op != "skip" || !strings.Contains(it.Detail, "nooit") {
		t.Errorf("ssh-forward moet geweigerd: %+v", it)
	}
	turn := m["wan:media/node/udp-49160-49200"]
	if turn.Op != "add" || turn.call == nil {
		t.Fatalf("TURN-relay: %+v", turn)
	}
	rule := turn.call.Body["rule"].(map[string]any)
	if rule["target"] != "192.168.10.145" || rule["local-port"] != "49160" {
		t.Errorf("forward naar VIP: %+v", rule)
	}
	if d := rule["destination"].(map[string]any); d["port"] != "cfr_p_49160_49200" {
		t.Errorf("bereik als poortalias: %+v", d)
	}
	if a := m["alias:cfr_p_49160_49200"]; a.Op != "add" || !strings.Contains(a.Detail, "49160:49200") {
		t.Errorf("poortalias: %+v", a)
	}
	if w := m["wanpass:media/node/udp-49160-49200"]; w.Op != "add" || w.call.Body["rule"].(map[string]any)["interface"] != "wan" {
		t.Errorf("pass op WAN: %+v", w)
	}
	src := m["alias:cfr_media_node"]
	if src.Op != "add" || src.Detail != "192.168.10.145, 192.168.10.146, 192.168.10.147" {
		t.Errorf("bronalias: %+v", src)
	}
	if p.PerCluster["media"] == 0 || p.Pending == 0 {
		t.Errorf("telling: %+v", p.PerCluster)
	}
	// Elke regel is pass en van ClusterForge.
	for _, it := range p.Items {
		if it.call == nil || it.Kind != "filter" {
			continue
		}
		r := it.call.Body["rule"].(map[string]any)
		if r["action"] != "pass" || !strings.HasPrefix(r["description"].(string), Mark) {
			t.Errorf("regel %s: %+v", it.Key, r)
		}
		if strings.Contains(r["interface"].(string), "opt9") {
			t.Errorf("regel op beschermd VLAN90: %s", it.Key)
		}
	}
}

// TestBuildIdempotent: wat ClusterForge zelf toepaste, staat daarna op ok;
// een gewijzigde vereiste wordt set op dezelfde regel.
func TestBuildIdempotent(t *testing.T) {
	st := DefaultSettings()
	in := Input{Apps: []App{media()}, Ifaces: testIfaces(), Settings: st, Have: Have{FilterOK: true, DNATOK: true}}
	first := Build(in)
	var have Have
	have.FilterOK, have.DNATOK = true, true
	n := 0
	for _, it := range first.Items {
		if it.call == nil {
			continue
		}
		n++
		id := uuid.NewString()
		switch it.Kind {
		case "alias":
			a := it.call.Body["alias"].(map[string]any)
			have.Aliases = append(have.Aliases, Obj{UUID: id, F: map[string]string{"name": a["name"].(string), "type": a["type"].(string) + " (Hosts)", "content": a["content"].(string), "enabled": "1"}})
		case "filter":
			r := it.call.Body["rule"].(map[string]any)
			have.Filter = append(have.Filter, Obj{UUID: id, F: map[string]string{"description": r["description"].(string), "enabled": "1"}})
		case "dnat":
			r := it.call.Body["rule"].(map[string]any)
			have.DNAT = append(have.DNAT, Obj{UUID: id, F: map[string]string{"descr": r["descr"].(string), "enabled": "1"}})
		}
	}
	in.Have = have
	second := Build(in)
	if second.Pending != 0 {
		for _, it := range second.Items {
			if it.Op != "ok" && it.Op != "skip" {
				t.Errorf("na toepassen nog %s %s (%s)", it.Op, it.Key, it.Detail)
			}
		}
	}
	// Moonlight-achtige wijziging: andere poort → set op dezelfde regel.
	in.Apps[0].Roles[0].Net.WANForward[0].Proto = "udp"
	in.Apps[0].Roles[0].Net.WANForward[0].Port = "3479"
	third := Build(in)
	m := byKey(third)
	if it := m["wan:media/node/udp-3479"]; it.Op != "add" {
		t.Errorf("nieuwe sleutel: %+v", it)
	}
	if it := m["wan:media/node/tcp/udp-3478"]; it.Op != "del" || !it.Manual {
		t.Errorf("oude regel weghalen op keuze: %+v", it)
	}
	// Vreemde regels (zonder cf-req:) blijven buiten beeld.
	in.Have.Filter = append(in.Have.Filter, Obj{UUID: "x", F: map[string]string{"description": "Anti-lockout"}})
	for _, it := range Build(in).Items {
		if strings.Contains(it.Detail, "Anti-lockout") {
			t.Errorf("vreemde regel aangeraakt: %+v", it)
		}
	}
	if n == 0 {
		t.Fatal("niets gepland")
	}
}

func TestCallsOrderAndAliases(t *testing.T) {
	st := DefaultSettings()
	st.BaseOn = false
	p := Build(Input{Apps: []App{media()}, Ifaces: testIfaces(), Settings: st, Have: Have{FilterOK: true, DNATOK: true}})
	calls, keys := p.Calls([]string{"wan:media/node/udp-49160-49200"})
	if len(calls) != 2 || calls[0].Path != "firewall/alias/addItem" || calls[1].Path != "firewall/d_nat/addRule" {
		t.Fatalf("alias moet meegaan en eerst: %v %v", keys, calls)
	}
}

func TestIngressAndNPM(t *testing.T) {
	st := DefaultSettings()
	st.BaseOn = false
	rd := App{ID: uuid.New(), Name: "remote", Slug: "remote", VIPs: []string{"192.168.104.10"}, Roles: []Role{{
		Name: "node", Hosts: []Host{{"rd1", "192.168.104.11"}},
		Net: templates.Network{
			IngressLAN: []templates.NetRule{{Proto: "udp", Port: "40000-40100"}},
			PublishNPM: []templates.NetRule{{Port: "8080"}},
		},
	}}}
	npm := App{ID: uuid.New(), Name: "nginx", Slug: "nginx", NPM: true, VIPs: []string{"192.168.102.244"}, Roles: []Role{{Name: "node", Hosts: []Host{{"npm1", "192.168.102.245"}}}}}
	p := Build(Input{Apps: []App{rd, npm}, Ifaces: testIfaces(), Settings: st, Have: Have{FilterOK: true, DNATOK: true}})
	m := byKey(p)
	in := m["in:remote/node/udp-40000-40100"]
	if in.Op != "add" {
		t.Fatalf("ingress: %+v", in)
	}
	r := in.call.Body["rule"].(map[string]any)
	if r["source_net"] != "Prive_netten" || r["destination_net"] != "192.168.104.10" || r["interface"] != "opt1,opt2" {
		t.Errorf("ingress-regel: %+v", r)
	}
	pub := m["npm:remote/node/8080"]
	r = pub.call.Body["rule"].(map[string]any)
	if pub.Op != "add" || r["interface"] != "opt2" || r["source_net"] != "cfr_npm" || r["destination_port"] != "8080" {
		t.Errorf("NPM: %+v %+v", pub, r)
	}
	// Zonder NPM-cluster: handmatig met de bestaande aliassen.
	p = Build(Input{Apps: []App{rd}, Ifaces: testIfaces(), Settings: st, Have: Have{FilterOK: true, DNATOK: true}})
	if it := byKey(p)["npm:remote/node/8080"]; it.Op != "manual" || !strings.Contains(it.Check, "Nginx_backend_hosts") {
		t.Errorf("zonder NPM: %+v", it)
	}
	if !strings.Contains(p.Checklist("fw"), "Nginx_backend_poorten") {
		t.Error("checklist mist NPM")
	}
}

func TestAliasName(t *testing.T) {
	if n := aliasName("een-heel-lang-clusternaam-voor-media", "camera", "ext"); len(n) > 32 || !strings.HasPrefix(n, "cfr_") {
		t.Errorf("%s", n)
	}
	if aliasName("a") == aliasName("b") {
		t.Error("botsing")
	}
}

// TestCameraRole (8/12): de camera-opnemer in VLAN 30; de medianodes
// (role:node) mogen naar zijn API, alleen op hun eigen interface.
func TestCameraRole(t *testing.T) {
	st := DefaultSettings()
	st.BaseOn = false
	ifs := append(testIfaces(), Iface{Name: "opt5", Descr: "VLAN30", Nets: []*net.IPNet{cidr("192.168.30.1/24")}})
	app := media()
	app.Roles[0].Net = templates.Network{}
	app.Roles = append(app.Roles, Role{Name: "camera", Hosts: []Host{{"cam1", "192.168.30.204"}}, Net: templates.Network{
		IngressLAN:  []templates.NetRule{{Proto: "tcp", Port: "8640", From: "role:node", Target: "nodes"}},
		EgressPorts: []templates.NetRule{{Proto: "tcp", Port: "443", To: "CT_domotica_extern"}},
	}})
	p := Build(Input{Apps: []App{app}, Ifaces: ifs, Settings: st, Have: Have{FilterOK: true, DNATOK: true}})
	m := byKey(p)
	it := m["in:media/camera/tcp-8640"]
	if it.Op != "add" {
		t.Fatalf("camera-API: %+v", it)
	}
	r := it.call.Body["rule"].(map[string]any)
	if r["interface"] != "opt1" || r["source_net"] != "cfr_media_node" || r["destination_net"] != "192.168.30.204" || r["destination_port"] != "8640" {
		t.Errorf("regel: %+v", r)
	}
	out := m["out:media/camera/tcp-443-CT_domotica_extern"].call.Body["rule"].(map[string]any)
	if out["interface"] != "opt5" || out["destination_net"] != "CT_domotica_extern" || out["source_net"] != "cfr_media_camera" {
		t.Errorf("egress: %+v", out)
	}
}

// TestBaseFromAlias (8/12): Docker Hub op AWS roteert; wat Morgan in
// CT_basis_extern zet (vaste IP's, netten, geneste aliassen, namen), neemt
// de basis over.
func TestBaseFromAlias(t *testing.T) {
	st := DefaultSettings()
	have := Have{FilterOK: true, DNATOK: true, Aliases: []Obj{
		{UUID: "a", F: map[string]string{"name": "CT_basis_extern", "type": "network", "content": "54.227.20.253\n3.216.34.172\nGitHub_netten\nregistry-1.docker.io\nhub.docker.com\nOnbestaand"}},
		{UUID: "b", F: map[string]string{"name": "GitHub_netten", "type": "network", "content": "140.82.112.0/20"}},
	}}
	p := Build(Input{Apps: []App{media()}, Ifaces: testIfaces(), Settings: st, Have: have})
	m := byKey(p)
	nets := m["alias:cfr_basis_net"]
	for _, want := range []string{"54.227.20.253", "3.216.34.172", "GitHub_netten", "104.16.0.0/19"} {
		if !strings.Contains(nets.Detail, want) {
			t.Errorf("basisnetten missen %s: %s", want, nets.Detail)
		}
	}
	if strings.Contains(nets.Detail, "Onbestaand") {
		t.Errorf("onbekende naam overgenomen: %s", nets.Detail)
	}
	if names := m["alias:cfr_basis"]; !strings.Contains(names.Detail, "hub.docker.com") {
		t.Errorf("namen: %s", names.Detail)
	}
	if !strings.Contains(strings.Join(p.Notes, " "), "CT_basis_extern") {
		t.Errorf("notitie: %v", p.Notes)
	}
	st.BaseFrom = "Bestaat_niet"
	p = Build(Input{Apps: []App{media()}, Ifaces: testIfaces(), Settings: st, Have: have})
	if !strings.Contains(strings.Join(p.Notes, " "), "bestaat niet") {
		t.Errorf("ontbrekende alias: %v", p.Notes)
	}
}

func npmApp() App {
	return App{ID: uuid.New(), Name: "npm", Slug: "npm", NPM: true, VIPs: []string{"192.168.102.244"}, Roles: []Role{{
		Name: "node", Hosts: []Host{{"npm1", "192.168.102.245"}, {"npm2", "192.168.102.246"}},
	}}}
}

// Extern publiceren (13/12): WAN 80/443 naar NPM alleen vanaf Cloudflare.
func TestExternCloudflare(t *testing.T) {
	cfAlias := Obj{UUID: "a1", F: map[string]string{"name": "Cloudflare_IPs", "type": "urltable"}}
	build := func(h Have) Item {
		st := DefaultSettings()
		st.BaseOn = false
		h.FilterOK, h.DNATOK = true, true
		return byKey(Build(Input{Apps: []App{npmApp()}, Ifaces: testIfaces(), Settings: st, Have: h}))[ExternKey]
	}
	if it := build(Have{}); it.Op != "manual" || !strings.Contains(it.Detail, "Cloudflare_IPs bestaat niet") {
		t.Errorf("zonder alias: %+v", it)
	}
	if it := build(Have{Aliases: []Obj{cfAlias}}); it.Op != "skip" {
		t.Errorf("zonder zichtbare regel: %+v", it)
	}
	ok := Have{Aliases: []Obj{cfAlias}, DNAT: []Obj{
		{UUID: "n1", F: map[string]string{"interface": "wan", "target": "192.168.102.244", "destination.port": "https", "source.network": "Cloudflare_IPs", "descr": "NPM https"}},
		{UUID: "n2", F: map[string]string{"interface": "wan", "target": "192.168.102.244", "destination.port": "80", "source.network": "Cloudflare_IPs", "descr": "NPM http"}},
		// RustDesk blijft rechtstreeks: geen invloed.
		{UUID: "n3", F: map[string]string{"interface": "wan", "target": "192.168.105.10", "destination.port": "21115-21119", "source.network": "any"}},
	}}
	if it := build(ok); it.Op != "ok" || !strings.Contains(it.Detail, "NPM https") {
		t.Errorf("alles via Cloudflare: %+v", it)
	}
	open := ok
	open.Filter = []Obj{{UUID: "f1", F: map[string]string{"interface": "wan", "action": "pass", "destination_net": "192.168.102.244", "destination_port": "443", "source_net": "any", "description": "oud"}}}
	if it := build(open); it.Op != "manual" || !strings.Contains(it.Detail, "regel oud (bron any)") {
		t.Errorf("open voor iedereen: %+v", it)
	}
	st := DefaultSettings()
	st.ExternCloudflare = false
	if _, found := byKey(Build(Input{Apps: []App{npmApp()}, Ifaces: testIfaces(), Settings: st, Have: ok}))[ExternKey]; found {
		t.Error("uitgezet: geen punt")
	}
	for v, want := range map[string]bool{"80": true, "https": true, "79-81": true, "443:443": true, "8080": false, "": false, "21115-21119": false} {
		if webPort(v) != want {
			t.Errorf("webPort(%q) = %v", v, !want)
		}
	}
}
