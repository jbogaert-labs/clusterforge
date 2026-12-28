package upkeep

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
	"github.com/Jonasz1996/clusterforge/internal/updates"
)

// TestChangeFreeze: the planned round waits during a change freeze, the
// button still works, and the round starts when the freeze ends inside the
// window.
func TestChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	bus := &fakeBus{scripts: map[uuid.UUID]string{}, active: map[uuid.UUID]bool{}}
	s := NewService(pool, ev, runner, bus, log)
	s.Run.Poll = 10 * time.Millisecond
	s.Gate.Poll = 20 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for rctx.Err() == nil {
			_, _ = pool.Exec(rctx, `UPDATE node_status SET heartbeat_at = clock_timestamp()`)
			time.Sleep(30 * time.Millisecond)
		}
	}()
	go runner.Run(rctx)

	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'lab') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	web1 := seed(t, pool, "web1", &cluster)
	s.Nodes = func(context.Context) ([]updates.Node, error) {
		return []updates.Node{{NodeID: web1, Hostname: "web1", ClusterID: &cluster, Online: true}}, nil
	}
	now := time.Now()
	if now.Hour() == 0 || now.Hour() == 23 {
		t.Skip("window around midnight")
	}
	p := DefaultPolicy
	p.Enabled, p.PauseSeconds = true, 0
	p.Window = "dagelijks " + now.Add(-time.Hour).Format("15:04") + "-" + now.Add(time.Hour).Format("15:04")
	if err := s.SetPolicy(ctx, events.System(), nil, EnvScope("lab"), "", p); err != nil {
		t.Fatal(err)
	}

	frz := freeze.NewService(pool, ev, log)
	frz.On = func() bool { return true }
	s.Freeze = frz.Gate(freeze.Upkeep)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: now.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	sc, err := s.Scope(ctx, ClusterScope(cluster))
	if err != nil {
		t.Fatal(err)
	}
	if sc.RunningJob != nil || sc.LastRun != nil {
		t.Fatalf("a round started during a freeze: %+v", sc)
	}
	got, err := frz.Get(ctx, f.ID)
	if err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.Upkeep || got.Held[0].Target != "Web" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}

	// The button still works: a preview by hand.
	id, err := s.Start(ctx, events.System(), ClusterScope(cluster), ModePreview, false)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, pool, id)

	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	sc, _ = s.Scope(ctx, ClusterScope(cluster))
	if sc.LastRun == nil || sc.LastRun.JobID == nil {
		t.Fatalf("no round after the freeze: %+v", sc)
	}
	waitJob(t, pool, *sc.LastRun.JobID)
}
