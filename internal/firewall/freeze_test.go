package firewall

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

// TestChangeFreeze: a managed node with a pending plan is not applied by
// itself during a change freeze. The button still applies, and after the
// freeze the loop does.
func TestChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	bus := newFakeBus()
	s := NewService(pool, ev, jobs.NewRunner(pool, ev, log), bus, log)
	s.CheckDelay = 0
	listeners := []protocol.FirewallListener{{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Unit: "ssh"}}
	waits := seed(t, pool, "web1", "10.42.0.11", nil, protocol.FirewallSince, "ssh")
	byHand := seed(t, pool, "web2", "10.42.0.12", nil, protocol.FirewallSince, "ssh")
	bus.listeners[waits], bus.listeners[byHand] = listeners, listeners
	if _, err := s.SetMode(ctx, events.System(), []uuid.UUID{waits, byHand}, "managed"); err != nil {
		t.Fatal(err)
	}
	tasks := func(node uuid.UUID) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND node_id = $2`, Kind, node).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.Firewall)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.Node(ctx, waits); err != nil || !n.Pending() || tasks(waits) != 0 || tasks(byHand) != 0 {
		t.Fatalf("applied during a freeze: %d and %d tasks, pending %v (%v)", tasks(waits), tasks(byHand), n.Pending(), err)
	}
	got, err := frz.Get(ctx, f.ID)
	if err != nil || len(got.Held) != 2 || got.Held[0].What != freeze.Firewall || got.Held[0].Target != "web1" || got.Held[1].Target != "web2" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}
	// The button.
	if _, err := s.Apply(ctx, events.System(), byHand); err != nil {
		t.Fatalf("by hand during a freeze: %v", err)
	}
	if tasks(byHand) != 1 {
		t.Fatalf("by hand: %d tasks", tasks(byHand))
	}

	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if tasks(waits) != 1 {
		t.Fatalf("after the freeze: %d tasks", tasks(waits))
	}
}
