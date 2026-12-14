package status

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestVIPFlapping: bij de vierde wissel binnen het uur één vip.flapping,
// bij de vijfde geen tweede (backlog 42).
func TestVIPFlapping(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	var cluster, vip uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'web', 'nginx', 'lab') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO vips (cluster_id, address) VALUES ($1, '10.0.30.100') RETURNING id`, cluster).Scan(&vip); err != nil {
		t.Fatal(err)
	}
	var nodes [2]uuid.UUID
	for i, h := range []string{"web01", "web02"} {
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id`, h, cluster).Scan(&nodes[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public) VALUES (gen_random_uuid(), $1, $2)`, nodes[i], "U"+h); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, addresses, services) VALUES ($1, now(), '{}', '{"keepalived": "active"}')`, nodes[i]); err != nil {
			t.Fatal(err)
		}
	}
	e := NewEvaluator(pool, ev, log)
	e.Warmup = 0
	count := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1 AND subject_id = $2`, action, vip.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := range 5 {
		holder := nodes[i%2]
		if _, err := pool.Exec(ctx, `UPDATE node_status SET heartbeat_at = now(), addresses = CASE WHEN node_id = $1 THEN '{10.0.30.100}'::text[] ELSE '{}'::text[] END`, holder); err != nil {
			t.Fatal(err)
		}
		if err := e.Evaluate(ctx); err != nil {
			t.Fatal(err)
		}
		want := 0
		if i >= FlapChanges-1 {
			want = 1
		}
		if c, f := count("vip.owner_changed"), count("vip.flapping"); c != i+1 || f != want {
			t.Fatalf("na wissel %d: %d wissels, %d flapping", i+1, c, f)
		}
	}
}
