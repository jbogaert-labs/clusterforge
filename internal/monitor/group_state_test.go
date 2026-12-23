package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// groupLab is a trigger "no ping" on four hosts, evaluated by one or more
// servers on the same database.
type groupLab struct {
	t     *testing.T
	pool  *pgxpool.Pool
	admin events.Actor
	hosts []Host
	now   time.Time
}

func newGroupLab(t *testing.T) (*groupLab, *Service) {
	t.Helper()
	l := &groupLab{t: t, pool: storetest.DB(t), admin: events.Actor{Type: "user", ID: uuid.NewString()}, now: time.Now()}
	ctx := context.Background()
	s := l.server()
	tpl, err := s.CreateTemplate(ctx, l.admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, l.admin, tpl.ID, ItemInput{Key: "icmpping"}); err != nil {
		t.Fatal(err)
	}
	four := 4
	if _, err := s.CreateTrigger(ctx, l.admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: no ping", Expression: "last(/Ping/icmpping)=0", Severity: &four, ManualClose: true}); err != nil {
		t.Fatal(err)
	}
	// Only the actions of the test.
	if _, err := l.pool.Exec(ctx, `DELETE FROM mon_actions`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		h, err := s.CreateHost(ctx, l.admin, HostInput{Name: fmt.Sprintf("pve%d", i), Address: fmt.Sprintf("192.0.2.%d", 30+i), Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLink(ctx, l.admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
		l.hosts = append(l.hosts, h)
	}
	return l, s
}

func (l *groupLab) server() *Service {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(l.pool, events.NewWriter(store.New(l.pool), log), log)
	s.eng.started = l.now.Add(-time.Hour)
	return s
}

func (l *groupLab) action(s *Service, in ActionInput) {
	l.t.Helper()
	if _, err := s.SaveAction(context.Background(), l.admin, nil, in); err != nil {
		l.t.Fatal(err)
	}
}

// run evaluates minutes rounds of a minute with the given ping values.
func (l *groupLab) run(s *Service, minutes int, ping ...string) {
	l.t.Helper()
	ctx := context.Background()
	for range minutes {
		l.now = l.now.Add(time.Minute)
		for i, h := range l.hosts {
			s.Record(ctx, h.ID, "icmpping", l.now, ping[i], "")
		}
		if err := s.Tick(ctx, l.now); err != nil {
			l.t.Fatal(err)
		}
	}
}

func (l *groupLab) events(action string) []map[string]any {
	l.t.Helper()
	rows, err := l.pool.Query(context.Background(), `SELECT payload FROM events WHERE action = $1 ORDER BY id`, action)
	if err != nil {
		l.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var p map[string]any
		if err := rows.Scan(&p); err != nil {
			l.t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func (l *groupLab) problem(s *Service, host Host) uuid.UUID {
	l.t.Helper()
	list, err := s.ListProblems(context.Background(), false, 0)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, p := range list {
		if p.HostID != nil && *p.HostID == host.ID {
			return p.ID
		}
	}
	l.t.Fatalf("no open problem on %s", host.Name)
	return uuid.Nil
}

func ptrTo[T any](v T) *T { return &v }

func channels(p map[string]any) []string {
	var out []string
	list, _ := p["channels"].([]any)
	for _, c := range list {
		out = append(out, c.(string))
	}
	slices.Sort(out)
	return out
}

var mailThenPhone = ActionInput{Name: "On call", OnRecovery: ptrTo(true), Steps: []ActionStep{
	{Channels: []string{"mail"}}, {AfterMinutes: 15, Channels: []string{"phone"}}}}

// Whichever host of a group recovers or is acknowledged first, the group
// goes on escalating for the others.
func TestGroupEscalatesAfterRecovery(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprintf("host %d", i+1), func(t *testing.T) {
			l, s := newGroupLab(t)
			l.action(s, mailThenPhone)
			l.run(s, 3, "0", "0", "0", "0")
			// One recovers, the next is acknowledged.
			if _, err := s.AckProblem(context.Background(), l.admin, nil, "admin", l.problem(s, l.hosts[(i+1)%4]), "", false); err != nil {
				t.Fatal(err)
			}
			ping := []string{"0", "0", "0", "0"}
			ping[i] = "1"
			l.run(s, 20, ping...)
			got := l.events(EventProblemEscalated)
			if len(got) != 1 || got[0]["host"] != "2 hosts" || got[0]["name"] != "no ping" || !slices.Equal(channels(got[0]), []string{"phone"}) {
				t.Fatalf("escalations: %v", got)
			}
			if alert := l.events(EventProblemGrouped); len(alert) != 1 || got[0]["group"] != alert[0]["group"] {
				t.Fatalf("escalation %v does not belong to the alert %v", got, alert)
			}
		})
	}
}

// When every open problem of the group is acknowledged, it is quiet.
func TestGroupAcknowledged(t *testing.T) {
	l, s := newGroupLab(t)
	l.action(s, mailThenPhone)
	l.run(s, 3, "0", "0", "0", "0")
	for _, h := range l.hosts {
		if _, err := s.AckProblem(context.Background(), l.admin, nil, "admin", l.problem(s, h), "", false); err != nil {
			t.Fatal(err)
		}
	}
	l.run(s, 30, "0", "0", "0", "0")
	if got := l.events(EventProblemEscalated); len(got) != 0 {
		t.Fatalf("escalations: %v", got)
	}
}

// The end of a group reaches every channel that heard about it: those of
// later steps, and those of actions that look at a host or a tag.
func TestGroupEndReachesEveryone(t *testing.T) {
	l, s := newGroupLab(t)
	l.action(s, mailThenPhone)
	l.action(s, ActionInput{Name: "Owner", OnRecovery: ptrTo(true), Conditions: ActionConditions{Hosts: []uuid.UUID{l.hosts[2].ID}},
		Steps: []ActionStep{{Channels: []string{"owner"}}}})
	l.action(s, ActionInput{Name: "Much later", OnRecovery: ptrTo(true), Steps: []ActionStep{{AfterMinutes: 600, Channels: []string{"boss"}}}})
	l.action(s, ActionInput{Name: "No end", OnRecovery: ptrTo(false), Steps: []ActionStep{{Channels: []string{"log"}}}})
	l.run(s, 20, "0", "0", "0", "0")
	l.run(s, 1, "1", "1", "1", "1")
	got := l.events(EventGroupResolved)
	if len(got) != 1 || got[0]["notify"] != true || !slices.Equal(channels(got[0]), []string{"mail", "owner", "phone"}) {
		t.Fatalf("end of the group: %v", got)
	}
}

// A group keeps its key when its first host recovered before a restart, and
// goes on where it was.
func TestGroupKeyAfterRestart(t *testing.T) {
	l, s := newGroupLab(t)
	l.action(s, mailThenPhone)
	l.run(s, 5, "0", "0", "0", "0")
	l.run(s, 1, "1", "1", "0", "0")
	s = l.server()
	l.run(s, 20, "1", "1", "0", "0")
	l.run(s, 1, "1", "1", "1", "1")
	alert, esc, end := l.events(EventProblemGrouped), l.events(EventProblemEscalated), l.events(EventGroupResolved)
	if len(alert) != 1 || len(esc) != 1 || len(end) != 1 {
		t.Fatalf("alerts %v, escalations %v, ends %v", alert, esc, end)
	}
	if alert[0]["group"] == "" || alert[0]["group"] != esc[0]["group"] || alert[0]["group"] != end[0]["group"] {
		t.Fatalf("keys %v, %v, %v", alert[0]["group"], esc[0]["group"], end[0]["group"])
	}
}

// Two servers take turns running the engine. What one did, the other knows
// when it takes over again.
func TestTwoServers(t *testing.T) {
	l, a := newGroupLab(t)
	l.action(a, mailThenPhone)
	b := l.server()
	l.run(a, 2, "0", "0", "0", "0")
	l.run(b, 2, "0", "0", "0", "0")
	l.run(b, 1, "1", "1", "1", "1")
	l.run(a, 2, "1", "1", "1", "1")
	if n := len(l.events(EventGroupResolved)); n != 1 {
		t.Fatalf("the end of the group went out %d times", n)
	}
	// Closed through the server that does not run the engine.
	l.run(a, 1, "0", "1", "1", "1")
	if _, err := b.AckProblem(context.Background(), l.admin, nil, "admin", l.problem(b, l.hosts[0]), "known", true); err != nil {
		t.Fatal(err)
	}
	opened := len(l.events(EventProblemOpened))
	l.run(a, 3, "0", "1", "1", "1")
	if n := len(l.events(EventProblemOpened)); n != opened {
		t.Fatalf("the closed problem opened again: %d, was %d", n, opened)
	}
	// After it was OK once, it may.
	l.run(a, 1, "1", "1", "1", "1")
	l.run(a, 1, "0", "1", "1", "1")
	if n := len(l.events(EventProblemOpened)); n != opened+1 {
		t.Fatalf("after OK: %d, was %d", n, opened)
	}
}
