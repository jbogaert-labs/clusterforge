package publish

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDecorateOpenPathsEnTerugval(t *testing.T) {
	adv := AuthentikSnippet("http://192.168.103.244:9000")
	fb := &Fallback{Scheme: "http", Host: "192.168.10.5", Port: 8080, Cluster: "oud"}
	got := decorate(adv, []string{"/api", "/guide.xml"}, fb)
	for _, want := range []string{
		"location ^~ /api { # open", "location = /guide.xml { # open", "location @cf_fallback",
		"proxy_pass          http://192.168.10.5:8080;", "error_page 502 504 = @cf_fallback;", fallbackMark,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("mist %q in\n%s", want, got)
		}
	}
	if p := extrasPaths(got); strings.Join(p, ",") != "/api,/guide.xml" {
		t.Errorf("paden %v", p)
	}
	if !hasFallback(got) {
		t.Error("geen terugval gezien")
	}
	// Opnieuw toepassen is hetzelfde; zonder extra's is het origineel terug.
	if again := decorate(got, []string{"/api", "/guide.xml"}, fb); again != got {
		t.Errorf("niet idempotent:\n%s\n---\n%s", got, again)
	}
	if back := decorate(got, nil, nil); back != adv {
		t.Errorf("niet terug naar het origineel:\n%s", back)
	}
	// Zonder forward auth geen open paden (er is niets om open te zetten).
	if plain := decorate("", []string{"/api"}, nil); plain != "" {
		t.Errorf("open pad zonder forward auth: %q", plain)
	}
	// keepSnippet houdt de extra's bij het bewerken van de eigen Advanced.
	kept, err := keepSnippet(got, "client_max_body_size 0;")
	if err != nil || !strings.Contains(kept, extrasBegin) || !strings.HasPrefix(kept, "client_max_body_size 0;") {
		t.Errorf("keepSnippet: %v\n%s", err, kept)
	}
	if own := ownAdvanced(kept); own != "client_max_body_size 0;" {
		t.Errorf("ownAdvanced %q", own)
	}
}

func TestPolicies(t *testing.T) {
	if _, err := cleanPolicy(Policy{Name: "Matomo", Mode: PolicyExceptPaths, Paths: []string{"/matomo.php", " /matomo.js", "/matomo.php"}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Policy{
		{Name: "x", Mode: PolicyExceptPaths},
		{Name: "x", Mode: PolicyExceptPaths, Paths: []string{"/a;b"}},
		{Name: "x", Mode: PolicyExceptPaths, Paths: []string{"/"}},
		{Name: "x", Mode: "raar"},
		{Name: "", Mode: PolicyNever},
	} {
		if _, err := cleanPolicy(bad); err == nil {
			t.Errorf("%+v aanvaard", bad)
		}
	}
	pols := map[string]Policy{"proxmox": {Name: "proxmox", Mode: PolicyNever}, "matomo": {Name: "matomo", Mode: PolicyExceptPaths, Paths: []string{"/matomo.js"}}}
	if p, ok := policyFor(pols, "proxmox50.jbogaert.be"); !ok || p.Mode != PolicyNever {
		t.Errorf("proxmox50: %+v %v", p, ok)
	}
	d := DefaultDefaults()
	if p := effectivePolicy(pols, d, "plex.jbogaert.be"); p.Mode != PolicyOwnLogin || !p.Implicit {
		t.Errorf("plex: %+v", p)
	}
	if p := effectivePolicy(pols, d, "sonarr.jbogaert.be"); !p.WantsAuthentik() {
		t.Errorf("sonarr: %+v", p)
	}
	if n := defaultName(ServiceRow{Label: "app", Environment: "test"}, "jbogaert.be"); n != "app.test.jbogaert.be" {
		t.Errorf("test: %s", n)
	}
	if n := defaultName(ServiceRow{Label: "app", Environment: "prod"}, "jbogaert.be"); n != "app.jbogaert.be" {
		t.Errorf("prod: %s", n)
	}
}

func TestBuildScan(t *testing.T) {
	prod, test := uuid.New(), uuid.New()
	n1 := uuid.New()
	now := time.Now()
	st := Settings{Domain: "jbogaert.be", Defaults: DefaultDefaults(), AuthentikClusterID: &prod, AuthentikHasToken: true}
	svc := func(key, label, cl, env string, id uuid.UUID) ServiceRow {
		r := ServiceRow{Key: key, ClusterID: &id, ClusterName: cl, Environment: env, Port: 80, Kind: "http", Web: true, Label: label,
			Target: "192.168.10.50", TargetVIP: true, Nodes: []NodeShort{{ID: n1}}}
		r.DefaultName = defaultName(r, st.Domain)
		return r
	}
	pols := map[string]Policy{
		"vaultx": {Name: "vaultx", Mode: PolicyOwnLogin},
		"matomo": {Name: "matomo", Mode: PolicyExceptPaths, Paths: []string{"/matomo.js"}},
	}
	snippet := AuthentikSnippet("http://192.168.103.244:9000")
	ov := &Overview{
		Settings:  st,
		Authentik: ReadState{Linked: true, ReadAt: &now},
		Services: []ServiceRow{
			svc("new", "sonarr", "media", "prod", prod),
			svc("vx", "vaultx", "vault", "prod", prod),
			svc("t", "wiki", "wiki-test", "test", test),
			svc("mv", "grafana", "grafana2", "prod", prod),
		},
		Hosts: []HostView{
			{ID: 1, Domains: []string{"grafana.jbogaert.be"}, Enabled: true, ForwardScheme: "http", ForwardHost: "192.168.20.9", ForwardPort: 3000, Authentik: AKProtected, ClusterName: "grafana"},
			{ID: 2, Domains: []string{"gimp.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.0.7", ForwardPort: 3000, Cleanup: true, Authentik: AKOpen},
			{ID: 3, Domains: []string{"radarr.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.60", ForwardPort: 7878, Authentik: AKOpen, ServiceKey: "x"},
			{ID: 4, Domains: []string{"matomo.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.61", ForwardPort: 80, Authentik: AKProtected, ServiceKey: "y"},
			{ID: 5, Domains: []string{"proxmox50.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.62", ForwardPort: 8006, Authentik: AKProtected, ServiceKey: "z",
				AdvancedFix: []AdvFix{{Old: "http://192.168.0.244:9000", New: "http://192.168.103.244:9000", Why: "outpost van Authentik uit de instellingen"}}},
		},
		rawHosts: []NPMHost{
			{ID: 1, DomainNames: []string{"grafana.jbogaert.be"}, AdvancedConfig: snippet},
			{ID: 4, DomainNames: []string{"matomo.jbogaert.be"}, AdvancedConfig: snippet},
			{ID: 5, DomainNames: []string{"proxmox50.jbogaert.be"}, AdvancedConfig: snippet},
		},
		Apps: []AKAppView{{Name: "Tautulli", Slug: "tautulli", Mode: "forward_single", External: "https://tautulli.jbogaert.be"}},
		rawAK: AKRead{
			Applications: []AKApplication{{Slug: "tautulli", Name: "Tautulli", Provider: intPtr(7)}},
			Providers:    []AKProxyProvider{{PK: 7, ExternalHost: "https://tautulli.jbogaert.be", Mode: "forward_single"}},
		},
	}
	items, _ := buildScan(st, ov, pols, map[string]Owner{}, map[string]bool{})
	got := map[string]ScanItem{}
	for _, it := range items {
		got[it.ID] = it
	}
	check := func(id, kind, what string) ScanItem {
		t.Helper()
		it, ok := got[id]
		if !ok {
			t.Fatalf("%s ontbreekt; wel: %v", id, keysOf(got))
		}
		if it.Kind != kind || it.What != what {
			t.Errorf("%s: %s/%s, wil %s/%s", id, it.Kind, it.What, kind, what)
		}
		return it
	}
	if it := check("add:new", ScanAdd, "publish"); it.Domain != "sonarr.jbogaert.be" || it.Action.Authentik == nil || !*it.Action.Authentik {
		t.Errorf("sonarr: %+v", it)
	}
	if it := check("add:vx", ScanAdd, "publish"); *it.Action.Authentik {
		t.Error("vaultx hoort zonder Authentik (eigen login)")
	}
	if it := check("add:t", ScanAdd, "publish"); it.Domain != "wiki.test.jbogaert.be" {
		t.Errorf("test: %s", it.Domain)
	}
	if it := check("move:mv", ScanUpdate, "move"); it.Action.HostID != 1 {
		t.Errorf("verhuizen: %+v", it)
	}
	check("disable:2", ScanRemove, "disable")
	check("protect:3", ScanUpdate, "protect")
	check("paths:4", ScanUpdate, "paths")
	check("outpost:5", ScanUpdate, "outpost")
	check("ak:tautulli", ScanRemove, "ak_disable")
	// Al uitgeschakeld: niet opnieuw.
	items, _ = buildScan(st, ov, pols, map[string]Owner{}, map[string]bool{"gimp.jbogaert.be": true, "ak:tautulli": true})
	for _, it := range items {
		if it.ID == "disable:2" || it.ID == "ak:tautulli" {
			t.Errorf("%s opnieuw voorgesteld", it.ID)
		}
	}
}

func intPtr(i int) *int { return &i }

func keysOf(m map[string]ScanItem) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// 8/12: HTTP/2 is de standaard. Een host met certificaat zonder HTTP/2 krijgt
// een regel "HTTP/2 aanzetten"; met HTTP/2 of zonder certificaat niet.
func TestBuildScanHTTP2(t *testing.T) {
	st := Settings{Domain: "jbogaert.be", Defaults: DefaultDefaults()}
	ov := &Overview{Settings: st, Hosts: []HostView{
		{ID: 106, Domains: []string{"media.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.70", ForwardPort: 80, CertID: 3},
		{ID: 107, Domains: []string{"a.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.71", ForwardPort: 80, CertID: 3, HTTP2: true},
		{ID: 108, Domains: []string{"b.jbogaert.be"}, Enabled: true, ForwardHost: "192.168.10.72", ForwardPort: 80},
	}}
	items, _ := buildScan(st, ov, map[string]Policy{}, map[string]Owner{}, map[string]bool{})
	var ids []string
	for _, it := range items {
		if it.What == "http2" {
			ids = append(ids, it.ID)
			if it.Kind != ScanUpdate || it.Action.Action != ActUpdate || it.Action.HTTP2 == nil || !*it.Action.HTTP2 {
				t.Errorf("%s: %+v", it.ID, it)
			}
		}
	}
	if len(ids) != 1 || ids[0] != "http2:106" {
		t.Errorf("http2-regels %v, wil alleen http2:106", ids)
	}
}

// Een beheerde host met certificaat wil altijd HTTP/2; Terugzetten zet het dus
// nooit uit. Zonder certificaat verandert er niets.
func TestWantHTTP2(t *testing.T) {
	d := map[string]any{"certificate_id": float64(3), "http2_support": false}
	wantHTTP2(d)
	if d["http2_support"] != true {
		t.Errorf("met certificaat: %v", d["http2_support"])
	}
	d = map[string]any{"certificate_id": float64(0), "http2_support": false}
	wantHTTP2(d)
	if d["http2_support"] != false {
		t.Errorf("zonder certificaat: %v", d["http2_support"])
	}
	wantHTTP2(nil)
}
