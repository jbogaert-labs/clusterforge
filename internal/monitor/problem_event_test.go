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

// When the event of a problem cannot be saved, neither is the change of the
// problem, so the next round tries both again and the alert still goes out.
func TestProblemAndEventTogether(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError + 1}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	sev := 4
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "down", Expression: "last(/Web/icmpping)=0", Severity: &sev}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "web-1", Address: "192.0.2.10", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(val string) error {
		now = now.Add(time.Minute)
		s.Record(ctx, h.ID, "icmpping", now, val, "")
		return s.Tick(ctx, now)
	}
	count := func(q string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	const (
		open     = `SELECT count(*) FROM mon_problems WHERE resolved_at IS NULL`
		opened   = `SELECT count(*) FROM events WHERE action = 'monitor.problem_opened'`
		resolved = `SELECT count(*) FROM events WHERE action = 'monitor.problem_resolved'`
	)
	exec(`CREATE FUNCTION test_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$`)
	refuse := func() {
		exec(`CREATE TRIGGER test_refuse BEFORE INSERT ON events FOR EACH ROW WHEN (NEW.action LIKE 'monitor.problem_%') EXECUTE FUNCTION test_refuse()`)
	}
	accept := func() { exec(`DROP TRIGGER test_refuse ON events`) }

	refuse()
	if err := step("0"); err == nil {
		t.Fatal("a round that could not save its event must fail")
	}
	if n := count(open); n != 0 {
		t.Fatalf("%d problems open without an event", n)
	}
	accept()
	if err := step("0"); err != nil {
		t.Fatal(err)
	}
	if count(open) != 1 || count(opened) != 1 {
		t.Fatalf("open %d, events %d; want 1 and 1", count(open), count(opened))
	}

	refuse()
	if err := step("1"); err == nil {
		t.Fatal("a round that could not save its event must fail")
	}
	if n := count(open); n != 1 {
		t.Fatalf("problem ended without an event: %d open", n)
	}
	accept()
	if err := step("1"); err != nil {
		t.Fatal(err)
	}
	if count(open) != 0 || count(resolved) != 1 {
		t.Fatalf("open %d, events %d; want 0 and 1", count(open), count(resolved))
	}
}
