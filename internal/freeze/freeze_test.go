package freeze

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestStateAt(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	ptr := func(v time.Time) *time.Time { return &v }
	f := Freeze{StartsAt: at(0), EndsAt: at(10)}
	for _, c := range []struct {
		name  string
		f     Freeze
		now   time.Time
		want  string
		until time.Time
	}{
		{"before the start", f, at(-1), StatePlanned, at(10)},
		{"at the start", f, at(0), StateActive, at(10)},
		{"during", f, at(5), StateActive, at(10)},
		{"at the end", f, at(10), StateEnded, at(10)},
		{"after", f, at(11), StateEnded, at(10)},
		{"ended early, before that", Freeze{StartsAt: at(0), EndsAt: at(10), EndedAt: ptr(at(4))}, at(3), StateActive, at(4)},
		{"ended early, after that", Freeze{StartsAt: at(0), EndsAt: at(10), EndedAt: ptr(at(4))}, at(5), StateEnded, at(4)},
		{"withdrawn before its start", Freeze{StartsAt: at(2), EndsAt: at(10), EndedAt: ptr(at(1))}, at(5), StateWithdrawn, at(1)},
		{"withdrawn, seen before its start", Freeze{StartsAt: at(2), EndsAt: at(10), EndedAt: ptr(at(1))}, at(1), StateWithdrawn, at(1)},
	} {
		if got := c.f.StateAt(c.now); got != c.want {
			t.Errorf("%s: state %q, want %q", c.name, got, c.want)
		}
		if got := c.f.Until(); !got.Equal(c.until) {
			t.Errorf("%s: until %v, want %v", c.name, got, c.until)
		}
	}
}

func TestKinds(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range Kinds {
		if k.What == "" || k.Label == "" || seen[k.What] {
			t.Errorf("kind %+v: empty or twice", k)
		}
		// The API translates a text only when it has a space in it.
		if en := locale.Translate("en", k.Label); en == k.Label || !strings.Contains(k.Label, " ") {
			t.Errorf("kind %s: %q has no English", k.What, k.Label)
		}
		seen[k.What] = true
		if Label(k.What) != k.Label {
			t.Errorf("Label(%q) = %q", k.What, Label(k.What))
		}
	}
	if got := DefaultAllow(); len(got) != 1 || got[0] != KEVUpdates {
		t.Errorf("DefaultAllow = %v, want only the updates for exploited vulnerabilities", got)
	}
	if Label("iets-anders") != "iets-anders" {
		t.Error("an unknown kind keeps its own name")
	}
}

type env struct {
	t   *testing.T
	s   *Service
	now time.Time
	who events.Actor
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
	e.s = NewService(pool, events.NewWriter(store.New(pool), log), log)
	e.s.Now = func() time.Time { return e.now }
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (username, password_hash, role) VALUES ('morgan', 'x', 'admin') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.who = events.User(id)
	return e
}

func (e *env) pass(d time.Duration) { e.now = e.now.Add(d) }

func (e *env) in(d time.Duration) time.Time { return e.now.Add(d) }

func (e *env) plan(in Input) Freeze {
	e.t.Helper()
	f, err := e.s.Plan(context.Background(), e.who, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return f
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.s.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) events(action string) int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM events WHERE action = $1`, action)
}

// A freeze that is on holds back the kinds it does not let through, writes
// down once what waited, and lets go when someone ends it.
func TestHold(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	upd, kev := e.s.Gate(Updates), e.s.Gate(KEVUpdates)

	var none *Service
	if why := none.Gate(Updates).Hold(ctx, "media"); why != "" {
		t.Fatalf("a nil service holds back: %q", why)
	}
	if why := (Gate{}).Hold(ctx, "media"); why != "" || (Gate{}).Reason(ctx) != "" {
		t.Fatalf("the zero gate holds back: %q", why)
	}
	if why := upd.Hold(ctx, "media"); why != "" {
		t.Fatalf("without a freeze: %q", why)
	}

	f := e.plan(Input{EndsAt: e.in(14 * 24 * time.Hour), Reason: "  vakantie  "})
	if f.State != StateActive || f.Reason != "vakantie" || f.CreatedBy != "morgan" || len(f.Allow) != 1 || f.Allow[0] != KEVUpdates {
		t.Fatalf("new freeze: %+v", f)
	}
	want := "wijzigingsstop tot " + f.EndsAt.Local().Format("2-1-2006 15:04")
	if why := upd.Hold(ctx, "media"); why != want {
		t.Fatalf("Hold = %q, want %q", why, want)
	}
	if why := upd.Reason(ctx); why != want {
		t.Fatalf("Reason = %q, want %q", why, want)
	}
	if why := kev.Hold(ctx, "media"); why != "" {
		t.Fatalf("updates for exploited vulnerabilities wait by default: %q", why)
	}
	// Reason writes nothing down; Hold once per change.
	e.pass(time.Minute)
	upd.Hold(ctx, "media")
	upd.Hold(ctx, "relay")
	if n := e.count(`SELECT count(*) FROM change_freeze_held`); n != 2 {
		t.Fatalf("%d held rows, want 2", n)
	}
	if n := e.count(`SELECT count(*) FROM change_freeze_held WHERE first_at = last_at`); n != 2 {
		t.Fatalf("a second look within ten minutes was written down: %d rows untouched, want 2", n)
	}
	e.pass(noteEvery)
	upd.Hold(ctx, "media")
	if n := e.count(`SELECT count(*) FROM change_freeze_held WHERE target = 'media' AND last_at > first_at`); n != 1 {
		t.Fatal("a later look did not move last_at")
	}

	// The plugin off: nothing waits, the freeze stays.
	on := true
	e.s.On = func() bool { return on }
	on = false
	if why := upd.Hold(ctx, "media"); why != "" || e.s.Active(ctx) != nil {
		t.Fatalf("with the plugin off: %q", why)
	}
	on = true

	got, err := e.s.Get(ctx, f.ID)
	if err != nil || len(got.Held) != 2 || got.Held[0].Target != "media" || got.Held[0].Label != Label(Updates) {
		t.Fatalf("Get: %+v, %v", got, err)
	}

	e.pass(time.Hour)
	ended, err := e.s.End(ctx, e.who, f.ID)
	if err != nil || ended.State != StateEnded || ended.EndedBy != "morgan" || ended.EndedAt == nil {
		t.Fatalf("End: %+v, %v", ended, err)
	}
	if why := upd.Hold(ctx, "media"); why != "" {
		t.Fatalf("after the end: %q", why)
	}
	if _, err := e.s.End(ctx, e.who, f.ID); !errors.Is(err, ErrOver) {
		t.Fatalf("ending twice: %v", err)
	}
	if _, err := e.s.End(ctx, e.who, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ending an unknown freeze: %v", err)
	}
	if _, err := e.s.Get(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown freeze: %v", err)
	}
	if e.events("change_freeze.planned") != 1 || e.events("change_freeze.ended") != 1 {
		t.Fatal("planning and ending each leave one line in the log")
	}
	// Ended by hand: the round writes no line for the start or for running
	// out.
	e.pass(30 * 24 * time.Hour)
	if err := e.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if e.events("change_freeze.started") != 0 || e.events("change_freeze.finished") != 0 {
		t.Fatal("a freeze that started at once and was ended by hand got a line from the round")
	}
}

// A freeze with nothing let through also holds the updates for exploited
// vulnerabilities; one that lets a kind through does not hold that kind.
func TestAllow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := e.plan(Input{EndsAt: e.in(time.Hour), Allow: []string{}})
	if len(f.Allow) != 0 {
		t.Fatalf("allow = %v", f.Allow)
	}
	if e.s.Gate(KEVUpdates).Hold(ctx, "media") == "" {
		t.Fatal("nothing let through, yet the updates for exploited vulnerabilities go")
	}
	if _, err := e.s.End(ctx, e.who, f.ID); err != nil {
		t.Fatal(err)
	}
	e.plan(Input{EndsAt: e.in(time.Hour), Allow: []string{Firewall, CrowdSec, Firewall}})
	if e.s.Gate(Firewall).Hold(ctx, "pve1") != "" || e.s.Gate(CrowdSec).Reason(ctx) != "" {
		t.Fatal("a kind that is let through waits")
	}
	if e.s.Gate(Updates).Hold(ctx, "media") == "" || e.s.Gate(KEVUpdates).Hold(ctx, "media") == "" {
		t.Fatal("a kind that is not let through goes")
	}
	if a := e.s.Active(ctx).Allow; len(a) != 2 || a[0] != CrowdSec || a[1] != Firewall {
		t.Fatalf("allow = %v, want each kind once, sorted", a)
	}
}

func TestPlanChecksInput(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past, soon := e.in(-time.Hour), e.in(time.Hour)
	all := []string{}
	for _, k := range Kinds {
		all = append(all, k.What)
	}
	for _, c := range []struct {
		name string
		in   Input
		want string
	}{
		{"no end", Input{}, "kies tot wanneer"},
		{"end in the past", Input{EndsAt: past}, "in het verleden"},
		{"end before the start", Input{StartsAt: &soon, EndsAt: e.in(30 * time.Minute)}, "voor het begin"},
		{"too long", Input{EndsAt: e.in((MaxDays*24 + 1) * time.Hour)}, "hoogstens 90 dagen"},
		{"long reason", Input{EndsAt: soon, Reason: strings.Repeat("é", MaxReason+1)}, "hoogstens 200 tekens"},
		{"unknown kind", Input{EndsAt: soon, Allow: []string{"koffie"}}, "onbekende soort wijziging: koffie"},
		{"everything let through", Input{EndsAt: soon, Allow: all}, "houdt niets tegen"},
	} {
		_, err := e.s.Plan(ctx, e.who, c.in)
		var fe *FieldError
		if !errors.As(err, &fe) || !strings.Contains(fe.Msg, c.want) {
			t.Errorf("%s: %v, want a field error with %q", c.name, err, c.want)
			continue
		}
		if en := locale.Translate("en", fe.Msg); en == fe.Msg {
			t.Errorf("%s: %q has no English", c.name, fe.Msg)
		}
	}
	if n := e.count(`SELECT count(*) FROM change_freezes`); n != 0 {
		t.Fatalf("%d freezes saved from wrong input", n)
	}
	// The longest reason and the longest period still pass, and a start in
	// the past is now.
	f := e.plan(Input{StartsAt: &past, EndsAt: e.in(MaxDays * 24 * time.Hour), Reason: strings.Repeat("é", MaxReason)})
	if !f.StartsAt.Equal(e.now) || f.State != StateActive {
		t.Fatalf("a start in the past: %+v", f)
	}
}

// A planned freeze holds nothing until it starts; the round writes one line
// when it starts and one when it runs out, also when two servers look.
func TestPlannedFreeze(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	start := e.in(24 * time.Hour)
	f := e.plan(Input{StartsAt: &start, EndsAt: e.in(72 * time.Hour), Reason: "verbouwing"})
	if f.State != StatePlanned {
		t.Fatalf("state %q", f.State)
	}
	g := e.s.Gate(Upkeep)
	if g.Hold(ctx, "prod") != "" {
		t.Fatal("a planned freeze holds back before its start")
	}
	if err := e.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if e.events("change_freeze.started") != 0 {
		t.Fatal("the line for the start came before the start")
	}

	e.pass(25 * time.Hour)
	// A second server with its own memory.
	other := NewService(e.s.pool, e.s.ev, e.s.log)
	other.Now = e.s.Now
	if g.Hold(ctx, "prod") == "" || other.Gate(Upkeep).Hold(ctx, "prod") == "" {
		t.Fatal("the freeze started, yet maintenance goes")
	}
	for _, s := range []*Service{e.s, other, e.s} {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.events("change_freeze.started"); n != 1 {
		t.Fatalf("%d lines for the start, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM change_freeze_held`); n != 1 {
		t.Fatalf("%d held rows for one change seen by two servers, want 1", n)
	}

	e.pass(48 * time.Hour)
	if g.Hold(ctx, "prod") != "" {
		t.Fatal("the freeze ran out, yet maintenance waits")
	}
	for _, s := range []*Service{other, e.s} {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.events("change_freeze.finished"); n != 1 {
		t.Fatalf("%d lines for running out, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE action = 'change_freeze.finished' AND (payload->>'held')::int = 1`); n != 1 {
		t.Fatal("the line for running out does not say how many changes waited")
	}
	got, err := e.s.Get(ctx, f.ID)
	if err != nil || got.State != StateEnded || got.EndedAt != nil {
		t.Fatalf("after running out: %+v, %v", got, err)
	}
	if _, err := e.s.End(ctx, e.who, f.ID); !errors.Is(err, ErrOver) {
		t.Fatalf("ending a freeze that ran out: %v", err)
	}
}

// Withdrawing a planned freeze: it never starts and gets no line for it.
func TestWithdraw(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	start := e.in(time.Hour)
	f := e.plan(Input{StartsAt: &start, EndsAt: e.in(5 * time.Hour)})
	got, err := e.s.End(ctx, e.who, f.ID)
	if err != nil || got.State != StateWithdrawn {
		t.Fatalf("withdraw: %+v, %v", got, err)
	}
	e.pass(2 * time.Hour)
	if e.s.Gate(Updates).Hold(ctx, "media") != "" {
		t.Fatal("a withdrawn freeze holds back")
	}
	if err := e.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	e.pass(10 * time.Hour)
	if err := e.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if e.events("change_freeze.withdrawn") != 1 || e.events("change_freeze.started") != 0 || e.events("change_freeze.finished") != 0 || e.events("change_freeze.ended") != 0 {
		t.Fatal("a withdrawn freeze leaves one line: withdrawn")
	}
	if _, err := e.s.End(ctx, e.who, f.ID); !errors.Is(err, ErrOver) {
		t.Fatalf("withdrawing twice: %v", err)
	}
}

// The page: the freeze that is on, what is planned, and what is over with
// the changes it held.
func TestOverview(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ov, err := e.s.Overview(ctx)
	if err != nil || ov.Active != nil || len(ov.Planned) != 0 || len(ov.Past) != 0 || len(ov.Kinds) != len(Kinds) || ov.MaxDays != MaxDays {
		t.Fatalf("empty overview: %+v, %v", ov, err)
	}
	old := e.plan(Input{EndsAt: e.in(time.Hour), Reason: "eerste"})
	e.s.Gate(Updates).Hold(ctx, "media")
	e.pass(2 * time.Hour)
	short := e.plan(Input{EndsAt: e.in(24 * time.Hour), Reason: "kort"})
	long := e.plan(Input{EndsAt: e.in(72 * time.Hour), Reason: "lang"})
	start := e.in(100 * time.Hour)
	later := e.plan(Input{StartsAt: &start, EndsAt: e.in(200 * time.Hour), Reason: "later"})
	gone := e.plan(Input{StartsAt: &start, EndsAt: e.in(300 * time.Hour), Reason: "ingetrokken"})
	if _, err := e.s.End(ctx, e.who, gone.ID); err != nil {
		t.Fatal(err)
	}

	// Of two freezes that are on, the longest decides until when.
	if f := e.s.Active(ctx); f == nil || f.ID != long.ID {
		t.Fatalf("active: %+v, want the longest", f)
	}
	ov, err = e.s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Active == nil || ov.Active.ID != long.ID {
		t.Fatalf("overview active: %+v", ov.Active)
	}
	if len(ov.Planned) != 2 || ov.Planned[0].ID != short.ID || ov.Planned[1].ID != later.ID {
		t.Fatalf("planned: %+v", ov.Planned)
	}
	if len(ov.Past) != 2 || ov.Past[0].ID != gone.ID || ov.Past[0].State != StateWithdrawn || ov.Past[1].ID != old.ID || ov.Past[1].State != StateEnded {
		t.Fatalf("past: %+v", ov.Past)
	}
	if h := ov.Past[1].Held; len(h) != 1 || h[0].What != Updates || h[0].Target != "media" {
		t.Fatalf("held of the past freeze: %+v", h)
	}

	// The short one runs out while the long one is still on.
	e.pass(30 * time.Hour)
	if f := e.s.Active(ctx); f == nil || f.ID != long.ID {
		t.Fatalf("active after the short one ran out: %+v", f)
	}
	// Past shows at most pastShown, newest first.
	for i := 0; i < pastShown+2; i++ {
		f := e.plan(Input{EndsAt: e.in(time.Minute)})
		if _, err := e.s.End(ctx, e.who, f.ID); err != nil {
			t.Fatal(err)
		}
		e.pass(time.Second)
	}
	ov, err = e.s.Overview(ctx)
	if err != nil || len(ov.Past) != pastShown {
		t.Fatalf("%d past freezes shown, want %d (%v)", len(ov.Past), pastShown, err)
	}
	for i := 1; i < len(ov.Past); i++ {
		if ov.Past[i].Until().After(ov.Past[i-1].Until()) {
			t.Fatalf("past is not newest first at %d", i)
		}
	}
}

// When the database cannot be read, a freeze that was on stays on.
func TestActiveKeepsMemory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.plan(Input{EndsAt: e.in(10 * time.Hour)})
	e.pass(stale + time.Second)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if e.s.Active(gone) == nil {
		t.Fatal("a failed read let go of the freeze")
	}
	if e.s.Gate(Updates).Hold(gone, "media") == "" {
		t.Fatal("a failed read let the update through")
	}
	// The note is written apart from the request that asked.
	if n := e.count(`SELECT count(*) FROM change_freeze_held`); n != 1 {
		t.Fatalf("%d held rows, want 1", n)
	}
}

// Two freezes that are on at once: a kind waits as long as one of them holds
// it back, and the reason names that one.
func TestTwoFreezes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// The long one lets the updates for exploited vulnerabilities through
	// and the short one does not; the short one lets the agents through.
	long := e.plan(Input{EndsAt: e.in(10 * 24 * time.Hour)})
	short := e.plan(Input{EndsAt: e.in(2 * 24 * time.Hour), Allow: []string{Agents}})
	kev, agents, upd := e.s.Gate(KEVUpdates), e.s.Gate(Agents), e.s.Gate(Updates)

	if why := kev.Hold(ctx, "media"); why != short.Text() {
		t.Fatalf("exploited, held by the short one: %q", why)
	}
	if why := agents.Hold(ctx, ""); why != long.Text() {
		t.Fatalf("agents, held by the long one: %q", why)
	}
	if why := upd.Hold(ctx, "media"); why != long.Text() {
		t.Fatalf("updates, held by both: %q", why)
	}
	for id, want := range map[uuid.UUID]string{short.ID: KEVUpdates, long.ID: Agents + " " + Updates} {
		f, err := e.s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range f.Held {
			got = append(got, h.What)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("held by %s: %v, want %s", id, got, want)
		}
	}

	// The short one runs out: the exploited ones go again.
	e.pass(3 * 24 * time.Hour)
	if why := kev.Hold(ctx, "media"); why != "" {
		t.Fatalf("exploited after the short one: %q", why)
	}
	if why := agents.Reason(ctx); why != long.Text() {
		t.Fatalf("agents after the short one: %q", why)
	}
}

// Wire gives every kind its gate and refuses a kind that nothing asks about.
func TestWire(t *testing.T) {
	var s *Service
	gates := map[string]*Gate{}
	for _, k := range Kinds {
		gates[k.What] = &Gate{}
	}
	if err := s.Wire(gates); err != nil {
		t.Fatal(err)
	}
	for what, g := range gates {
		if g.what != what {
			t.Fatalf("gate of %s asks about %q", what, g.what)
		}
	}
	missing := map[string]*Gate{}
	for what, g := range gates {
		if what != Firewall {
			missing[what] = g
		}
	}
	if err := s.Wire(missing); err == nil || !strings.Contains(err.Error(), Firewall) {
		t.Fatalf("a kind without a gate: %v", err)
	}
	gates["iets-anders"] = &Gate{}
	if err := s.Wire(gates); err == nil || !strings.Contains(err.Error(), "iets-anders") {
		t.Fatalf("an unknown kind: %v", err)
	}
}

// What a change that waits says about it reads in English, also inside the
// sentence of a skipped run.
func TestTextInEnglish(t *testing.T) {
	f := Freeze{EndsAt: time.Date(2027, 1, 12, 8, 30, 0, 0, time.Local)}
	for nl, en := range map[string]string{
		f.Text():                    "change freeze until 12-1-2027 08:30",
		"Overgeslagen: " + f.Text(): "Skipped: change freeze until 12-1-2027 08:30",
		ErrNotFound.Error():         "change freeze not found",
		ErrOver.Error():             "this change freeze is already over",
	} {
		if got := locale.Translate("en", nl); got != en {
			t.Errorf("%q in English: %q, want %q", nl, got, en)
		}
	}
}
