package httpapi

import (
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestNotifyNoiseMute (Jonas 1/12, punt 3): iedereen leest de ruis, alleen
// een beheerder dempt; dienst plat en overzichten zijn niet te dempen.
func TestNotifyNoiseMute(t *testing.T) {
	e, c := adminClient(t)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	var n struct {
		Days     int            `json:"days"`
		Outcomes map[string]int `json:"outcomes"`
		Muted    []struct {
			Event   string `json:"event"`
			Mutable bool   `json:"mutable"`
		} `json:"muted"`
	}
	if s := viewer.do("GET", "/api/v1/notify/noise", nil, &n); s != http.StatusOK || n.Days != 7 || len(n.Outcomes) != 6 || len(n.Muted) != 0 {
		t.Fatalf("ruis: %d %+v", s, n)
	}
	// Backlog 222: periode 1, 7 of 30 dagen.
	if s := viewer.do("GET", "/api/v1/notify/noise?days=30", nil, &n); s != http.StatusOK || n.Days != 30 {
		t.Fatalf("ruis 30 dagen: %d %+v", s, n)
	}
	if s := viewer.do("GET", "/api/v1/notify/noise?days=3", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("ruis 3 dagen: %d", s)
	}
	if s := viewer.do("POST", "/api/v1/notify/mute", map[string]any{"event": "job.failed", "mute": true}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker dempt: %d", s)
	}
	for _, ev := range []string{"service.down", "daily", ""} {
		if s := c.do("POST", "/api/v1/notify/mute", map[string]any{"event": ev, "mute": true}, nil); s != http.StatusBadRequest {
			t.Fatalf("%q dempen: %d", ev, s)
		}
	}
	if s := c.do("POST", "/api/v1/notify/mute", map[string]any{"event": "job.failed", "mute": true}, nil); s != http.StatusNoContent {
		t.Fatalf("dempen: %d", s)
	}
	var rules struct {
		Rules struct {
			Muted []string `json:"muted"`
		} `json:"rules"`
	}
	if c.do("GET", "/api/v1/notify", nil, &rules); len(rules.Rules.Muted) != 1 || rules.Rules.Muted[0] != "job.failed" {
		t.Fatalf("regels: %+v", rules)
	}
	if c.do("GET", "/api/v1/notify/noise", nil, &n); len(n.Muted) != 1 || n.Muted[0].Event != "job.failed" || !n.Muted[0].Mutable {
		t.Fatalf("gedempt: %+v", n)
	}
	// Bewaren zonder muted houdt de gedempte soorten.
	in := map[string]any{"channels": []map[string]any{}, "rules": map[string]any{"incidents": "high", "bundle": "off"}}
	if s := c.do("PUT", "/api/v1/notify", in, nil); s != http.StatusOK {
		t.Fatalf("bewaren: %d", s)
	}
	if c.do("GET", "/api/v1/notify", nil, &rules); len(rules.Rules.Muted) != 1 {
		t.Fatalf("na bewaren: %+v", rules)
	}
	if s := c.do("POST", "/api/v1/notify/mute", map[string]any{"event": "job.failed", "mute": false}, nil); s != http.StatusNoContent {
		t.Fatalf("weer melden: %d", s)
	}
	if c.do("GET", "/api/v1/notify/noise", nil, &n); len(n.Muted) != 0 {
		t.Fatalf("nog gedempt: %+v", n)
	}
}
