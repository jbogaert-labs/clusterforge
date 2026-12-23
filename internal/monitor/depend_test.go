package monitor

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A trigger is evaluated after the triggers it depends on, also in a chain
// where each waits for one other, and whatever order they come in.
func TestDependencyOrder(t *testing.T) {
	tr := func(name string, deps ...string) subjectTrigger {
		return subjectTrigger{t: &engTrigger{name: name, dependsOn: deps}}
	}
	names := func(list []subjectTrigger) []string {
		out := make([]string, len(list))
		for i, st := range list {
			out[i] = st.t.name
		}
		return out
	}
	for _, c := range []struct {
		name string
		in   []subjectTrigger
		want []string
	}{
		{"nothing depends on anything", []subjectTrigger{tr("b"), tr("a"), tr("c")}, []string{"b", "a", "c"}},
		{"a chain that comes in backwards", []subjectTrigger{tr("top", "middle"), tr("middle", "base"), tr("base")}, []string{"base", "middle", "top"}},
		{"a chain between other triggers", []subjectTrigger{tr("x"), tr("top", "middle"), tr("y"), tr("middle", "base"), tr("base"), tr("z")},
			[]string{"x", "y", "base", "z", "middle", "top"}},
		{"one that waits for two", []subjectTrigger{tr("answer", "service", "state"), tr("state", "cause"), tr("service", "agent"), tr("cause"), tr("agent")},
			[]string{"cause", "agent", "state", "service", "answer"}},
		{"a trigger of another host or template", []subjectTrigger{tr("worker", "service"), tr("service", "agent of the node template")},
			[]string{"service", "worker"}},
		{"a cycle is cut where it closes", []subjectTrigger{tr("a", "b"), tr("b", "a"), tr("c")}, []string{"c", "b", "a"}},
		{"one that names itself", []subjectTrigger{tr("a", "a"), tr("b")}, []string{"b", "a"}},
		{"none", nil, []string{}},
	} {
		got := names(dependencyOrder(c.in))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Two hosts of a role can both bring a trigger with a name: both go
	// before the one that depends on that name.
	got := names(dependencyOrder([]subjectTrigger{tr("top", "base"), tr("base"), tr("base")}))
	if !slices.Equal(got, []string{"base", "base", "top"}) {
		t.Errorf("a name twice: %q", got)
	}
}

// TestDependencyChain runs a chain of three triggers through the engine:
// one alert for one cause, and when the cause recovers the next one in the
// chain alerts, not the last.
func TestDependencyChain(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Chain"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"k.base", "k.middle", "k.top"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: key, Type: "trap", ValueType: "unsigned"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range []TriggerInput{
		{Name: "Base", Expression: "last(/Chain/k.base)=1", Severity: sev(4)},
		{Name: "Middle", Expression: "last(/Chain/k.middle)=1", Severity: sev(3), DependsOn: []string{"Base"}},
		{Name: "Top", Expression: "last(/Chain/k.top)=1", Severity: sev(3), DependsOn: []string{"Middle"}},
	} {
		if _, err := s.CreateTrigger(ctx, admin, tpl.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	// Rewrite the row in the middle, as a new version of a template does:
	// the database then gives it after the trigger that depends on it.
	if _, err := pool.Exec(ctx, `UPDATE mon_triggers SET description = 'rewritten' WHERE name = 'Middle'`); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "app-1", Address: "192.0.2.10", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(base, middle, top string) map[string]Problem {
		t.Helper()
		now = now.Add(time.Minute)
		for key, v := range map[string]string{"k.base": base, "k.middle": middle, "k.top": top} {
			s.Record(ctx, h.ID, key, now, v, "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			out[p.Name] = p
		}
		return out
	}
	waitsFor := func(p Problem, parent string) bool {
		return strings.HasPrefix(p.Suppressed, suppressDepends) && strings.HasSuffix(p.Suppressed, parent)
	}

	// Everything fails at once: only the cause alerts.
	got := step("1", "1", "1")
	if len(got) != 3 || got["Base"].Suppressed != "" || !waitsFor(got["Middle"], "Base") || !waitsFor(got["Top"], "Middle") {
		t.Fatalf("all three fire: %+v", got)
	}
	// A round later nothing changed: the last one keeps waiting.
	got = step("1", "1", "1")
	if len(got) != 3 || got["Base"].Suppressed != "" || !waitsFor(got["Middle"], "Base") || !waitsFor(got["Top"], "Middle") {
		t.Fatalf("a round later: %+v", got)
	}
	// The cause recovers and the rest stays: the middle one alerts now,
	// and the last still waits behind it.
	got = step("0", "1", "1")
	if len(got) != 2 || got["Middle"].Suppressed != "" || !waitsFor(got["Top"], "Middle") {
		t.Fatalf("the cause recovered: %+v", got)
	}
	// A trigger that waits for two: when the one it named recovers while
	// the other is open, it keeps waiting and names that one.
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "Both", Expression: "last(/Chain/k.top)=1", Severity: sev(2), DependsOn: []string{"Base", "Middle"}}); err != nil {
		t.Fatal(err)
	}
	if got = step("1", "1", "1"); !waitsFor(got["Both"], "Base") || got["Base"].Suppressed != "" {
		t.Fatalf("a trigger that waits for two: %+v", got)
	}
	if got = step("0", "1", "1"); !waitsFor(got["Both"], "Middle") || got["Middle"].Suppressed != "" {
		t.Fatalf("the first of the two recovered: %+v", got["Both"])
	}
	// The first one comes back while the one it names is still open: the
	// text stays as it is.
	if got = step("1", "1", "1"); !waitsFor(got["Both"], "Middle") || got["Base"].Suppressed != "" {
		t.Fatalf("the first of the two came back: %+v", got["Both"])
	}
	if _, err := pool.Exec(ctx, `DELETE FROM mon_triggers WHERE name = 'Both'`); err != nil {
		t.Fatal(err)
	}
	// The middle one recovers too: the last one alerts.
	got = step("0", "0", "1")
	if len(got) != 1 || got["Top"].Suppressed != "" {
		t.Fatalf("the middle recovered: %+v", got)
	}
	if got = step("0", "0", "0"); len(got) != 0 {
		t.Fatalf("all recovered: %+v", got)
	}
}
