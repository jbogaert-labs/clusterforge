package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// An event whose transaction commits after a round that already saw a
// higher number still gives a notification, exactly once.
func TestNotifyLateCommit(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	s.Now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	rules := DefaultRules
	rules.Failures = true
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "test", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	failed := func(q *store.Queries, action, title string) {
		t.Helper()
		if err := ev.Write(ctx, q, events.Event{Actor: events.System(), SubjectType: "job", SubjectID: title, Action: action,
			Payload: map[string]any{"kind": "x", "title": title, "error": title}}); err != nil {
			t.Fatal(err)
		}
	}
	tick := func() {
		t.Helper()
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	failed(store.New(tx), "job.failed", "late")
	failed(nil, "backup.db_dump_failed", "early")
	tick()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	got := h.take()
	if len(got) != 2 {
		t.Fatalf("%d notifications, want 2 (the late event and the early one)", len(got))
	}
}
