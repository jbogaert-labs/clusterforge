package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// TestMonitoringHealth: the outside watch reads it without a session; it
// fails when the engine stands still. The watch itself is for
// administrators.
func TestMonitoringHealth(t *testing.T) {
	e, c := adminClient(t)
	get := func() (int, string) {
		var h struct{ Monitoring string }
		s := e.client().do("GET", "/api/v1/health/monitoring", nil, &h)
		return s, h.Monitoring
	}
	if s, m := get(); s != http.StatusOK || m != "ok" {
		t.Fatalf("health: %d %s", s, m)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO mon_settings (key, value) VALUES ('engine', jsonb_build_object('last_round', $1::text))`,
		time.Now().Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if s, m := get(); s != http.StatusServiceUnavailable || m != "stalled" {
		t.Fatalf("stalled: %d %s", s, m)
	}
	if s := c.do("PUT", "/api/v1/plugins/clusterforge-monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	var w struct {
		Settings struct {
			AfterMinutes int `json:"after_minutes"`
		}
	}
	if s := c.do("GET", "/api/v1/monitor/watch", nil, &w); s != http.StatusOK || w.Settings.AfterMinutes != 5 {
		t.Fatalf("watch: %d %+v", s, w)
	}
	if s := e.client().do("GET", "/api/v1/monitor/watch", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("watch without a session: %d", s)
	}
}
