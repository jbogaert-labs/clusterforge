package unitfail

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestCheck(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	node := func(host, lifecycle, services string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle) VALUES ($1, $2) RETURNING id`, host, lifecycle).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, services) VALUES ($1, now(), $2)`, id, services); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ha := node("ha3-3", "active", `{"mariadb": "failed", "keepalived": "active"}`)
	node("onderhoud", "maintenance", `{"mariadb": "failed"}`)
	if _, err := pool.Exec(ctx, `INSERT INTO node_changes (node_id, ts, source, kind, subject, action, summary) VALUES ($1, now(), 'agent', 'service', 'mariadb', 'failed', 'Failed to set environment: Access denied')`, ha); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, log)
	s.Events = events.NewWriter(store.New(pool), log)
	// De heartbeat is vers voor de echte klok; de klok van de test loopt
	// vanaf nu.
	now := time.Now()
	s.Now = func() time.Time { return now }
	count := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	step := func(d time.Duration) {
		t.Helper()
		now = now.Add(d)
		if _, err := pool.Exec(ctx, `UPDATE node_status SET heartbeat_at = $1`, now); err != nil {
			t.Fatal(err)
		}
		if err := s.Check(ctx); err != nil {
			t.Fatal(err)
		}
	}
	step(0)
	step(59 * time.Minute)
	if count("node.service_failed_long") != 0 {
		t.Fatal("te vroeg")
	}
	step(2 * time.Minute)
	step(time.Minute)
	if count("node.service_failed_long") != 1 {
		t.Fatalf("melding: %d", count("node.service_failed_long"))
	}
	var reason, unit string
	_ = pool.QueryRow(ctx, `SELECT payload->>'reason', payload->>'unit' FROM events WHERE action = 'node.service_failed_long'`).Scan(&reason, &unit)
	if unit != "mariadb" || reason != "Failed to set environment: Access denied" {
		t.Fatalf("payload: %q %q", unit, reason)
	}
	// Een oude heartbeat: niets veranderen.
	if _, err := pool.Exec(ctx, `UPDATE node_status SET services = '{"mariadb": "active"}', heartbeat_at = $1 WHERE node_id = $2`, now.Add(-time.Hour), ha); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := s.Check(ctx); err != nil || count("node.service_failed_recovered") != 0 {
		t.Fatalf("oude heartbeat: %v", err)
	}
	step(time.Minute)
	if count("node.service_failed_recovered") != 1 {
		t.Fatal("niet hersteld")
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM unit_failed`).Scan(&left)
	if left != 0 {
		t.Fatalf("rijen over: %d", left)
	}
}
