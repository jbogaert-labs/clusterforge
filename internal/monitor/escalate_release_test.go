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

// A problem that was muted first escalates counting from its first alert,
// not from its opening: its later steps do not all fire at once.
func TestEscalateFromAlert(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Load"})
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "load"}); err != nil {
		t.Fatal(err)
	}
	four := 4
	trg, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: load high", Expression: "last(/Load/load)>10", Severity: &four})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "On call", Steps: []ActionStep{
		{Channels: []string{"mail"}}, {AfterMinutes: 30, Channels: []string{"phone"}}}}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "web1", Address: "192.0.2.21", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	if _, err := s.CreateMute(ctx, admin, "admin", MuteInput{TriggerID: &trg.ID, Until: now.Add(60 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	escalated := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, EventProblemEscalated).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := 0; i < 70; i++ {
		now = now.Add(time.Minute)
		s.Record(ctx, h.ID, "load", now, "20", "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	// The mute ended about 10 minutes ago: the 30-minute step is not due.
	if n := escalated(); n != 0 {
		t.Fatalf("escalated %d times 10 minutes after the first alert", n)
	}
	for i := 0; i < 25; i++ {
		now = now.Add(time.Minute)
		s.Record(ctx, h.ID, "load", now, "20", "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if n := escalated(); n != 1 {
		t.Fatalf("escalations 35 minutes after the first alert: %d", n)
	}
}
