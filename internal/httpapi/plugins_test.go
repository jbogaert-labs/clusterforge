package httpapi

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/plugins"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// elke functie buiten de kern is een plugin die je aan- en
// uitzet; uit = zijn API geeft 404 plugin_off, de gegevens blijven.
func TestPlugins(t *testing.T) {
	e, c := adminClient(t)
	type plugin struct {
		Key     string   `json:"key"`
		Enabled bool     `json:"enabled"`
		Web     []string `json:"web"`
	}
	var list struct {
		Plugins []plugin `json:"plugins"`
	}
	if s := c.do("GET", "/api/v1/plugins", nil, &list); s != 200 || len(list.Plugins) < 5 {
		t.Fatalf("lijst: %d %+v", s, list)
	}
	for _, p := range list.Plugins {
		// The test environment is an existing installation: the plugins
		// that used to be on by default stay on (plugins.LegacyOn).
		cat, _ := plugins.Find(p.Key)
		if want := cat.Default || slices.Contains(plugins.LegacyOn, p.Key); p.Enabled != want {
			t.Fatalf("%s: aan=%v, verwacht %v", p.Key, p.Enabled, want)
		}
	}
	if s := c.do("GET", "/api/v1/crowdsec", nil, nil); s != 200 {
		t.Fatalf("crowdsec aan: %d", s)
	}
	var got plugin
	if s := c.do("PUT", "/api/v1/plugins/crowdsec", map[string]any{"enabled": false}, &got); s != 200 || got.Enabled {
		t.Fatalf("uitzetten: %d %+v", s, got)
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if s := c.do("GET", "/api/v1/crowdsec", nil, &errBody); s != 404 || errBody.Error != "plugin_off" {
		t.Fatalf("crowdsec uit: %d %+v", s, errBody)
	}
	// De kern blijft werken.
	if s := c.do("GET", "/api/v1/clusters", nil, nil); s != 200 {
		t.Fatalf("kern: %d", s)
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE action = 'plugin.disabled' AND subject_id = 'crowdsec'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
	if s := c.do("PUT", "/api/v1/plugins/bestaat-niet", map[string]any{"enabled": false}, nil); s != 404 {
		t.Fatalf("onbekend: %d", s)
	}
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatal("login kijker")
	}
	if s := v.do("PUT", "/api/v1/plugins/crowdsec", map[string]any{"enabled": true}, nil); s != 403 {
		t.Fatalf("viewer: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/crowdsec", map[string]any{"enabled": true}, nil); s != 200 {
		t.Fatalf("aanzetten: %d", s)
	}
	if s := c.do("GET", "/api/v1/crowdsec", nil, nil); s != 200 {
		t.Fatalf("crowdsec weer aan: %d", s)
	}
}

func TestAttentionWithoutOffPlugins(t *testing.T) {
	e, c := adminClient(t)
	items := []gen.AttentionItem{{Id: "a", Href: "/zabbix/problemen"}, {Id: "b", Href: "/clusters"}, {Id: "c", Href: "/crowdsec?x=1"}}
	if got := e.api.withoutOffPlugins(slices.Clone(items)); len(got) != 3 {
		t.Fatalf("alles aan: %d", len(got))
	}
	if s := c.do("PUT", "/api/v1/plugins/zabbix", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("uitzetten: %d", s)
	}
	got := e.api.withoutOffPlugins(slices.Clone(items))
	if len(got) != 2 || got[0].Id != "b" || got[1].Id != "c" {
		t.Fatalf("zabbix uit: %+v", got)
	}
}

// Kwetsbaarheden uit: zijn API weg, maar /security/oidc en prod-2fa
// (kern) blijven werken.
func TestPluginKwetsbaarhedenKeepsCoreSecurity(t *testing.T) {
	_, c := adminClient(t)
	// verharding-baseline en beveiligingsupdates (13/12) hebben
	// kwetsbaarheden nodig: eerst die uit.
	if s := c.do("PUT", "/api/v1/plugins/kwetsbaarheden", map[string]any{"enabled": false}, nil); s != 409 {
		t.Fatalf("uitzetten met baseline aan: %d", s)
	}
	for _, p := range []string{"verharding-baseline", "beveiligingsupdates"} {
		if s := c.do("PUT", "/api/v1/plugins/"+p, map[string]any{"enabled": false}, nil); s != 200 {
			t.Fatalf("%s uitzetten: %d", p, s)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/kwetsbaarheden", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("uitzetten: %d", s)
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if s := c.do("GET", "/api/v1/security", nil, &errBody); s != 404 || errBody.Error != "plugin_off" {
		t.Fatalf("/security: %d %+v", s, errBody)
	}
	for _, p := range []string{"/api/v1/security/oidc", "/api/v1/security/prod-2fa"} {
		if s := c.do("GET", p, nil, nil); s != 200 {
			t.Fatalf("%s: %d", p, s)
		}
	}
	var a struct {
		Items []struct {
			Href string `json:"href"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/attention", nil, &a); s != 200 {
		t.Fatalf("aandacht: %d", s)
	}
	for _, it := range a.Items {
		if strings.HasPrefix(it.Href, "/kwetsbaarheden") {
			t.Fatalf("regel van uitgezette plugin: %+v", it)
		}
	}
}

func TestPluginPublicatie(t *testing.T) {
	_, c := adminClient(t)
	if s := c.do("GET", "/api/v1/publish/settings", nil, nil); s != 200 {
		t.Fatalf("aan: %d", s)
	}
	// cloudflare (13/12) heeft publicatie nodig: eerst die uit.
	if s := c.do("PUT", "/api/v1/plugins/publicatie", map[string]any{"enabled": false}, nil); s != 409 {
		t.Fatalf("uitzetten met cloudflare aan: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/cloudflare", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("cloudflare uitzetten: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/publicatie", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("uitzetten: %d", s)
	}
	if s := c.do("GET", "/api/v1/publish/settings", nil, nil); s != 404 {
		t.Fatalf("uit: %d", s)
	}
}

// A plugin that comes with an update is off, so the list marks it as new:
// until someone turns it on or off, an administrator marks the new plugins
// as seen, or 60 days have passed.
func TestPluginsNewSinceUpdate(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	type plugin struct {
		Key     string  `json:"key"`
		Group   string  `json:"group"`
		New     bool    `json:"new"`
		AddedAt *string `json:"added_at"`
		AddedIn *string `json:"added_in"`
	}
	list := func() map[string]plugin {
		t.Helper()
		var out struct {
			Plugins []plugin `json:"plugins"`
			Groups  []string `json:"groups"`
		}
		if s := c.do("GET", "/api/v1/plugins", nil, &out); s != 200 {
			t.Fatalf("list: %d", s)
		}
		if !slices.Equal(out.Groups, plugins.Groups) {
			t.Fatalf("groups: %v, want %v", out.Groups, plugins.Groups)
		}
		byKey := map[string]plugin{}
		for _, p := range out.Plugins {
			if !slices.Contains(out.Groups, p.Group) {
				t.Errorf("%s: group %q is not in the list of groups", p.Key, p.Group)
			}
			byKey[p.Key] = p
		}
		return byKey
	}
	fresh := func(got map[string]plugin) []string {
		var out []string
		for _, p := range got {
			if p.New {
				out = append(out, p.Key)
			}
		}
		slices.Sort(out)
		return out
	}
	register := func(version string) {
		t.Helper()
		if err := e.api.plugins.Register(ctx, version); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	// The first start that keeps track: everything that is there is known.
	register("1.0.0")
	for _, p := range list() {
		if p.New || p.AddedAt != nil || p.AddedIn != nil {
			t.Fatalf("%s: new after the first start: %+v", p.Key, p)
		}
	}

	// An update brings two plugins.
	exec(`DELETE FROM plugin_seen WHERE key IN ('meldcontext', 'takenbewaking')`)
	register("1.1.0")
	got := list()
	if n := fresh(got); !slices.Equal(n, []string{"meldcontext", "takenbewaking"}) {
		t.Fatalf("new after the update: %v", n)
	}
	if p := got["meldcontext"]; p.AddedIn == nil || *p.AddedIn != "1.1.0" || p.AddedAt == nil {
		t.Fatalf("meldcontext: %+v, want added in 1.1.0", p)
	}
	// The next start changes nothing about them.
	register("1.1.1")
	if p := list()["takenbewaking"]; !p.New || p.AddedIn == nil || *p.AddedIn != "1.1.0" {
		t.Fatalf("takenbewaking after a restart: %+v", p)
	}

	// Someone turns one on: that one is known now.
	if s := c.do("PUT", "/api/v1/plugins/meldcontext", map[string]any{"enabled": true}, nil); s != 200 {
		t.Fatalf("turn on: %d", s)
	}
	if n := fresh(list()); !slices.Equal(n, []string{"takenbewaking"}) {
		t.Fatalf("new after turning meldcontext on: %v", n)
	}

	// Only an administrator marks the new plugins as seen.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatal("login viewer")
	}
	if s := v.do("POST", "/api/v1/plugins/seen", nil, nil); s != 403 {
		t.Fatalf("viewer marks as seen: %d", s)
	}
	if n := fresh(list()); len(n) != 1 {
		t.Fatalf("new after the refused mark: %v", n)
	}
	if s := c.do("POST", "/api/v1/plugins/seen", nil, nil); s != 204 {
		t.Fatalf("mark as seen: %d", s)
	}
	got = list()
	if n := fresh(got); len(n) != 0 {
		t.Fatalf("new after the mark: %v", n)
	}
	if p := got["takenbewaking"]; p.AddedIn == nil || *p.AddedIn != "1.1.0" {
		t.Fatalf("takenbewaking keeps where it came from: %+v", p)
	}

	// Without a mark a plugin stops being new after 60 days.
	exec(`UPDATE plugin_seen SET acked_at = NULL, seen_at = now() - interval '59 days' WHERE key = 'takenbewaking'`)
	if n := fresh(list()); !slices.Equal(n, []string{"takenbewaking"}) {
		t.Fatalf("new after 59 days: %v", n)
	}
	exec(`UPDATE plugin_seen SET seen_at = now() - interval '61 days' WHERE key = 'takenbewaking'`)
	if n := fresh(list()); len(n) != 0 {
		t.Fatalf("new after 61 days: %v", n)
	}
}

// With cascade a plugin goes on together with the plugins it requires, and
// off together with the plugins that require it; without it the answer
// stays 409.
func TestPluginsCascade(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	type plugin struct {
		Key     string `json:"key"`
		Enabled bool   `json:"enabled"`
	}
	state := func() map[string]bool {
		t.Helper()
		var out struct {
			Plugins []plugin `json:"plugins"`
		}
		if s := c.do("GET", "/api/v1/plugins", nil, &out); s != 200 {
			t.Fatalf("list: %d", s)
		}
		on := map[string]bool{}
		for _, p := range out.Plugins {
			on[p.Key] = p.Enabled
		}
		return on
	}
	// The order of the lines in the log for one action.
	logged := func(action string) []string {
		t.Helper()
		rows, err := e.pool.Query(ctx, `SELECT subject_id FROM events WHERE action = $1 ORDER BY id`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			out = append(out, k)
		}
		return out
	}
	before := state()
	if !before["publicatie"] || !before["cloudflare"] || before["zone-optimalisatie"] || before["clusterforge-monitoring"] || before["publicatiecheck"] {
		t.Fatalf("the start of the test changed: %v", before)
	}

	// Off: cloudflare needs publicatie.
	if s := c.do("PUT", "/api/v1/plugins/publicatie", map[string]any{"enabled": false}, nil); s != 409 {
		t.Fatalf("off without cascade: %d", s)
	}
	var got plugin
	if s := c.do("PUT", "/api/v1/plugins/publicatie", map[string]any{"enabled": false, "cascade": true}, &got); s != 200 || got.Key != "publicatie" || got.Enabled {
		t.Fatalf("off with cascade: %d %+v", s, got)
	}
	after := state()
	if after["publicatie"] || after["cloudflare"] {
		t.Fatalf("publicatie and cloudflare are still on: %v", after)
	}
	// What needs it goes first, and what was off already is not in the log.
	if l := logged("plugin.disabled"); !slices.Equal(l, []string{"cloudflare", "publicatie"}) {
		t.Fatalf("log of turning off: %v", l)
	}
	for k, on := range before {
		if k != "publicatie" && k != "cloudflare" && after[k] != on {
			t.Errorf("%s changed with it: %v", k, after[k])
		}
	}

	// On: publicatiecheck needs the monitoring and publicatie.
	if s := c.do("PUT", "/api/v1/plugins/publicatiecheck", map[string]any{"enabled": true}, nil); s != 409 {
		t.Fatalf("on without cascade: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/publicatiecheck", map[string]any{"enabled": true, "cascade": true}, &got); s != 200 || got.Key != "publicatiecheck" || !got.Enabled {
		t.Fatalf("on with cascade: %d %+v", s, got)
	}
	after = state()
	if !after["publicatiecheck"] || !after["clusterforge-monitoring"] || !after["publicatie"] {
		t.Fatalf("publicatiecheck and what it needs are not all on: %v", after)
	}
	if after["cloudflare"] {
		t.Fatal("cloudflare came back on: nothing asked for it")
	}
	if l := logged("plugin.enabled"); !slices.Equal(l, []string{"clusterforge-monitoring", "publicatie", "publicatiecheck"}) {
		t.Fatalf("log of turning on: %v", l)
	}

	if s := c.do("PUT", "/api/v1/plugins/bestaat-niet", map[string]any{"enabled": true, "cascade": true}, nil); s != 404 {
		t.Fatalf("an unknown plugin with cascade: %d", s)
	}
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatal("login viewer")
	}
	if s := v.do("PUT", "/api/v1/plugins/publicatie", map[string]any{"enabled": false, "cascade": true}, nil); s != 403 {
		t.Fatalf("viewer with cascade: %d", s)
	}
}
