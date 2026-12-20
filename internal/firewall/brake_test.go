package firewall

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/autobrake"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// A node the brake stopped starts no task. Those rounds must not count as
// automatic runs: they used to set "the plan keeps changing" every hour.
func TestBrakedNodeIsNotReportedAsLooping(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	bus := newFakeBus()
	s := NewService(pool, ev, runner, bus, log)
	s.CheckDelay = 0
	s.Brake = autobrake.New(pool, ev)

	id := seed(t, pool, "host1", "192.0.2.10", nil, protocol.FirewallSince, "ssh")
	bus.listeners[id] = []protocol.FirewallListener{{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Unit: "ssh"}}
	if _, err := s.SetMode(ctx, events.System(), []uuid.UUID{id}, "managed"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO auto_brakes (kind, target_id, target_name, reason) VALUES ($1, $2, 'host1', 'test')`, Kind, id); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.Node(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if n.ApplyError != "" {
		t.Errorf("apply error on a braked node: %q", n.ApplyError)
	}
	var jobsN int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1`, Kind).Scan(&jobsN); err != nil || jobsN != 0 {
		t.Errorf("tasks on a braked node: %d (%v)", jobsN, err)
	}
}
