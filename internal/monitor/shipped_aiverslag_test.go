package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// aivRule evaluates a rule of the AI-verslag template on a history, with
// the macros of the template, and gives what its problem would show.
func aivRule(t *testing.T, name string, now time.Time, hist map[string][]Sample) (fired, known bool, shown string) {
	t.Helper()
	tr := shippedTrigger(t, TemplateAIVerslag, name)
	e, err := ParseExpression(tr.Expression)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	h := func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }
	macros := func(macro, _ string) (string, bool) {
		v := shippedMacro(TemplateAIVerslag, macro)
		return v, v != ""
	}
	units := func(key string) string {
		for _, st := range shippedTemplates() {
			if st.input.Name != TemplateAIVerslag {
				continue
			}
			for _, it := range st.items {
				if it.Key == key {
					return it.Units
				}
			}
		}
		t.Fatalf("%s shows %s, which is not an item of the template", name, key)
		return ""
	}
	started := now.Add(-24 * time.Hour)
	fired, _, known = e.EvalEach(now, started, h, nil, nil, macros)
	return fired, known, e.InfoText(now, started, h, nil, macros, units)
}

// ages gives a history of an age item, one value per minute and newest
// first: the age grows by a minute per minute, so the values go down from
// the newest one. A negative age, of a job that did not end since the
// machine started, grows the other way.
func ages(now time.Time, newest int, minutes int) []Sample {
	out := make([]string, minutes)
	for i := range out {
		v := newest - 60*i
		if newest < 0 {
			v = newest + 60*i
		}
		out[i] = strconv.Itoa(v)
	}
	return series(now, time.Minute, out...)
}

// A job has not run for too long when no run ended for longer than its
// macro allows: counted from the last end, or from the start of the machine
// when none ended since. A machine that just started, a run in the window
// and a job that is not installed are not a problem.
func TestShippedAIVerslagJobOverdue(t *testing.T) {
	now := time.Now()
	join := func(parts ...[]Sample) []Sample {
		var out []Sample
		for _, p := range parts {
			for _, s := range p {
				out = append(out, Sample{At: now.Add(-time.Duration(len(out)) * time.Minute), Value: s.Value})
			}
		}
		return out
	}
	const (
		run    = "AI-verslag: analyse te lang niet gedraaid"
		worker = "AI-verslag: werker te lang niet gedraaid"
		github = "AI-verslag: momentopname naar GitHub te lang niet gedraaid"
	)
	key := map[string]string{
		run: "cf.unit.age[aiverslag-run.service]", worker: "cf.unit.age[aiverslag-werker.service]",
		"AI-verslag: inzicht te lang niet gedraaid": "cf.unit.age[aiverslag-inzicht.service]",
		github: "cf.unit.age[aiverslag-github.service]",
	}
	for _, c := range []struct {
		name, rule string
		hist       []Sample
		want       bool
		shown      string
	}{
		{"ended 20 minutes ago", run, ages(now, 1200, 15), false, ""},
		{"no run ended for 2 hours 40", run, ages(now, 9600, 15), true, "2h 40m"},
		{"over the limit for 5 minutes only", run, ages(now, 8700, 15), false, ""},
		{"a run ended a minute ago, after a long silence", run, join(ages(now, 60, 2), ages(now, 12000, 13)), false, ""},
		{"never since the start 3 hours ago", run, ages(now, -10800, 15), true, "3h"},
		{"the machine started 20 minutes ago", run, ages(now, -1200, 15), false, ""},
		{"restarted 5 minutes ago, after a long silence", run, join(ages(now, -300, 5), ages(now, 12000, 10)), false, ""},
		{"the first run after a restart", run, join(ages(now, 30, 1), ages(now, -9000, 14)), false, ""},
		// A turn of the worker may last 30 minutes, and the next one starts
		// 5 minutes later: 35 minutes without an end is still fine.
		{"a worker turn of full length", worker, ages(now, 2100, 15), false, ""},
		{"the worker ended nothing for 55 minutes", worker, ages(now, 3300, 15), true, "55m"},
		{"a nightly job that ran last night", github, ages(now, 80000, 15), false, ""},
		{"a nightly job that skipped a night", github, ages(now, 100000, 15), true, "1d 3h"},
	} {
		fired, known, shown := aivRule(t, c.rule, now, map[string][]Sample{key[c.rule]: c.hist})
		if !known || fired != c.want || (c.want && shown != c.shown) {
			t.Errorf("%s: fired %v (known %v) showing %q, want %v showing %q", c.name, fired, known, shown, c.want, c.shown)
		}
	}
	// A job that is not on the machine has no age: no value, no problem.
	for rule := range key {
		if fired, known, _ := aivRule(t, rule, now, nil); fired || known {
			t.Errorf("%s without an age: fired %v, known %v", rule, fired, known)
		}
	}
	// Each of these rules keeps silent while its timer is reported off,
	// and the limits leave room for the longest run systemd allows.
	for rule, timer := range map[string]string{
		run: "AI-verslag plant geen analyses", "AI-verslag: inzicht te lang niet gedraaid": "AI-verslag plant geen inzichten",
		worker: "AI-verslag plant de werker niet", github: "AI-verslag plant geen momentopname naar GitHub",
	} {
		tr := shippedTrigger(t, TemplateAIVerslag, rule)
		if len(tr.DependsOn) < 2 || tr.DependsOn[0] != timer || tr.Severity == nil || *tr.Severity != 3 {
			t.Errorf("%s: severity %v, depends on %v", rule, tr.Severity, tr.DependsOn)
		}
	}
	// Seconds between two starts plus the longest run of each job, as the
	// units of AI-verslag set them (OnCalendar and TimeoutStartSec).
	for macro, longest := range map[string]int{
		"{$AIV.RUN.MAXAGE}": 3600 + 3000, "{$AIV.INZICHT.MAXAGE}": 600 + 1500, "{$AIV.WERKER.MAXAGE}": 300 + 1800,
	} {
		// The rule wants the age over the limit for 10 minutes.
		if limit, err := strconv.Atoi(shippedMacro(TemplateAIVerslag, macro)); err != nil || limit+600 <= longest {
			t.Errorf("%s = %d: a run of full length (%d s without an end) would be a problem", macro, limit, longest)
		}
	}
}

// The parts of AI-verslag that are not on every installation: a stopped
// unit is a problem where systemd knows it, and none where it is not
// installed or masked.
func TestShippedAIVerslagOptionalParts(t *testing.T) {
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	off, on, broken := s("inactive", "inactive", "inactive"), s("active", "active", "active"), s("failed", "failed", "failed")
	state := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ",ActiveState]" }
	load := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ",LoadState]" }
	for rule, unit := range map[string]string{
		"De meldwachter van AI-verslag draait niet":      "meldwachter.service",
		"AI-verslag plant de werker niet":                "werker.timer",
		"AI-verslag plant geen momentopname naar GitHub": "github.timer",
	} {
		for _, c := range []struct {
			name         string
			state, known []Sample
			want         bool
		}{
			{"stopped", off, s("loaded"), true},
			{"failed", broken, s("loaded"), true},
			{"running", on, s("loaded"), false},
			{"not installed", off, s("not-found"), false},
			{"masked", off, s("masked"), false},
			{"installed a moment ago", off, s("loaded", "not-found"), true},
			{"removed a moment ago", off, s("not-found", "loaded"), false},
			{"two values only", s("inactive", "inactive"), s("loaded"), false},
			{"restarting", s("inactive", "activating", "inactive"), s("loaded"), false},
		} {
			fired, _, _ := aivRule(t, rule, now, map[string][]Sample{state(unit): c.state, load(unit): c.known})
			if fired != c.want {
				t.Errorf("%s, %s: fired %v, want %v", rule, c.name, fired, c.want)
			}
		}
		// Before systemd said whether the unit exists, nothing is known.
		if fired, known, _ := aivRule(t, rule, now, map[string][]Sample{state(unit): off}); fired || known {
			t.Errorf("%s without a load state: fired %v, known %v", rule, fired, known)
		}
	}
	// The analyses and the insight are part of every installation: their
	// timers have no such condition.
	for _, rule := range []string{"AI-verslag plant geen analyses", "AI-verslag plant geen inzichten"} {
		job := map[string]string{"AI-verslag plant geen analyses": "run", "AI-verslag plant geen inzichten": "inzicht"}[rule]
		if fired, known, _ := aivRule(t, rule, now, map[string][]Sample{state(job + ".timer"): off}); !fired || !known {
			t.Errorf("%s with the timer off: fired %v, known %v", rule, fired, known)
		}
		if strings.Contains(shippedTrigger(t, TemplateAIVerslag, rule).Expression, "LoadState") {
			t.Errorf("%s looks at the load state", rule)
		}
	}
}

// A slow API, an Ollama that does not answer or has no models, and a job
// that failed.
func TestShippedAIVerslagAnswers(t *testing.T) {
	now := time.Now()
	every := func(step time.Duration, n int, v string) []Sample {
		out := make([]string, n)
		for i := range out {
			out[i] = v
		}
		return series(now, step, out...)
	}
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	const (
		speed  = "cf.http.local.time[8088,/api/app/ping]"
		tags   = "cf.http.local[11434,/api/tags]"
		models = "cf.http.local.body[11434,/api/tags]"
	)
	result := func(job string) string { return "systemd.unit.info[aiverslag-" + job + ".service,Result]" }
	fine := map[string][]Sample{result("run"): s("success"), result("inzicht"): s("success"), result("werker"): s(""), result("github"): s("exec-condition")}
	with := func(job, v string) map[string][]Sample {
		out := map[string][]Sample{}
		for k, h := range fine {
			out[k] = h
		}
		out[result(job)] = s(v)
		return out
	}
	for _, c := range []struct {
		name, rule string
		hist       map[string][]Sample
		want       bool
		shown      string
	}{
		{"slow for 10 minutes", "AI-verslag is traag", map[string][]Sample{speed: every(time.Minute, 12, "3500")}, true, "3500 ms"},
		{"one quick answer", "AI-verslag is traag", map[string][]Sample{speed: s("3500", "3500", "3500", "120", "3500", "3500", "3500", "3500", "3500", "3500", "3500")}, false, ""},
		{"quick", "AI-verslag is traag", map[string][]Sample{speed: every(time.Minute, 12, "85")}, false, ""},
		{"exactly the limit", "AI-verslag is traag", map[string][]Sample{speed: every(time.Minute, 12, "3000")}, false, ""},

		{"Ollama gives no answer", "Ollama antwoordt niet", map[string][]Sample{tags: every(time.Minute, 5, "0")}, true, ""},
		{"Ollama gives an error", "Ollama antwoordt niet", map[string][]Sample{tags: every(time.Minute, 5, "500")}, true, ""},
		{"Ollama missed one answer", "Ollama antwoordt niet", map[string][]Sample{tags: s("0", "200", "0", "0", "0")}, false, ""},
		{"Ollama answers", "Ollama antwoordt niet", map[string][]Sample{tags: every(time.Minute, 5, "200")}, false, ""},
		{"two answers only", "Ollama antwoordt niet", map[string][]Sample{tags: s("0", "0")}, false, ""},

		{"no models", "Ollama heeft geen modellen", map[string][]Sample{models: every(2*time.Minute, 5, "0")}, true, ""},
		{"models", "Ollama heeft geen modellen", map[string][]Sample{models: every(2*time.Minute, 5, "3")}, false, ""},
		{"a model came back", "Ollama heeft geen modellen", map[string][]Sample{models: series(now, 2*time.Minute, "1", "0", "0", "0", "0")}, false, ""},
		{"the last model just went", "Ollama heeft geen modellen", map[string][]Sample{models: series(now, 2*time.Minute, "0", "0", "0", "2", "2")}, false, ""},
		{"two counts only", "Ollama heeft geen modellen", map[string][]Sample{models: series(now, 2*time.Minute, "0", "0")}, false, ""},

		{"every job fine", "Een analyse van AI-verslag mislukte", fine, false, ""},
		{"the analysis failed", "Een analyse van AI-verslag mislukte", with("run", "exit-code"), true, ""},
		{"the snapshot ran into its time limit", "Een analyse van AI-verslag mislukte", with("github", "timeout"), true, ""},
		{"the worker was killed", "Een analyse van AI-verslag mislukte", with("werker", "oom-kill"), true, ""},
	} {
		fired, _, shown := aivRule(t, c.rule, now, c.hist)
		if fired != c.want || (c.shown != "" && shown != c.shown) {
			t.Errorf("%s: fired %v showing %q, want %v showing %q", c.name, fired, shown, c.want, c.shown)
		}
	}
	// A rule behind another one keeps silent while that one reports the
	// cause, and the severities follow what each part costs.
	for rule, want := range map[string]struct {
		severity int
		first    string
	}{
		"AI-verslag is traag":                       {2, "AI-verslag antwoordt niet"},
		"Ollama antwoordt niet":                     {3, "Ollama draait niet"},
		"Ollama heeft geen modellen":                {3, "Ollama antwoordt niet"},
		"De meldwachter van AI-verslag draait niet": {4, "Agent meldt zich niet"},
	} {
		tr := shippedTrigger(t, TemplateAIVerslag, rule)
		if tr.Severity == nil || *tr.Severity != want.severity || len(tr.DependsOn) == 0 || tr.DependsOn[0] != want.first {
			t.Errorf("%s: severity %v, depends on %v", rule, tr.Severity, tr.DependsOn)
		}
	}
}

// The number of models is the number of entries in the list Ollama gives,
// also when that list is empty or null.
func TestAIVerslagModelCount(t *testing.T) {
	var steps []Step
	for _, st := range shippedTemplates() {
		if st.input.Name != TemplateAIVerslag {
			continue
		}
		for _, it := range st.items {
			if it.Key == "cf.http.local.body[11434,/api/tags]" {
				steps = it.Preprocessing
			}
			if it.Key == "cf.http.local.body[11434,/api/ps]" && (len(it.Preprocessing) != 1 || it.ValueType != "unsigned") {
				t.Errorf("loaded models: %+v", it)
			}
		}
	}
	if len(steps) != 1 {
		t.Fatalf("steps of the model count: %+v", steps)
	}
	for body, want := range map[string]string{
		`{"models":[{"name":"llama3.1:8b","model":"llama3.1:8b","size":4920753328,"details":{"family":"llama","parameter_size":"8.0B"}},{"name":"qwen2.5:14b","size":8988124069}]}`: "2",
		`{"models":[{"name":"llama3.1:8b"}]}`: "1",
		`{"models":[]}`:                       "0",
		`{"models":null}`:                     "0",
		`{}`:                                  "0",
	} {
		got, discard, err := stepValue(steps[0], body, nil, time.Now())
		if err != nil || discard || got != want {
			t.Errorf("%s: %q (discard %v, %v), want %s", body, got, discard, err, want)
		}
	}
	// Something that is not the answer of Ollama is not "no models".
	for _, body := range []string{"", "<html>502 Bad Gateway</html>", `{"models":`} {
		if got, _, err := stepValue(steps[0], body, nil, time.Now()); err == nil {
			t.Errorf("%q: %q without an error", body, got)
		}
	}
}

// AI-verslag through the whole engine, with a stand-in agent: a healthy
// machine without the snapshot to GitHub is quiet, and then each rule opens
// and closes: no models, an analysis that does not end (before and after a
// restart of the machine), a stopped alert watcher that is then removed, a
// snapshot job that is installed with its timer off, and a slow API.
func TestShippedAIVerslagProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('ai1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	raw, _ := json.Marshal(protocol.Facts{Hostname: "ai1", Virtualization: "lxc"})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, raw)

	state := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ",ActiveState]" }
	load := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ",LoadState]" }
	result := func(job string) string { return "systemd.unit.info[aiverslag-" + job + ".service,Result]" }
	age := func(job string) string { return "cf.unit.age[aiverslag-" + job + ".service]" }
	const (
		health, speed = "cf.http.local[8088,/api/app/ping]", "cf.http.local.time[8088,/api/app/ping]"
		tags, models  = "cf.http.local[11434,/api/tags]", "cf.http.local.body[11434,/api/tags]"
		loaded        = "cf.http.local.body[11434,/api/ps]"
		twoModels     = `{"models":[{"name":"llama3.1:8b","size":4920753328},{"name":"qwen2.5:14b","size":8988124069}]}`
	)
	// What the machine answers: everything runs, and the snapshot to
	// GitHub is not installed.
	var mu sync.Mutex
	answer := map[string]string{
		state("web.service"): "active", state("meldwachter.service"): "active", load("meldwachter.service"): "loaded",
		health: "200", speed: "45",
		state("run.timer"): "active", state("inzicht.timer"): "active",
		state("werker.timer"): "active", load("werker.timer"): "loaded",
		state("github.timer"): "inactive", load("github.timer"): "not-found",
		result("run"): "success", result("inzicht"): "success", result("werker"): "success", result("github"): "success",
		"systemd.unit.info[ollama.service,ActiveState]": "active", tags: "200", models: twoModels, loaded: `{"models":[]}`,
	}
	// The ages, and how much each grows per minute.
	ageNow := map[string]int{"run": 600, "inzicht": 120, "werker": 60}
	grows := map[string]int{"run": 60, "inzicht": 60, "werker": 60}
	asked := map[string]int{}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,"1"]}]}}`, node.String())
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			asked[q.Key]++
			job := strings.TrimSuffix(strings.TrimPrefix(q.Key, "cf.unit.age[aiverslag-"), ".service]")
			v, ok := answer[q.Key]
			switch {
			case job != q.Key:
				if n, there := ageNow[job]; there {
					res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: strconv.Itoa(n)})
				} else {
					res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, NotApplicable: true,
						Error: "de unit aiverslag-" + job + ".service is er niet op deze machine"})
				}
			case ok && v == "":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "geen antwoord op poort 8088"})
			case ok:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: v})
			default:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
			}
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
	linked := false
	for _, tpl := range templates {
		if tpl.Name == TemplateAIVerslag {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
			linked = true
		}
	}
	if !linked {
		t.Fatal("no template " + TemplateAIVerslag)
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	mine := regexp.MustCompile(`AI-verslag|Ollama`)
	// step lets minutes pass, with a heartbeat in each, and gives the open
	// problems of this template by name.
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			mu.Lock()
			for job, by := range grows {
				ageNow[job] += by
			}
			mu.Unlock()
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
	names := func(m map[string]Problem) string {
		var out []string
		for n, p := range m {
			if p.Suppressed != "" {
				n += " (stil)"
			}
			out = append(out, n)
		}
		sort.Strings(out)
		return strings.Join(out, " | ")
	}
	set := func(change func()) {
		mu.Lock()
		change()
		mu.Unlock()
	}
	// ran is a job that just ended a run, as it does on a healthy machine.
	ran := func(jobs ...string) {
		for _, job := range jobs {
			ageNow[job], grows[job] = 30, 60
		}
	}
	item := func(key string) (value, na, errText string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT value, not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host, key).Scan(&value, &na, &errText); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return value, na, errText
	}

	// A healthy machine without the snapshot job: quiet, also about the
	// timer that is not there.
	for range 4 {
		if got := step(3); len(got) != 0 {
			t.Fatalf("healthy machine: %s", names(got))
		}
		set(func() { ran("inzicht", "werker") })
	}
	for key, want := range map[string]string{models: "2", loaded: "0", speed: "45", health: "200"} {
		if v, na, e := item(key); v != want || na != "" || e != "" {
			t.Errorf("%s: value %q, not applicable %q, error %q, want %s", key, v, na, e, want)
		}
	}
	if v, na, e := item(age("run")); v == "" || na != "" || e != "" {
		t.Errorf("age of the analysis: value %q, not applicable %q, error %q", v, na, e)
	}
	// The job that is not installed has no age, and that is not an error.
	if v, na, e := item(age("github")); v != "" || !strings.Contains(na, "is er niet op deze machine") || e != "" {
		t.Errorf("age of a job that is not installed: value %q, not applicable %q, error %q", v, na, e)
	}
	mu.Lock()
	for _, key := range []string{age("run"), age("github"), models, loaded, speed, load("github.timer"), load("werker.timer"), load("meldwachter.service")} {
		if asked[key] == 0 {
			t.Errorf("the agent was never asked %s", key)
		}
	}
	mu.Unlock()
	if t.Failed() {
		t.FailNow()
	}

	// Ollama answers, but its models are gone.
	set(func() { answer[models] = `{"models":null}` })
	if got := step(8); len(got) != 0 {
		t.Fatalf("no models for 8 minutes: %s", names(got))
	}
	set(func() { ran("inzicht", "werker") })
	got := step(5)
	if p := got["Ollama heeft geen modellen"]; names(got) != "Ollama heeft geen modellen" || p.Severity != 3 {
		t.Fatalf("no models: %s %+v", names(got), p)
	}
	set(func() { answer[models] = twoModels; ran("inzicht", "werker") })
	if got := step(3); len(got) != 0 {
		t.Fatalf("the models are back: %s", names(got))
	}

	// No analysis ended for more than 8400 seconds: the rule waits until
	// that held for 10 minutes, and shows how long it has been.
	const overdue = "AI-verslag: analyse te lang niet gedraaid"
	set(func() { ageNow["run"] = 8000; ran("inzicht", "werker") })
	if got := step(14); len(got) != 0 {
		t.Fatalf("over the limit for 7 minutes: %s", names(got))
	}
	set(func() { ran("inzicht", "werker") })
	got = step(5)
	if p := got[overdue]; names(got) != overdue || p.Severity != 3 || !regexp.MustCompile(`^2h 3\dm$`).MatchString(p.LastValue) {
		t.Fatalf("no analysis ended: %s %+v", names(got), p)
	}
	// The machine restarts: systemd forgot the last run, and the count
	// starts again from that restart.
	set(func() {
		for _, job := range []string{"run", "inzicht", "werker"} {
			ageNow[job], grows[job] = -30, -60
		}
	})
	if got := step(3); len(got) != 0 {
		t.Fatalf("just restarted: %s", names(got))
	}
	// The other jobs run again; the analysis never does. That is a problem
	// once the machine is up for longer than the limit.
	set(func() { ran("inzicht", "werker"); ageNow["run"] = -8000 })
	if got := step(14); len(got) != 0 {
		t.Fatalf("up for 8400 seconds and 7 minutes without an analysis: %s", names(got))
	}
	set(func() { ran("inzicht", "werker") })
	got = step(5)
	if p := got[overdue]; names(got) != overdue || !regexp.MustCompile(`^2h 3\dm$`).MatchString(p.LastValue) {
		t.Fatalf("no analysis since the restart: %s %+v", names(got), p)
	}
	set(func() { ran("run", "inzicht", "werker") })
	if got := step(2); len(got) != 0 {
		t.Fatalf("an analysis ended: %s", names(got))
	}

	// The alert watcher stops. Later it is removed from the machine: an
	// installation without it has nothing to report.
	const watcher = "De meldwachter van AI-verslag draait niet"
	set(func() { answer[state("meldwachter.service")] = "failed" })
	got = step(4)
	if p := got[watcher]; names(got) != watcher || p.Severity != 4 {
		t.Fatalf("stopped alert watcher: %s %+v", names(got), p)
	}
	set(func() {
		answer[state("meldwachter.service")], answer[load("meldwachter.service")] = "inactive", "not-found"
		ran("run", "inzicht", "werker")
	})
	if got := step(7); len(got) != 0 {
		t.Fatalf("alert watcher removed: %s", names(got))
	}

	// The snapshot to GitHub gets installed, with its timer still off.
	const snapshot = "AI-verslag plant geen momentopname naar GitHub"
	set(func() {
		answer[load("github.timer")] = "loaded"
		ageNow["github"], grows["github"] = -400, -60
		ran("run", "inzicht", "werker")
	})
	got = step(7)
	if p := got[snapshot]; names(got) != snapshot || p.Severity != 3 {
		t.Fatalf("snapshot job with its timer off: %s %+v", names(got), p)
	}
	if v, na, e := item(age("github")); v == "" || na != "" || e != "" {
		t.Errorf("age of the installed job: value %q, not applicable %q, error %q", v, na, e)
	}
	set(func() { answer[state("github.timer")] = "active"; ran("run", "inzicht", "werker") })
	if got := step(2); len(got) != 0 {
		t.Fatalf("timer of the snapshot on: %s", names(got))
	}

	// The API takes more than 3 seconds, for 10 minutes.
	const slow = "AI-verslag is traag"
	set(func() { answer[speed] = "4200"; ran("run", "inzicht", "werker") })
	if got := step(8); len(got) != 0 {
		t.Fatalf("slow for 8 minutes: %s", names(got))
	}
	set(func() { ran("inzicht", "werker") })
	got = step(4)
	if p := got[slow]; names(got) != slow || p.Severity != 2 || p.LastValue != "4200 ms" {
		t.Fatalf("slow API: %s %+v", names(got), p)
	}
	set(func() { answer[speed] = "60"; ran("inzicht", "werker") })
	if got := step(2); len(got) != 0 {
		t.Fatalf("quick again: %s", names(got))
	}
}
