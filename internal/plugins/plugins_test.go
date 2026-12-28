package plugins

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// set zet de stand zonder database, zoals Load na een wijziging.
func (s *Service) set(t *testing.T, key string, on bool) {
	t.Helper()
	s.mu.Lock()
	st := map[string]bool{}
	for k, v := range s.state {
		st[k] = v
	}
	st[key] = on
	s.state = st
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

func newTest(t *testing.T) *Service {
	t.Helper()
	s := NewService(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCatalogConsistent(t *testing.T) {
	keys := map[string]bool{}
	loops := map[string]string{}
	for _, p := range Catalog {
		if p.Key == "" || p.Name == "" || p.Description == "" {
			t.Errorf("plugin %q mist sleutel, naam of beschrijving", p.Key)
		}
		if keys[p.Key] {
			t.Errorf("dubbele plugin %q", p.Key)
		}
		keys[p.Key] = true
		for _, l := range p.Loops {
			if o, ok := loops[l]; ok {
				t.Errorf("lus %q hoort bij %q en %q", l, o, p.Key)
			}
			loops[l] = p.Key
		}
	}
	for _, p := range Catalog {
		for _, r := range p.Requires {
			if !keys[r] {
				t.Errorf("%s heeft onbekende plugin %q nodig", p.Key, r)
			}
		}
	}
}

func TestOwner(t *testing.T) {
	cases := map[string]string{
		"/zabbix":               "zabbix",
		"/zabbix/hosts":         "zabbix",
		"/zabbix-agents/x":      "zabbix",
		"/zabbixfoo":            "",
		"/pbs-orphans":          "pbs",
		"/opnsense/firewalls/1": "opnsense",
		"/clusters":             "",
		"/plugins":              "",
		"/assistant/ask":        "assistant",
		"/security":             "kwetsbaarheden",
		"/security/findings/1":  "kwetsbaarheden",
		"/security/oidc":        "",
		"/security/prod-2fa":    "",
	}
	for path, want := range cases {
		if got := Owner(path); got != want {
			t.Errorf("Owner(%q) = %q, wil %q", path, got, want)
		}
	}
}

func TestEnabledDefaults(t *testing.T) {
	var nilSvc *Service
	if !nilSvc.Enabled("zabbix") {
		t.Fatal("zonder service moet alles aan staan")
	}
	s := newTest(t)
	if !s.Enabled("kern-iets") {
		t.Fatal("onbekende sleutel is kern, altijd aan")
	}
	for _, p := range Catalog {
		if s.Enabled(p.Key) != p.Default {
			t.Errorf("%s: standaard %v", p.Key, p.Default)
		}
	}
	s.set(t, "zabbix", false)
	if s.Enabled("zabbix") {
		t.Fatal("zabbix staat uit")
	}
}

func TestCheckRequires(t *testing.T) {
	old := Catalog
	t.Cleanup(func() { Catalog = old })
	Catalog = []Plugin{
		{Key: "a", Name: "A", Description: "a", Default: true},
		{Key: "b", Name: "B", Description: "b", Default: true, Requires: []string{"a"}},
	}
	s := newTest(t)
	err := s.check(Catalog[0], false)
	if ce, ok := err.(*ConflictError); !ok || !strings.Contains(ce.Msg, "B") {
		t.Fatalf("A uitzetten terwijl B aan staat: %v", err)
	}
	s.set(t, "b", false)
	if err := s.check(Catalog[0], false); err != nil {
		t.Fatalf("A uitzetten met B uit: %v", err)
	}
	s.set(t, "a", false)
	if _, ok := s.check(Catalog[1], true).(*ConflictError); !ok {
		t.Fatal("B aanzetten met A uit moet weigeren")
	}
}

func TestMiddleware(t *testing.T) {
	s := newTest(t)
	s.set(t, "zabbix", true)
	h := s.Middleware("/api/v1")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	do := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if c := do("/api/v1/zabbix/hosts").Code; c != http.StatusTeapot {
		t.Fatalf("aan: %d", c)
	}
	s.set(t, "zabbix", false)
	rec := do("/api/v1/zabbix/hosts")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "plugin_off") || !strings.Contains(rec.Body.String(), "Zabbix") {
		t.Fatalf("uit: %d %s", rec.Code, rec.Body.String())
	}
	if c := do("/api/v1/clusters").Code; c != http.StatusTeapot {
		t.Fatalf("kern geblokkeerd: %d", c)
	}
}

func TestGoStartsAndStops(t *testing.T) {
	s := newTest(t)
	s.set(t, "zabbix", true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var running, starts atomic.Int32
	start := func(c context.Context, _ string, run func(context.Context)) { go run(c) }
	s.Go(ctx, "zabbix", "zabbixmon", start, func(c context.Context) {
		starts.Add(1)
		running.Add(1)
		<-c.Done()
		running.Add(-1)
	})
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("wacht op %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait("start", func() bool { return running.Load() == 1 })
	s.set(t, "zabbix", false)
	wait("stop", func() bool { return running.Load() == 0 })
	s.set(t, "zabbix", true)
	wait("herstart", func() bool { return running.Load() == 1 && starts.Load() == 2 })
	// Een andere plugin wijzigen herstart de lus niet.
	s.set(t, "pbs", false)
	time.Sleep(50 * time.Millisecond)
	if starts.Load() != 2 {
		t.Fatalf("lus herstart bij andere plugin: %d", starts.Load())
	}
	cancel()
	wait("einde", func() bool { return running.Load() == 0 })
}

func TestGoCoreAlwaysRuns(t *testing.T) {
	var nilSvc *Service
	ran := make(chan struct{})
	nilSvc.Go(context.Background(), "zabbix", "x", func(c context.Context, _ string, run func(context.Context)) { go run(c) },
		func(context.Context) { close(ran) })
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("lus zonder service draait niet")
	}
}

func TestWebAndEventOwner(t *testing.T) {
	web := map[string]string{
		"/zabbix/problemen?x=1": "zabbix",
		"/docker/stacks#a":      "docker",
		"/containers":           "docker",
		"/clusters":             "",
		"/instellingen#plugins": "",
	}
	for href, want := range web {
		if got := WebOwner(href); got != want {
			t.Errorf("WebOwner(%q) = %q, wil %q", href, got, want)
		}
	}
	ev := map[string]string{
		"zabbix.problem_escalated": "zabbix",
		"zabbixagent.installed":    "zabbix",
		"crowdsec.parser_silent":   "crowdsec",
		"kube.deployed":            "kubernetes",
		"cluster.down":             "",
	}
	for a, want := range ev {
		if got := EventOwner(a); got != want {
			t.Errorf("EventOwner(%q) = %q, wil %q", a, got, want)
		}
	}
	s := newTest(t)
	if s.Off("") || s.Off("kwetsbaarheden") {
		t.Fatal("kern en standaard staan aan")
	}
	// A new installation starts with most plugins off.
	if !s.Off("zabbix") {
		t.Fatal("zabbix staat standaard uit")
	}
	s.set(t, "zabbix", true)
	if s.Off("zabbix") {
		t.Fatal("zabbix staat aan")
	}
	s.set(t, "zabbix", false)
	if !s.Off("zabbix") {
		t.Fatal("zabbix staat uit")
	}
}

// TestTemplateOwner (ModLab 13/12): een template van een plugin hoort bij
// die plugin; de templates van de kern bij niemand.
func TestTemplateOwner(t *testing.T) {
	if got := TemplateOwner("modlab"); got != "modlab" {
		t.Fatalf("modlab: %q", got)
	}
	if got := TemplateOwner("rustdesk"); got != "" {
		t.Fatalf("rustdesk is kern: %q", got)
	}
	p, _ := Find("modlab")
	if p.Default {
		t.Fatal("de plugin modlab staat standaard uit (plugin-regel Morgan)")
	}
}

// Turning on takes what the plugin needs first; turning off takes what needs
// the plugin first. The plugin itself is always the last one.
func TestChain(t *testing.T) {
	old := Catalog
	t.Cleanup(func() { Catalog = old })
	Catalog = []Plugin{
		{Key: "a", Name: "A", Description: "a"},
		{Key: "b", Name: "B", Description: "b", Requires: []string{"a"}},
		{Key: "c", Name: "C", Description: "c", Requires: []string{"a"}},
		{Key: "d", Name: "D", Description: "d", Requires: []string{"b", "c"}},
		{Key: "e", Name: "E", Description: "e"},
	}
	s := newTest(t)
	keys := func(list []Plugin) string {
		var out []string
		for _, p := range list {
			out = append(out, p.Key)
		}
		return strings.Join(out, " ")
	}
	if got := keys(s.Chain("d", true)); got != "a b c d" {
		t.Errorf("d on with everything off: %q, want a b c d", got)
	}
	s.set(t, "a", true)
	s.set(t, "c", true)
	if got := keys(s.Chain("d", true)); got != "b d" {
		t.Errorf("d on with a and c on: %q, want b d", got)
	}
	// A plugin that is on already is still the last of its own chain.
	if got := keys(s.Chain("a", true)); got != "a" {
		t.Errorf("a on while it is on: %q, want a", got)
	}
	s.set(t, "b", true)
	s.set(t, "d", true)
	s.set(t, "e", true)
	if got := keys(s.Chain("a", false)); got != "d b c a" {
		t.Errorf("a off with everything on: %q, want d b c a", got)
	}
	s.set(t, "d", false)
	s.set(t, "b", false)
	if got := keys(s.Chain("a", false)); got != "c a" {
		t.Errorf("a off with only c on: %q, want c a", got)
	}
	if got := keys(s.Chain("e", false)); got != "e" {
		t.Errorf("e off: %q, want e", got)
	}
	if got := s.Chain("none", true); got != nil {
		t.Errorf("an unknown plugin: %v", got)
	}
}

// Every plugin has a group the list knows, the lines of groupOf name
// plugins that exist, and a plugin without a line follows what it requires.
func TestGroupOf(t *testing.T) {
	for key, g := range groupOf {
		if _, ok := Find(key); !ok {
			t.Errorf("groupOf names %q, which is not a plugin", key)
		}
		if !knownGroup(g) {
			t.Errorf("%s: unknown group %q", key, g)
		}
	}
	for _, p := range Catalog {
		if g := GroupOf(p.Key); !knownGroup(g) {
			t.Errorf("%s: unknown group %q", p.Key, g)
		}
	}
	for key, want := range map[string]string{
		"clusterforge-monitoring": GroupMonitoring,
		"monitoring":              GroupMonitoring, // the old key of the monitoring
		"kernproblemen":           GroupMonitoring, // through what it requires
		"zabbixtemplates":         GroupMonitoring,
		"centrale-meldingen":      GroupNotifications,
		"meldknoppen":             GroupNotifications, // its own line wins from what it requires
		"cloudflare":              GroupPublishing,
		"firewallvereisten":       GroupNetwork,
		"ai-diagnose":             GroupAI,
		"docker-subnetten":        GroupPlatform,
		"wijzigingsstop":          GroupManagement,
		"opstartvolgorde":         GroupPlatform,
		"bestaat-niet":            GroupOther,
	} {
		if got := GroupOf(key); got != want {
			t.Errorf("%s: group %q, want %q", key, got, want)
		}
	}

	old := Catalog
	t.Cleanup(func() { Catalog = old })
	Catalog = append(slices.Clone(old),
		Plugin{Key: "nieuw-los", Name: "Los", Description: "los"},
		Plugin{Key: "nieuw-bij-publicatie", Name: "Bij", Description: "bij", Requires: []string{"nieuw-los", "publicatie"}})
	if got := GroupOf("nieuw-los"); got != GroupOther {
		t.Errorf("a new plugin without a line: %q, want %q", got, GroupOther)
	}
	if got := GroupOf("nieuw-bij-publicatie"); got != GroupPublishing {
		t.Errorf("a new plugin follows the first plugin with a group it requires: %q, want %q", got, GroupPublishing)
	}
}
