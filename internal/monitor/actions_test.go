package monitor

import (
	"context"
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

// TestActions routes problems through alert actions: the first step at
// once, escalation and reminders until the acknowledgement, and the
// follow-up messages only to the channels that heard about the problem.
func TestActions(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	sev := func(n int) *int { return &n }

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} down", Expression: "last(/Ping/icmpping)=0", Severity: sev(4)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} flaky", Expression: "last(/Ping/icmpping)=2", Severity: sev(2)}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "db-1", Address: "192.0.2.20", Mode: "cf", Tags: []Tag{{Tag: "team", Value: "db"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}

	// The migration's default action routes everything; replace it.
	list, err := s.Actions(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Alle problemen" {
		t.Fatalf("default action: %+v %v", list, err)
	}
	if err := s.DeleteAction(ctx, admin, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "bad", Steps: []ActionStep{{AfterMinutes: 5}, {AfterMinutes: 5}}}); err == nil {
		t.Fatal("steps out of order accepted")
	}
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "bad", Conditions: ActionConditions{NameMatch: "("}, Steps: []ActionStep{{}}}); err == nil {
		t.Fatal("bad pattern accepted")
	}
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{
		Name:       "Database team",
		Conditions: ActionConditions{MinSeverity: 4, Tags: []Tag{{Tag: "team", Value: "db"}}, NameMatch: "down$"},
		Steps: []ActionStep{
			{AfterMinutes: 0, Channels: []string{"phone"}},
			{AfterMinutes: 10, RepeatMinutes: 5, Channels: []string{"mail"}},
		},
		OnAck: true,
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(d time.Duration, v string) {
		now = now.Add(d)
		s.Record(ctx, h.ID, "icmpping", now, v, "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	type ev struct {
		notify   bool
		channels []string
	}
	last := func(action string) (ev, int) {
		rows, err := pool.Query(ctx, `SELECT coalesce((payload->>'notify')::boolean, false), coalesce(payload->'channels', '[]'::jsonb), payload ? 'alert_key'
			FROM events WHERE action = $1 ORDER BY ts`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out ev
		n := 0
		for rows.Next() {
			var chans []string
			var keyed bool
			if err := rows.Scan(&out.notify, &chans, &keyed); err != nil {
				t.Fatal(err)
			}
			// Only a problem that an alert of ClusterForge itself opened
			// carries the key of that alert.
			if keyed {
				t.Fatalf("%s of a problem of the engine carries an alert_key", action)
			}
			out.channels = chans
			n++
		}
		return out, n
	}

	// A warning matches no action: no alert.
	step(time.Minute, "2")
	if e, n := last(EventProblemOpened); n != 1 || e.notify {
		t.Fatalf("flaky: %+v %d", e, n)
	}
	// Down matches: the first step goes to the phone only.
	step(time.Minute, "0")
	if e, n := last(EventProblemOpened); n != 2 || !e.notify || !slices.Equal(e.channels, []string{"phone"}) {
		t.Fatalf("down: %+v %d", e, n)
	}
	var probID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_problems WHERE name = 'db-1 down'`).Scan(&probID); err != nil {
		t.Fatal(err)
	}
	test, err := s.TestActions(ctx, probID)
	if err != nil || !slices.Equal(test.Actions, []string{"Database team"}) || test.All || !slices.Equal(test.Channels, []string{"phone"}) {
		t.Fatalf("test: %+v %v", test, err)
	}
	// After ten minutes: escalation to mail, then a reminder every five.
	step(5*time.Minute, "0")
	if _, n := last(EventProblemEscalated); n != 0 {
		t.Fatal("escalated too early")
	}
	step(5*time.Minute, "0")
	if e, n := last(EventProblemEscalated); n != 1 || !slices.Equal(e.channels, []string{"mail"}) {
		t.Fatalf("escalation: %+v %d", e, n)
	}
	step(2*time.Minute, "0")
	if _, n := last(EventProblemEscalated); n != 1 {
		t.Fatal("reminder too early")
	}
	step(3*time.Minute, "0")
	if _, n := last(EventProblemEscalated); n != 2 {
		t.Fatal("no reminder")
	}
	// The acknowledgement stops it and tells both channels.
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", probID, "looking", false); err != nil {
		t.Fatal(err)
	}
	if e, n := last(EventProblemAcked); n != 1 || !e.notify || !sameSet(e.channels, []string{"phone", "mail"}) {
		t.Fatalf("ack: %+v %d", e, n)
	}
	// Every message about the problem names it, so that the notifications
	// file the acknowledgement under the alert it answers.
	for _, action := range []string{EventProblemOpened, EventProblemEscalated, EventProblemAcked} {
		var named, all int
		if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE payload->>'problem_id' = $2), count(*) FROM events WHERE action = $1 AND payload->>'name' = 'db-1 down'`,
			action, probID.String()).Scan(&named, &all); err != nil || all == 0 || named != all {
			t.Fatalf("%s: %d of %d events name the problem (%v)", action, named, all, err)
		}
	}
	step(10*time.Minute, "0")
	if _, n := last(EventProblemEscalated); n != 2 {
		t.Fatal("reminder after ack")
	}
	// Over: the recovery follows the same channels.
	step(time.Minute, "1")
	e, _ := last(EventProblemResolved)
	if !e.notify || !sameSet(e.channels, []string{"phone", "mail"}) {
		t.Fatalf("resolved: %+v", e)
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
