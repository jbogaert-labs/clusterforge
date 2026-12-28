package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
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

// TestMonitoringHealthReason: the health says in one word what does not
// work, the cause before what follows from it, and it writes to the
// database at most once per half minute.
func TestMonitoringHealthReason(t *testing.T) {
	e := newTestEnv(t)
	ctx := t.Context()
	get := func() (int, string) {
		t.Helper()
		var h struct{ Monitoring string }
		s := e.client().do("GET", "/api/v1/health/monitoring", nil, &h)
		return s, h.Monitoring
	}
	want := func(what string, status int, state string) {
		t.Helper()
		if s, m := get(); s != status || m != state {
			t.Fatalf("%s: %d %s, want %d %s", what, s, m, status, state)
		}
	}
	// again forgets the last write test, as half a minute does.
	again := func() {
		e.api.writeProbe.mu.Lock()
		e.api.writeProbe.at = time.Time{}
		e.api.writeProbe.mu.Unlock()
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	written := func() time.Time {
		t.Helper()
		var at time.Time
		if err := e.pool.QueryRow(ctx, `SELECT at FROM health_probe WHERE id = 1`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	// It works, and the write test left its row. A second question within
	// half a minute writes nothing.
	want("works", http.StatusOK, "ok")
	first := written()
	want("works again", http.StatusOK, "ok")
	if at := written(); !at.Equal(first) {
		t.Fatalf("wrote twice within half a minute: %s then %s", first, at)
	}
	again()
	want("after half a minute", http.StatusOK, "ok")
	if at := written(); !at.After(first) {
		t.Fatalf("no new write test after half a minute: %s", at)
	}

	// A write that fails while reading works. The outcome stands for half
	// a minute, also when the database works again in between.
	exec(`ALTER TABLE health_probe RENAME TO health_probe_away`)
	want("still the last outcome", http.StatusOK, "ok")
	again()
	want("write fails", http.StatusServiceUnavailable, "write_failed")
	exec(`ALTER TABLE health_probe_away RENAME TO health_probe`)
	want("the failed outcome stands", http.StatusServiceUnavailable, "write_failed")
	again()
	want("write works again", http.StatusOK, "ok")

	// The monitoring stands still: no round for an hour.
	exec(`INSERT INTO mon_settings (key, value) VALUES ('engine', jsonb_build_object('last_round', $1::text))`,
		time.Now().Add(-time.Hour).Format(time.RFC3339))
	want("stalled", http.StatusServiceUnavailable, "stalled")

	// Read-only is the cause of rounds that stop, so it goes first, and
	// nothing is written.
	ro := store.NewReadOnlyMonitor(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	old := e.api.ro
	e.api.ro = ro
	defer func() { e.api.ro = old }()
	ro.MarkReadOnly()
	again()
	before := written()
	want("read-only", http.StatusServiceUnavailable, "read_only")
	if at := written(); !at.Equal(before) {
		t.Fatal("wrote while the database only reads")
	}

	// With the plugin off nobody keeps watch: off, whatever else.
	e.api.monitor.SetEnabled(func() bool { return false })
	want("plugin off", http.StatusOK, "off")
	e.api.monitor.SetEnabled(func() bool { return true })
	want("plugin on", http.StatusServiceUnavailable, "read_only")
	e.api.ro = old
	exec(`DELETE FROM mon_settings WHERE key = 'engine'`)
	want("back", http.StatusOK, "ok")

	// Without NATS no agent reaches the server; the database is not asked
	// to write then.
	e.bus.Close()
	again()
	before = written()
	want("NATS down", http.StatusServiceUnavailable, "nats")
	if at := written(); !at.Equal(before) {
		t.Fatal("wrote while NATS is down")
	}
}
