package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// "Deze week" (fase 50): updates, back-ups, drift en alarmen in vier
// blokken; wat ouder is dan een week valt weg, tenzij het nog openstaat.
func TestWeek(t *testing.T) {
	e := newTestEnv(t)
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleViewer)
	c := e.client()
	c.login("morgan", "een-lang-wachtwoord", "")
	ctx := context.Background()

	exec := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'down')`)
	exec(`INSERT INTO nodes (hostname, cluster_id) SELECT h, (SELECT id FROM clusters WHERE slug = 'web') FROM (VALUES ('web1'), ('web2')) AS v(h)`)
	exec(`INSERT INTO drift_checks (node_id, status, source, findings, checked_at, drift_since)
		SELECT id, 'drift', 'template', '[{"key":"a"},{"key":"b"}]', now(), now() - interval '10 days' FROM nodes WHERE hostname = 'web1'`)
	exec(`INSERT INTO jobs (kind, title, status, finished_at, error) VALUES
		('updates.run', 'Updates Web', 'failed', now() - interval '1 day', 'apt brak af'),
		('updates.run', 'Updates DB', 'succeeded', now() - interval '2 days', ''),
		('updates.run', 'Updates oud', 'failed', now() - interval '9 days', ''),
		('cluster.apply', 'Drift herstellen', 'failed', now() - interval '3 days', '')`)
	exec(`INSERT INTO incidents (title, severity, status, started_at, detected_at, resolved_at, caused_by_test) VALUES
		('Web plat', 'critical', 'open', now() - interval '20 days', now(), NULL, false),
		('DB kort weg', 'high', 'resolved', now() - interval '2 days', now(), now() - interval '1 day', false),
		('Failovertest', 'high', 'resolved', now() - interval '2 days', now(), now() - interval '1 day', true)`)

	type line struct {
		Tone   string `json:"tone"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Href   string `json:"href"`
	}
	var rep struct {
		Sections []struct {
			Key   string `json:"key"`
			Open  int    `json:"open"`
			Items []line `json:"items"`
		} `json:"sections"`
	}
	if s := c.do("GET", "/api/v1/week", nil, &rep); s != 200 {
		t.Fatalf("week: %d", s)
	}
	by := map[string][]line{}
	open := map[string]int{}
	var keys []string
	for _, s := range rep.Sections {
		keys = append(keys, s.Key)
		by[s.Key] = s.Items
		open[s.Key] = s.Open
	}
	if strings.Join(keys, ",") != "updates,backups,drift,alarms" {
		t.Fatalf("blokken: %v", keys)
	}
	has := func(key, tone, title string) bool {
		for _, l := range by[key] {
			if l.Tone == tone && strings.Contains(l.Title, title) {
				return true
			}
		}
		return false
	}
	for _, w := range []struct{ key, tone, title string }{
		{"updates", "red", "Mislukt: Updates Web"},
		{"updates", "green", "1 update-taak gelukt"},
		{"drift", "amber", "Web · web1: wijkt af"},
		{"alarms", "red", "Open incident #1 Web plat"},
		{"alarms", "green", "1 incident opgelost"},
		{"alarms", "amber", "1 taak mislukt deze week"},
		{"alarms", "red", "cluster ligt plat"},
	} {
		if !has(w.key, w.tone, w.title) {
			t.Errorf("%s: geen %s-regel %q in %+v", w.key, w.tone, w.title, by[w.key])
		}
	}
	if has("updates", "red", "Updates oud") {
		t.Errorf("taak van 9 dagen geleden telt niet: %+v", by["updates"])
	}
	// De drift en het mislukte updatetaak staan niet dubbel bij de alarmen.
	for _, l := range by["alarms"] {
		if strings.Contains(l.Title, "wijk") || strings.Contains(l.Title, "laatste 24 uur") {
			t.Errorf("dubbel bij alarmen: %+v", l)
		}
	}
	if d := by["drift"]; len(d) != 1 || !strings.Contains(d[0].Detail, "2 afwijkingen, al langer dan een week") || open["drift"] != 1 {
		t.Errorf("drift: %+v", d)
	}
	if by["alarms"][0].Tone != "red" {
		t.Errorf("rood eerst: %+v", by["alarms"])
	}
}
