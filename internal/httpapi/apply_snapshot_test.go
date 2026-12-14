package httpapi

import (
	"context"
	"net/http"
	"testing"
)

// Backlog 278: de snapshot vóór Toepassen per cluster aan of uit.
func TestClusterApplySnapshot(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'lab') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	on := func() bool {
		var b bool
		if err := e.pool.QueryRow(ctx, `SELECT apply_snapshot FROM clusters WHERE id = $1`, id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !on() {
		t.Fatal("standaard uit")
	}
	var out struct {
		Enabled bool `json:"enabled"`
	}
	if s := c.do("PUT", "/api/v1/clusters/"+id+"/apply-snapshot", map[string]any{"enabled": false}, &out); s != http.StatusOK || out.Enabled || on() {
		t.Fatalf("uitzetten: %d %+v", s, out)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'cluster.apply_snapshot_set' AND payload->>'enabled' = 'false'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("event: %d %v", n, err)
	}
	if s := c.do("PUT", "/api/v1/clusters/"+id+"/apply-snapshot", map[string]any{"enabled": true}, &out); s != http.StatusOK || !out.Enabled || !on() {
		t.Fatalf("aanzetten: %d %+v", s, out)
	}
	if s := c.do("PUT", "/api/v1/clusters/00000000-0000-0000-0000-000000000001/apply-snapshot", map[string]any{"enabled": false}, nil); s != http.StatusNotFound {
		t.Errorf("onbekend cluster: %d", s)
	}
}
