package meldknoppen

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// okBus runs every command with success and counts them.
type okBus struct {
	mu   sync.Mutex
	runs int
}

func (b *okBus) Run(_ context.Context, _ uuid.UUID, req protocol.RunRequest) (protocol.RunResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.Op == protocol.RunStart {
		b.runs++
	}
	now := time.Now()
	exit := 0
	return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunOK, StartedAt: now, EndedAt: &now, Exit: &exit}, Output: "ok\n", Offset: 3}, nil
}

func (b *okBus) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.runs
}

// TestPress presses buttons against the real monitoring: what each does,
// that it works once, and what it answers when there is nothing to do.
func TestPress(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := quiet()
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)
	mon := monitor.NewService(pool, ev, log)
	bus := &okBus{}
	mon.SetRemedies(runner, bus, func(context.Context, noderun.Log, uuid.UUID, uuid.UUID) (string, bool, error) {
		return "cfupd-test", true, nil
	})

	s := New(pool, testKey, mon, log)
	on := false
	s.On = func() bool { return on }
	s.Core = func() bool { return true }
	s.Link = func(context.Context) string { return "https://cf.example.com" }
	phone := notify.Channel{Name: "phone", Kind: "ntfy"}

	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	problem := func(id uuid.UUID) monitor.Problem {
		t.Helper()
		p, err := mon.Problem(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// key makes the key of a button as Buttons would.
	key := func(c claim) string {
		t.Helper()
		if c.Expires == 0 {
			c.Expires = time.Now().Add(Valid).Unix()
		}
		k, err := s.token(c)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	// press wants an answer in words and no error.
	press := func(k, want string) {
		t.Helper()
		res, err := s.Press(ctx, k)
		if err != nil || res.Text != want {
			t.Fatalf("pressed: %q %v, want %q", res.Text, err, want)
		}
	}
	const by = "knop in de melding (phone)"
	var refused *Refused
	var uses int

	disk, _, err := mon.OpenExternal(ctx, monitor.External{Source: "test", Key: "disk", Name: "Schijf vol", Severity: 4})
	if err != nil {
		t.Fatal(err)
	}
	ack := key(claim{Op: opAck, Problem: disk.String(), Channel: "phone"})
	snooze := key(claim{Op: opSnooze, Problem: disk.String(), Channel: "phone"})

	// The plugin is off: a good key is no key.
	if _, err := s.Press(ctx, ack); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plugin off: %v", err)
	}
	on = true
	if _, err := s.Press(ctx, "nonsense"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no key: %v", err)
	}
	// Too old: refused, and it stays refused.
	old := key(claim{Op: opAck, Problem: disk.String(), Expires: time.Now().Add(-time.Second).Unix()})
	for range 2 {
		if _, err := s.Press(ctx, old); !errors.Is(err, ErrExpired) {
			t.Fatalf("expired key: %v", err)
		}
	}
	if p := problem(disk); p.AcknowledgedAt != nil || p.SnoozedUntil != nil || len(p.Comments) != 0 {
		t.Fatalf("refused keys changed the problem: %+v", p)
	}
	if n := count(`SELECT count(*) FROM notify_button_uses`); n != 0 {
		t.Fatalf("%d refused keys were recorded as used", n)
	}

	// Quiet for an hour. The key around it has spaces, as a client may add.
	before := time.Now()
	press(" "+snooze+"\n", "Herinneringen 60 minuten stil: Schijf vol")
	p := problem(disk)
	if p.SnoozedUntil == nil || p.SnoozedUntil.Before(before.Add(SnoozeFor-time.Second)) || p.SnoozedUntil.After(time.Now().Add(SnoozeFor+time.Second)) {
		t.Fatalf("quiet until %v", p.SnoozedUntil)
	}
	if len(p.Comments) != 1 || p.Comments[0].User != by || p.AcknowledgedAt != nil {
		t.Fatalf("after the quiet button: %+v", p)
	}
	// Once: the same button again does nothing, and says so.
	press(snooze, "Deze knop is al gebruikt.")
	if p := problem(disk); len(p.Comments) != 1 {
		t.Fatalf("the second press added a comment: %+v", p.Comments)
	}
	if n := count(`SELECT count(*) FROM events WHERE action = $1`, monitor.EventProblemSnoozed); n != 1 {
		t.Fatalf("%d snooze events, want 1", n)
	}

	// Acknowledge: by the button, not by a user.
	press(ack, "Bevestigd: Schijf vol")
	p = problem(disk)
	if p.AcknowledgedAt == nil || p.AcknowledgedBy != "" || len(p.Comments) != 2 || p.Comments[1].User != by || p.ResolvedAt != nil {
		t.Fatalf("after the acknowledge button: %+v", p)
	}
	var who, actor string
	if err := pool.QueryRow(ctx, `SELECT payload->>'by', actor_type FROM events WHERE action = $1`, monitor.EventProblemAcked).Scan(&who, &actor); err != nil || who != by || actor != "system" {
		t.Fatalf("acknowledged by %q as %q (%v)", who, actor, err)
	}
	// The buttons of a later reminder: acknowledged already, so nothing is
	// said a second time, and such a button is not used up.
	press(key(claim{Op: opAck, Problem: disk.String(), Channel: "phone"}), "Al bevestigd: Schijf vol")
	press(key(claim{Op: opSnooze, Problem: disk.String(), Channel: "phone"}), "Al bevestigd: Schijf vol")
	if n := count(`SELECT count(*) FROM events WHERE action = $1`, monitor.EventProblemAcked); n != 1 {
		t.Fatalf("%d acknowledgements, want 1", n)
	}
	if n := count(`SELECT count(*) FROM notify_button_uses`); n != 2 {
		t.Fatalf("%d buttons recorded as used, want 2", n)
	}
	// A button without the name of a channel.
	other, _, err := mon.OpenExternal(ctx, monitor.External{Source: "test", Key: "fan", Name: "Ventilator", Severity: 3})
	if err != nil {
		t.Fatal(err)
	}
	press(key(claim{Op: opAck, Problem: other.String()}), "Bevestigd: Ventilator")
	if p := problem(other); len(p.Comments) != 1 || p.Comments[0].User != "knop in de melding" {
		t.Fatalf("without a channel: %+v", p.Comments)
	}

	// Over: nothing to do. Gone from the list: the same.
	if _, err := mon.ResolveExternal(ctx, "test", "disk", "", "", false); err != nil {
		t.Fatal(err)
	}
	press(key(claim{Op: opAck, Problem: disk.String()}), "Al opgelost: Schijf vol")
	press(key(claim{Op: opRemedy, Problem: disk.String()}), "Al opgelost: Schijf vol")
	press(key(claim{Op: opAck, Problem: uuid.NewString()}), "Dit probleem bestaat niet meer.")
	if _, err := s.Press(ctx, signed(s, []byte(`{"o":"ack","p":"not-an-id","i":"x","e":99999999999}`))); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a key with a broken id: %v", err)
	}

	// An alert of ClusterForge itself: the notification went out before
	// the list had the problem, so its buttons carry the key of the alert.
	unit, _, err := mon.OpenExternal(ctx, monitor.External{Source: monitor.SourceCore, Key: "event:unit|web-1|nginx", Name: "nginx gefaald op web-1", Severity: 4})
	if err != nil {
		t.Fatal(err)
	}
	byKey := s.Buttons(ctx, phone, notify.Message{Event: "node.service_failed_long", Key: "unit|web-1|nginx"})
	if len(byKey) != 2 {
		t.Fatalf("%d buttons on an alert of ClusterForge", len(byKey))
	}
	press(byKey[1].Body, "Herinneringen 60 minuten stil: nginx gefaald op web-1")
	press(byKey[0].Body, "Bevestigd: nginx gefaald op web-1")
	if p := problem(unit); p.AcknowledgedAt == nil || p.SnoozedUntil == nil || len(p.Comments) != 2 {
		t.Fatalf("by the key of the alert: %+v", p)
	}
	// The alert is over: the buttons of its notification say so.
	if _, err := mon.ResolveExternal(ctx, monitor.SourceCore, "event:unit|web-1|nginx", "", "", false); err != nil {
		t.Fatal(err)
	}
	ago := func(d time.Duration) int64 { return time.Now().Add(Valid - d).Unix() }
	press(key(claim{Op: opAck, Key: "unit|web-1|nginx", Expires: ago(30 * time.Second)}), "Al opgelost: nginx gefaald op web-1")
	// The same service fails again and alerts again, with the same key.
	// Until the list has the new problem, the button of the new alert is
	// asked to come again: "solved" would be about the problem of before.
	again := key(claim{Op: opAck, Key: "unit|web-1|nginx"})
	if _, err := s.Press(ctx, again); !errors.As(err, &refused) || refused.Msg != "dit probleem staat nog niet in de lijst; probeer het zo opnieuw" {
		t.Fatalf("pressed for an alert that came again, before the list had it: %v", err)
	}
	second, _, err := mon.OpenExternal(ctx, monitor.External{Source: monitor.SourceCore, Key: "event:unit|web-1|nginx", Name: "nginx gefaald op web-1", Severity: 4})
	if err != nil {
		t.Fatal(err)
	}
	// A button of an alert of hours ago is about the problem of then, not
	// about this one.
	press(key(claim{Op: opSnooze, Key: "unit|web-1|nginx", Expires: ago(3 * time.Hour)}), "Dit probleem is al voorbij.")
	if p := problem(second); p.SnoozedUntil != nil || p.AcknowledgedAt != nil {
		t.Fatalf("a button of hours ago acted on the problem of now: %+v", p)
	}
	press(again, "Bevestigd: nginx gefaald op web-1")
	if p := problem(second); p.AcknowledgedAt == nil {
		t.Fatalf("the button of the new alert, pressed again: %+v", p)
	}
	if p := problem(unit); p.ResolvedAt == nil || len(p.Comments) != 2 {
		t.Fatalf("the problem of before changed: %+v", p)
	}
	// The alert goes out a few seconds before the list has its problem. A
	// press in that time is refused, so the phone keeps the notification,
	// and the button still works afterwards.
	early := key(claim{Op: opAck, Key: "unit|web-2|nginx"})
	uses = count(`SELECT count(*) FROM notify_button_uses`)
	if _, err := s.Press(ctx, early); !errors.As(err, &refused) || refused.Msg != "dit probleem staat nog niet in de lijst; probeer het zo opnieuw" {
		t.Fatalf("pressed before the list had the problem: %v", err)
	}
	if n := count(`SELECT count(*) FROM notify_button_uses`); n != uses {
		t.Fatal("a button that came too early was used up")
	}
	late, _, err := mon.OpenExternal(ctx, monitor.External{Source: monitor.SourceCore, Key: "event:unit|web-2|nginx", Name: "nginx gefaald op web-2", Severity: 4})
	if err != nil {
		t.Fatal(err)
	}
	press(early, "Bevestigd: nginx gefaald op web-2")
	if p := problem(late); p.AcknowledgedAt == nil {
		t.Fatalf("the button that came too early, pressed again: %+v", p)
	}
	// An alert of a while ago that the list never had: nothing to do.
	press(key(claim{Op: opAck, Key: "never listed", Expires: time.Now().Add(Valid - listDelay - time.Second).Unix()}), "Dit probleem is al voorbij.")

	// A remedy. The problem of a trigger on a node, with a command.
	prod := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`)
	node := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-01', 'web', $1) RETURNING id`, prod)
	if err := mon.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	host := one(`SELECT id FROM mon_hosts WHERE node_id = $1`, node)
	tpl := one(`INSERT INTO mon_templates (name) VALUES ('Web') RETURNING id`)
	trig := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'nginx down', 'last(/Web/x)=0') RETURNING id`, tpl)
	cmd := one(`INSERT INTO commands (name, script) VALUES ('Restart nginx', 'systemctl restart nginx') RETURNING id`)
	down := one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity, opened_at) VALUES ($1, $2, 'nginx down', 3, $3) RETURNING id`,
		trig, host, time.Now().Add(-5*time.Minute))
	opened := notify.Message{Event: monitor.EventProblemOpened, Ref: down.String()}

	// No remedy yet: no button, and a key for it is refused.
	if got := s.Buttons(ctx, phone, opened); len(got) != 2 {
		t.Fatalf("%d buttons without a remedy", len(got))
	}
	if _, err := s.Press(ctx, key(claim{Op: opRemedy, Problem: down.String()})); !errors.As(err, &refused) || refused.Msg != "dit probleem heeft geen herstel (meer)" {
		t.Fatalf("remedy button without a remedy: %v", err)
	}
	yes := true
	sys := events.System()
	rem, err := mon.SaveRemedy(ctx, sys, nil, monitor.RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &yes})
	if err != nil {
		t.Fatal(err)
	}
	got := s.Buttons(ctx, phone, opened)
	if len(got) != 3 || got[2].Label != "Herstellen" {
		t.Fatalf("buttons with a remedy that allows it: %+v", got)
	}
	remedy := got[2].Body
	// The administrator took the choice back after the alert went out:
	// refused, nothing ran, and the button is not used up.
	if _, err := mon.SaveRemedy(ctx, sys, &rem.ID, monitor.RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Buttons(ctx, phone, opened); len(got) != 2 {
		t.Fatalf("%d buttons for a remedy that does not allow it", len(got))
	}
	uses = count(`SELECT count(*) FROM notify_button_uses`)
	if _, err := s.Press(ctx, remedy); !errors.As(err, &refused) || refused.Msg != "dit herstel mag niet vanuit een melding gestart worden" {
		t.Fatalf("remedy button on a remedy that does not allow it: %v", err)
	}
	if n := count(`SELECT count(*) FROM notify_button_uses`); n != uses {
		t.Fatalf("a refused button was used up (%d, was %d)", n, uses)
	}
	if n := count(`SELECT count(*) FROM mon_remedy_runs`); n != 0 || bus.count() != 0 {
		t.Fatalf("a refused button ran: %d runs, %d commands", n, bus.count())
	}
	// Allowed again: the same button now starts it, once.
	if _, err := mon.SaveRemedy(ctx, sys, &rem.ID, monitor.RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &yes}); err != nil {
		t.Fatal(err)
	}
	press(remedy, "Herstel gestart: Restart nginx op web-01")
	press(remedy, "Deze knop is al gebruikt.")
	deadline := time.Now().Add(20 * time.Second)
	for count(`SELECT (SELECT count(*) FROM mon_remedy_runs WHERE status = 'running') + (SELECT count(*) FROM jobs WHERE status IN ('queued', 'running'))`) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("remedy still running")
		}
		time.Sleep(50 * time.Millisecond)
	}
	runs, err := mon.RemedyRuns(ctx, 0)
	if err != nil || len(runs) != 1 || runs[0].Via != by || runs[0].Status != "ok" || bus.count() != 1 {
		t.Fatalf("runs: %+v, %d commands (%v)", runs, bus.count(), err)
	}
	// The remedy does not acknowledge: the problem is open as before.
	if p := problem(down); p.AcknowledgedAt != nil || p.ResolvedAt != nil {
		t.Fatalf("after the remedy: %+v", p)
	}

	// What was pressed long ago is forgotten; what could still be pressed
	// a second time is kept.
	if _, err := pool.Exec(ctx, `INSERT INTO notify_button_uses (id, expires_at) VALUES ('long ago', now() - interval '3 days'), ('just over', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	press(key(claim{Op: opSnooze, Problem: down.String()}), "Herinneringen 60 minuten stil: nginx down")
	if n := count(`SELECT count(*) FROM notify_button_uses WHERE id = 'long ago'`); n != 0 {
		t.Fatal("a use from three days ago is still kept")
	}
	if n := count(`SELECT count(*) FROM notify_button_uses WHERE id = 'just over'`); n != 1 {
		t.Fatal("a use of an hour ago is gone")
	}
}
