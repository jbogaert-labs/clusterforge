package drp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// assumptions says every assumption in one line: its minutes, and a star
// for one an administrator chose.
func assumptions(list []Assumption) string {
	var l []string
	for _, a := range list {
		t := fmt.Sprintf("%s=%d", a.Key, a.Minutes)
		if a.Changed {
			t += "*"
		}
		l = append(l, t)
	}
	return strings.Join(l, " ")
}

const proposal = "ha=5 move=10 repair=240 stop=5 network=60 bridge=30 boot=15 isolate=15 hardware=4320 install=120 offsite=30 self=60"

// The table of the plan: every key once, with a text that reads in English
// too, and a number an administrator could have typed.
func TestAssumptionsThePlanProposes(t *testing.T) {
	same(t, "the proposal", assumptions(Assumptions(nil).List()), proposal)
	seen := map[string]bool{}
	for _, a := range Assumptions(nil).List() {
		if seen[a.Key] || a.Key == "" || len(a.Key) > 40 {
			t.Errorf("the key %q is empty, too long or listed twice", a.Key)
		}
		seen[a.Key] = true
		if a.DefaultMinutes != a.Minutes || a.DefaultMinutes < 1 || a.DefaultMinutes > MaxAssumedMinutes {
			t.Errorf("%s proposes %d minutes and counts with %d", a.Key, a.DefaultMinutes, a.Minutes)
		}
		if en := locale.Translate("en", a.Label); en == a.Label || en == "" {
			t.Errorf("%s: %q does not read in English", a.Key, a.Label)
		}
	}
	// What was chosen replaces the proposal. A number that cannot be, and a
	// key the plan does not know, change nothing.
	a := Assumptions{AssumeHardware: 10080, AssumeHA: 0, AssumeMove: -3, "coffee": 15}
	if got := []int{a.minutes(AssumeHardware), a.minutes(AssumeHA), a.minutes(AssumeMove), a.minutes("coffee"), a.minutes("")}; !slices.Equal(got, []int{10080, 5, 10, 15, 0}) {
		t.Errorf("minutes: %v", got)
	}
	if got := assumptions(a.List()); !strings.Contains(got, "hardware=10080*") || strings.Contains(got, "coffee") || len(a.List()) != len(proposed) {
		t.Errorf("the list: %s", got)
	}
}

// A recovery counts with what was chosen, and names the assumptions it
// leans on.
func TestRecoverWithChosenAssumptions(t *testing.T) {
	s := newSite().withBackupServer()
	used := func(out Outcome) string { return strings.Join(out.Recovery.Assumptions, " ") }

	// A fire as the plan proposes it: three days for the hardware and two
	// hours to install it.
	out := s.recover(t, ScenarioSite, "", s.facts())
	if got := out.Recovery.Steps[0]; got.Minutes != 4320 || got.Basis != BasisAssumed || got.Assumption != AssumeHardware {
		t.Errorf("the hardware as proposed: %+v", got)
	}
	same(t, "a fire leans on", used(out), "hardware install")
	before := out.Recovery.Minutes

	// The hardware takes a week here and installing it a day: the fire
	// takes that much longer, and nothing else moves.
	s.as = Assumptions{AssumeHardware: 10080, AssumeInstall: 1440}
	out = s.recover(t, ScenarioSite, "", s.facts())
	same(t, "a fire, chosen", strings.Join(strings.Split(steps(out), "\n")[:2], "\n"), `1 manual "Zorg voor nieuwe hardware" 10080m assumed
2 manual "Installeer Proxmox en sluit de opslag aan" 1440m assumed !`)
	if got, want := out.Recovery.Minutes, before+(10080-4320)+(1440-120); got != want {
		t.Errorf("a fire takes %d minutes, want %d", got, want)
	}
	// Installing the hosts is one assumption: ransomware counts with it too.
	out = s.recover(t, ScenarioRansomware, "", s.facts())
	if got := out.Recovery.Steps[2]; got.Minutes != 1440 || got.Assumption != AssumeInstall {
		t.Errorf("installing after ransomware: %+v", got)
	}
	same(t, "ransomware leans on", used(out), "isolate install")

	// A host with a guest Proxmox HA restarts and one on shared storage
	// that is started by hand: both are assumptions, and the second one is
	// that of a node in a step.
	s = newSite().withBackupServer()
	s.guestOf("login-01").HAState = ""
	s.as = Assumptions{AssumeHA: 2, AssumeMove: 25}
	out = s.recover(t, ScenarioHost, s.host("pve3"), s.facts())
	same(t, "a host, chosen", strings.Join(strings.Split(steps(out), "\n")[1:3], "\n"), `2 wait "Wacht tot Proxmox HA klaar is" [clusterforge] {cf-03 ha→pve1} 2m assumed
3 manual "Start login op een host die werkt" [login] {login-01 move 25m assumed} 25m assumed !`)
	same(t, "a host leans on", used(out), "ha move")
	if a := out.Recovery.Steps[2].Assumption; a != "" {
		t.Errorf("the step that starts login names the assumption %q: its duration is that of its nodes", a)
	}
	// The app is back after both: the verdict follows what was chosen.
	same(t, "login", strings.Split(recovered(out), "\n")[0], "login back=3@27m whole=- rto=met loss=none rpo=met")

	// A node that is broken by itself leans on none.
	out = s.recover(t, ScenarioNode, topo.NodeKey(s.id("wiki-01")), s.facts())
	if got := out.Recovery.Assumptions; got == nil || len(got) != 0 {
		t.Errorf("a node leans on %v, want an empty list", got)
	}
	// A power outage leans on starting the hosts. ClusterForge itself gone
	// leans on none while the plan knows which nodes to put back, and on
	// installing it again when it does not.
	same(t, "a power outage leans on", used(s.recover(t, ScenarioPower, "", s.facts())), "boot")
	same(t, "itself leans on", used(s.recover(t, ScenarioSelf, "", s.facts())), "")
	for i := range s.in {
		s.in[i].System = strings.Replace(s.in[i].System, SystemSelf, "", 1)
	}
	s.self = 0
	s.as = Assumptions{AssumeSelf: 45}
	out = s.recover(t, ScenarioSelf, "", s.facts())
	same(t, "itself, unknown where", used(out), "self")
	if got := out.Recovery.Steps[0]; got.Minutes != 45 || got.Basis != BasisAssumed {
		t.Errorf("installing ClusterForge again: %+v", got)
	}
}

// What an administrator chooses is kept, logged and used by every scenario.
func TestSetAssumption(t *testing.T) {
	f := newFixture(t)
	f.site()
	ctx := context.Background()
	f.s.Now = func() time.Time { return noon }
	actor := events.User(f.user)
	list := func() string {
		t.Helper()
		v, err := f.s.Assumptions(ctx)
		if err != nil || v.MaxMinutes != MaxAssumedMinutes {
			t.Fatalf("the list: %+v, %v", v, err)
		}
		return assumptions(v.Assumptions)
	}
	hardware := func() int {
		t.Helper()
		out, err := f.s.Scenario(ctx, ScenarioSite, "")
		if err != nil {
			t.Fatal(err)
		}
		return out.Recovery.Steps[0].Minutes
	}
	same(t, "nothing chosen", list(), proposal)
	if got := hardware(); got != 4320 {
		t.Fatalf("the hardware takes %d minutes before anything was chosen", got)
	}
	logged := len(f.events())

	// A week for the hardware.
	v, err := f.s.SetAssumption(ctx, actor, AssumeHardware, 10080)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "the answer", assumptions(v.Assumptions), strings.Replace(proposal, "hardware=4320", "hardware=10080*", 1))
	same(t, "the list", list(), assumptions(v.Assumptions))
	if got := hardware(); got != 10080 {
		t.Errorf("the hardware takes %d minutes in the scenario, want 10080", got)
	}
	var minutes int
	var by *string
	if err := f.pool.QueryRow(ctx, `SELECT minutes, updated_by::text FROM drp_assumptions WHERE key = 'hardware'`).Scan(&minutes, &by); err != nil || minutes != 10080 || by == nil || *by != f.user.String() {
		t.Errorf("the row: %d by %v, %v", minutes, by, err)
	}
	ev := f.events()
	if len(ev) != logged+1 {
		t.Fatalf("%d events, want one more than %d", len(ev), logged)
	}
	last := ev[len(ev)-1]
	if last.Action != "drp.assumption_updated" || last.SubjectType != "drp" || last.SubjectID != "assumptions" || last.Payload["key"] != "hardware" ||
		last.Payload["minutes"] != float64(10080) || last.Payload["previous"] != float64(4320) || last.Payload["proposed"] != false ||
		last.Payload["label"] != "Voor nieuwe hardware zorgen" || last.ActorID != f.user.String() {
		t.Errorf("the event: %+v", last)
	}

	// The same number again writes and logs nothing.
	if _, err := f.s.SetAssumption(ctx, actor, AssumeHardware, 10080); err != nil || len(f.events()) != logged+1 {
		t.Errorf("the same number again: %v, %d events", err, len(f.events()))
	}
	// Another one, and the first one changed once more.
	if _, err := f.s.SetAssumption(ctx, actor, AssumeHA, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.SetAssumption(ctx, actor, AssumeHardware, MaxAssumedMinutes); err != nil {
		t.Fatal(err)
	}
	same(t, "two chosen", list(), strings.NewReplacer("ha=5", "ha=1*", "hardware=4320", fmt.Sprintf("hardware=%d*", MaxAssumedMinutes)).Replace(proposal))

	// What the plan proposes itself is no choice: the row goes.
	if v, err = f.s.SetAssumption(ctx, actor, AssumeHA, 5); err != nil || strings.Contains(assumptions(v.Assumptions), "ha=5*") {
		t.Errorf("the proposal typed: %s, %v", assumptions(v.Assumptions), err)
	}
	// Back to the proposal.
	if v, err = f.s.ResetAssumption(ctx, actor, AssumeHardware); err != nil {
		t.Fatal(err)
	}
	same(t, "back to the proposal", assumptions(v.Assumptions), proposal)
	var rows int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM drp_assumptions`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d rows are left, %v", rows, err)
	}
	ev = f.events()
	if last = ev[len(ev)-1]; last.Payload["proposed"] != true || last.Payload["minutes"] != float64(4320) || last.Payload["previous"] != float64(MaxAssumedMinutes) {
		t.Errorf("the event of the reset: %+v", last)
	}
	logged = len(ev)
	// Back again changes nothing.
	if _, err := f.s.ResetAssumption(ctx, actor, AssumeHardware); err != nil || len(f.events()) != logged {
		t.Errorf("back again: %v, %d events", err, len(f.events()))
	}
	if got := hardware(); got != 4320 {
		t.Errorf("the hardware takes %d minutes after the reset", got)
	}

	// What is refused: a key the plan does not know, and a duration that
	// cannot be.
	for _, key := range []string{"", "coffee", "Hardware", "hardware "} {
		if _, err := f.s.SetAssumption(ctx, actor, key, 30); !errors.Is(err, ErrNoAssumption) {
			t.Errorf("the key %q: %v", key, err)
		}
		if _, err := f.s.ResetAssumption(ctx, actor, key); !errors.Is(err, ErrNoAssumption) {
			t.Errorf("a reset of the key %q: %v", key, err)
		}
	}
	for _, minutes := range []int{0, -1, MaxAssumedMinutes + 1} {
		var fe *FieldError
		if _, err := f.s.SetAssumption(ctx, actor, AssumeBoot, minutes); !errors.As(err, &fe) {
			t.Errorf("%d minutes: %v", minutes, err)
		}
	}
	if len(f.events()) != logged {
		t.Errorf("a refusal logged: %d events, before %d", len(f.events()), logged)
	}

	// A row of a key the plan no longer knows, and one that holds the
	// proposal, are no choices.
	f.exec(`INSERT INTO drp_assumptions (key, minutes) VALUES ('coffee', 15), ('boot', 15)`)
	same(t, "rows that are no choice", list(), proposal)
}
