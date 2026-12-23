package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// fakeCore is a source of alerts of ClusterForge itself.
type fakeCore struct {
	cursor  int64
	alerts  []CoreAlert
	down    []CoreAlert
	downErr error
	// told: ClusterForge itself says when something works again.
	told bool
}

func (f *fakeCore) Since(_ context.Context, cursor int64) ([]CoreAlert, int64, error) {
	if cursor == 0 {
		// It never ran: what happened before is not replayed.
		f.alerts = nil
		f.cursor += 100
		return nil, f.cursor, nil
	}
	if cursor != f.cursor {
		return nil, cursor, errors.New("asked with a cursor that was never given")
	}
	out := f.alerts
	f.alerts = nil
	f.cursor += int64(len(out))
	return out, f.cursor, nil
}

func (f *fakeCore) Down(context.Context) ([]CoreAlert, bool, error) {
	return f.down, f.told, f.downErr
}

// TestCoreProblems follows the alerts of ClusterForge itself: each becomes a
// problem on the host or the cluster it is about, the engine leaves it
// alone, the later steps of the alert actions apply until someone
// acknowledges it, and it ends when ClusterForge says so, when a person
// closes it or when the plugin is turned off. That it is over is said
// once: by ClusterForge, or else by the monitoring to whoever it reminded.
// Planned maintenance and a mute keep it in the list without reminders.
func TestCoreProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	var cl, node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ('web-1', $1, 'web') RETURNING id`, cl).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	var host uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_hosts WHERE node_id = $1`, node).Scan(&host); err != nil {
		t.Fatal(err)
	}
	// One action: high and up to both channels, again every half hour.
	list, err := s.Actions(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("default action: %+v %v", list, err)
	}
	if err := s.DeleteAction(ctx, admin, list[0].ID); err != nil {
		t.Fatal(err)
	}
	both := []string{"ntfy", "telegram"}
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "Hoog en ramp", Conditions: ActionConditions{MinSeverity: 4},
		Steps: []ActionStep{{AfterMinutes: 0, RepeatMinutes: 30, Channels: both}}, OnAck: true}); err != nil {
		t.Fatal(err)
	}
	web, err := s.SaveMonService(ctx, admin, nil, MonServiceInput{Name: "Website", ProblemTags: []Tag{{Tag: "cluster", Value: "Web"}}, MinSeverity: 4})
	if err != nil {
		t.Fatal(err)
	}

	src := &fakeCore{}
	on := false
	s.SetCore(src, func() bool { return on })
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	round := func(d time.Duration) {
		t.Helper()
		now = now.Add(d)
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		if err := s.CoreRound(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	open := func() []Problem {
		t.Helper()
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	one := func() Problem {
		t.Helper()
		list := open()
		if len(list) != 1 {
			t.Fatalf("%d problems open, want 1: %+v", len(list), list)
		}
		return list[0]
	}
	// evs gives the payloads of the events of an action, oldest first.
	evs := func(action string) []map[string]any {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []map[string]any
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				t.Fatal(err)
			}
			p := map[string]any{}
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return out
	}
	channels := func(p map[string]any) []string {
		var out []string
		list, _ := p["channels"].([]any)
		for _, c := range list {
			out = append(out, c.(string))
		}
		slices.Sort(out)
		return out
	}
	runs := func(id uuid.UUID) (n, step int, sent []string) {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT step, sent_channels FROM mon_action_runs WHERE problem_id = $1`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := rows.Scan(&step, &sent); err != nil {
				t.Fatal(err)
			}
			n++
		}
		return n, step, sent
	}
	unit := CoreAlert{Key: "unit:web-1:nginx.service", Name: "Dienst nginx.service op web-1 is al een uur gefaald",
		Detail: "nginx.service staat sinds 14:02 op failed.", Severity: 5, Node: &node, Cluster: &cl}

	// The plugin is off: nothing is followed.
	src.alerts = []CoreAlert{unit}
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("a problem with the plugin off: %+v", open())
	}
	// Turned on: it starts from now, without what came before.
	on = true
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("the history was replayed: %+v", open())
	}

	// An alert about a node: a problem on its host, without an alert of
	// its own, and the action counts its first step as taken.
	src.alerts = []CoreAlert{unit}
	round(time.Minute)
	p := one()
	if p.Source != SourceCore || p.HostID == nil || *p.HostID != host || p.ClusterID == nil || *p.ClusterID != cl ||
		p.Name != unit.Name || p.Severity != 5 || p.LastValue != unit.Detail || p.Suppressed != "" || !p.ManualClose || p.TriggerID != nil {
		t.Fatalf("problem: %+v", p)
	}
	for _, want := range []Tag{{Tag: "role", Value: "web"}, {Tag: "cluster", Value: "Web"}, {Tag: "env", Value: "prod"}} {
		if !slices.Contains(p.Tags, want) {
			t.Fatalf("tag %+v missing: %+v", want, p.Tags)
		}
	}
	// alert_key is the key ClusterForge itself uses for this problem, so
	// that the notifications file every message about it under one number.
	if e := evs(EventProblemOpened); len(e) != 1 || e[0]["notify"] != false || e[0]["source"] != SourceCore || e[0]["host"] != "web-1" || e[0]["alert_key"] != unit.Key {
		t.Fatalf("opened: %+v", e)
	}
	if n, step, sent := runs(p.ID); n != 1 || step != 0 || len(sent) != 0 {
		t.Fatalf("action run: %d step %d sent %v", n, step, sent)
	}
	// It counts for the service of its cluster.
	if svs, err := s.Services(ctx); err != nil || len(svs) != 1 || !svs[0].Down || svs[0].Problems != 1 {
		t.Fatalf("service: %+v %v", svs, err)
	}

	// The engine leaves it alone, and nothing goes out before the half
	// hour is over.
	round(10 * time.Minute)
	if got := one(); got.ID != p.ID {
		t.Fatalf("the engine touched it: %+v", got)
	}
	if e := evs(EventProblemEscalated); len(e) != 0 {
		t.Fatalf("reminder too early: %+v", e)
	}
	// The same alert again changes nothing but the text.
	again := unit
	again.Detail = "nginx.service staat sinds 14:02 op failed, 3 keer herstart."
	src.alerts = []CoreAlert{again}
	round(10 * time.Minute)
	if got := one(); got.ID != p.ID || got.LastValue != again.Detail {
		t.Fatalf("after the same alert: %+v", got)
	}
	if e := evs(EventProblemOpened); len(e) != 1 {
		t.Fatalf("opened twice: %+v", e)
	}
	round(11 * time.Minute)
	e := evs(EventProblemEscalated)
	if len(e) != 1 || e[0]["notify"] != true || !slices.Equal(channels(e[0]), both) || e[0]["host"] != "web-1" || e[0]["reminder"] != true || e[0]["alert_key"] != unit.Key {
		t.Fatalf("reminder: %+v", e)
	}

	// An acknowledgement stops the reminders and tells the channels that
	// got one.
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", p.ID, "bezig", false); err != nil {
		t.Fatal(err)
	}
	if e := evs(EventProblemAcked); len(e) != 1 || e[0]["notify"] != true || !slices.Equal(channels(e[0]), both) || e[0]["alert_key"] != unit.Key || e[0]["closed"] != false {
		t.Fatalf("acknowledged: %+v", e)
	}
	round(31 * time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 1 {
		t.Fatalf("reminder after the acknowledgement: %+v", e)
	}

	// Over, and ClusterForge says so itself: the monitoring adds nothing,
	// also not for the channels that got its reminder.
	src.alerts = []CoreAlert{{Key: unit.Key, Resolve: true}}
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("still open: %+v", open())
	}
	e = evs(EventProblemResolved)
	if len(e) != 1 || e[0]["notify"] != false || e[0]["source"] != SourceCore || e[0]["host"] != "web-1" || e[0]["alert_key"] != unit.Key {
		t.Fatalf("resolved: %+v", e)
	}
	src.alerts = []CoreAlert{{Key: unit.Key, Resolve: true}}
	round(time.Minute)
	if e := evs(EventProblemResolved); len(e) != 1 {
		t.Fatalf("ended twice: %+v", e)
	}
	if svs, err := s.Services(ctx); err != nil || svs[0].Down {
		t.Fatalf("service still down: %+v %v", svs, err)
	}

	// The same again during planned maintenance of its host: it is in the
	// list, but the service is not down and nobody is reminded.
	start := now.Add(-time.Minute)
	window, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Updates", HostIDs: []uuid.UUID{host},
		Periods: []Period{{Type: "once", Start: &start, Duration: "3h"}}})
	if err != nil {
		t.Fatal(err)
	}
	src.alerts = []CoreAlert{unit}
	round(time.Minute)
	p = one()
	if p.Suppressed != suppressMaint+"Updates" {
		t.Fatalf("during maintenance: %+v", p)
	}
	if svs, err := s.Services(ctx); err != nil || svs[0].Down {
		t.Fatalf("service down during maintenance: %+v %v", svs, err)
	}
	// Its alert comes again meanwhile: still maintenance.
	src.alerts = []CoreAlert{again}
	round(40 * time.Minute)
	if got := one(); got.ID != p.ID || got.Suppressed != suppressMaint+"Updates" || got.LastValue != again.Detail {
		t.Fatalf("during maintenance, alert again: %+v", got)
	}
	if e := evs(EventProblemEscalated); len(e) != 1 {
		t.Fatalf("reminder during maintenance: %+v", e)
	}
	// The maintenance is over and the problem is still there: it counts
	// again and the reminders go on.
	if err := s.DeleteMaintenance(ctx, admin, window.ID); err != nil {
		t.Fatal(err)
	}
	round(time.Minute)
	if got := one(); got.ID != p.ID || got.Suppressed != "" {
		t.Fatalf("after the maintenance: %+v", got)
	}
	if svs, err := s.Services(ctx); err != nil || !svs[0].Down {
		t.Fatalf("service not down after the maintenance: %+v %v", svs, err)
	}
	round(time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 2 || e[1]["host"] != "web-1" || e[1]["reminder"] != true {
		t.Fatalf("reminder after the maintenance: %+v", e)
	}
	// Over, and ClusterForge keeps silent about it (the rule for that is
	// off): the monitoring tells the channels it reminded.
	src.alerts = []CoreAlert{{Key: unit.Key, Resolve: true, Quiet: "staat uit bij Instellingen → Meldingen"}}
	round(time.Minute)
	e = evs(EventProblemResolved)
	if len(open()) != 0 || len(e) != 2 || e[1]["notify"] != true || !slices.Equal(channels(e[1]), both) {
		t.Fatalf("resolved without a word of ClusterForge: %+v, open %+v", e, open())
	}

	// An alarm that nothing ends: a person may close it. Nobody got a
	// reminder, so nobody hears of the end through the action.
	smart := CoreAlert{Key: "disk.smart_failed:web-1:sda", NoEnd: true, Name: "SMART-fout op web-1: /dev/sda", Severity: 5, Node: &node}
	src.alerts = []CoreAlert{smart}
	round(time.Minute)
	p = one()
	if !p.ManualClose || p.Source != SourceCore {
		t.Fatalf("alarm: %+v", p)
	}
	// It says that something happened, not for how long: no downtime.
	if svs, err := s.Services(ctx); err != nil || svs[0].Down {
		t.Fatalf("an alarm without an end counts as downtime: %+v %v", svs, err)
	}
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", p.ID, "schijf vervangen", true); err != nil {
		t.Fatal(err)
	}
	if len(open()) != 0 {
		t.Fatalf("not closed by hand: %+v", open())
	}
	if e := evs(EventProblemAcked); len(e) != 2 || e[1]["notify"] != false || e[1]["alert_key"] != smart.Key || e[1]["closed"] != true {
		t.Fatalf("closed by hand: %+v", e)
	}
	// It comes back as a new problem, and closes by itself when it stays
	// silent for the days of the settings. So does a problem whose end
	// never came, as when ClusterForge was down while it was over.
	src.alerts = []CoreAlert{smart}
	round(time.Minute)
	again2 := one()
	if again2.ID == p.ID {
		t.Fatal("the closed problem was opened again instead of a new one")
	}
	src.alerts = []CoreAlert{unit}
	round(time.Minute)
	// The reminders of those days are not what this test is about.
	if _, err := pool.Exec(ctx, `UPDATE mon_problems SET acknowledged_at = now() WHERE resolved_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	round(13 * 24 * time.Hour)
	if len(open()) != 2 {
		t.Fatalf("closed too early: %+v", open())
	}
	round(2 * 24 * time.Hour)
	if len(open()) != 0 {
		t.Fatalf("not closed by itself: %+v", open())
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT closed_reason FROM mon_problems WHERE id = $1`, again2.ID).Scan(&reason); err != nil || !strings.HasPrefix(reason, "vanzelf gesloten na 14 dagen") {
		t.Fatalf("closed reason %q %v", reason, err)
	}
	var byItself int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_problems WHERE closed_reason = $1`, reason).Scan(&byItself); err != nil || byItself != 2 {
		t.Fatalf("%d problems closed by themselves, want 2 (%v)", byItself, err)
	}

	// What is down: a problem on the cluster while it is in the list.
	down := CoreAlert{Key: "cluster:" + cl.String(), Name: "Dienst plat: cluster Web werkt niet", Detail: "Geen node antwoordt.", Severity: 5, Cluster: &cl}
	src.down = []CoreAlert{down}
	round(time.Minute)
	p = one()
	if p.HostID != nil || p.ClusterID == nil || *p.ClusterID != cl || p.ClusterName != "Web" || !p.ManualClose || p.Name != down.Name {
		t.Fatalf("down: %+v", p)
	}
	if svs, err := s.Services(ctx); err != nil || !svs[0].Down {
		t.Fatalf("service not down: %+v %v", svs, err)
	}
	// And in its SLA: an hour of it is an hour of downtime.
	if _, err := pool.Exec(ctx, `UPDATE mon_problems SET opened_at = now() - interval '1 hour' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if rep, err := s.ServiceSLA(ctx, web.ID, 7); err != nil || rep.DowntimeSeconds < 3500 || rep.DowntimeSeconds > 3700 {
		t.Fatalf("SLA: %+v %v", rep, err)
	}
	// Still down in the next round: nothing is written.
	changed := func() (at time.Time) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT value_changed_at FROM mon_problems WHERE id = $1`, p.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := changed()
	round(time.Minute)
	if got := one(); got.ID != p.ID || !changed().Equal(before) {
		t.Fatalf("down, second round: %+v, changed %s, was %s", got, changed(), before)
	}
	// Other words about the same storing: the list follows.
	down.Detail = "Geen node antwoordt sinds 14:02."
	src.down = []CoreAlert{down}
	round(time.Minute)
	if got := one(); got.ID != p.ID || got.LastValue != down.Detail || got.Suppressed != "" {
		t.Fatalf("down, other words: %+v", got)
	}
	// An administrator mutes the storing for a while: it stays in the
	// list, and the reminders wait.
	muted := down
	muted.Quiet = "gedempt bij de meldingen"
	src.down = []CoreAlert{muted}
	round(time.Minute)
	if got := one(); got.ID != p.ID || got.Suppressed != muted.Quiet {
		t.Fatalf("down, muted: %+v", got)
	}
	round(40 * time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 2 {
		t.Fatalf("reminder for a muted storing: %+v", e)
	}
	// The mute is over and it is still down: the reminders go on.
	src.down = []CoreAlert{down}
	round(time.Minute)
	if got := one(); got.ID != p.ID || got.Suppressed != "" {
		t.Fatalf("down, mute over: %+v", got)
	}
	round(time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 3 || e[2]["host"] != "Web" || e[2]["reminder"] != true || !slices.Equal(channels(e[2]), both) || e[2]["alert_key"] != down.Key {
		t.Fatalf("reminder after the mute: %+v", e)
	}
	// A source that fails says nothing: it stays open.
	src.downErr = errors.New("geen antwoord")
	round(time.Minute)
	if got := one(); got.ID != p.ID {
		t.Fatalf("down, failing source: %+v", got)
	}
	// It works again and ClusterForge does not say so: the channels that
	// got the reminder hear it from the monitoring.
	src.downErr, src.down = nil, nil
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("still down: %+v", open())
	}
	e = evs(EventProblemResolved)
	if last := e[len(e)-1]; last["notify"] != true || !slices.Equal(channels(last), both) || last["host"] != "Web" || last["alert_key"] != down.Key {
		t.Fatalf("works again without a word of ClusterForge: %+v", last)
	}
	// Down once more, with a reminder. Now ClusterForge says itself that
	// it works again, so the monitoring says nothing.
	src.down, src.told = []CoreAlert{down}, true
	round(time.Minute)
	if got := one(); got.ID == p.ID {
		t.Fatalf("down again reopened the old problem: %+v", got)
	}
	round(31 * time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 4 {
		t.Fatalf("reminder, down again: %+v", e)
	}
	src.down = nil
	round(time.Minute)
	e = evs(EventProblemResolved)
	if last := e[len(e)-1]; len(open()) != 0 || last["notify"] != false || last["host"] != "Web" {
		t.Fatalf("works again, said by ClusterForge: %+v, open %+v", last, open())
	}
	// A person has the last word: closed by hand while it is still down,
	// it stays closed until it worked again and went down once more.
	src.down = []CoreAlert{down}
	round(time.Minute)
	p = one()
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", p.ID, "dit cluster gaat weg", true); err != nil {
		t.Fatal(err)
	}
	round(time.Minute)
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("closed by hand and back while it is still down: %+v", open())
	}
	src.down = nil
	round(time.Minute)
	src.down = []CoreAlert{down}
	round(time.Minute)
	if got := one(); got.ID == p.ID {
		t.Fatalf("down again after it worked: %+v", got)
	}
	src.down = nil
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("still down: %+v", open())
	}

	// An alert that ClusterForge did not send is only listed. When it gets
	// worse and goes out, the actions start from there.
	inc := CoreAlert{Key: "incident:7", Name: "Incident #7 (laag): web-1 traag", Severity: 5, Cluster: &cl, Quiet: "staat uit bij Instellingen → Meldingen"}
	src.alerts = []CoreAlert{inc}
	round(time.Minute)
	p = one()
	if p.Suppressed != inc.Quiet {
		t.Fatalf("quiet: %+v", p)
	}
	if n, _, _ := runs(p.ID); n != 0 {
		t.Fatalf("%d action runs for a quiet problem", n)
	}
	round(40 * time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 4 {
		t.Fatalf("reminder for a quiet problem: %+v", e)
	}
	worse := CoreAlert{Key: "incident:7", Name: "Incident #7 erger (kritiek): web-1 plat", Severity: 5, Cluster: &cl}
	src.alerts = []CoreAlert{worse}
	round(time.Minute)
	if got := one(); got.ID != p.ID || got.Suppressed != "" || got.Name != worse.Name {
		t.Fatalf("worse: %+v", got)
	}
	if n, step, _ := runs(p.ID); n != 1 || step != 0 {
		t.Fatalf("action run after it got worse: %d step %d", n, step)
	}
	round(31 * time.Minute)
	if e := evs(EventProblemEscalated); len(e) != 5 || e[4]["host"] != "Web" {
		t.Fatalf("reminder after it got worse: %+v", e)
	}

	// About ClusterForge itself: no host and no cluster.
	behind := CoreAlert{Key: "clusterforge.server_behind::", NoEnd: true, Name: "Een oudere server draait nog op deze database", Severity: 4}
	src.alerts = []CoreAlert{behind}
	round(time.Minute)
	if got := open(); len(got) != 2 {
		t.Fatalf("%d problems, want 2: %+v", len(got), got)
	}
	var own Problem
	for _, x := range open() {
		if x.Name == behind.Name {
			own = x
		}
	}
	if own.HostID != nil || own.ClusterID != nil || !own.ManualClose || own.Severity != 4 {
		t.Fatalf("about ClusterForge itself: %+v", own)
	}
	if e := evs(EventProblemOpened); e[len(e)-1]["host"] != ownName {
		t.Fatalf("opened: %+v", e[len(e)-1])
	}

	// The plugin off: nothing follows them, so they end, and it forgets
	// where it was.
	on = false
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("open with the plugin off: %+v", open())
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_settings WHERE key = $1`, coreStateKey).Scan(&left); err != nil || left != 0 {
		t.Fatalf("state kept: %d %v", left, err)
	}
	if err := pool.QueryRow(ctx, `SELECT closed_reason FROM mon_problems WHERE id = $1`, own.ID).Scan(&reason); err != nil || reason == "" {
		t.Fatalf("closed reason %q %v", reason, err)
	}
	// Without a message, also for the incident that got a reminder: the
	// problems are not over, the list only stopped following them.
	e = evs(EventProblemResolved)
	for _, x := range e[len(e)-2:] {
		if x["notify"] != false || x["reason"] != reason {
			t.Fatalf("closed with the plugin off: %+v", x)
		}
	}
	on = true
	src.alerts = []CoreAlert{unit}
	round(time.Minute)
	if len(open()) != 0 {
		t.Fatalf("turned on again: %+v", open())
	}
	// The noise report is about triggers that fire too often: an alert of
	// ClusterForge itself has none and is not in it.
	if rows, err := s.Noise(ctx, 7); err != nil || len(rows) != 0 {
		t.Fatalf("noise report: %+v %v", rows, err)
	}
}
