package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// appItem gives the item of a shipped template with this key.
func appItem(t *testing.T, template, key string) ItemInput {
	t.Helper()
	for _, st := range shippedTemplates() {
		if st.input.Name != template {
			continue
		}
		for _, it := range st.items {
			if it.Key == key {
				return it
			}
		}
	}
	t.Fatalf("%s has no item %s", template, key)
	return ItemInput{}
}

// fromAnswer gives what an item made from the health answer says for an
// answer: its value, or the error when the steps fail.
func fromAnswer(t *testing.T, template, key, answer string) string {
	t.Helper()
	it := appItem(t, template, key)
	res := (&Service{}).preprocess(uuid.Nil, key, it.Preprocessing, answer, "", time.Now(), func(v string) string { return v })
	if res.err != "" || res.discard {
		t.Errorf("%s on %q: error %q, discarded %v; want a value", key, answer, res.err, res.discard)
	}
	return res.value
}

// appRule evaluates a rule of an application template on the history of
// one node and gives what the problem shows.
func appRule(t *testing.T, template, name string, now time.Time, hist map[string][]Sample) (fired, known bool, shown string) {
	t.Helper()
	e, err := ParseExpression(shippedTrigger(t, template, name).Expression)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	h := func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }
	macros := func(macro, _ string) (string, bool) {
		v := shippedMacro(template, macro)
		return v, v != ""
	}
	started := now.Add(-24 * time.Hour)
	fired, _, known = e.EvalEach(now, started, h, nil, nil, macros)
	return fired, known, e.InfoText(now, started, h, nil, macros, func(key string) string { return appItem(t, template, key).Units })
}

// Every application reads its health answer once, also when the answer is
// an error, and makes an item of each part of it. An answer that is
// missing, is not JSON or lacks the part gives an empty value: that says
// nothing, and is no failed check.
func TestHealthPartItems(t *testing.T) {
	for _, c := range []struct {
		template, body string
		answers        map[string]map[string]string // answer -> key -> value
	}{
		{TemplateMedia, "cf.http.local.body[80,/health/ready,any]", map[string]map[string]string{
			`{"status":"ok","checks":{"database":"ok","data":"ok"}}`: {
				"media.health.status": "ok", "media.health.database": "ok", "media.health.data": "ok",
				"media.health.checks": `{"data":"ok","database":"ok"}`},
			`{"status":"fout","checks":{"database":"geen antwoord","data":"fout 107"}}`: {
				"media.health.status": "fout", "media.health.database": "geen antwoord", "media.health.data": "fout 107",
				"media.health.checks": `{"data":"fout 107","database":"geen antwoord"}`},
			`{"status":"ok"}`: {"media.health.status": "ok", "media.health.database": "", "media.health.data": "", "media.health.checks": ""},
			``:                {"media.health.status": "", "media.health.database": "", "media.health.data": "", "media.health.checks": ""},
			`<html><body>502 Bad Gateway</body></html>`: {"media.health.status": "", "media.health.database": "", "media.health.data": "", "media.health.checks": ""},
		}},
		{TemplateVaultX, "cf.http.local.body[8000,/health/ready,any]", map[string]map[string]string{
			`{"status":"ok","database":"up","migrations":"ok","version":"1.4.2","commit":"0a1b2c3"}`: {
				"vaultx.health.status": "ok", "vaultx.health.database": "up", "vaultx.health.migrations": "ok"},
			`{"status":"degraded","database":"down","migrations":"pending"}`: {
				"vaultx.health.status": "degraded", "vaultx.health.database": "down", "vaultx.health.migrations": "pending"},
			`{"status":"error","database":null}`: {"vaultx.health.status": "error", "vaultx.health.database": "null", "vaultx.health.migrations": ""},
			`Internal Server Error`:              {"vaultx.health.status": "", "vaultx.health.database": "", "vaultx.health.migrations": ""},
		}},
		{TemplateCssthema, "cf.http.local.body[80,/readyz,any]", map[string]map[string]string{
			`{"status":"ok","checks":{"database":"ok","redis":"ok","storage":"ok"}}`: {
				"cssthema.health.status": "ok", "cssthema.health.database": "ok", "cssthema.health.redis": "ok",
				"cssthema.health.checks": `{"database":"ok","redis":"ok","storage":"ok"}`},
			`{"status":"error","checks":{"database":"ok","redis":"connection refused","storage":"ok"}}`: {
				"cssthema.health.status": "error", "cssthema.health.database": "ok", "cssthema.health.redis": "connection refused",
				"cssthema.health.checks": `{"database":"ok","redis":"connection refused","storage":"ok"}`},
			`[]`: {"cssthema.health.status": "", "cssthema.health.database": "", "cssthema.health.redis": "", "cssthema.health.checks": ""},
		}},
		{TemplateHomepage, "cf.http.local.body[80,/api/healthz,any]", map[string]map[string]string{
			`{"ok":true,"herstart":false}`: {"homepage.health.ok": "true", "homepage.health.restart": "false"},
			`{"ok":false,"herstart":true}`: {"homepage.health.ok": "false", "homepage.health.restart": "true"},
			`{"ok":true}`:                  {"homepage.health.ok": "true", "homepage.health.restart": ""},
			``:                             {"homepage.health.ok": "", "homepage.health.restart": ""},
		}},
	} {
		// The answer is read by the agent, whatever its status.
		if it := appItem(t, c.template, c.body); it.Type != "agent" || it.ValueType != "text" {
			t.Errorf("%s: %s is %s/%s, want an agent item with text", c.template, c.body, it.Type, it.ValueType)
		}
		seen := map[string]bool{}
		for answer, want := range c.answers {
			for key, value := range want {
				seen[key] = true
				if it := appItem(t, c.template, key); it.Type != "dependent" || it.MasterKey != c.body || it.ValueType != "char" {
					t.Errorf("%s: %s is %s of %q (%s), want a dependent item of the answer", c.template, key, it.Type, it.MasterKey, it.ValueType)
				}
				if got := fromAnswer(t, c.template, key, answer); got != value {
					t.Errorf("%s: %s on %q = %q, want %q", c.template, key, answer, got, value)
				}
			}
		}
		// Every item the template makes from the answer is in the table.
		for _, st := range shippedTemplates() {
			if st.input.Name != c.template {
				continue
			}
			for _, it := range st.items {
				if it.Type == "dependent" && !seen[it.Key] {
					t.Errorf("%s: %s is not tested", c.template, it.Key)
				}
			}
		}
	}
}

// A part that is wrong for five minutes raises its own problem, which
// shows what the health check says. No answer, an answer without the part
// and a single bad answer do not.
func TestHealthPartRules(t *testing.T) {
	now := time.Now()
	minutes := func(v ...string) []Sample { return series(now.Add(-10*time.Second), time.Minute, v...) }
	rep := func(v string, n int) []string { return slices.Repeat([]string{v}, n) }
	const (
		mediaDB    = "Media bereikt zijn database niet"
		mediaData  = "Media bereikt de gedeelde opslag niet"
		mediaState = "De gezondheidscontrole van Media meldt een fout"
		vaultDB    = "Vault-X bereikt zijn database niet"
		migrations = "De migraties van Vault-X zijn niet in orde"
		redis      = "cssthema bereikt Redis niet"
		restart    = "Homepage vraagt een herstart"
		hpState    = "De gezondheidscontrole van Homepage meldt een fout"
	)
	for _, c := range []struct {
		name, template, rule string
		hist                 map[string][]Sample
		want                 bool
		shown                string
	}{
		{"the database does not answer", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes(rep("geen antwoord", 6)...)}, true, "geen antwoord"},
		{"the database answers", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes(rep("ok", 6)...)}, false, "ok"},
		{"written in capitals", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes(rep("OK", 6)...)}, false, "OK"},
		{"one bad answer", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes("OperationalError", "ok", "ok", "ok", "ok", "ok")}, false, "OperationalError"},
		{"bad for three minutes", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes("geen antwoord", "geen antwoord", "geen antwoord", "ok", "ok", "ok")}, false, "geen antwoord"},
		{"the platform does not answer at all", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes(rep("", 6)...)}, false, ""},
		{"bad, then no answer at all", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes("", "", "geen antwoord", "geen antwoord", "geen antwoord", "geen antwoord")}, false, ""},
		{"only two answers yet", TemplateMedia, mediaDB, map[string][]Sample{"media.health.database": minutes("geen antwoord", "geen antwoord")}, false, "geen antwoord"},
		{"the mount is gone", TemplateMedia, mediaData, map[string][]Sample{"media.health.data": minutes(rep("fout 107", 6)...)}, true, "fout 107"},
		{"the mount is there", TemplateMedia, mediaData, map[string][]Sample{"media.health.data": minutes(rep("ok", 6)...)}, false, "ok"},
		{"a check the template does not know", TemplateMedia, mediaState, map[string][]Sample{
			"media.health.status": minutes(rep("fout", 6)...), "media.health.checks": minutes(`{"data":"ok","database":"ok","wachtrij":"vol"}`)},
			true, `fout; {"data":"ok","database":"ok","wachtrij":"vol"}`},
		{"a healthy platform", TemplateMedia, mediaState, map[string][]Sample{
			"media.health.status": minutes(rep("ok", 6)...), "media.health.checks": minutes(`{"data":"ok","database":"ok"}`)},
			false, `ok; {"data":"ok","database":"ok"}`},
		{"Vault-X: database up", TemplateVaultX, vaultDB, map[string][]Sample{"vaultx.health.database": minutes(rep("up", 6)...)}, false, "up"},
		{"Vault-X: database ok", TemplateVaultX, vaultDB, map[string][]Sample{"vaultx.health.database": minutes(rep("ok", 6)...)}, false, "ok"},
		{"Vault-X: database down", TemplateVaultX, vaultDB, map[string][]Sample{"vaultx.health.database": minutes(rep("down", 6)...)}, true, "down"},
		{"Vault-X: the schema is behind", TemplateVaultX, migrations, map[string][]Sample{"vaultx.health.migrations": minutes(rep("pending", 6)...)}, true, "pending"},
		{"Vault-X: the schema fits", TemplateVaultX, migrations, map[string][]Sample{"vaultx.health.migrations": minutes(rep("ok", 6)...)}, false, "ok"},
		{"cssthema: Redis refuses", TemplateCssthema, redis, map[string][]Sample{"cssthema.health.redis": minutes(rep("connection refused", 6)...)}, true, "connection refused"},
		{"cssthema: Redis answers", TemplateCssthema, redis, map[string][]Sample{"cssthema.health.redis": minutes(rep("ok", 6)...)}, false, "ok"},
		{"Homepage: a new version waits for a quarter of an hour", TemplateHomepage, restart, map[string][]Sample{"homepage.health.restart": minutes(rep("true", 16)...)}, true, "true"},
		{"Homepage: an update is running", TemplateHomepage, restart, map[string][]Sample{"homepage.health.restart": minutes(append(rep("true", 5), rep("false", 11)...)...)}, false, "true"},
		{"Homepage: nothing waits", TemplateHomepage, restart, map[string][]Sample{"homepage.health.restart": minutes(rep("false", 16)...)}, false, "false"},
		{"Homepage: an older version without the field", TemplateHomepage, restart, map[string][]Sample{"homepage.health.restart": minutes(rep("", 16)...)}, false, ""},
		{"Homepage: says it is not healthy", TemplateHomepage, hpState, map[string][]Sample{"homepage.health.ok": minutes(rep("false", 6)...)}, true, "false"},
		{"Homepage: says it is healthy", TemplateHomepage, hpState, map[string][]Sample{"homepage.health.ok": minutes(rep("true", 6)...)}, false, "true"},
	} {
		fired, known, shown := appRule(t, c.template, c.rule, now, c.hist)
		if !known || fired != c.want {
			t.Errorf("%s: fired %v (known %v), want %v", c.name, fired, known, c.want)
		}
		if shown != c.shown {
			t.Errorf("%s: the problem shows %q, want %q", c.name, shown, c.shown)
		}
	}
	// An item that never had a value says nothing either.
	if fired, known, _ := appRule(t, TemplateMedia, mediaDB, now, nil); fired || known {
		t.Errorf("no value yet: fired %v, known %v", fired, known)
	}
}

// One cause gives one alert on a node: the rule on the answer waits behind
// the rules that name a part of it, and the rule on what the answer says
// as a whole only speaks when no part explains it.
func TestHealthRuleOrder(t *testing.T) {
	for _, c := range []struct {
		template, app string
		causes        []string
		state         string
		others        []string // rules on a part that explain nothing about the answer
	}{
		{TemplateMedia, "Media", []string{"Media bereikt zijn database niet", "Media bereikt de gedeelde opslag niet"}, "De gezondheidscontrole van Media meldt een fout", nil},
		{TemplateVaultX, "Vault-X", []string{"Vault-X bereikt zijn database niet", "De migraties van Vault-X zijn niet in orde"}, "De gezondheidscontrole van Vault-X meldt een fout", nil},
		{TemplateCssthema, "cssthema", []string{"cssthema bereikt zijn database niet", "cssthema bereikt Redis niet"}, "De gezondheidscontrole van cssthema meldt een fout", nil},
		{TemplateHomepage, "Homepage", nil, "De gezondheidscontrole van Homepage meldt een fout", []string{"Homepage vraagt een herstart"}},
	} {
		unhealthy := shippedTrigger(t, c.template, c.app+" antwoordt niet gezond op deze node")
		want := append([]string{c.app + " draait niet op de node met de VIP"}, c.causes...)
		want = append(want, c.state)
		if got := slices.Sorted(slices.Values(unhealthy.DependsOn)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s: the rule on the answer waits for %q, want %q", c.template, unhealthy.DependsOn, want)
		}
		state := shippedTrigger(t, c.template, c.state)
		if !slices.Equal(slices.Sorted(slices.Values(state.DependsOn)), slices.Sorted(slices.Values(c.causes))) {
			t.Errorf("%s: the rule on the state waits for %q, want %q", c.template, state.DependsOn, c.causes)
		}
		for _, name := range append(slices.Clone(c.causes), c.others...) {
			if tr := shippedTrigger(t, c.template, name); len(tr.DependsOn) != 0 {
				t.Errorf("%s: %q waits for %q", c.template, name, tr.DependsOn)
			}
		}
		for _, name := range c.others {
			if slices.Contains(unhealthy.DependsOn, name) {
				t.Errorf("%s: the rule on the answer waits for %q, which does not explain it", c.template, name)
			}
		}
	}
}

// The cluster problem for an application that cannot be reached through
// its VIP: no node gets an answer there while a node is healthy on its own
// address. It stays open until a node gets an answer again.
func TestHealthThroughVIP(t *testing.T) {
	now := time.Now()
	// Every node asks once a minute; at marks the newest value.
	at := func(newest time.Duration, v ...string) []Sample { return series(now.Add(-newest), time.Minute, v...) }
	minutes := func(v ...string) []Sample { return at(10*time.Second, v...) }
	const (
		vip   = "cf.http.vip[{CLUSTER.VIP},80,/health/ready]"
		local = "cf.http.local[80,/health/ready]"
		rule  = "Media is via de VIP niet bereikbaar"
	)
	if it := appItem(t, TemplateMedia, vip); it.Type != "agent" || it.ValueType != "unsigned" {
		t.Errorf("%s is %s/%s", vip, it.Type, it.ValueType)
	}
	tr := shippedTrigger(t, TemplateMedia, rule)
	if tr.Scope != "cluster" || tr.Severity == nil || *tr.Severity != 5 || tr.RecoveryExpression == "" {
		t.Fatalf("%s: %+v", rule, tr)
	}
	recovery := tr
	recovery.Expression = tr.RecoveryExpression
	ok, sick, silent := minutes("200", "200", "200", "200", "200"), minutes("503", "503", "503", "503", "503"), minutes("0", "0", "0", "0", "0")
	for _, c := range []struct {
		name          string
		each          map[string][][]Sample
		opens, closes bool
	}{
		{"every node gets an answer", map[string][][]Sample{vip: {ok, ok, ok}, local: {ok, ok, ok}}, false, true},
		{"the VIP is on no node", map[string][][]Sample{vip: {silent, silent, silent}, local: {ok, ok, ok}}, true, false},
		{"the node with the VIP is not healthy and keeps it", map[string][][]Sample{vip: {sick, sick, sick}, local: {sick, ok, ok}}, true, false},
		{"the gateway in front of the application fails", map[string][][]Sample{vip: {minutes("502", "502", "502", "502"), minutes("502", "502", "502", "502")}, local: {ok, ok}}, true, false},
		{"only the node with the VIP may ask", map[string][][]Sample{vip: {ok, silent, silent}, local: {ok, ok, ok}}, false, true},
		{"the web server redirects", map[string][][]Sample{vip: {minutes("301", "301", "301", "301"), silent}, local: {ok, ok}}, false, true},
		{"the web server refuses the node", map[string][][]Sample{vip: {minutes("403", "403", "403", "403"), silent}, local: {ok, ok}}, false, true},
		{"one answer in the last three minutes", map[string][][]Sample{vip: {minutes("0", "0", "200", "200"), silent}, local: {ok, ok}}, false, true},
		{"silent for two minutes", map[string][][]Sample{vip: {minutes("0", "0", "200", "200"), minutes("0", "0", "200", "200")}, local: {ok, ok}}, false, true},
		{"silent for three minutes", map[string][][]Sample{vip: {minutes("0", "0", "0", "200"), minutes("0", "0", "0", "200")}, local: {ok, ok}}, true, false},
		// The rule about no healthy node at all says this one.
		{"no node is healthy", map[string][][]Sample{vip: {sick, sick, sick}, local: {sick, sick, sick}}, false, false},
		{"the platform runs nowhere", map[string][][]Sample{vip: {silent, silent, silent}, local: {silent, silent, silent}}, false, false},
		// Everything failed at once, and the node asks the VIP earlier in
		// the minute than its own address: the last good answer of the
		// VIP is over three minutes old while the last healthy one of the
		// node is not. That is still no node that is healthy now.
		{"everything fails at once", map[string][][]Sample{
			vip:   {at(50*time.Second, "503", "503", "503", "200", "200"), at(50*time.Second, "503", "503", "503", "200", "200")},
			local: {at(20*time.Second, "503", "503", "503", "200", "200"), at(20*time.Second, "503", "503", "503", "200", "200")}}, false, false},
		{"the first value of each node", map[string][][]Sample{vip: {minutes("0"), minutes("0"), minutes("0")}, local: {ok, ok, ok}}, false, false},
		{"the second value", map[string][][]Sample{vip: {minutes("0", "0"), minutes("0")}, local: {ok, ok, ok}}, true, false},
		// Nobody asks any more: an open problem closes, nothing opens.
		{"the agents are silent", map[string][][]Sample{vip: {at(10*time.Minute, "0", "0", "0"), at(10*time.Minute, "0", "0", "0")}, local: {ok, ok}}, false, true},
		// Nothing is known about the VIP at all: nothing opens, and what
		// is open stays as it is.
		{"a cluster without a main VIP", map[string][][]Sample{local: {ok, ok, ok}}, false, false},
		{"a cluster without values", map[string][][]Sample{}, false, false},
	} {
		if got, known := evalTrigger(t, TemplateMedia, tr, now, nil, c.each); !known || got != c.opens {
			t.Errorf("%s: opens %v (known %v), want %v", c.name, got, known, c.opens)
		}
		// As the engine reads it: a problem closes when the recovery
		// expression is known and true.
		if got, known := evalTrigger(t, TemplateMedia, recovery, now, nil, c.each); (known && got) != c.closes {
			t.Errorf("%s: closes %v (known %v), want %v", c.name, got, known, c.closes)
		}
	}
	// Right after a start of the server the history holds a minute of
	// values, whatever happened before. That opens nothing and closes
	// nothing: not when the VIP is silent, and not when nobody asked yet.
	for name, each := range map[string]map[string][][]Sample{
		"the VIP is silent": {vip: {minutes("0"), minutes("0"), minutes("0")}, local: {minutes("200"), minutes("200"), minutes("200")}},
		"nobody asked yet":  {},
	} {
		for what, in := range map[string]string{"opens": tr.Expression, "closes": tr.RecoveryExpression} {
			e, err := ParseExpression(in)
			if err != nil {
				t.Fatal(err)
			}
			hist := func(string) ([]Sample, bool) { return nil, false }
			got, _, known := e.EvalEach(now, now.Add(-time.Minute), hist, func(ref string) [][]Sample { return each[ref] }, nil, nil)
			if known && got {
				t.Errorf("a minute after a start, %s: it %s", name, what)
			}
		}
	}
	// Every application has the rule, on its own health path.
	for template, key := range map[string]string{
		TemplateHomepage: "cf.http.vip[{CLUSTER.VIP},80,/api/healthz]", TemplateVaultX: "cf.http.vip[{CLUSTER.VIP},80,/health/ready]",
		TemplateCssthema: "cf.http.vip[{CLUSTER.VIP},80,/readyz]", TemplateMedia: vip,
	} {
		appItem(t, template, key)
		found := false
		for _, st := range shippedTemplates() {
			if st.input.Name != template {
				continue
			}
			for _, tr := range st.triggers {
				if strings.HasSuffix(tr.Name, " is via de VIP niet bereikbaar") && strings.Contains(tr.Expression, key) && strings.Contains(tr.RecoveryExpression, key) {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s has no rule on %s", template, key)
		}
	}
}

// {CLUSTER.VIP} in a key is the main VIP of the cluster of the host, and
// stays as it is where there is none.
func TestClusterVIPMacro(t *testing.T) {
	cfg := &engConfig{templates: map[uuid.UUID]*engTemplate{}}
	const key = "cf.http.vip[{CLUSTER.VIP},80,/health/ready]"
	in := &engHost{name: "app-01", address: "192.0.2.21", vip: "192.0.2.10"}
	if got := cfg.expandKey(in, key); got != "cf.http.vip[192.0.2.10,80,/health/ready]" || needsClusterVIP(got) {
		t.Errorf("in a cluster: %s", got)
	}
	// Through a macro of the host too, next to the macros of the host itself.
	in.macros = []Macro{{Macro: "{$APP.URL}", Value: "http://{CLUSTER.VIP}:8080/on/{HOST.CONN}"}}
	if got := cfg.expandKey(in, "http.status[{$APP.URL}]"); got != "http.status[http://192.0.2.10:8080/on/192.0.2.21]" {
		t.Errorf("through a macro: %s", got)
	}
	out := &engHost{name: "nas", address: "192.0.2.30"}
	if got := cfg.expandKey(out, key); got != key || !needsClusterVIP(got) {
		t.Errorf("outside a cluster: %s", got)
	}
	if needsClusterVIP("cf.http.local[80,/health/ready]") {
		t.Error("a key without the macro needs no VIP")
	}
	for _, c := range []struct {
		param string
		addrs []string
		want  string
	}{
		{"192.0.2.10", []string{"192.0.2.10", "192.0.2.11"}, "192.0.2.10"},
		{"192.0.2.10/24", nil, "192.0.2.10"},
		{"", []string{"192.0.2.11"}, "192.0.2.11"},
		{"", []string{"192.0.2.10", "192.0.2.11"}, ""},
		{"", nil, ""},
		{"geen adres", []string{"192.0.2.11"}, "192.0.2.11"},
	} {
		if got := mainVIP(c.param, c.addrs); got != c.want {
			t.Errorf("mainVIP(%q, %v) = %q, want %q", c.param, c.addrs, got, c.want)
		}
	}
}

// TestShippedAppHealthProblems runs the template of an application through
// the engine on a cluster of three nodes, with an agent that answers the
// health items: the answer is read once and its parts become values, the
// VIP of the cluster is filled in the key, one cause gives one alert, and
// the problem about the VIP stays open until the VIP answers again.
func TestShippedAppHealthProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	// Every node of the cluster below runs the platform, so that each has
	// an answer for the rules per node to judge. A real cluster runs it on
	// the node with the VIP only, and the rule that says so would cover
	// the problems of the nodes here; TestShippedAppOnTwoNodes has it.
	exec(`UPDATE mon_triggers SET enabled = false WHERE name = 'Media draait op meer dan één node'`)
	// The cluster under test has two VIPs and says which one is its own; the
	// other cluster has two VIPs and does not.
	var cluster, other uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status, spec)
		VALUES ('media', 'Media', 'generic', 'prod', 'healthy', '{"params":{"vip":"192.0.2.10/24"}}') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status)
		VALUES ('lab', 'Lab', 'generic', 'test', 'healthy') RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	nodeName := map[uuid.UUID]string{}
	facts := func(name, address string, vip bool) []byte {
		f := protocol.Facts{Hostname: name, Virtualization: "lxc",
			Services:   []protocol.Service{{Name: "cf-platform.service", Active: "active"}},
			Keepalived: &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.10"}},
			Interfaces: []protocol.Interface{{Name: "eth0", Addresses: []string{address + "/24"}}}}
		if vip {
			f.Interfaces[0].Addresses = append(f.Interfaces[0].Addresses, "192.0.2.10/32")
		}
		raw, _ := json.Marshal(f)
		return raw
	}
	for i, name := range []string{"media-1", "media-2", "media-3", "lab-1"} {
		cl := cluster
		if name == "lab-1" {
			cl = other
		}
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ($1, $2, 'media') RETURNING id`, name, cl).Scan(&id); err != nil {
			t.Fatal(err)
		}
		nodeName[id] = name
		exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id)
		exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, facts(name, fmt.Sprintf("192.0.2.%d", 21+i), name == "media-1"))
		if name == "media-1" {
			exec(`INSERT INTO vips (cluster_id, address, owner_node_id) VALUES ($1, '192.0.2.10', $2), ($1, '192.0.2.11', $2)`, cluster, id)
		}
		if name == "lab-1" {
			exec(`INSERT INTO vips (cluster_id, address, owner_node_id) VALUES ($1, '192.0.2.50', $2), ($1, '192.0.2.51', $2)`, other, id)
		}
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range templates {
		if tpl.Name != TemplateMedia {
			continue
		}
		for _, cl := range []uuid.UUID{cluster, other} {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{ClusterID: &cl}); err != nil {
				t.Fatal(err)
			}
		}
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostID := map[string]uuid.UUID{}
	for _, h := range hosts {
		hostID[h.Name] = h.ID
	}

	// What each node answers: on its own address (the status and the
	// answer itself) and through the VIP.
	const (
		good     = `{"status":"ok","checks":{"database":"ok","data":"ok"}}`
		noDB     = `{"status":"fout","checks":{"database":"geen antwoord","data":"ok"}}`
		newCheck = `{"status":"fout","checks":{"database":"ok","data":"ok","wachtrij":"vol"}}`
	)
	type answer struct{ local, body, vip string }
	var mu sync.Mutex
	answers := map[string]answer{}
	asked := map[string]bool{}
	agent := func(_ context.Context, node uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		a := answers[nodeName[node]]
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			if strings.HasPrefix(q.Key, "cf.http.") {
				asked[nodeName[node]+" "+q.Key] = true
			}
			switch q.Key {
			case "cf.http.local[80,/health/ready]":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: a.local})
			case "cf.http.local.body[80,/health/ready,any]":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: a.body})
			case "cf.http.vip[192.0.2.10,80,/health/ready]":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: a.vip})
			default:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "item wordt niet ondersteund"})
			}
		}
		return res, nil
	}
	s.SetAgentItems(agent)
	set := func(node string, a answer) {
		mu.Lock()
		answers[node] = a
		mu.Unlock()
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			// The rest of the node templates has nothing to read here.
			if !strings.Contains(p.Name, "Media") && !strings.Contains(p.Name, "gezondheidscontrole") {
				continue
			}
			where := p.HostName
			if p.HostID == nil {
				where = p.ClusterName
			}
			if where == "lab-1" || where == "Lab" {
				continue
			}
			out[p.Name+"@"+where] = p
		}
		return out
	}
	names := func(m map[string]Problem) []string {
		out := []string{}
		for n, p := range m {
			if p.Suppressed != "" {
				n += " (" + p.Suppressed + ")"
			}
			out = append(out, n)
		}
		slices.Sort(out)
		return out
	}
	value := func(host, key string) ItemValue {
		t.Helper()
		vals, err := s.LatestValues(ctx, hostID[host])
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if v.Key == key {
				return v
			}
		}
		t.Fatalf("%s has no value for %s", host, key)
		return ItemValue{}
	}
	const (
		viaVIP    = "cf.http.vip[{CLUSTER.VIP},80,/health/ready]"
		noDBRule  = "Media bereikt zijn database niet"
		sick      = "Media antwoordt niet gezond op deze node"
		state     = "De gezondheidscontrole van Media meldt een fout"
		nowhere   = "Media antwoordt op geen enkele node gezond"
		unreached = "Media is via de VIP niet bereikbaar"
	)

	// A healthy cluster: nothing, the parts have their values, and every
	// node asked the VIP of its cluster.
	for _, n := range []string{"media-1", "media-2", "media-3", "lab-1"} {
		set(n, answer{"200", good, "200"})
	}
	if got := step(6); len(got) != 0 {
		t.Fatalf("healthy cluster: %q", names(got))
	}
	for _, n := range []string{"media-1", "media-2", "media-3"} {
		if !asked[n+" cf.http.vip[192.0.2.10,80,/health/ready]"] {
			t.Errorf("%s was not asked for the VIP of its cluster: %v", n, asked)
		}
		if v := value(n, viaVIP); v.Value != "200" || v.Error != "" {
			t.Errorf("%s through the VIP: %+v", n, v)
		}
		for key, want := range map[string]string{"media.health.status": "ok", "media.health.database": "ok", "media.health.data": "ok",
			"media.health.checks": `{"data":"ok","database":"ok"}`} {
			if v := value(n, key); v.Value != want || v.Error != "" {
				t.Errorf("%s %s = %+v, want %q", n, key, v, want)
			}
		}
	}
	// The other cluster has no VIP of its own: the item does not apply, and
	// its agent is not asked for an address nobody chose.
	if v := value("lab-1", viaVIP); v.NotApplicable != noClusterVIP || v.Error != "" {
		t.Errorf("a cluster without a main VIP: %+v", v)
	}
	for k := range asked {
		if strings.HasPrefix(k, "lab-1 cf.http.vip") {
			t.Errorf("asked %s", k)
		}
	}

	// One node loses the database: one alert, that says so. The rules on
	// the answer wait behind it.
	set("media-2", answer{"503", noDB, "200"})
	got := step(7)
	if p := got[noDBRule+"@media-2"]; p.Name == "" || p.Suppressed != "" || p.LastValue != "geen antwoord" || p.Severity != 3 {
		t.Fatalf("one node without the database: %q, the problem: %+v", names(got), p)
	}
	for _, rule := range []string{sick, state} {
		if p := got[rule+"@media-2"]; p.Name == "" || !strings.HasPrefix(p.Suppressed, suppressDepends) {
			t.Errorf("%s should wait behind the database: %q", rule, names(got))
		}
	}
	if len(got) != 3 {
		t.Errorf("one node without the database: %q", names(got))
	}
	// A check no rule knows: the rule on the answer as a whole says which.
	set("media-2", answer{"503", newCheck, "200"})
	got = step(7)
	p := got[state+"@media-2"]
	if p.Name == "" || p.Suppressed != "" || p.LastValue != `fout; {"data":"ok","database":"ok","wachtrij":"vol"}` {
		t.Fatalf("an unknown check: %q, the problem: %+v", names(got), p)
	}
	// The rule on the answer waits behind that one now, and says so.
	if q := got[sick+"@media-2"]; q.Suppressed != suppressDepends+state || len(got) != 2 {
		t.Errorf("an unknown check: %q", names(got))
	}
	set("media-2", answer{"200", good, "200"})
	if got = step(7); len(got) != 0 {
		t.Fatalf("recovered: %q", names(got))
	}

	// The node with the VIP is not healthy and keeps the VIP: nobody gets
	// an answer through it, while the other nodes are healthy.
	set("media-1", answer{"503", noDB, "503"})
	set("media-2", answer{"200", good, "503"})
	set("media-3", answer{"200", good, "503"})
	got = step(4)
	if p := got[unreached+"@Media"]; p.Name == "" || p.Suppressed != "" || p.Severity != 5 || p.ClusterID == nil {
		t.Fatalf("the VIP does not answer: %q, the problem: %+v", names(got), p)
	}
	// The problems of that node come later and are covered by it.
	got = step(3)
	if p := got[noDBRule+"@media-1"]; p.Name == "" || !strings.HasPrefix(p.Suppressed, suppressCluster) {
		t.Errorf("the node with the VIP: %q", names(got))
	}
	// The server restarts while the problem is open. It starts without a
	// history: nobody asked the VIP as far as it knows, and that is no
	// reason to call the VIP reachable again.
	s = NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetAgentItems(agent)
	s.eng.started = now
	for minute := 1; minute <= 6; minute++ {
		if got = step(1); got[unreached+"@Media"].Name == "" {
			t.Fatalf("minute %d after a restart: the problem about the VIP closed: %q", minute, names(got))
		}
	}
	// Then the other nodes fail too. The VIP still does not answer: the
	// problem stays, and the one for no healthy node at all joins it.
	set("media-2", answer{"503", noDB, "503"})
	set("media-3", answer{"503", noDB, "503"})
	got = step(4)
	if p := got[unreached+"@Media"]; p.Name == "" {
		t.Fatalf("the last healthy node failed: the problem about the VIP closed: %q", names(got))
	}
	got = step(3)
	if got[unreached+"@Media"].Name == "" || got[nowhere+"@Media"].Name == "" {
		t.Fatalf("nothing healthy: %q", names(got))
	}
	// Everything answers again: all closed.
	for _, n := range []string{"media-1", "media-2", "media-3"} {
		set(n, answer{"200", good, "200"})
	}
	if got = step(7); len(got) != 0 {
		t.Fatalf("all healthy again: %q", names(got))
	}

	// Everything fails at once: the problem for no healthy node, and not
	// the one about the VIP.
	for _, n := range []string{"media-1", "media-2", "media-3"} {
		set(n, answer{"503", noDB, "503"})
	}
	got = step(8)
	if got[nowhere+"@Media"].Name == "" || got[unreached+"@Media"].Name != "" {
		t.Fatalf("everything failed at once: %q", names(got))
	}
}
