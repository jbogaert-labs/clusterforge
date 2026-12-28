package zabbixagent

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestChangeFreeze: with automatic apply on, a new node gets no Zabbix agent
// by itself during a change freeze; after it, it does.
func TestChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	seed(t, pool, "web1", "192.0.2.10", nil, false)
	s := NewService(pool, ev, jobs.NewRunner(pool, ev, log), &fakeBus{scripts: map[uuid.UUID]string{}, fail: map[uuid.UUID]bool{}}, log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	s.lastProxy = time.Now()
	tok := "geheim-token"
	if _, err := s.UpdateSettings(ctx, events.System(), nil, SettingsInput{Settings: Settings{
		AutoApply: true, Server: "192.0.2.1", Version: "8.0", HostMetadata: "Linux", APIURL: "http://192.0.2.1/zabbix",
		HostGroup: "ClusterForge", Templates: []string{"Linux by Zabbix agent"},
	}, Token: &tok}); err != nil {
		t.Fatal(err)
	}
	tasks := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1`, Kind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.ZabbixAgent)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if tasks() != 0 {
		t.Fatalf("%d tasks during a freeze", tasks())
	}
	if got, err := frz.Get(ctx, f.ID); err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.ZabbixAgent || got.Held[0].Target != "web1" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}
	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if tasks() != 1 {
		t.Fatalf("%d tasks after the freeze", tasks())
	}
}
