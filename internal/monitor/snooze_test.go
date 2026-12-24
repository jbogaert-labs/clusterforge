package monitor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSnooze keeps the reminders of a problem quiet for a while: no step
// and no reminder of an alert action goes out meanwhile, and they go on
// when the time is over. It is no acknowledgement and it does not hide
// that the problem is over.
func TestSnooze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	sev := 4

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} down", Expression: "last(/Ping/icmpping)=0", Severity: &sev}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "db-1", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Actions(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("default action: %+v %v", list, err)
	}
	if err := s.DeleteAction(ctx, admin, list[0].ID); err != nil {
		t.Fatal(err)
	}
	// The phone at once, the mail after ten minutes and then every five.
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "Everyone", Steps: []ActionStep{
		{AfterMinutes: 0, Channels: []string{"phone"}},
		{AfterMinutes: 10, RepeatMinutes: 5, Channels: []string{"mail"}},
	}}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(d time.Duration, v string) {
		t.Helper()
		now = now.Add(d)
		s.Record(ctx, h.ID, "icmpping", now, v, "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	count := func(action string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	step(time.Minute, "0")
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_problems WHERE name = 'db-1 down'`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	// What it refuses: a time that is over, more than a day, a problem
	// that does not exist.
	sys := events.System()
	var bad *ValidationError
	if _, err := s.SnoozeProblem(ctx, sys, "x", id, time.Now().Add(-time.Second)); !errors.As(err, &bad) {
		t.Fatalf("a time in the past: %v", err)
	}
	if _, err := s.SnoozeProblem(ctx, sys, "x", id, time.Now().Add(MaxSnooze+2*time.Hour)); !errors.As(err, &bad) {
		t.Fatalf("more than a day: %v", err)
	}
	if _, err := s.SnoozeProblem(ctx, sys, "x", uuid.New(), time.Now().Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown problem: %v", err)
	}
	if n := count(EventProblemSnoozed); n != 0 {
		t.Fatalf("%d events for refused requests", n)
	}

	// Quiet for an hour, one minute into the problem. The clock of the
	// test is that minute ahead of the real one, so it reads 61 minutes.
	until := now.Add(time.Hour)
	p, err := s.SnoozeProblem(ctx, sys, "knop in de melding (phone)", id, until)
	if err != nil {
		t.Fatal(err)
	}
	if p.SnoozedUntil == nil || !p.SnoozedUntil.Equal(until.Truncate(time.Microsecond)) || p.AcknowledgedAt != nil {
		t.Fatalf("snoozed problem: until %v, acknowledged %v", p.SnoozedUntil, p.AcknowledgedAt)
	}
	if len(p.Comments) != 1 || p.Comments[0].User != "knop in de melding (phone)" || p.Comments[0].Message != "Herinneringen 61 minuten stil" {
		t.Fatalf("comment: %+v", p.Comments)
	}
	var payload map[string]any
	if err := pool.QueryRow(ctx, `SELECT payload FROM events WHERE action = $1`, EventProblemSnoozed).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["problem_id"] != id.String() || payload["name"] != "db-1 down" || payload["host"] != "db-1" ||
		payload["by"] != "knop in de melding (phone)" || payload["minutes"] != float64(61) || payload["alert_key"] != nil {
		t.Fatalf("event: %v", payload)
	}

	// The escalation is due after ten minutes and waits.
	step(10*time.Minute, "0")
	step(20*time.Minute, "0")
	step(25*time.Minute, "0")
	if n := count(EventProblemEscalated); n != 0 {
		t.Fatalf("%d steps went out while the problem was quiet", n)
	}
	// The hour is over: the step that waited goes out, then the reminders.
	step(6*time.Minute, "0")
	if n := count(EventProblemEscalated); n != 1 {
		t.Fatalf("%d steps after the quiet hour, want 1", n)
	}
	step(5*time.Minute, "0")
	if n := count(EventProblemEscalated); n != 2 {
		t.Fatalf("%d steps and reminders, want 2", n)
	}
	// Quiet again: the reminders stop again, a second comment.
	if p, err = s.SnoozeProblem(ctx, sys, "knop in de melding (phone)", id, now.Add(30*time.Minute)); err != nil || len(p.Comments) != 2 {
		t.Fatalf("second time: %+v %v", p.Comments, err)
	}
	step(10*time.Minute, "0")
	step(10*time.Minute, "0")
	if n := count(EventProblemEscalated); n != 2 {
		t.Fatalf("%d steps and reminders during the second quiet time, want 2", n)
	}
	// The list knows until when.
	open, err := s.ListProblems(ctx, false, 0)
	if err != nil || len(open) != 1 || open[0].SnoozedUntil == nil {
		t.Fatalf("list: %+v %v", open, err)
	}
	// Over while it is quiet: the channels that heard of it are told.
	step(time.Minute, "1")
	var channels []string
	if err := pool.QueryRow(ctx, `SELECT payload->'channels' FROM events WHERE action = $1`, EventProblemResolved).Scan(&channels); err != nil {
		t.Fatal(err)
	}
	if !sameSet(channels, []string{"phone", "mail"}) {
		t.Fatalf("the end went to %v", channels)
	}
	// A problem that is over cannot be kept quiet.
	if _, err := s.SnoozeProblem(ctx, sys, "x", id, time.Now().Add(time.Hour)); !errors.As(err, &bad) || bad.Msg != "dit probleem is al opgelost" {
		t.Fatalf("resolved problem: %v", err)
	}

	// A problem behind an alert of ClusterForge itself: found by the key of
	// that alert, in each of its three kinds, and its event carries the
	// key, so the notifications file it under the alert.
	for _, prefix := range []string{coreEvent, coreAlarm, coreDown} {
		key := "unit|" + prefix
		cid, opened, err := s.OpenExternal(ctx, External{Source: SourceCore, Key: prefix + key, Name: "Dienst gefaald", Severity: 4})
		if err != nil || !opened {
			t.Fatalf("%s: %v %v", prefix, opened, err)
		}
		got, err := s.CoreProblem(ctx, key, time.Now())
		if err != nil || got != cid {
			t.Fatalf("%s: found %v, want %v (%v)", prefix, got, cid, err)
		}
		// The alert goes out before the list has its problem: an alert of
		// a few minutes ago is still about this problem, one of long ago
		// is not.
		if got, err := s.CoreProblem(ctx, key, time.Now().Add(-CoreListWindow+time.Minute)); err != nil || got != cid {
			t.Fatalf("%s: for an alert of a few minutes ago found %v, want %v (%v)", prefix, got, cid, err)
		}
		if got, err := s.CoreProblem(ctx, key, time.Now().Add(-CoreListWindow-time.Minute)); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: for an alert of long before the problem found %v (%v)", prefix, got, err)
		}
		if _, err := s.SnoozeProblem(ctx, sys, "x", cid, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		var keys []string
		rows, err := pool.Query(ctx, `SELECT payload->>'alert_key' FROM events WHERE action = $1 AND payload->>'problem_id' = $2`, EventProblemSnoozed, cid.String())
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k *string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			if k != nil {
				keys = append(keys, *k)
			}
		}
		rows.Close()
		if !slices.Equal(keys, []string{key}) {
			t.Fatalf("%s: the event carries the keys %v, want %q", prefix, keys, key)
		}
		// Over: an alert from before its end still finds it, so that who
		// asks hears that it is over.
		before := time.Now().Add(-time.Second)
		if _, err := s.ResolveExternal(ctx, SourceCore, prefix+key, "", "", false); err != nil {
			t.Fatal(err)
		}
		if got, err := s.CoreProblem(ctx, key, before); err != nil || got != cid {
			t.Fatalf("%s: after its end found %v, want %v (%v)", prefix, got, cid, err)
		}
		// The same alert again, after that end, is about a new problem,
		// which the list does not have yet. The old one is not its problem:
		// it would say "solved" about something that just failed again.
		after := time.Now().Add(time.Second)
		if got, err := s.CoreProblem(ctx, key, after); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: an alert after the end of the problem found %v (%v)", prefix, got, err)
		}
		again, opened, err := s.OpenExternal(ctx, External{Source: SourceCore, Key: prefix + key, Name: "Dienst gefaald", Severity: 4})
		if err != nil || !opened || again == cid {
			t.Fatalf("%s again: %v %v %v", prefix, again, opened, err)
		}
		if got, err := s.CoreProblem(ctx, key, after); err != nil || got != again {
			t.Fatalf("%s: the new alert found %v, want the new problem %v (%v)", prefix, got, again, err)
		}
		// Both were open around the first alert: the open one goes first.
		if got, err := s.CoreProblem(ctx, key, before); err != nil || got != again {
			t.Fatalf("%s: with a resolved and an open problem found %v, want the open %v (%v)", prefix, got, again, err)
		}
		// An alert of an hour ago, whose problem ended then: the problem of
		// now came long after it and is not found by it.
		if _, err := pool.Exec(ctx, `UPDATE mon_problems SET opened_at = opened_at - interval '1 hour', resolved_at = resolved_at - interval '1 hour' WHERE id = $1`, cid); err != nil {
			t.Fatal(err)
		}
		if got, err := s.CoreProblem(ctx, key, before.Add(-time.Hour)); err != nil || got != cid {
			t.Fatalf("%s: the alert of an hour ago found %v, want its own problem %v (%v)", prefix, got, cid, err)
		}
	}
	if _, err := s.CoreProblem(ctx, "never alerted", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a key the list never had: %v", err)
	}
	if _, err := s.CoreProblem(ctx, "", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty key: %v", err)
	}
	// A problem of a trigger is never found by a key.
	if _, err := s.CoreProblem(ctx, "db-1 down", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a trigger problem by key: %v", err)
	}
}
