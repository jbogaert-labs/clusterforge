package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Opdracht Jonas 1/12: vastgelopen MariaDB herstellen, per cluster.
func TestDbSelfHeal(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('zb', 'Zabbix', 'generic', 'prod') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/clusters/" + cid + "/db-selfheal"
	var out struct {
		Mode string `json:"mode"`
	}
	if s := c.do("GET", url, nil, &out); s != http.StatusOK || out.Mode != "auto" {
		t.Fatalf("standaard: %d %+v", s, out)
	}
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	if s := v.do("PUT", url, map[string]any{"mode": "off"}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker: %d", s)
	}
	if s := c.do("PUT", url, map[string]any{"mode": "soms"}, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekend: %d", s)
	}
	if s := c.do("PUT", url, map[string]any{"mode": "notify"}, &out); s != http.StatusOK || out.Mode != "notify" {
		t.Fatalf("zetten: %d %+v", s, out)
	}
	if s := c.do("GET", url, nil, &out); s != http.StatusOK || out.Mode != "notify" {
		t.Fatalf("lezen: %d %+v", s, out)
	}
	if s := c.do("GET", "/api/v1/clusters/00000000-0000-0000-0000-000000000000/db-selfheal", nil, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend cluster: %d", s)
	}
	// Backlog 358: de laatste ingrepen, nieuwste eerst, met de query of de fout.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload) VALUES
		(now() - interval '3 minutes', 'system', 'node', 'x', $1, 'cluster.database_stuck', '{"hostname": "zdb1", "reason": "Joined, wachtrij daalt niet"}'),
		(now() - interval '2 minutes', 'system', 'node', 'x', $1, 'cluster.database_stuck_killed', '{"hostname": "zdb1", "reason": "r", "query": "ALTER TABLE history ADD x int"}'),
		(now() - interval '40 days', 'system', 'node', 'x', $1, 'cluster.database_stuck_alarm', '{"hostname": "zdb1", "reason": "oud"}')`, cid); err != nil {
		t.Fatal(err)
	}
	var full struct {
		Recent []struct{ Node, Kind, Detail string } `json:"recent"`
	}
	if s := c.do("GET", url, nil, &full); s != http.StatusOK || len(full.Recent) != 2 || full.Recent[0].Kind != "killed" ||
		full.Recent[0].Detail != "ALTER TABLE history ADD x int" || full.Recent[1].Kind != "detected" || full.Recent[1].Node != "zdb1" {
		t.Fatalf("recent: %d %+v", s, full)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'cluster.db_selfheal_changed'`).Scan(&n)
	if n != 1 {
		t.Fatalf("logboek: %d", n)
	}
}
