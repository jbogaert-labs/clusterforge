package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// What an app reports about itself comes and goes. A check, a value or a
// whole app that is not reported now does not apply; that is not an item
// that fails.
func TestAppCheckItems(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	id := uuid.New()
	size := uint64(2048)
	f := &protocol.Facts{Apps: []protocol.AppStatus{
		{App: "media-platform", Title: "Mediaplatform", Version: "abc123", UpdatedAt: now.Add(-90 * time.Second),
			Checks: []protocol.AppCheck{{ID: "mount", Label: "Bestanden gemount", OK: true, Severity: "red", Detail: "gemount"},
				{ID: "waakhond", Label: "Waakhond van de app", OK: false, Severity: "amber", Detail: "/health/ready faalt al 70 s"}},
			Values: []protocol.AppValue{{ID: "mount_rss", Label: "Geheugen", Value: "2.0KiB", Bytes: &size}}},
		{App: "old-app"},
	}}
	r := &builtinRun{s: &Service{}, now: now, factsCache: map[uuid.UUID]*protocol.Facts{id: f}}
	h := &engHost{nodeID: &id}
	for key, want := range map[string]string{
		"cf.app.check[media-platform,mount]": "1", "cf.app.check[media-platform,waakhond]": "0",
		"cf.app.check.detail[media-platform,waakhond]": "/health/ready faalt al 70 s",
		"cf.app.age[media-platform]":                   "90",
		"cf.app.value[media-platform,mount_rss]":       "2048",
		"cf.app.version[media-platform]":               "abc123",
		"cf.app.checks.failed":                         "1",
		"cf.app.discovery[apps]":                       `[{"{#APP}":"media-platform","{#TITLE}":"Mediaplatform"},{"{#APP}":"old-app","{#TITLE}":"old-app"}]`,
	} {
		if got, err := r.value(h, key); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	if v, err := r.value(h, "cf.app.discovery"); err != nil || !strings.Contains(v, `"{#CHECK}":"waakhond"`) || strings.Contains(v, "{#TITLE}") {
		t.Errorf("the checks: %s %v", v, err)
	}
	for key, why := range map[string]string{
		"cf.app.check[media-platform,start]":        "meldt deze controle nu niet",
		"cf.app.check.detail[media-platform,start]": "meldt deze controle nu niet",
		"cf.app.value[media-platform,verfris]":      "meldt deze waarde nu niet",
		"cf.app.check[gone-app,mount]":              "meldt op deze node geen stand",
		"cf.app.check.detail[gone-app,mount]":       "meldt op deze node geen stand",
		"cf.app.age[gone-app]":                      "meldt op deze node geen stand",
		"cf.app.version[gone-app]":                  "meldt op deze node geen stand",
		"cf.app.value[gone-app,x]":                  "meldt op deze node geen stand",
		// A status without a time says nothing about its age.
		"cf.app.age[old-app]": "meldt niet wanneer",
	} {
		v, err := r.value(h, key)
		var na notApplicable
		if !errors.As(err, &na) || v != "" || !strings.Contains(string(na), why) {
			t.Errorf("%s = %q (%v), want not applicable: %s", key, v, err, why)
		}
	}
	// The age is that of the status when the agent sent it: the facts on
	// the server stay as they are until the next send, and the status in
	// them does not grow old meanwhile.
	r.factsAt = map[uuid.UUID]time.Time{id: now.Add(-14 * time.Minute)}
	f.Apps[0].UpdatedAt = now.Add(-14*time.Minute - 40*time.Second)
	if got, err := r.value(h, "cf.app.age[media-platform]"); err != nil || got != "40" {
		t.Errorf("a status of 40 s in facts of 14 minutes ago: %q %v", got, err)
	}
	// A clock that runs behind never gives a negative age.
	f.Apps[0].UpdatedAt = now.Add(5 * time.Second)
	if got, err := r.value(h, "cf.app.age[media-platform]"); err != nil || got != "0" {
		t.Errorf("a status from the future: %q %v", got, err)
	}
	if _, err := r.value(h, "cf.app.discovery[checks]"); err == nil {
		t.Error("an unknown parameter of the discovery was accepted")
	}
}

// The rules for what an app reports: a check that fails for three minutes,
// and a status that is no longer written. Both close by themselves when
// the app stops reporting.
func TestAppCheckRules(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	now := time.Now()
	fill := strings.NewReplacer("{#APP}", "media-platform", "{#CHECK}", "waakhond", "{#LABEL}", "Waakhond van de app")
	macros := func(name, c string) (string, bool) {
		if name == "{$APP.STATUS.AGE.MAX}" && c == "slow-app" {
			return "3600", true
		}
		v := shippedMacro(ln, name)
		return v, v != ""
	}
	eval := func(expr string, since time.Duration, hist map[string][]Sample) (bool, bool) {
		t.Helper()
		e, err := ParseExpression(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		res, _, known := e.EvalEach(now, now.Add(-since), func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }, nil, nil, macros)
		return res, known
	}
	minutes := func(v ...string) []Sample { return series(now.Add(-10*time.Second), time.Minute, v...) }

	check := shippedTrigger(t, ln, "{#APP}: {#LABEL} niet in orde")
	if check.Severity == nil || *check.Severity != 3 || !strings.Contains(check.Expression, "info(") {
		t.Fatalf("%+v", check)
	}
	const key = "cf.app.check[media-platform,waakhond]"
	for _, c := range []struct {
		name         string
		since        time.Duration
		values       []Sample
		fires, known bool
	}{
		{"in order", time.Hour, minutes("1", "1", "1", "1"), false, true},
		{"fails for three minutes", time.Hour, minutes("0", "0", "0", "1"), true, true},
		{"fails for two", time.Hour, minutes("0", "0", "1", "1"), false, true},
		{"in order again", time.Hour, minutes("1", "0", "0", "0"), false, true},
		{"one value so far", time.Hour, minutes("0"), false, true},
		{"two values", time.Hour, minutes("0", "0"), true, true},
		// The app stopped reporting the check: the last value is minutes
		// old. That is known and it is no problem, so what is open closes.
		{"no longer reported", time.Hour, series(now.Add(-4*time.Minute), time.Minute, "0", "0", "0"), false, true},
		{"never reported", time.Hour, nil, false, true},
		// Right after a start nothing is known: what is open stays open.
		{"a minute after a start", time.Minute, minutes("0"), false, false},
	} {
		got, known := eval(fill.Replace(check.Expression), c.since, map[string][]Sample{key: c.values})
		if known != c.known || (known && got != c.fires) {
			t.Errorf("check, %s: fires %v (known %v), want %v (known %v)", c.name, got, known, c.fires, c.known)
		}
	}

	stale := shippedTrigger(t, ln, "{#APP}: de stand is verouderd")
	if stale.Severity == nil || *stale.Severity != 3 || !strings.Contains(stale.Expression, `{$APP.STATUS.AGE.MAX:"{#APP}"}`) {
		t.Fatalf("%+v", stale)
	}
	if shippedMacro(ln, "{$APP.STATUS.AGE.MAX}") != "600" {
		t.Fatalf("the limit is %q", shippedMacro(ln, "{$APP.STATUS.AGE.MAX}"))
	}
	for _, c := range []struct {
		name   string
		app    string
		values []Sample
		fires  bool
	}{
		// The value is the age at the last send of the agent, so it stays
		// the same until the next one.
		{"written every minute", "media-platform", minutes("40", "40", "40", "35", "35", "35"), false},
		{"a run that took two minutes", "media-platform", minutes("130", "130", "130", "130", "130", "130"), false},
		{"exactly at the limit", "media-platform", minutes("600", "600", "600", "600", "600", "600"), false},
		{"not written any more", "media-platform", minutes("660", "660", "660", "660", "660", "660"), true},
		{"not written any more, seen a minute ago", "media-platform", minutes("660", "40", "40", "40", "40", "40"), false},
		{"not written any more, for four minutes", "media-platform", minutes("660", "660", "660", "660", "40", "40"), false},
		{"written again", "media-platform", minutes("20", "1560", "1560", "1560", "1560", "1560"), false},
		{"an app that may take an hour", "slow-app", minutes("1560", "1560", "1560", "1560", "1560", "1560"), false},
		{"an app that may take an hour, and took longer", "slow-app", minutes("3660", "3660", "3660", "3660", "3660"), true},
		{"the app is gone", "media-platform", series(now.Add(-6*time.Minute), time.Minute, "660", "660", "660"), false},
	} {
		expr := strings.ReplaceAll(stale.Expression, "{#APP}", c.app)
		got, known := eval(expr, time.Hour, map[string][]Sample{"cf.app.age[" + c.app + "]": c.values})
		if !known || got != c.fires {
			t.Errorf("status, %s: fires %v (known %v), want %v", c.name, got, known, c.fires)
		}
	}
	// The rule for the apps themselves has its own discovery, next to the
	// one for the checks.
	if r := shippedRule(t, ln, "cf.app.discovery[apps]"); len(r.ItemPrototypes) != 1 || r.ItemPrototypes[0].Key != "cf.app.age[{#APP}]" || r.ItemPrototypes[0].Units != "s" {
		t.Errorf("%+v", r.ItemPrototypes)
	}
}

// Through the engine: a check that fails raises a problem that shows what
// the app says, and the problem closes within minutes when the app stops
// reporting that check, not a day later when the item is removed. A status
// that is no longer written raises its own problem.
func TestShippedAppCheckProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('media-1') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, $2)`, node, now)
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{}', $2)`, node, now)

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
		}
		return res, nil
	})
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := hosts[0].ID
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge Linux-node" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// What the app reports. written is when it last wrote its status; nil
	// means it writes every minute.
	mount := protocol.AppCheck{ID: "mount", Label: "Bestanden gemount", OK: true, Severity: "red", Detail: "gemount"}
	watchdog := protocol.AppCheck{ID: "waakhond", Label: "Waakhond van de app", OK: false, Severity: "amber", Detail: "/health/ready faalt al 70 s"}
	checks := []protocol.AppCheck{mount}
	var written *time.Time
	// lag is how old the status is when the agent reads it.
	lag := 100 * time.Second
	reports := true
	// How the agent sends: every quarter of an hour, and an agent that
	// knows how also at once when a check comes, goes or turns, or when the
	// status turns too old or is written again. Words alone wait.
	atOnce := false
	sent, minute := "", 0
	s.eng.started = now.Add(-time.Hour)
	mine := regexp.MustCompile(`^media-platform: `)
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			minute++
			f := protocol.Facts{Hostname: "media-1"}
			state := "no app"
			if reports {
				at := now.Add(-lag)
				if written != nil {
					at = *written
				}
				f.Apps = []protocol.AppStatus{{App: "media-platform", Title: "Mediaplatform", UpdatedAt: at, Checks: checks}}
				state = fmt.Sprint(now.Sub(at) > 10*time.Minute+30*time.Second)
				for _, c := range checks {
					state += fmt.Sprint(" ", c.ID, " ", c.OK)
				}
			}
			if minute%15 == 0 || (atOnce && state != sent) {
				sent = state
				raw, _ := json.Marshal(f)
				exec(`UPDATE node_facts SET facts = $2, collected_at = $3 WHERE node_id = $1`, node, raw, now)
			}
			exec(`UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, node, now)
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			if mine.MatchString(p.Name) {
				out[p.Name] = p
			}
		}
		return out
	}
	// quarter goes on to the next regular send of the agent.
	quarter := func() map[string]Problem {
		t.Helper()
		return step(15 - minute%15)
	}
	names := func(m map[string]Problem) []string {
		out := []string{}
		for n := range m {
			out = append(out, n)
		}
		return out
	}
	state := func(key string) (value, na, errText string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT value, not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host, key).Scan(&value, &na, &errText); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return
	}
	ever := func(name string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_problems WHERE name = $1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const (
		failing = "media-platform: Waakhond van de app niet in orde"
		stale   = "media-platform: de stand is verouderd"
		check   = "cf.app.check[media-platform,waakhond]"
		detail  = "cf.app.check.detail[media-platform,waakhond]"
		age     = "cf.app.age[media-platform]"
	)

	// A healthy app behind an agent that only sends every quarter of an
	// hour, with a status script that takes its time. Between two sends
	// the status on the server is up to fifteen minutes old, and that is
	// not a status that is no longer written.
	if got := step(50); len(got) != 0 || ever(stale) != 0 {
		t.Fatalf("a healthy app: %q, a stale status was reported %d times", names(got), ever(stale))
	}
	if v, na, e := state("cf.app.check[media-platform,mount]"); v != "1" || na != "" || e != "" {
		t.Fatalf("the mount: %q %q %q", v, na, e)
	}
	if v, na, e := state(age); v != "100" || na != "" || e != "" {
		t.Fatalf("the age of the status: %q %q %q", v, na, e)
	}
	lag = 20 * time.Second

	// The watchdog of the app starts to report. This agent tells it with
	// the next quarter: until then the server cannot know.
	checks = []protocol.AppCheck{mount, watchdog}
	if got := step(15 - minute%15 - 1); len(got) != 0 {
		t.Fatalf("before the agent sent it: %q", names(got))
	}
	// Then the discovery finds the check within two minutes, and three
	// minutes of it is a problem that shows its words.
	got := step(7)
	p := got[failing]
	if len(got) != 1 || p.Severity != 3 || p.Suppressed != "" || p.LastValue != "/health/ready faalt al 70 s" {
		t.Fatalf("a failing check: %q, the problem: %+v", names(got), p)
	}
	// The app says more. Words alone are no reason to send at once: they
	// come with the next quarter, and then the problem shows them.
	atOnce = true
	watchdog.Detail = "/health/ready faalt al 130 s"
	checks = []protocol.AppCheck{mount, watchdog}
	if got = step(2); got[failing].LastValue != "/health/ready faalt al 70 s" {
		t.Fatalf("words alone were sent at once: %+v", got[failing])
	}
	quarter()
	if got = step(2); got[failing].LastValue != "/health/ready faalt al 130 s" {
		t.Fatalf("the newest detail: %+v", got[failing])
	}

	// The app recovers and no longer reports the check, and the agent says
	// so at once. The item does not apply any more, which is no error, and
	// the problem closes within minutes instead of waiting a day for the
	// item to be removed.
	checks = []protocol.AppCheck{mount}
	if got = step(1); got[failing].Name == "" {
		t.Fatal("closed in the first minute, before three minutes without the check")
	}
	if got = step(4); len(got) != 0 {
		t.Fatalf("the check is gone: %q", names(got))
	}
	for _, key := range []string{check, detail} {
		if v, na, e := state(key); na == "" || e != "" {
			t.Errorf("%s after the check is gone: value %q, not applicable %q, error %q", key, v, na, e)
		}
	}
	// It comes back: the same item, a new problem, within minutes.
	checks = []protocol.AppCheck{mount, watchdog}
	if got = step(4); got[failing].Name == "" || len(got) != 1 {
		t.Fatalf("the check is back: %q", names(got))
	}
	checks = []protocol.AppCheck{mount}
	if got = step(5); len(got) != 0 {
		t.Fatalf("gone again: %q", names(got))
	}

	// The status script stops. The agent says so when the status is more
	// than ten minutes old, and five minutes of that is a problem that
	// shows the age.
	at := now
	written = &at
	if got = step(15); len(got) != 0 {
		t.Fatalf("a quarter of an hour without a new status: %q", names(got))
	}
	got = step(2)
	p = got[stale]
	if len(got) != 1 || p.Severity != 3 || !regexp.MustCompile(`^1[1-5]m( \d+s)?$`).MatchString(p.LastValue) {
		t.Fatalf("a status that is no longer written: %q, the problem: %+v", names(got), p)
	}
	// It runs again, and the agent says so at once.
	written = nil
	if got = step(2); len(got) != 0 {
		t.Fatalf("written again: %q", names(got))
	}

	// The same behind an agent that only sends every quarter of an hour:
	// later, but it is seen, and it closes again.
	atOnce = false
	quarter()
	at = now
	written = &at
	if got = step(9); len(got) != 0 {
		t.Fatalf("nine minutes without a new status: %q", names(got))
	}
	if got = step(27); got[stale].Name == "" || len(got) != 1 {
		t.Fatalf("no longer written, an agent that sends every quarter: %q", names(got))
	}
	written = nil
	quarter()
	if got = step(1); len(got) != 0 {
		t.Fatalf("written again, an agent that sends every quarter: %q", names(got))
	}

	// The app is removed from the node while its status was old: nothing
	// applies any more and the problem closes.
	atOnce = true
	at = now
	written = &at
	if got = step(18); got[stale].Name == "" {
		t.Fatalf("stale again: %q", names(got))
	}
	reports = false
	if got = step(7); len(got) != 0 {
		t.Fatalf("the app is gone: %q", names(got))
	}
	if v, na, e := state(age); na == "" || e != "" {
		t.Errorf("the age after the app is gone: value %q, not applicable %q, error %q", v, na, e)
	}
}
