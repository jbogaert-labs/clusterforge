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

// TestCheckLoops: 7/12 crowdsec-firewall-bouncer op elitedeskmini. Vijf
// automatische herstarts in een uur geven één melding; daarna stil tot
// het een uur rustig is, dan "crasht niet meer".
func TestCheckLoops(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle) VALUES ('elitedeskmini', 'active') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	restart := func(n int) {
		for range n {
			if _, err := pool.Exec(ctx, `INSERT INTO node_changes (node_id, ts, source, kind, subject, action, summary, detail)
VALUES ($1, $2, 'agent', 'service', 'crowdsec-firewall-bouncer', 'auto_restarted', '', '{"restarts":"7"}')`, id, now.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			now = now.Add(time.Second)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, log)
	s.Events = events.NewWriter(store.New(pool), log)
	s.Now = func() time.Time { return now }
	count := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func() {
		t.Helper()
		if err := s.CheckLoops(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restart(4)
	check()
	if count("node.service_crashloop") != 0 {
		t.Fatal("4 herstarts is nog geen lus")
	}
	restart(1)
	check()
	restart(3)
	check()
	if count("node.service_crashloop") != 1 {
		t.Fatalf("één melding verwacht, %d", count("node.service_crashloop"))
	}
	now = now.Add(2 * time.Hour)
	check()
	if count("node.service_crashloop_over") != 1 {
		t.Fatal("geen melding dat het voorbij is")
	}
}
