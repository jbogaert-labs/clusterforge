package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/whatbroke"
)

// A read-only user who is limited to a host group sees nothing of the
// monitoring outside it, also not on the pages of a cluster, an incident,
// the notifications and the maps. Everything outside the group has "hidden"
// in its name here, everything in it "mine".
func TestMonitorLimitedViewer(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	e.api.meldcentrum = meldcentrum.NewService(e.pool, nil, nil)
	for _, p := range []string{"clusterforge-monitoring", "centrale-meldingen"} {
		if s := c.do("PUT", "/api/v1/plugins/"+p, map[string]any{"enabled": true}, nil); s != http.StatusOK {
			t.Fatalf("%s on: %d", p, s)
		}
	}
	if err := e.api.plugins.Load(ctx); err != nil {
		t.Fatal(err)
	}
	one := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := e.pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return id
	}
	cl := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'test', 'degraded') RETURNING id`)
	node := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-01', 'web', $1) RETURNING id`, cl)
	node2 := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-02', 'web', $1) RETURNING id`, cl)
	hidden := one(`INSERT INTO mon_hosts (name, kind, node_id) VALUES ('web-01', 'node', $1) RETURNING id`, node)
	mine := one(`INSERT INTO mon_hosts (name, kind, node_id, tags) VALUES ('web-02', 'node', $1, '[{"tag": "hostgroup", "value": "Network"}]') RETURNING id`, node2)
	one(`INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'mine is slow', 3) RETURNING id`, mine)
	one(`INSERT INTO mon_problems (cluster_id, name, severity) VALUES ($1, 'hidden cluster problem', 4) RETURNING id`, cl)
	one(`INSERT INTO mon_proxies (name, hostname) VALUES ('proxy-hidden', 'proxy-hidden.example') RETURNING name`)
	one(`INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		VALUES (now() - interval '2 minutes', 'system', 'node', $1, $2, 'node.updated', '{"hostname": "web-01"}') RETURNING id::text`, node, cl)
	problem := func(host, name string) string {
		return one(`INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
			VALUES (now() - interval '1 minute', 'system', 'mon_problem', gen_random_uuid()::text, $1, 'monitor.problem_opened',
				jsonb_build_object('host_id', $2::text, 'host', $3::text || '-host', 'name', $3::text || ' is slow', 'severity', 3)) RETURNING id::text`, cl, host, name)
	}
	problem(mine, "mine")
	first := problem(hidden, "hidden")
	one(`INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		VALUES (now() - interval '1 minute', 'system', 'mon_group', 'g', $1, 'monitor.problem_grouped', '{"name": "hidden on many", "count": 5}') RETURNING id::text`, cl)
	remedy := one(`INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		VALUES (now() - interval '90 seconds', 'system', 'node', $1, $2, 'monitor.remedy_ran',
			'{"command": "restart-hidden", "hostname": "web-01", "problem": "hidden is slow", "result": "ok"}') RETURNING id::text`, node, cl)

	// An incident of which the first symptom and the likely cause come from
	// the monitoring.
	inc := one(`INSERT INTO incidents (title, severity, status, started_at, detected_at, analysis, analysis_version, analyzed_at,
			ai_analysis, ai_model, ai_at, ai_scope)
		VALUES ('Web verminderd', 'high', 'open', now() - interval '1 minute', now(), $1, $2, now(), 'hidden is slow', 'model', now(), 'viewer') RETURNING id`,
		fmt.Sprintf(`{"version": %d, "first_symptom": {"entry_id": "e%s", "ts": "2026-01-01T10:00:00Z", "from": "2026-01-01T10:00:00Z",
			"to": "2026-01-01T10:00:00Z", "summary": "Probleem op hidden-host: hidden is slow", "why": ""},
			"window_from": "2026-01-01T08:00:00Z", "window_to": "2026-01-01T10:01:00Z", "changes": 2, "anomalies": [], "consumers": [],
			"conclusion": "Waarschijnlijke oorzaak: restart-hidden",
			"causes": [{"entry_id": "e%s", "ts": "2026-01-01T09:59:00Z", "level": "likely", "score": 0.9, "kind": "other",
				"summary": "Herstel restart-hidden op web-01 voor hidden is slow: ok", "reasons": ["Op web-01"]}]}`, whatbroke.Version, first, remedy),
		whatbroke.Version)
	one(`INSERT INTO incident_subjects (incident_id, subject_type, subject_id, name, cluster_id, first_status, worst_status, last_status, since)
		VALUES ($1, 'cluster', $2, 'Web', $2, 'degraded', 'degraded', 'degraded', now() - interval '1 minute') RETURNING name`, inc, cl)

	one(`INSERT INTO notify_problems (key, id, title, body, event, priority, opened_at, last_at, sent_at)
		VALUES ('k', 'p', 'Probleem op hidden-host', 'hidden is slow', 'monitor.problem_opened', 3, now(), now(), now()) RETURNING id`)
	one(`INSERT INTO notify_log (ts, event, level, title, key, outcome)
		VALUES (now(), 'monitor.problem_opened', 'warning', 'Probleem op hidden-host', 'k', 'sent') RETURNING title`)
	if s := c.do("POST", "/api/v1/notify/mute", map[string]any{"event": "monitor.problem_opened|Probleem op hidden-host", "mute": true}, nil); s != http.StatusNoContent {
		t.Fatalf("mute: %d", s)
	}
	service := one(`INSERT INTO mon_services (name, problem_tags) VALUES ('service-hidden', '[]') RETURNING id`)
	card := one(`INSERT INTO mon_maps (name, elements) VALUES ('Kaart', jsonb_build_array(
		jsonb_build_object('id', 'a', 'kind', 'service', 'ref', $1::text, 'label', '', 'x', 10, 'y', 10),
		jsonb_build_object('id', 'b', 'kind', 'host', 'ref', $2::text, 'label', '', 'x', 20, 'y', 10))) RETURNING id`, service, mine)

	login := func(name string) *client {
		t.Helper()
		e.createUser(name, "een-lang-wachtwoord", store.UserRoleViewer)
		v := e.client()
		if s, _, _ := v.login(name, "een-lang-wachtwoord", ""); s != http.StatusOK {
			t.Fatalf("login %s: %d", name, s)
		}
		return v
	}
	reads, limited := login("leest-alles"), login("leest-netwerk")
	id := one(`SELECT id FROM users WHERE username = 'leest-netwerk'`)
	if s := c.do("PUT", "/api/v1/monitor/access/"+id, map[string]any{"host_tags": []map[string]string{{"tag": "hostgroup", "value": "Network"}}}, nil); s != http.StatusOK {
		t.Fatalf("access: %d", s)
	}
	get := func(v *client, path string) string {
		t.Helper()
		s, _, body := v.get("/api/v1" + path)
		if s != http.StatusOK {
			t.Fatalf("%s: %d %s", path, s, body)
		}
		return body
	}
	for _, x := range []struct {
		path string
		// all are what everyone sees there, mine what the limited user
		// keeps seeing.
		all, mine []string
	}{
		{"/clusters/" + cl + "/timeline", []string{"hidden-host", "hidden on many", "restart-hidden"}, []string{"mine-host", "node.updated"}},
		{"/clusters/" + cl + "/timeline?class=symptom&limit=1", []string{"hidden on many"}, []string{"mine-host"}},
		{"/nodes/" + node + "/timeline", []string{"restart-hidden"}, []string{"node.updated"}},
		{"/incidents/" + inc, []string{"hidden-host", "hidden on many", "restart-hidden"}, []string{"mine-host"}},
		{"/incidents", []string{"restart-hidden"}, []string{"Web verminderd"}},
		{"/monitor/health", []string{"proxy-hidden"}, []string{"deadman_minutes"}},
		{"/notify-central", []string{"hidden-host"}, nil},
		{"/notify/noise", []string{"hidden-host"}, []string{"monitor.problem_opened"}},
		{"/notify", []string{"hidden-host"}, nil},
		{"/monitor/maps/" + card, []string{"service-hidden"}, []string{"web-02"}},
	} {
		full, part := get(reads, x.path), get(limited, x.path)
		for _, want := range x.all {
			if !strings.Contains(full, want) {
				t.Errorf("%s without a limit is without %s: %s", x.path, want, full)
			}
		}
		for _, want := range x.mine {
			if !strings.Contains(part, want) {
				t.Errorf("%s with a limit is without %s: %s", x.path, want, part)
			}
		}
		if i := strings.Index(part, "hidden\":"); i >= 0 {
			part = strings.ReplaceAll(part, `"hidden":`, "")
		}
		if i := strings.Index(part, "hidden"); i >= 0 {
			t.Errorf("%s with a limit shows ...%s", x.path, part[max(0, i-60):min(len(part), i+40)])
		}
	}

	// The cluster stands on the map in space, without the number of its own
	// problems.
	var space struct {
		Nodes []struct {
			Kind     string     `json:"kind"`
			Ref      *uuid.UUID `json:"ref"`
			Problems int        `json:"problems"`
		} `json:"nodes"`
	}
	for v, want := range map[*client]int{reads: 1, limited: 0} {
		if s := v.do("GET", "/api/v1/monitor/map3d", nil, &space); s != http.StatusOK {
			t.Fatalf("map3d: %d", s)
		}
		found := false
		for _, n := range space.Nodes {
			if n.Kind == "cluster" {
				found = true
				if n.Problems != want {
					t.Errorf("map3d: %d problems on the cluster, want %d", n.Problems, want)
				}
			}
		}
		if !found {
			t.Error("map3d without the cluster")
		}
	}

	// With the cluster in the limit its lines come back.
	if s := c.do("PUT", "/api/v1/monitor/access/"+id, map[string]any{"cluster_ids": []string{cl}}, nil); s != http.StatusOK {
		t.Fatalf("access: %d", s)
	}
	if body := get(limited, "/clusters/"+cl+"/timeline"); !strings.Contains(body, "hidden-host") {
		t.Errorf("timeline with the cluster in the limit: %s", body)
	}
}
