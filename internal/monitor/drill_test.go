package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The weekly moment: the last one at or before now, and the one after.
func TestDrillMoments(t *testing.T) {
	brussels, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Skip("no time zone data")
	}
	old := serverZone
	serverZone = func() *time.Location { return brussels }
	t.Cleanup(func() { serverZone = old })
	at := func(v string) time.Time {
		t.Helper()
		tm, err := time.ParseInLocation("2006-01-02 15:04", v, brussels)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	monday := DrillSettings{Weekday: 1, Time: "09:00"}
	for _, tc := range []struct {
		name       string
		st         DrillSettings
		now        time.Time
		last, next string
	}{
		// 2026-12-21 is a Monday.
		{"the moment itself", monday, at("2026-12-21 09:00"), "2026-12-21 09:00", "2026-12-28 09:00"},
		{"a minute before", monday, at("2026-12-21 08:59"), "2026-12-14 09:00", "2026-12-21 09:00"},
		{"later that day", monday, at("2026-12-21 17:30"), "2026-12-21 09:00", "2026-12-28 09:00"},
		{"the Sunday after", monday, at("2026-12-27 23:59"), "2026-12-21 09:00", "2026-12-28 09:00"},
		{"across the new year", DrillSettings{Weekday: 4, Time: "23:30"}, at("2027-01-02 10:00"), "2026-12-31 23:30", "2027-01-07 23:30"},
		{"Sunday is day 0", DrillSettings{Weekday: 0, Time: "00:00"}, at("2026-12-23 12:00"), "2026-12-20 00:00", "2026-12-27 00:00"},
		// The clock goes forward on 2027-03-28 and back on 2026-10-25: the
		// drill stays at nine on the wall clock.
		{"into summer time", monday, at("2027-03-24 12:00"), "2027-03-22 09:00", "2027-03-29 09:00"},
		{"out of summer time", monday, at("2026-10-21 12:00"), "2026-10-19 09:00", "2026-10-26 09:00"},
	} {
		last, err := tc.st.moment(tc.now)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		next, err := tc.st.next(tc.now)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !last.Equal(at(tc.last)) || !next.Equal(at(tc.next)) {
			t.Errorf("%s: last %s, next %s; want %s and %s", tc.name, last.Format("2006-01-02 15:04"), next.Format("2006-01-02 15:04"), tc.last, tc.next)
		}
	}
	// A zone of its own: nine in the morning there, whatever the server has.
	tokyo := DrillSettings{Weekday: 1, Time: "09:00", Timezone: "Asia/Tokyo"}
	last, err := tokyo.moment(at("2026-12-21 08:00"))
	if err != nil {
		t.Fatal(err)
	}
	if want := at("2026-12-21 01:00"); !last.Equal(want) {
		t.Errorf("Tokyo: %s, want %s", last.In(brussels).Format("2006-01-02 15:04"), want.Format("2006-01-02 15:04"))
	}
	// The day of the week is that of the zone the settings are in: Sunday
	// afternoon in Brussels is Monday already in Tokyo.
	early := DrillSettings{Weekday: 1, Time: "00:30", Timezone: "Asia/Tokyo"}
	if last, err = early.moment(at("2026-12-20 17:00")); err != nil {
		t.Fatal(err)
	}
	if want := at("2026-12-20 16:30"); !last.Equal(want) {
		t.Errorf("Monday in Tokyo: %s, want %s", last.In(brussels).Format("2006-01-02 15:04"), want.Format("2006-01-02 15:04"))
	}
	// Settings that cannot hold give no moment.
	for _, bad := range []DrillSettings{{Weekday: 1, Time: "9 uur"}, {Weekday: 1, Time: "09:00", Timezone: "Mars/Olympus"}} {
		if _, err := bad.moment(at("2026-12-21 08:00")); err == nil {
			t.Errorf("%+v gave a moment", bad)
		}
	}
}

type drillWorld struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	admin events.Actor
	on    bool
	now   time.Time
}

// newDrillWorld is a monitoring whose clock the test moves, with the server
// on UTC and one alert action: high and up goes to ntfy at once, and to
// telegram after half an hour without an acknowledgement, again every half
// hour.
func newDrillWorld(t *testing.T) *drillWorld {
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	w := &drillWorld{t: t, ctx: context.Background(), s: NewService(pool, events.NewWriter(store.New(pool), log), log),
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
	// A Wednesday at noon, well away from a change of the day or the week.
	w.now = time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	w.s.eng.started = w.now.Add(-time.Hour)
	zone, clock := serverZone, drillNow
	serverZone = func() *time.Location { return time.UTC }
	drillNow = func() time.Time { return w.now }
	t.Cleanup(func() { serverZone, drillNow = zone, clock })
	w.s.SetDrill(func() bool { return w.on })
	list, err := w.s.Actions(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if err := w.s.DeleteAction(w.ctx, w.admin, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.s.SaveAction(w.ctx, w.admin, nil, ActionInput{Name: "Hoog en ramp", Conditions: ActionConditions{MinSeverity: 4},
		Steps: []ActionStep{{AfterMinutes: 0, Channels: []string{"ntfy"}}, {AfterMinutes: 30, RepeatMinutes: 30, Channels: []string{"telegram"}}}, OnAck: true}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *drillWorld) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.s.pool.Exec(w.ctx, q, args...); err != nil {
		w.t.Fatal(err)
	}
}

// round moves the clock and runs a round of the engine.
func (w *drillWorld) round(d time.Duration) {
	w.t.Helper()
	w.now = w.now.Add(d)
	if err := w.s.Tick(w.ctx, w.now); err != nil {
		w.t.Fatal(err)
	}
}

// to moves the clock to at in rounds of step, so the reminders of the alert
// actions go out on the way as they would.
func (w *drillWorld) to(at time.Time, step time.Duration) {
	w.t.Helper()
	for w.now.Add(step).Before(at) {
		w.round(step)
	}
	w.round(at.Sub(w.now))
}

func (w *drillWorld) save(st DrillSettings) Drill {
	w.t.Helper()
	d, err := w.s.SaveDrillSettings(w.ctx, w.admin, st)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

func (w *drillWorld) drill() Drill {
	w.t.Helper()
	d, err := w.s.Drill(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

// runs gives the drills, the newest first, each as "planned|by hand
// outcome[ by who][ after N min] steps N".
func (w *drillWorld) runs() []string {
	w.t.Helper()
	out := []string{}
	for _, r := range w.drill().Runs {
		line := "by hand"
		if r.Planned {
			line = "planned"
		}
		outcome := r.Outcome
		if outcome == "" {
			outcome = "running"
		}
		line += " " + outcome
		if r.AcknowledgedBy != "" {
			line += " by " + r.AcknowledgedBy
		}
		if r.AckSeconds != nil {
			line += " after " + (time.Duration(*r.AckSeconds) * time.Second).String()
		}
		out = append(out, line+" steps "+strings.TrimSpace(strings.Repeat("I", r.Steps)+" "))
	}
	return out
}

func (w *drillWorld) same(what string, got, want []string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

// open gives the open problems of the drill by key: "name|severity|why no
// alert".
func (w *drillWorld) open() map[string]string {
	w.t.Helper()
	rows, err := w.s.pool.Query(w.ctx, `SELECT source_key, name, severity, suppressed, no_end, host_id IS NULL AND cluster_id IS NULL FROM mon_problems
		WHERE source = $1 AND resolved_at IS NULL`, SourceDrill)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, name, supp string
		var sev int16
		var noEnd, own bool
		if err := rows.Scan(&key, &name, &sev, &supp, &noEnd, &own); err != nil {
			w.t.Fatal(err)
		}
		if !noEnd || !own {
			w.t.Errorf("problem %s: no end %v, about ClusterForge itself %v; a drill is no downtime of anything", key, noEnd, own)
		}
		out[key] = name + "|" + string(rune('0'+sev)) + "|" + supp
	}
	return out
}

// problem gives the id of the open drill problem.
func (w *drillWorld) problem() uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.s.pool.QueryRow(w.ctx, `SELECT id FROM mon_problems WHERE source = $1 AND source_key = $2 AND resolved_at IS NULL`, SourceDrill, drillKey).Scan(&id); err != nil {
		w.t.Fatalf("no open drill problem: %v", err)
	}
	return id
}

// alerts gives what the monitoring wrote about the problems of the drill,
// oldest first: "event[ step N][ reminder] -> channels[ (reason)][ [note]]",
// where the channels are "-" for an event that notifies nobody and the
// note is what the message that it is over adds.
func (w *drillWorld) alerts() []string {
	w.t.Helper()
	rows, err := w.s.pool.Query(w.ctx, `SELECT action, payload FROM events
		WHERE action IN ('monitor.problem_opened', 'monitor.problem_escalated', 'monitor.problem_acked', 'monitor.problem_resolved')
			AND payload->>'name' ILIKE '%oefening%' ORDER BY id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var action string
		var raw []byte
		if err := rows.Scan(&action, &raw); err != nil {
			w.t.Fatal(err)
		}
		p := map[string]any{}
		if err := json.Unmarshal(raw, &p); err != nil {
			w.t.Fatal(err)
		}
		line := strings.TrimPrefix(action, "monitor.problem_")
		if step, ok := p["step"].(float64); ok {
			line += " step " + string(rune('0'+int(step)))
		}
		if b, _ := p["reminder"].(bool); b {
			line += " reminder"
		}
		to := "-"
		if b, _ := p["notify"].(bool); b {
			var chans []string
			list, _ := p["channels"].([]any)
			for _, c := range list {
				chans = append(chans, c.(string))
			}
			slices.Sort(chans)
			to = strings.Join(chans, "+")
			if len(chans) == 0 {
				to = "all"
			}
		}
		line += " -> " + to
		if why, _ := p["reason"].(string); why != "" {
			line += " (" + why + ")"
		}
		if note, _ := p["note"].(string); note != "" {
			line += " [" + note + "]"
		}
		out = append(out, line)
	}
	return out
}

// audit gives the events of the drill itself, oldest first.
func (w *drillWorld) audit() []string {
	w.t.Helper()
	rows, err := w.s.pool.Query(w.ctx, `SELECT action || ' ' || coalesce(payload->>'planned', payload->>'outcome', payload->>'time', '') || coalesce(' ' || (payload->>'by'), '')
		FROM events WHERE action LIKE 'monitor.drill_%' ORDER BY id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(line))
	}
	return out
}

// kept gives what the event log keeps of the n-th event with this action,
// as JSON with its keys in order.
func (w *drillWorld) kept(action string, n int) string {
	w.t.Helper()
	var raw []byte
	if err := w.s.pool.QueryRow(w.ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id OFFSET $2 LIMIT 1`, action, n).Scan(&raw); err != nil {
		w.t.Fatalf("event %d of %s: %v", n, action, err)
	}
	p := map[string]any{}
	if err := json.Unmarshal(raw, &p); err != nil {
		w.t.Fatal(err)
	}
	out, err := json.Marshal(p)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(out)
}

func (w *drillWorld) ack(user string, close bool) {
	w.t.Helper()
	if _, err := w.s.AckProblem(w.ctx, w.admin, nil, user, w.problem(), "", close); err != nil {
		w.t.Fatal(err)
	}
}

// The settings of the drill: what holds until someone saves, what is
// refused, and what the page gets.
func TestDrillSettings(t *testing.T) {
	w := newDrillWorld(t)
	d := w.drill()
	if d.Enabled || d.NextAt != nil || d.Settings != DefaultDrillSettings || d.Zone != "UTC" || len(d.Runs) != 0 {
		t.Fatalf("before anything: %+v", d)
	}
	if want := (DrillSettings{Weekday: 1, Time: "09:00", Severity: 4, WaitMinutes: 240}); DefaultDrillSettings != want {
		t.Errorf("defaults: %+v", DefaultDrillSettings)
	}
	// The alert actions a drill of this severity goes through.
	w.same("actions of a high drill", d.Actions, []string{"Hoog en ramp"})
	if d.AllChannels {
		t.Error("all channels with an action defined")
	}

	for _, bad := range []DrillSettings{
		{Weekday: 7, Time: "09:00", Severity: 4, WaitMinutes: 240},
		{Weekday: -1, Time: "09:00", Severity: 4, WaitMinutes: 240},
		{Weekday: 1, Time: "24:00", Severity: 4, WaitMinutes: 240},
		{Weekday: 1, Time: "", Severity: 4, WaitMinutes: 240},
		{Weekday: 1, Time: "09:00", Timezone: "Mars/Olympus", Severity: 4, WaitMinutes: 240},
		{Weekday: 1, Time: "09:00", Severity: 1, WaitMinutes: 240},
		{Weekday: 1, Time: "09:00", Severity: 6, WaitMinutes: 240},
		{Weekday: 1, Time: "09:00", Severity: 4, WaitMinutes: 14},
		{Weekday: 1, Time: "09:00", Severity: 4, WaitMinutes: 1441},
	} {
		var v *ValidationError
		if _, err := w.s.SaveDrillSettings(w.ctx, w.admin, bad); !errors.As(err, &v) {
			t.Errorf("%+v was saved (%v)", bad, err)
		}
	}
	if got := w.drill().Settings; got != DefaultDrillSettings {
		t.Fatalf("a refused save changed the settings: %+v", got)
	}
	// The bounds themselves hold.
	for _, good := range []DrillSettings{
		{Weekday: 0, Time: "00:00", Severity: 2, WaitMinutes: 15},
		{Weekday: 6, Time: "23:59", Timezone: "Asia/Tokyo", Severity: 5, WaitMinutes: 1440},
	} {
		if err := good.validate(); err != nil {
			t.Errorf("%+v was refused: %v", good, err)
		}
	}

	// Saved with the plugin off: kept, and nothing counts yet.
	st := DrillSettings{Weekday: 5, Time: "16:30", Timezone: "Europe/Brussels", Severity: 3, WaitMinutes: 15}
	d = w.save(st)
	if d.Settings != st || d.Zone != "Europe/Brussels" || d.Enabled || d.NextAt != nil {
		t.Fatalf("saved: %+v", d)
	}
	// No action takes an average problem about ClusterForge itself: the
	// page can say that the drill would reach nobody.
	w.same("actions of an average drill", d.Actions, []string{})
	var n int
	if err := w.s.pool.QueryRow(w.ctx, `SELECT count(*) FROM mon_settings WHERE key = $1`, drillFromKey).Scan(&n); err != nil || n != 0 {
		t.Errorf("the weekly moments count with the plugin off (%d, %v)", n, err)
	}
	w.same("audit", w.audit(), []string{"monitor.drill_saved 16:30"})
	if got, want := w.kept(EventDrillSaved, 0), `{"severity":3,"time":"16:30","timezone":"Europe/Brussels","wait_minutes":15,"weekday":5}`; got != want {
		t.Errorf("the event of the save keeps %s, want %s", got, want)
	}

	// The plugin on: the page says when the next drill is. Wednesday noon
	// UTC is 13:00 in Brussels, so Friday 16:30 there is in two days.
	w.on = true
	d = w.drill()
	if want := time.Date(2027, 1, 8, 15, 30, 0, 0, time.UTC); !d.Enabled || d.NextAt == nil || !d.NextAt.Equal(want) {
		t.Fatalf("next: %+v, want %s", d.NextAt, want)
	}
	// Without any alert action a problem goes to every channel.
	list, err := w.s.Actions(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if err := w.s.DeleteAction(w.ctx, w.admin, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	if d = w.drill(); !d.AllChannels || len(d.Actions) != 0 {
		t.Errorf("without actions: all channels %v, actions %q", d.AllChannels, d.Actions)
	}
}

// A drill from its weekly moment to its acknowledgement, and one that
// nobody acknowledges.
func TestDrillRuns(t *testing.T) {
	w := newDrillWorld(t)
	// Thursday 09:00, the day after the test starts.
	st := DrillSettings{Weekday: 4, Time: "09:00", Severity: 4, WaitMinutes: 120}
	first := time.Date(2027, 1, 7, 9, 0, 0, 0, time.UTC)
	w.save(st)

	// The plugin off: nothing happens at the moment of the drill.
	w.to(first.Add(time.Minute), time.Hour)
	w.same("with the plugin off", w.runs(), []string{})
	if len(w.open()) != 0 {
		t.Fatalf("a problem with the plugin off: %v", w.open())
	}
	// Turned on an hour after that moment: the weekly moments count from
	// here, so the one that passed starts nothing.
	w.to(first.Add(time.Hour), time.Hour)
	w.on = true
	w.round(time.Minute)
	w.round(time.Minute)
	w.same("turned on after the moment", w.runs(), []string{})

	// A week later, a minute before: nothing yet. At the moment: the drill.
	second := first.AddDate(0, 0, 7)
	w.to(second.Add(-time.Minute), 6*time.Hour)
	w.same("a minute before", w.runs(), []string{})
	w.round(time.Minute)
	w.same("at the moment", w.runs(), []string{"planned running steps I"})
	if got, want := w.open(), map[string]string{drillKey: drillName + "|4|"}; len(got) != 1 || got[drillKey] != want[drillKey] {
		t.Fatalf("open: %v", got)
	}
	// It went the way of a real high problem: the first step of the action.
	w.same("first alert", w.alerts(), []string{"opened -> ntfy"})
	run := w.drill().Runs[0]
	if !run.StartedAt.Equal(second) || run.Severity != 4 || run.WaitMinutes != 120 || run.ProblemID == nil || *run.ProblemID != w.problem() || run.EndedAt != nil {
		t.Fatalf("the run: %+v", run)
	}
	// The same moment starts no second drill.
	w.round(time.Minute)
	w.round(10 * time.Minute)
	w.same("still one", w.runs(), []string{"planned running steps I"})

	// Nobody acknowledges: after half an hour the second step of the
	// action, as for any problem.
	w.to(second.Add(31*time.Minute), 5*time.Minute)
	w.same("escalated", w.alerts(), []string{"opened -> ntfy", "escalated step 2 -> telegram"})
	// Someone acknowledges it, 40 minutes in: the drill is over at once,
	// without waiting for the engine, and the channels that heard of it
	// hear how it ended.
	w.to(second.Add(40*time.Minute), time.Minute)
	w.ack("morgan", false)
	w.same("acknowledged", w.runs(), []string{"planned acknowledged by morgan after 40m0s steps II"})
	if len(w.open()) != 0 {
		t.Fatalf("open after the acknowledgement: %v", w.open())
	}
	first1 := []string{
		"opened -> ntfy", "escalated step 2 -> telegram", "acked -> ntfy+telegram",
		"resolved -> ntfy+telegram (bevestigd door morgan na 40 min) [De oefening is bevestigd door morgan na 40 min.]",
	}
	w.same("alerts of the first drill", w.alerts(), first1)
	run = w.drill().Runs[0]
	if run.EndedAt == nil || !run.EndedAt.Equal(w.now) {
		t.Errorf("ended at %v, want %s", run.EndedAt, w.now)
	}
	// What the event log keeps of it.
	if got, want := w.kept(EventDrillStarted, 0), `{"planned":true,"problem_id":"`+run.ProblemID.String()+`","severity":4,"wait_minutes":120}`; got != want {
		t.Errorf("the event of the start keeps %s, want %s", got, want)
	}
	if got, want := w.kept(EventDrillEnded, 0), `{"by":"morgan","minutes":40,"outcome":"acknowledged","steps":2}`; got != want {
		t.Errorf("the event of the end keeps %s, want %s", got, want)
	}
	// The engine finds nothing left to end.
	w.round(time.Minute)
	w.same("after the next look", w.runs(), []string{"planned acknowledged by morgan after 40m0s steps II"})
	w.same("alerts after the next look", w.alerts(), first1)
	// No reminder after the end.
	w.to(second.Add(3*time.Hour), 10*time.Minute)
	if got := w.alerts(); len(got) != 4 {
		t.Errorf("alerts after the drill ended: %q", got)
	}

	// The week after, nobody acknowledges. The reminders go on, and when
	// the wait is over the drill ends as missed and a problem says so,
	// without an alert of its own.
	third := second.AddDate(0, 0, 7)
	w.to(third, 6*time.Hour)
	w.same("third week", w.runs()[:1], []string{"planned running steps I"})
	w.to(third.Add(119*time.Minute), 5*time.Minute)
	w.same("a minute before the wait is over", w.runs()[:1], []string{"planned running steps II"})
	w.round(time.Minute)
	w.same("missed", w.runs(), []string{"planned missed steps II", "planned acknowledged by morgan after 40m0s steps II"})
	open := w.open()
	if len(open) != 1 || open[drillMissedKey] != drillMissedName+"|2|"+drillMissedQuiet {
		t.Fatalf("open after a missed drill: %v", open)
	}
	w.same("alerts of the missed drill", w.alerts()[4:], []string{
		// The second step after half an hour and its reminder every half
		// hour after that; at two hours the drill ends, before a reminder.
		"opened -> ntfy", "escalated step 2 -> telegram", "escalated step 2 reminder -> telegram", "escalated step 2 reminder -> telegram",
		"resolved -> ntfy+telegram (niet bevestigd binnen 120 minuten) [Niemand bevestigde de oefening binnen 120 minuten: de meldketen is niet bewezen.]",
		"opened -> -",
	})
	var detail string
	if err := w.s.pool.QueryRow(w.ctx, `SELECT last_value FROM mon_problems WHERE source = $1 AND source_key = $2 AND resolved_at IS NULL`, SourceDrill, drillMissedKey).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if want := "De oefening van 2027-01-21 09:00 is niet bevestigd binnen 120 minuten. Kijk na of je meldingen aankomen: Monitoring → Alarmacties toont wat er verstuurd is"; detail != want {
		t.Errorf("detail of the missed drill:\n %s\n %s", detail, want)
	}
	if got, want := w.kept(EventDrillEnded, 1), `{"minutes":120,"outcome":"missed","steps":2}`; got != want {
		t.Errorf("the event of a missed drill keeps %s, want %s", got, want)
	}
	// The problem of the missed drill gets no reminders either.
	w.to(third.Add(6*time.Hour), 30*time.Minute)
	if got := w.alerts(); len(got) != 10 {
		t.Errorf("alerts after the missed drill: %q", got)
	}

	// A drill by hand, next to the weekly ones, acknowledged with the
	// button in the notification and closed at once: the chain is proven
	// again, so the problem of the missed drill ends.
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	w.same("by hand", w.runs()[:1], []string{"by hand running steps I"})
	var v *ValidationError
	if _, err := w.s.StartDrill(w.ctx, w.admin); !errors.As(err, &v) {
		t.Errorf("a second drill while one runs: %v", err)
	}
	w.round(2 * time.Minute)
	// Acknowledging the problem of the missed drill is not acknowledging
	// the drill that runs.
	var marker uuid.UUID
	if err := w.s.pool.QueryRow(w.ctx, `SELECT id FROM mon_problems WHERE source = $1 AND source_key = $2 AND resolved_at IS NULL`, SourceDrill, drillMissedKey).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.AckProblem(w.ctx, w.admin, nil, "morgan", marker, "", false); err != nil {
		t.Fatal(err)
	}
	w.same("after acknowledging the missed one", w.runs()[:1], []string{"by hand running steps I"})
	before := len(w.alerts())
	w.ack("knop in de melding (ntfy)", true)
	w.same("by hand, acknowledged", w.runs()[:2], []string{"by hand acknowledged by knop in de melding (ntfy) after 2m0s steps I", "planned missed steps II"})
	if len(w.open()) != 0 {
		t.Fatalf("open after a drill that was acknowledged: %v", w.open())
	}
	// Closed by hand: that message is the end, no second one follows. The
	// problem of the missed drill never alerted and ends without one too.
	w.same("alerts of a drill closed by hand", w.alerts()[before:], []string{
		"acked -> ntfy", "resolved -> - (een latere oefening is bevestigd)",
	})
	w.round(time.Minute)
	w.same("events of the drill", w.audit(), []string{
		"monitor.drill_saved 09:00",
		"monitor.drill_started true", "monitor.drill_ended acknowledged morgan",
		"monitor.drill_started true", "monitor.drill_ended missed",
		"monitor.drill_started false", "monitor.drill_ended acknowledged knop in de melding (ntfy)",
	})
}

// When the drill starts and when it does not: late after ClusterForge was
// down, a moment that passed before the settings were saved, the plugin
// turned off while a drill runs.
func TestDrillPlanning(t *testing.T) {
	w := newDrillWorld(t)
	w.on = true
	st := DrillSettings{Weekday: 4, Time: "09:00", Severity: 4, WaitMinutes: 60}
	first := time.Date(2027, 1, 7, 9, 0, 0, 0, time.UTC)
	w.round(time.Minute)
	w.save(st)

	// ClusterForge was down at the moment and is back within three hours:
	// the drill comes then.
	w.round(first.Add(2*time.Hour + 59*time.Minute).Sub(w.now))
	w.same("back in time", w.runs(), []string{"planned running steps I"})
	w.round(time.Minute)
	w.ack("morgan", false)
	// Back later than that: no drill at a moment nobody expects it.
	second := first.AddDate(0, 0, 7)
	w.round(second.Add(3 * time.Hour).Sub(w.now))
	w.round(time.Minute)
	w.round(time.Hour)
	w.same("back too late", w.runs(), []string{"planned acknowledged by morgan after 1m0s steps I"})

	// The settings are saved an hour after the moment of the week: that
	// moment starts nothing, the one of next week does.
	third := second.AddDate(0, 0, 7)
	w.round(third.Add(-24 * time.Hour).Sub(w.now))
	w.save(DrillSettings{Weekday: 3, Time: "08:00", Severity: 4, WaitMinutes: 60})
	w.round(time.Minute)
	w.round(time.Minute)
	w.same("saved after the moment", w.runs()[:1], []string{"planned acknowledged by morgan after 1m0s steps I"})
	w.round(third.Add(-25*time.Hour).AddDate(0, 0, 7).Sub(w.now))
	w.same("the week after", w.runs()[:1], []string{"planned running steps I"})

	// The plugin is turned off while the drill runs: it ends without a
	// message, and what a missed drill left in the list ends too.
	if _, _, err := w.s.OpenExternal(w.ctx, External{Source: SourceDrill, Key: drillMissedKey, Name: drillMissedName, Severity: 2, NoEnd: true, Quiet: drillMissedQuiet}); err != nil {
		t.Fatal(err)
	}
	before := len(w.alerts())
	w.on = false
	w.round(time.Minute)
	w.same("turned off", w.runs()[:1], []string{"planned stopped steps I"})
	if len(w.open()) != 0 {
		t.Fatalf("open with the plugin off: %v", w.open())
	}
	w.same("the end of a stopped drill", w.alerts()[before:], []string{
		"resolved -> - (de oefening is gestopt)",
		"resolved -> - (de plugin Vaste oefening van de meldketen staat uit)",
	})
	if _, err := w.s.StartDrill(w.ctx, w.admin); err == nil {
		t.Error("a drill by hand with the plugin off")
	}
	// The clock of the server is set back an hour while a drill runs: the
	// engine does not wait that hour before it looks at the drill again.
	w.on = true
	w.round(time.Minute)
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	w.round(time.Minute)
	w.on = false
	w.round(-time.Hour)
	w.same("after the clock went back", w.runs()[:1], []string{"by hand stopped steps I"})
	w.round(time.Hour + time.Minute)
	// Off costs nothing: the engine does not look again.
	w.exec(`INSERT INTO mon_drills (started_at, severity, wait_minutes) VALUES ($1, 4, 60)`, w.now)
	w.round(time.Minute)
	w.same("off, not followed", w.runs()[:1], []string{"planned running steps "})
	// On again: what was left is ended, and the moments count from here.
	w.on = true
	w.round(time.Minute)
	w.same("on again", w.runs()[:1], []string{"planned stopped steps "})
	var from time.Time
	var raw []byte
	if err := w.s.pool.QueryRow(w.ctx, `SELECT value FROM mon_settings WHERE key = $1`, drillFromKey).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	unjs(raw, &from)
	if !from.Equal(w.now) {
		t.Errorf("the moments count from %s, want %s", from, w.now)
	}
}

// A drill of a severity no alert action takes reaches nobody, and the page
// shows what the notifications delivered of a drill.
func TestDrillReach(t *testing.T) {
	w := newDrillWorld(t)
	w.on = true
	w.round(time.Minute)
	w.save(DrillSettings{Weekday: 1, Time: "09:00", Timezone: "Asia/Tokyo", Severity: 3, WaitMinutes: 15})
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	w.same("an average drill", w.alerts(), []string{"opened -> -"})
	w.same("its run", w.runs(), []string{"by hand running steps "})
	w.to(w.now.Add(15*time.Minute), time.Minute)
	w.same("missed by nobody who heard", w.runs(), []string{"by hand missed steps "})
	// The problem it leaves names the moment of the drill on the clock the
	// settings are in: a minute past noon UTC is a minute past nine in the
	// evening in Tokyo.
	var detail string
	if err := w.s.pool.QueryRow(w.ctx, `SELECT last_value FROM mon_problems WHERE source = $1 AND source_key = $2 AND resolved_at IS NULL`, SourceDrill, drillMissedKey).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if want := "De oefening van 2027-01-06 21:01 is niet bevestigd binnen 15 minuten. Kijk na of je meldingen aankomen: Monitoring → Alarmacties toont wat er verstuurd is"; detail != want {
		t.Errorf("detail of the missed drill:\n %s\n %s", detail, want)
	}

	// What the notifications delivered, by channel: the alerts count, the
	// message that it is over does not.
	w.save(DrillSettings{Weekday: 1, Time: "09:00", Severity: 5, WaitMinutes: 15})
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	ref := w.problem().String()
	for _, d := range []struct {
		channel, kind, event string
		ok                   bool
	}{
		{"Telefoon", "ntfy", EventProblemOpened, true},
		{"Telefoon", "ntfy", EventProblemEscalated, true},
		{"Groep", "telegram", EventProblemEscalated, false},
		{"Telefoon", "ntfy", EventProblemResolved, true},
	} {
		w.exec(`INSERT INTO notify_deliveries (channel_id, channel, kind, event, ok, ref) VALUES ($1, $1, $2, $3, $4, $5)`, d.channel, d.kind, d.event, d.ok, ref)
	}
	w.exec(`INSERT INTO notify_deliveries (channel_id, channel, kind, event, ok, ref) VALUES ('x', 'Ander', 'ntfy', $1, true, 'iets anders')`, EventProblemOpened)
	// Why the notifications kept an alert of the drill back, in the order
	// it happened: an alert that went out says nothing, and neither does
	// the message that the drill is over or the alert of something else.
	for i, l := range []struct{ event, outcome, ref string }{
		{EventProblemOpened, "sent", ref},
		{EventProblemEscalated, "quiet", ref},
		{EventProblemEscalated, "muted", ref},
		{EventProblemEscalated, "quiet", ref},
		{EventProblemResolved, "limited", ref},
		{EventProblemOpened, "repeat", "iets anders"},
	} {
		w.exec(`INSERT INTO notify_log (ts, event, level, title, key, outcome, ref) VALUES ($1, $2, 'critical', 'x', 'x', $3, $4)`,
			w.now.Add(time.Duration(i)*time.Second), l.event, l.outcome, l.ref)
	}
	runs := w.drill().Runs
	if len(runs) != 2 {
		t.Fatalf("runs: %+v", runs)
	}
	// Each drill keeps the severity and the wait it was held with.
	if runs[0].Severity != 5 || runs[1].Severity != 3 || runs[0].WaitMinutes != 15 {
		t.Errorf("severity %d and %d, wait %d; want 5 and 3, and 15", runs[0].Severity, runs[1].Severity, runs[0].WaitMinutes)
	}
	want := []DrillDelivery{{Channel: "Telefoon", Kind: "ntfy", Sent: 2}, {Channel: "Groep", Kind: "telegram", Failed: 1}}
	if !slices.Equal(runs[0].Deliveries, want) || len(runs[1].Deliveries) != 0 {
		t.Errorf("deliveries: %+v and %+v, want %+v and none", runs[0].Deliveries, runs[1].Deliveries, want)
	}
	if !slices.Equal(runs[0].Held, []string{"quiet", "muted"}) || len(runs[1].Held) != 0 {
		t.Errorf("held back: %q and %q, want quiet and muted, and nothing", runs[0].Held, runs[1].Held)
	}

	// The page shows the last twelve drills, the one that runs first.
	for i := 1; i <= 12; i++ {
		w.exec(`INSERT INTO mon_drills (started_at, severity, wait_minutes, ended_at, outcome) VALUES ($1, 4, 60, $1, 'stopped')`, w.now.Add(-time.Duration(i)*time.Hour))
	}
	runs = w.drill().Runs
	if len(runs) != 12 || runs[0].Outcome != "" || !runs[11].StartedAt.Equal(w.now.Add(-10*time.Hour)) {
		t.Errorf("%d runs on the page, the first %q, the last from %s", len(runs), runs[0].Outcome, runs[len(runs)-1].StartedAt)
	}
}

// Who acknowledged a drill and how it ends when two come to end it: the
// name is that of the acknowledgement, also after someone kept the
// reminders quiet first, and a drill ends once.
func TestDrillEnd(t *testing.T) {
	w := newDrillWorld(t)
	w.on = true
	w.round(time.Minute)
	start := func() {
		t.Helper()
		if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
			t.Fatal(err)
		}
	}
	ended := func() int {
		t.Helper()
		var n int
		if err := w.s.pool.QueryRow(w.ctx, `SELECT count(*) FROM events WHERE action = $1`, EventDrillEnded).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Kept quiet by one, acknowledged by another: the drill has the name
	// of who acknowledged.
	start()
	if _, err := w.s.SnoozeProblem(w.ctx, w.admin, "sam", w.problem(), time.Now().Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	w.round(time.Minute)
	w.ack("morgan", false)
	w.same("after a snooze", w.runs(), []string{"by hand acknowledged by morgan after 1m0s steps I"})
	if n := ended(); n != 1 {
		t.Errorf("%d end events for one drill", n)
	}

	// An acknowledgement that could not end the drill itself: the engine
	// does at its next look. It has the user of the acknowledgement to go
	// by, and else the first comment.
	var user uuid.UUID
	if err := w.s.pool.QueryRow(w.ctx, `INSERT INTO users (username, password_hash, role) VALUES ('robin', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		by       *uuid.UUID
		comments string
		want     string
	}{
		{&user, `[{"user": "sam", "message": "Herinneringen 30 minuten stil"}, {"user": "robin"}]`, "robin"},
		{nil, `[{"user": "knop in de melding (ntfy)"}]`, "knop in de melding (ntfy)"},
		{nil, `[]`, "iemand"},
	} {
		start()
		w.exec(`UPDATE mon_problems SET acknowledged_at = now(), acknowledged_by = $2, comments = $3::jsonb WHERE id = $1`, w.problem(), c.by, c.comments)
		w.round(time.Minute)
		w.same("ended by the engine", w.runs()[:1], []string{"by hand acknowledged by " + c.want + " after 1m0s steps I"})
	}
	if n := ended(); n != 4 {
		t.Errorf("%d end events for four drills", n)
	}

	// The wait is over in the very round someone acknowledges: whoever
	// comes first ends the drill, the other finds nothing to do.
	w.save(DrillSettings{Weekday: 1, Time: "09:00", Severity: 4, WaitMinutes: 15})
	start()
	var d openDrill
	if err := w.s.pool.QueryRow(w.ctx, `SELECT id, started_at, wait_minutes, problem_id FROM mon_drills WHERE ended_at IS NULL`).Scan(&d.id, &d.started, &d.wait, &d.problem); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(15 * time.Minute)
	before := len(w.alerts())
	if err := w.s.endDrill(w.ctx, d, DrillMissed, "", w.now); err != nil {
		t.Fatal(err)
	}
	if err := w.s.endDrill(w.ctx, d, DrillAcknowledged, "morgan", w.now); err != nil {
		t.Fatal(err)
	}
	w.same("ended twice", w.runs()[:1], []string{"by hand missed steps I"})
	if n := ended(); n != 5 {
		t.Errorf("%d end events for five drills", n)
	}
	// The second one did not take away what the first one left: the
	// problem that says the drill was missed.
	if open := w.open(); len(open) != 1 || open[drillMissedKey] == "" {
		t.Errorf("open after a drill that ended twice: %v", open)
	}
	w.same("alerts of a drill that ended twice", w.alerts()[before:], []string{
		"resolved -> ntfy (niet bevestigd binnen 15 minuten) [Niemand bevestigde de oefening binnen 15 minuten: de meldketen is niet bewezen.]",
		"opened -> -",
	})

	// Acknowledged within the minute: the message says so in words.
	start()
	before = len(w.alerts())
	w.now = w.now.Add(20 * time.Second)
	w.ack("morgan", false)
	w.same("within the minute", w.runs()[:1], []string{"by hand acknowledged by morgan after 20s steps I"})
	w.same("its alerts", w.alerts()[before:], []string{
		"acked -> ntfy",
		"resolved -> ntfy (bevestigd door morgan na 0 min) [De oefening is bevestigd door morgan binnen de minuut.]",
		"resolved -> - (een latere oefening is bevestigd)",
	})

	// A drill by hand can start in the middle of a round of the engine, and
	// that round then ends it on a clock that is before its start: it took
	// no time, not less than none.
	start()
	if err := w.s.pool.QueryRow(w.ctx, `SELECT started_at FROM mon_drills WHERE ended_at IS NULL`).Scan(&d.started); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE mon_problems SET acknowledged_at = now() WHERE id = $1`, w.problem())
	if err := w.s.followDrill(w.ctx, true, d.started.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	w.same("ended before its start", w.runs()[:1], []string{"by hand acknowledged by iemand after 0s steps I"})
}

// A drill by hand counts its steps from its own start, whatever clock the
// node it was asked on has left from its last round, and without alert
// actions the drill and its end go to every channel.
func TestDrillByHand(t *testing.T) {
	w := newDrillWorld(t)
	w.on = true
	w.round(time.Minute)
	// This node ran its last round six hours ago: another one has the
	// engine now.
	w.s.eng.mu.Lock()
	w.s.eng.round = w.now.Add(-6 * time.Hour)
	w.s.eng.mu.Unlock()
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	w.round(time.Minute)
	w.to(w.now.Add(28*time.Minute), 5*time.Minute)
	w.same("before the second step is due", w.alerts(), []string{"opened -> ntfy"})
	w.round(time.Minute)
	w.same("half an hour after the start", w.alerts(), []string{"opened -> ntfy", "escalated step 2 -> telegram"})
	w.ack("morgan", false)

	// No alert action at all: every channel, as for any problem. Nobody
	// hears of the acknowledgement then; of the end they do.
	list, err := w.s.Actions(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if err := w.s.DeleteAction(w.ctx, w.admin, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	before := len(w.alerts())
	if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	w.round(2 * time.Minute)
	w.ack("morgan", false)
	w.same("without alert actions", w.alerts()[before:], []string{
		"opened -> all", "acked -> -",
		"resolved -> all (bevestigd door morgan na 2 min) [De oefening is bevestigd door morgan na 2 min.]",
	})
	w.same("its run", w.runs()[:1], []string{"by hand acknowledged by morgan after 2m0s steps "})
}

// One drill at a time: a weekly moment that falls in a running drill starts
// its drill when that one has ended, also when another drill by hand came
// in between, and it starts it once.
func TestDrillOneAtATime(t *testing.T) {
	w := newDrillWorld(t)
	w.on = true
	w.round(time.Minute)
	w.save(DrillSettings{Weekday: 4, Time: "09:00", Severity: 4, WaitMinutes: 120})
	moment := time.Date(2027, 1, 7, 9, 0, 0, 0, time.UTC)
	start := func() {
		t.Helper()
		if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
			t.Fatal(err)
		}
	}
	// A drill by hand runs when the weekly moment comes.
	w.to(moment.Add(-10*time.Minute), time.Hour)
	start()
	w.to(moment.Add(time.Minute), time.Minute)
	w.same("across the moment", w.runs(), []string{"by hand running steps I"})
	// It is acknowledged, and someone starts another one before the engine
	// looks again: the weekly drill still waits.
	w.ack("morgan", false)
	start()
	w.round(time.Minute)
	w.same("a second one by hand", w.runs(), []string{"by hand running steps I", "by hand acknowledged by morgan after 11m0s steps I"})
	// That one ends too: now the drill of the week comes.
	w.ack("morgan", false)
	w.round(time.Minute)
	w.same("the weekly drill", w.runs()[:1], []string{"planned running steps I"})
	if got := w.drill().Runs[0].StartedAt; !got.Equal(moment.Add(3 * time.Minute)) {
		t.Errorf("the weekly drill started at %s", got)
	}
	// Once: when it is over, the same moment starts no other.
	w.ack("morgan", false)
	w.round(time.Minute)
	w.round(time.Hour)
	w.same("once", w.runs(), []string{
		"planned acknowledged by morgan after 0s steps I",
		"by hand acknowledged by morgan after 1m0s steps I",
		"by hand acknowledged by morgan after 11m0s steps I",
	})
}

// What a drill left behind is cleaned up: after a restart with the plugin
// turned off meanwhile, when its problem ended behind its back, and when
// only its problem is left.
func TestDrillLeftOver(t *testing.T) {
	w := newDrillWorld(t)
	start := func() {
		t.Helper()
		if _, err := w.s.StartDrill(w.ctx, w.admin); err != nil {
			t.Fatal(err)
		}
	}
	marker := External{Source: SourceDrill, Key: drillMissedKey, Name: drillMissedName, Severity: 2, NoEnd: true, Quiet: drillMissedQuiet}
	// A drill ran and an earlier one was missed when ClusterForge stopped;
	// the plugin is off when it comes back. The first look of the engine
	// ends both, without a message.
	w.on = true
	start()
	if _, _, err := w.s.OpenExternal(w.ctx, marker); err != nil {
		t.Fatal(err)
	}
	w.on = false
	w.round(time.Minute)
	w.same("off after a restart", w.runs(), []string{"by hand stopped steps I"})
	if len(w.open()) != 0 {
		t.Fatalf("open after a restart with the plugin off: %v", w.open())
	}
	w.same("its alerts", w.alerts(), []string{
		"opened -> ntfy", "opened -> -",
		"resolved -> - (de oefening is gestopt)",
		"resolved -> - (de plugin Vaste oefening van de meldketen staat uit)",
	})

	// The problem of a drill ends behind its back: the drill is stopped, not
	// missed when its wait is over.
	w.on = true
	w.round(time.Minute)
	start()
	if done, err := w.s.ResolveExternal(w.ctx, SourceDrill, drillKey, "weg", "", false); err != nil || !done {
		t.Fatalf("ending the problem of the drill: %v %v", done, err)
	}
	w.round(time.Minute)
	w.same("its problem ended", w.runs()[:1], []string{"by hand stopped steps I"})
	if len(w.open()) != 0 {
		t.Fatalf("open after a drill whose problem ended: %v", w.open())
	}

	// Only the problem of a drill is left, without its drill: turning the
	// plugin off ends it, without a message.
	before := len(w.alerts())
	if _, _, err := w.s.OpenExternal(w.ctx, External{Source: SourceDrill, Key: drillKey, Name: drillName, Severity: 4, NoEnd: true, Alert: true}); err != nil {
		t.Fatal(err)
	}
	w.round(time.Minute)
	if len(w.open()) != 1 {
		t.Fatalf("open with the plugin on: %v", w.open())
	}
	w.on = false
	w.round(time.Minute)
	if len(w.open()) != 0 {
		t.Fatalf("open with the plugin off: %v", w.open())
	}
	w.same("alerts of a problem that was left", w.alerts()[before:], []string{
		"opened -> ntfy", "resolved -> - (de plugin Vaste oefening van de meldketen staat uit)",
	})
	w.same("the drills", w.runs(), []string{"by hand stopped steps I", "by hand stopped steps I"})
}
