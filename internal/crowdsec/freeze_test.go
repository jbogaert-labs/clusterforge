package crowdsec

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestChangeFreeze: during a change freeze a pending plan is not applied by
// itself, but a bouncer that is down is still repaired: blocking attackers
// does not wait for the end of a holiday.
func TestChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	bus := newFakeBus()
	s := NewService(pool, ev, runner, bus, log)
	s.Run.Poll = 10 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	tasks := func(node uuid.UUID) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND node_id = $2`, Kind, node).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	applied := func(id uuid.UUID, want int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			n, err := s.Node(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var busy int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND node_id = $2 AND status IN ('queued', 'running')`, Kind, id).Scan(&busy); err != nil {
				t.Fatal(err)
			}
			if n.AppliedHash != "" && !n.Pending() && !n.ApplyRunning && busy == 0 && tasks(id) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d tasks, want %d applied: %+v", n.Hostname, tasks(id), want, n)
			}
		}
	}
	tick := func() {
		t.Helper()
		// Read the state of every node again in this round.
		if _, err := pool.Exec(ctx, `UPDATE crowdsec_nodes SET status_at = NULL`); err != nil {
			t.Fatal(err)
		}
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// One node that already runs CrowdSec.
	guarded := seed(t, pool, "edge1", nil, protocol.CrowdSecSince, "ssh")
	if _, err := s.Enable(ctx, events.System(), []uuid.UUID{guarded}, nil); err != nil {
		t.Fatal(err)
	}
	tick()
	applied(guarded, 1)

	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.CrowdSec)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	// A new node waits; the bouncer of the first one stops.
	waits := seed(t, pool, "web1", nil, protocol.CrowdSecSince, "ssh")
	if _, err := s.Enable(ctx, events.System(), []uuid.UUID{waits}, nil); err != nil {
		t.Fatal(err)
	}
	bus.mu.Lock()
	bus.bouncerDown[guarded] = true
	bus.mu.Unlock()
	tick()
	tick()
	if n, err := s.Node(ctx, waits); err != nil || !n.Pending() || tasks(waits) != 0 {
		t.Fatalf("applied during a freeze: %d tasks, pending %v (%v)", tasks(waits), n.Pending(), err)
	}
	bus.mu.Lock()
	bus.bouncerDown[guarded] = false
	bus.mu.Unlock()
	applied(guarded, 2)
	if got, err := frz.Get(ctx, f.ID); err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.CrowdSec || got.Held[0].Target != "web1" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}

	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	tick()
	applied(waits, 1)
}
