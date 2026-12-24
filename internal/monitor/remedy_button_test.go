package monitor

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestRemedyByButton starts a remedy from the button of a notification.
// Nobody is signed in there, so it only runs for a remedy that allows it,
// and the run keeps where it came from.
func TestRemedyByButton(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// A production cluster: there a remedy never runs by itself, so every
	// run in this test comes from a click or a button.
	prod := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`)
	web1 := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-01', 'web', $1) RETURNING id`, prod)

	s := NewService(pool, ev, log)
	bus := &remedyBus{}
	s.SetRemedies(runner, bus, func(_ context.Context, l noderun.Log, _, _ uuid.UUID) (string, bool, error) {
		l.Logf("snapshot")
		return "cfupd-test", true, nil
	})
	s.nodeRun.Poll = 10 * time.Millisecond
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	host := one(`SELECT id FROM mon_hosts WHERE node_id = $1`, web1)
	tpl := one(`INSERT INTO mon_templates (name) VALUES ('Web') RETURNING id`)
	trig := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'nginx down', 'last(/Web/x)=0') RETURNING id`, tpl)
	cmd := one(`INSERT INTO commands (name, script) VALUES ('Restart nginx', 'systemctl restart nginx') RETURNING id`)
	actor := events.System()
	yes, no := true, false

	// A new remedy does not allow the button unless it says so.
	rem, err := s.SaveRemedy(ctx, actor, nil, RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm"})
	if err != nil || rem.Button {
		t.Fatalf("new remedy: button %v, %v", rem.Button, err)
	}
	problem := one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity, opened_at) VALUES ($1, $2, 'nginx down', 3, $3) RETURNING id`,
		trig, host, time.Now().Add(-5*time.Minute))
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM mon_remedy_runs WHERE status = 'running')
				+ (SELECT count(*) FROM jobs WHERE status IN ('queued', 'running'))`).Scan(&n)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("remedy still running")
	}
	runs := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_remedy_runs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const by = "knop in de melding (phone)"
	var busy *RemedyBusyError

	// Not allowed: refused, nothing recorded, nothing ran.
	if _, err := s.StartRemedyByButton(ctx, problem, by); !errors.As(err, &busy) || busy.Msg != "dit herstel mag niet vanuit een melding gestart worden" {
		t.Fatalf("button on a remedy that does not allow it: %v", err)
	}
	if runs() != 0 || bus.count() != 0 {
		t.Fatalf("a refused button left %d runs and %d commands", runs(), bus.count())
	}
	// A click of someone who is signed in still works, and says nothing
	// about a button.
	run, err := s.StartRemedy(ctx, actor, nil, problem, false)
	if err != nil || run.Via != "" {
		t.Fatalf("click: %+v %v", run, err)
	}
	wait()

	// Allowed: it runs, with the snapshot of the remedy, and keeps where
	// the button was.
	if rem, err = s.SaveRemedy(ctx, actor, &rem.ID, RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &yes}); err != nil || !rem.Button {
		t.Fatalf("allow the button: %+v %v", rem, err)
	}
	if got, err := s.ProblemRemedy(ctx, problem); err != nil || !got.Button {
		t.Fatalf("remedy of the problem: %+v %v", got, err)
	}
	run, err = s.StartRemedyByButton(ctx, problem, by)
	if err != nil || run.Status != "running" || run.Via != by || run.Command != "Restart nginx" || run.HostName != "web-01" {
		t.Fatalf("button: %+v %v", run, err)
	}
	wait()
	if bus.count() != 2 {
		t.Fatalf("%d commands ran, want 2", bus.count())
	}
	list, err := s.RemedyRuns(ctx, 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("runs: %+v %v", list, err)
	}
	// Newest first: the button, then the click.
	if list[0].Via != by || list[0].Status != "ok" || list[0].Snapshot != "cfupd-test" || list[1].Via != "" {
		t.Fatalf("runs: %+v", list)
	}
	var requested *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT requested_by FROM mon_remedy_runs WHERE id = $1`, list[0].ID).Scan(&requested); err != nil || requested != nil {
		t.Fatalf("a run by button names the user %v (%v)", requested, err)
	}
	// The logbook says where each run came from.
	rows, err := pool.Query(ctx, `SELECT coalesce(payload->>'via', '') FROM events WHERE action = $1 ORDER BY ts`, EventRemedyRan)
	if err != nil {
		t.Fatal(err)
	}
	var via []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		via = append(via, v)
	}
	rows.Close()
	if len(via) != 2 || via[0] != "" || via[1] != by {
		t.Fatalf("events say %q", via)
	}

	// Saved again without the choice: off again, as for the snapshot a
	// missing value is the safe one.
	if rem, err = s.SaveRemedy(ctx, actor, &rem.ID, RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm"}); err != nil || rem.Button {
		t.Fatalf("saved without the choice: %+v %v", rem, err)
	}
	if rem, err = s.SaveRemedy(ctx, actor, &rem.ID, RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &no}); err != nil || rem.Button {
		t.Fatalf("turned off: %+v %v", rem, err)
	}
	if _, err := s.StartRemedyByButton(ctx, problem, by); !errors.As(err, &busy) {
		t.Fatalf("button after it was turned off: %v", err)
	}
	// A problem without a remedy.
	other := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'disk full', 'last(/Web/y)=0') RETURNING id`, tpl)
	bare := one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity) VALUES ($1, $2, 'disk full', 3) RETURNING id`, other, host)
	if _, err := s.StartRemedyByButton(ctx, bare, by); !errors.Is(err, ErrNotFound) {
		t.Fatalf("problem without a remedy: %v", err)
	}
	if runs() != 2 {
		t.Fatalf("%d runs, want 2", runs())
	}
}
