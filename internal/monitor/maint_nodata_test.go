package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A maintenance window without data collection drops the values of the
// host; nodata() must not read that as silence, during or after it.
func TestNodataAfterNoDataMaintenance(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Agent"})
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "agent.ping"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: agent silent", Expression: "nodata(/Agent/agent.ping,5m)=1"}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "db1", Address: "192.0.2.50", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	no := false
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	start := now.Add(5 * time.Minute)
	if _, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Patching", Collect: &no, HostIDs: []uuid.UUID{h.ID},
		Periods: []Period{{Type: "once", Start: &start, Duration: "30m"}}}); err != nil {
		t.Fatal(err)
	}
	// The agent answers every minute, also during the window.
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		s.Record(ctx, h.ID, "agent.ping", now, "1", "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM mon_problems`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d problems for an agent that answered all the time", n)
	}
}
