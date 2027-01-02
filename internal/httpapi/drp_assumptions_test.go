package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type drpAssumptionsView struct {
	Assumptions []struct {
		Key            string `json:"key"`
		Label          string `json:"label"`
		Minutes        int    `json:"minutes"`
		DefaultMinutes int    `json:"default_minutes"`
		Changed        bool   `json:"changed"`
	} `json:"assumptions"`
	MaxMinutes int `json:"max_minutes"`
}

// lines says every assumption in one word: its minutes, and a star for one
// an administrator chose.
func (v drpAssumptionsView) lines() string {
	var out []string
	for _, a := range v.Assumptions {
		l := fmt.Sprintf("%s=%d", a.Key, a.Minutes)
		if a.Changed {
			l += "*"
		}
		out = append(out, l)
	}
	return strings.Join(out, " ")
}

// TestDisasterRecoveryAssumptionsAPI: how long work takes that nobody can
// time is the plan's guess until an administrator says otherwise. It is off
// with the plugin, everyone who is signed in reads it, only an administrator
// changes it, and every scenario counts with it.
func TestDisasterRecoveryAssumptionsAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	const proposal = "ha=5 move=10 repair=240 stop=5 network=60 bridge=30 boot=15 isolate=15 hardware=4320 install=120 offsite=30 self=60"
	week := map[string]any{"minutes": 10080}

	var web cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web-prod", "name": "web-prod", "type": "nginx", "environment": "prod"}, &web)
	var web01 node
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID}, &web01); s != http.StatusCreated {
		t.Fatalf("a node: %d", s)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET lifecycle = 'active' WHERE id = $1`, web01.ID); err != nil {
		t.Fatal(err)
	}

	// Off by default: the API is not there.
	for what, call := range map[string]func(out any) int{
		"read":   func(out any) int { return c.do("GET", "/api/v1/drp/assumptions", nil, out) },
		"change": func(out any) int { return c.do("PUT", "/api/v1/drp/assumptions/hardware", week, out) },
		"reset":  func(out any) int { return c.do("DELETE", "/api/v1/drp/assumptions/hardware", nil, out) },
	} {
		var off aiErr
		if s := call(&off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// What the plan proposes, with a text per kind of work in the language
	// of the reader.
	var v drpAssumptionsView
	if s := c.do("GET", "/api/v1/drp/assumptions?lang=en", nil, &v); s != http.StatusOK || v.MaxMinutes != drp.MaxAssumedMinutes {
		t.Fatalf("assumptions: %d %+v", s, v)
	}
	if got := v.lines(); got != proposal {
		t.Fatalf("assumptions:\n got %s\nwant %s", got, proposal)
	}
	if a := v.Assumptions[8]; a.Key != "hardware" || a.Label != "Get new hardware" || a.DefaultMinutes != 4320 {
		t.Fatalf("the hardware in English: %+v", a)
	}
	if s := c.do("GET", "/api/v1/drp/assumptions?lang=nl", nil, &v); s != http.StatusOK || v.Assumptions[8].Label != "Voor nieuwe hardware zorgen" {
		t.Fatalf("the hardware in Dutch: %d %+v", s, v.Assumptions[8])
	}
	// A fire as the plan proposes it.
	site := drpScenario(t, c, drp.ScenarioSite, "", "en")
	if st := site.Recovery.Steps[0]; st.Minutes != 4320 || st.Basis != "assumed" || site.Recovery.Minutes != 4440 {
		t.Fatalf("a fire as proposed: %+v, %d minutes", st, site.Recovery.Minutes)
	}
	if got := strings.Join(site.Recovery.Assumptions, " "); got != "hardware install" {
		t.Fatalf("a fire leans on %q", got)
	}

	// What cannot be changed says why.
	for what, c2 := range map[string]struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		"a key that is not there":     {"PUT", "/api/v1/drp/assumptions/coffee", week, http.StatusNotFound, "not_found"},
		"a reset of such a key":       {"DELETE", "/api/v1/drp/assumptions/coffee", nil, http.StatusNotFound, "not_found"},
		"no minutes":                  {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{}, http.StatusBadRequest, "invalid"},
		"no time at all":              {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": 0}, http.StatusBadRequest, "invalid"},
		"less than nothing":           {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": -5}, http.StatusBadRequest, "invalid"},
		"more than a year":            {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": drp.MaxAssumedMinutes + 1}, http.StatusBadRequest, "invalid"},
		"a word for a number":         {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": "a week"}, http.StatusBadRequest, "bad_request"},
		"half a minute":               {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": 1.5}, http.StatusBadRequest, "bad_request"},
		"no body":                     {"PUT", "/api/v1/drp/assumptions/hardware", nil, http.StatusBadRequest, "bad_request"},
		"a field that does not exist": {"PUT", "/api/v1/drp/assumptions/hardware", map[string]any{"minutes": 60, "hours": 1}, http.StatusBadRequest, "bad_request"},
	} {
		var er apiErr
		if s := c.do(c2.method, c2.path, c2.body, &er); s != c2.status || er.Code != c2.code || er.Message == "" {
			t.Errorf("%s: %d %+v", what, s, er)
		}
	}
	var er apiErr
	if s := c.do("PUT", "/api/v1/drp/assumptions/coffee?lang=en", week, &er); s != http.StatusNotFound || er.Message != "this assumption does not exist" {
		t.Errorf("an unknown key in English: %d %+v", s, er)
	}
	if s := c.do("PUT", "/api/v1/drp/assumptions/hardware?lang=en", map[string]any{"minutes": 0}, &er); s != http.StatusBadRequest ||
		er.Message != "an assumption is at least 1 minute and at most 365 days" {
		t.Errorf("no time at all in English: %d %+v", s, er)
	}
	if s := c.do("PUT", "/api/v1/drp/assumptions/hardware?lang=en", map[string]any{}, &er); s != http.StatusBadRequest || er.Message != "give the duration in minutes" {
		t.Errorf("no minutes in English: %d %+v", s, er)
	}

	// Without a session there is nothing; a viewer reads and does not change.
	if s := e.client().do("GET", "/api/v1/drp/assumptions", nil, nil); s != http.StatusUnauthorized {
		t.Errorf("without a session: %d", s)
	}
	if s := e.client().do("PUT", "/api/v1/drp/assumptions/hardware", week, nil); s != http.StatusUnauthorized && s != http.StatusForbidden {
		t.Errorf("changing without a session: %d", s)
	}
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpAssumptionsView
	if s := piet.do("GET", "/api/v1/drp/assumptions", nil, &seen); s != http.StatusOK || seen.lines() != proposal {
		t.Fatalf("viewer reads: %d %s", s, seen.lines())
	}
	if s := piet.do("PUT", "/api/v1/drp/assumptions/hardware", week, nil); s != http.StatusForbidden {
		t.Fatalf("viewer changes: %d", s)
	}
	if s := piet.do("DELETE", "/api/v1/drp/assumptions/hardware", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer resets: %d", s)
	}
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_assumptions), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("reading and refusals wrote %d rows and %d events: %v", rows, logged, err)
	}

	// New hardware takes a week here: the answer is the list as it is now,
	// and the fire takes that much longer for a viewer too.
	if s := c.do("PUT", "/api/v1/drp/assumptions/hardware", week, &v); s != http.StatusOK {
		t.Fatalf("a week for the hardware: %d", s)
	}
	if got, want := v.lines(), strings.Replace(proposal, "hardware=4320", "hardware=10080*", 1); got != want {
		t.Fatalf("a week for the hardware:\n got %s\nwant %s", got, want)
	}
	if a := v.Assumptions[8]; a.DefaultMinutes != 4320 || !a.Changed {
		t.Fatalf("a week for the hardware: %+v", a)
	}
	site = drpScenario(t, piet, drp.ScenarioSite, "", "en")
	if st := site.Recovery.Steps[0]; st.Minutes != 10080 || st.Basis != "assumed" || site.Recovery.Minutes != 10200 {
		t.Fatalf("a fire with a week for the hardware: %+v, %d minutes", st, site.Recovery.Minutes)
	}
	// The event log says who changed what, in the language of the reader.
	var logged1 []string
	for _, it := range c.audit("category=backups&lang=en").Items {
		if it.Action == "drp.assumption_updated" {
			logged1 = append(logged1, it.Actor.Name+": "+it.Summary)
		}
	}
	if len(logged1) != 1 || logged1[0] != "admin: Disaster recovery plan: the assumption for 'Get new hardware' is now 7 days (was 3 days)" {
		t.Fatalf("the event log: %q", logged1)
	}

	// Back to what the plan proposes, and a second time changes nothing.
	for i := 0; i < 2; i++ {
		if s := c.do("DELETE", "/api/v1/drp/assumptions/hardware", nil, &v); s != http.StatusOK || v.lines() != proposal {
			t.Fatalf("back to the proposal (%d): %d %s", i, s, v.lines())
		}
	}
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_assumptions), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 2 {
		t.Fatalf("after the reset: %d rows and %d events: %v", rows, logged, err)
	}
	if site = drpScenario(t, c, drp.ScenarioSite, "", "en"); site.Recovery.Minutes != 4440 {
		t.Fatalf("a fire after the reset: %d minutes", site.Recovery.Minutes)
	}
}
