package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The template for the containers of a node: it stands alone, asks the
// agent six values per container, and its four rules only show.
func TestContainerRules(t *testing.T) {
	rule := shippedRule(t, TemplateContainers, "cf.docker.container.discovery")
	if rule.Type != "agent" || rule.Delay != "10m" || rule.Lifetime != "1d" {
		t.Fatalf("the containers are read by the agent every ten minutes and kept for a day: %q %q %q", rule.Type, rule.Delay, rule.Lifetime)
	}
	// Linked to nothing by itself: no kind of node gets it, and no other
	// template brings it along.
	for _, k := range NodeKinds() {
		if k.Template == TemplateContainers {
			t.Errorf("every %s gets the template by itself", k.Kind)
		}
	}
	for _, st := range shippedTemplates() {
		if slices.Contains(st.input.Linked, TemplateContainers) {
			t.Errorf("%s brings the template along", st.input.Name)
		}
		if st.input.Name == TemplateContainers && (len(st.items) != 0 || len(st.triggers) != 0 || len(st.rules) != 1 || len(st.input.Linked) != 0) {
			t.Errorf("the template is one discovery rule and nothing else: %d items, %d triggers, %d rules, linked %v",
				len(st.items), len(st.triggers), len(st.rules), st.input.Linked)
		}
	}
	items := map[string]ItemInput{}
	for _, it := range rule.ItemPrototypes {
		_, params := protocol.ParseItemKey(it.Key)
		if it.Type != "agent" || len(params) != 2 || params[0] != "{#CONTAINER}" || !strings.HasPrefix(it.Name, "Container {#CONTAINER}: ") {
			t.Errorf("item %+v", it)
			continue
		}
		items[params[1]] = it
	}
	if len(items) != 6 {
		t.Fatalf("items: %v", items)
	}
	for what, want := range map[string][2]string{"state": {"char", ""}, "image": {"char", ""}, "unhealthy": {"unsigned", ""},
		"restarts": {"unsigned", ""}, "oom": {"unsigned", ""}, "image.age": {"unsigned", "s"}} {
		it, ok := items[what]
		if !ok || it.ValueType != want[0] || it.Units != want[1] {
			t.Errorf("%s: %+v, want a %s in %q", what, it, want[0], want[1])
		}
		// Only the counter of restarts is kept as the change since the
		// last time: Docker starts it again at 0 for a container that is
		// made anew.
		if change := len(it.Preprocessing) == 1 && it.Preprocessing[0].Type == "SIMPLE_CHANGE"; change != (what == "restarts") || len(it.Preprocessing) > 1 {
			t.Errorf("%s: preprocessing %+v", what, it.Preprocessing)
		}
	}
	// Four rules, none of which alerts or waits for another.
	triggers := map[string]TriggerInput{}
	for _, tr := range rule.TriggerPrototypes {
		triggers[tr.Name] = tr
		if tr.Severity == nil || *tr.Severity != 1 || len(tr.DependsOn) != 0 || tr.Description == "" {
			t.Errorf("%s: %+v", tr.Name, tr)
		}
		// Each shows what the container does now, the image rule which
		// image and how old.
		shown := []string{"state"}
		if tr.Name == containerStale {
			shown = []string{"image", "image.age"}
		}
		for _, what := range shown {
			if !strings.Contains(tr.Expression, "info(/"+TemplateContainers+"/cf.docker.container[{#CONTAINER},"+what+"])") {
				t.Errorf("%s does not show %s: %s", tr.Name, what, tr.Expression)
			}
		}
	}
	if len(triggers) != 4 {
		t.Fatalf("rules: %v", triggers)
	}
	for _, name := range []string{containerSick, containerLoop, containerOOM, containerStale} {
		if _, ok := triggers[name]; !ok {
			t.Errorf("no rule %q", name)
		}
	}
	if got := [3]string{shippedMacro(TemplateContainers, "{$CONTAINER.IGNORE}"), shippedMacro(TemplateContainers, "{$CONTAINER.RESTARTS.MAX}"),
		shippedMacro(TemplateContainers, "{$CONTAINER.IMAGE.AGE.MAX}")}; got != [3]string{"^$", "3", "365d"} {
		t.Errorf("macros: %q", got)
	}

	// A container without a health check gets no item and no rule about
	// one; with a health check nothing is left out.
	plain := func(s string) string { return s }
	for check, want := range map[string][]string{"1": {}, "0": {items["unhealthy"].Name, containerSick}} {
		var out []string
		for _, o := range rule.Overrides {
			if ok, err := o.Filter.matches(map[string]string{"{#CONTAINER}": "web", "{#HEALTHCHECK}": check}, plain); err != nil {
				t.Fatal(err)
			} else if !ok {
				continue
			}
			for _, op := range o.Operations {
				if op.Discover == nil || *op.Discover || op.Operator != "EQUAL" {
					t.Errorf("%s: operation %+v", o.Name, op)
					continue
				}
				out = append(out, op.Value)
				if op.Object != map[bool]string{true: "trigger_prototype", false: "item_prototype"}[op.Value == containerSick] {
					t.Errorf("%s: %q is no %s", o.Name, op.Value, op.Object)
				}
			}
		}
		if strings.Join(out, "|") != strings.Join(want, "|") {
			t.Errorf("a container with {#HEALTHCHECK} %s leaves out %q, want %q", check, out, want)
		}
	}
	// No other rule reads the item that is left out.
	for name, tr := range triggers {
		if name != containerSick && strings.Contains(tr.Expression, ",unhealthy]") {
			t.Errorf("%s reads the health check, which not every container has", name)
		}
	}
	// The filter keeps every name until the macro names some.
	for _, c := range []struct {
		ignore, name string
		want         bool
	}{
		{"^$", "web", true}, {"^$", "tmp-job", true},
		{"^tmp-", "tmp-job", false}, {"^tmp-", "web", true}, {"^(web|db)$", "db", false}, {"^(web|db)$", "db2", true},
	} {
		expand := func(s string) string { return strings.ReplaceAll(s, "{$CONTAINER.IGNORE}", c.ignore) }
		if got, err := rule.Filter.matches(map[string]string{"{#CONTAINER}": c.name}, expand); err != nil || got != c.want {
			t.Errorf("{$CONTAINER.IGNORE} %q keeps %q: %v %v, want %v", c.ignore, c.name, got, err, c.want)
		}
	}

	// When each rule is a problem.
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) } // the newest value first
	key := func(what string) string { return "cf.docker.container[web," + what + "]" }
	const year = 365 * 24 * 3600
	quiet := []string{"0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0"}
	at := func(minutes ...int) []Sample { // restarts so many minutes ago
		v := slices.Clone(quiet)
		for _, m := range minutes {
			v[m] = "1"
		}
		return s(v...)
	}
	for _, c := range []struct {
		name, trigger string
		hist          map[string][]Sample
		macros        map[string]string
		want          bool
	}{
		{"healthy", containerSick, map[string][]Sample{key("unhealthy"): s(quiet...)}, nil, false},
		{"unhealthy for five minutes", containerSick, map[string][]Sample{key("unhealthy"): s("1", "1", "1", "1", "1", "1")}, nil, true},
		{"one failed check", containerSick, map[string][]Sample{key("unhealthy"): s("1", "0", "0", "0", "0", "0")}, nil, false},
		{"healthy again", containerSick, map[string][]Sample{key("unhealthy"): s("0", "1", "1", "1", "1", "1")}, nil, false},

		{"no restarts", containerLoop, map[string][]Sample{key("restarts"): at()}, nil, false},
		{"two restarts in a quarter", containerLoop, map[string][]Sample{key("restarts"): at(0, 6)}, nil, false},
		{"three restarts in a quarter", containerLoop, map[string][]Sample{key("restarts"): at(0, 6, 12)}, nil, true},
		{"three restarts, one of them longer ago", containerLoop, map[string][]Sample{key("restarts"): at(0, 6, 18)}, nil, false},
		{"three at once", containerLoop, map[string][]Sample{key("restarts"): s("3", "0", "0")}, nil, true},
		{"a container that may restart more often", containerLoop, map[string][]Sample{key("restarts"): at(0, 6, 12)},
			map[string]string{`{$CONTAINER.RESTARTS.MAX}:web`: "5"}, false},
		{"the number of another container", containerLoop, map[string][]Sample{key("restarts"): at(0, 6, 12)},
			map[string]string{`{$CONTAINER.RESTARTS.MAX}:db`: "5"}, true},
		{"a lower number for every container", containerLoop, map[string][]Sample{key("restarts"): at(0, 6)},
			map[string]string{`{$CONTAINER.RESTARTS.MAX}`: "2"}, true},

		{"no process was stopped", containerOOM, map[string][]Sample{key("oom"): s("0", "0")}, nil, false},
		{"a process was stopped", containerOOM, map[string][]Sample{key("oom"): s("1", "0")}, nil, true},
		{"the container started again", containerOOM, map[string][]Sample{key("oom"): s("0", "1")}, nil, false},

		{"a young image", containerStale, map[string][]Sample{key("image.age"): s("864000")}, nil, false},
		{"exactly the term", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(year))}, nil, false},
		{"a second past the term", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(year + 1))}, nil, true},
		{"the rule switched off", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(9 * year))},
			map[string]string{`{$CONTAINER.IMAGE.AGE.MAX}`: "0"}, false},
		{"switched off for this container", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(9 * year))},
			map[string]string{`{$CONTAINER.IMAGE.AGE.MAX}:web`: "0"}, false},
		{"switched off for another container", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(9 * year))},
			map[string]string{`{$CONTAINER.IMAGE.AGE.MAX}:db`: "0"}, true},
		{"a longer term for this container", containerStale, map[string][]Sample{key("image.age"): s(fmt.Sprint(year + 1))},
			map[string]string{`{$CONTAINER.IMAGE.AGE.MAX}:web`: "730d"}, false},
		{"a shorter term", containerStale, map[string][]Sample{key("image.age"): s("864000")},
			map[string]string{`{$CONTAINER.IMAGE.AGE.MAX}`: "1w"}, true},
	} {
		e, err := ParseExpression(strings.ReplaceAll(triggers[c.trigger].Expression, "{#CONTAINER}", "web"))
		if err != nil {
			t.Fatalf("%s: %v", c.trigger, err)
		}
		hist := func(ref string) ([]Sample, bool) { v, ok := c.hist[ref]; return v, ok }
		macros := func(name, context string) (string, bool) {
			if v, ok := c.macros[name+":"+context]; ok {
				return v, true
			}
			if v, ok := c.macros[name]; ok {
				return v, true
			}
			v := shippedMacro(TemplateContainers, name)
			return v, v != ""
		}
		got, _, ok := e.EvalEach(now, now.Add(-24*time.Hour), hist, nil, nil, macros)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	// The rule of your own the documentation gives: a container that has
	// to run.
	own, err := ParseExpression(`find(/docker1/cf.docker.container[db,state],,"like","running")=0`)
	if err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]bool{"running": false, "running (healthy)": false, "running (unhealthy)": false,
		"exited (0)": true, "exited (137)": true, "restarting": true, "paused": true, "created": true} {
		hist := func(ref string) ([]Sample, bool) {
			return s(state), ref == "cf.docker.container[db,state]"
		}
		if got, _, ok := own.EvalEach(now, now.Add(-24*time.Hour), hist, nil, nil, nil); !ok || got != want {
			t.Errorf("a container that has to run, in state %q: %v (known %v), want %v", state, got, ok, want)
		}
	}
}

// The two alerts of the node about its containers name the containers.
func TestNodeContainerAlertsNameTheContainers(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	now := time.Now()
	for name, list := range map[string]string{"Container is niet gezond": "cf.docker.health[unhealthy.list]", "Container blijft herstarten": "cf.docker.health[restarting.list]"} {
		tr := shippedTrigger(t, ln, name)
		e, err := ParseExpression(tr.Expression)
		if err != nil {
			t.Fatal(err)
		}
		hist := func(ref string) ([]Sample, bool) {
			if ref == list {
				return series(now, time.Minute, "db, web (4×)"), true
			}
			return nil, false
		}
		if got := e.InfoText(now, now.Add(-time.Hour), hist, nil, nil, nil); got != "db, web (4×)" {
			t.Errorf("%s shows %q", name, got)
		}
		if *tr.Severity != 3 || !slices.Contains(tr.DependsOn, "Agent meldt zich niet") {
			t.Errorf("%s: %+v", name, tr)
		}
	}
}

// containerLab is one node with Docker, the stand-in for its agent and the
// engine that watches it, minute by minute.
type containerLab struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	db    *pgxpool.Pool
	admin events.Actor
	host  uuid.UUID
	now   time.Time

	mu sync.Mutex
	// agent is what the agent answers per key, fail what it answers as
	// an error.
	agent map[string]string
	fail  map[string]string
	asked map[string]int
}

func containerKey(name, what string) string { return "cf.docker.container[" + name + "," + what + "]" }

func newContainerLab(t *testing.T) *containerLab {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	l := &containerLab{t: t, ctx: ctx, db: pool, agent: map[string]string{}, fail: map[string]string{}, asked: map[string]int{},
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('docker1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	facts, _ := json.Marshal(protocol.Facts{Hostname: "docker1", Mounts: &protocol.MountFacts{Other: []string{}}})
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, []any{node}},
		{`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, []any{node, facts}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,"1"]}]}}`, node.String())
	}))
	t.Cleanup(vm.Close)

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	// A value of a container that is not in the list does not apply, as
	// the agent says of a container that is gone.
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			l.asked[q.Key]++
			v, ok := l.agent[q.Key]
			switch {
			case l.fail[q.Key] != "":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: l.fail[q.Key]})
			case ok:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: v})
			case strings.HasPrefix(q.Key, "cf.docker.container["):
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "deze container is er niet meer op deze node", NotApplicable: true})
			default:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
			}
		}
		return res, nil
	})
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
	l.host = hosts[0].ID
	l.s, l.now = s, time.Now()
	s.eng.started = l.now.Add(-2 * time.Hour)
	return l
}

// link applies the template of the containers to the node.
func (l *containerLab) link() {
	l.t.Helper()
	templates, err := l.s.ListTemplates(l.ctx)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, tpl := range templates {
		if tpl.Name == TemplateContainers {
			if _, err := l.s.CreateLink(l.ctx, l.admin, tpl.ID, LinkInput{HostID: &l.host}); err != nil {
				l.t.Fatal(err)
			}
			return
		}
	}
	l.t.Fatalf("no template %s", TemplateContainers)
}

// run is a container the node has: check says whether it has a health
// check, the values are what the agent answers about it.
func (l *containerLab) run(name string, check bool, values map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.agent["lld:"+name] = map[bool]string{true: "1", false: "0"}[check]
	for what, v := range values {
		l.agent[containerKey(name, what)] = v
	}
	l.list()
}

// set changes what the agent answers about a container.
func (l *containerLab) set(name string, values map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for what, v := range values {
		l.agent[containerKey(name, what)] = v
	}
}

// remove takes a container off the node.
func (l *containerLab) remove(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.agent {
		if k == "lld:"+name || strings.HasPrefix(k, "cf.docker.container["+name+",") {
			delete(l.agent, k)
		}
	}
	l.list()
}

// list writes the answer of the discovery from the containers there are.
func (l *containerLab) list() {
	var names []string
	for k := range l.agent {
		if name, ok := strings.CutPrefix(k, "lld:"); ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	rows := []map[string]string{}
	for _, n := range names {
		rows = append(rows, map[string]string{"{#CONTAINER}": n, "{#IMAGE}": "example.com/" + n, "{#PROJECT}": "", "{#HEALTHCHECK}": l.agent["lld:"+n]})
	}
	b, _ := json.Marshal(rows)
	l.agent["cf.docker.container.discovery"] = string(b)
}

// step lets the minutes pass and gives the open problems of the
// containers of the node. The node is a new one, so it has the templates
// of its kind as well; their problems are not in the list.
func (l *containerLab) step(minutes int) map[string]Problem {
	l.t.Helper()
	for range minutes {
		l.now = l.now.Add(time.Minute)
		if err := l.s.Tick(l.ctx, l.now); err != nil {
			l.t.Fatal(err)
		}
	}
	list, err := l.s.ListProblems(l.ctx, false, 0)
	if err != nil {
		l.t.Fatal(err)
	}
	out := map[string]Problem{}
	for _, p := range list {
		if strings.HasPrefix(p.Name, "Container ") && strings.Contains(p.Name, ": ") {
			out[p.Name] = p
		}
	}
	return out
}

// names lists what the discovery made of the containers in a table; lost
// gives only what the node no longer has.
func (l *containerLab) names(table string, lost bool) string {
	l.t.Helper()
	q := `SELECT name FROM ` + table + ` WHERE host_id = $1 AND discovered_by IS NOT NULL AND name LIKE 'Container %:%'`
	if lost {
		q += ` AND lost_at IS NOT NULL`
	}
	rows, err := l.db.Query(l.ctx, q+` ORDER BY name`, l.host)
	if err != nil {
		l.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			l.t.Fatal(err)
		}
		out = append(out, n)
	}
	return "\n" + strings.Join(out, "\n") + "\n"
}

// discovery gives the state of the rule on the node.
func (l *containerLab) discovery() DiscoveryState {
	l.t.Helper()
	states, err := l.s.HostDiscovery(l.ctx, l.host)
	if err != nil {
		l.t.Fatal(err)
	}
	for _, st := range states {
		if st.Key == "cf.docker.container.discovery" {
			return st
		}
	}
	l.t.Fatalf("the rule did not run on the node: %+v", states)
	return DiscoveryState{}
}

func (l *containerLab) count(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked[key]
}

// The containers of a node through the engine: nothing until the template
// is linked, then items and rules per container, each problem with its
// start, its end and what the container does, and a container that goes.
func TestShippedContainers(t *testing.T) {
	l := newContainerLab(t)
	const day = 24 * 3600
	fine := func(image string, age int) map[string]string {
		return map[string]string{"state": "running", "image": image, "restarts": "0", "oom": "0", "image.age": fmt.Sprint(age)}
	}
	web := fine("nginx:1.19 (0f5c1a9d3b7e)", 366*day)
	web["state"], web["unhealthy"] = "running (healthy)", "0"
	db := fine("postgres:16 (9a8b7c6d5e4f)", 30*day)
	db["state"], db["unhealthy"], db["restarts"] = "running (healthy)", "0", "7"
	l.run("web", true, web)
	l.run("db", true, db)
	l.run("cache", false, fine("redis:7 (1a2b3c4d5e6f)", 400*day))
	l.run("tmp-job", false, fine("alpine (aaaabbbbcccc)", 800*day))

	// The template comes with ClusterForge and applies to nothing: a new
	// node gets the templates of its kind, and this one is not among them.
	if got := l.step(3); len(got) != 0 || l.names("mon_items", false) != "\n\n" || l.count("cf.docker.container.discovery") != 0 {
		t.Fatalf("before the template is linked: %v %s, asked %d times", problemNames(got), l.names("mon_items", false), l.count("cf.docker.container.discovery"))
	}
	if _, err := l.s.UpdateHost(l.ctx, l.admin, l.host, HostInput{Name: "docker1", Mode: "cf", Macros: []Macro{
		{Macro: "{$CONTAINER.IGNORE}", Value: "^tmp-"},
		{Macro: `{$CONTAINER.RESTARTS.MAX:"db"}`, Value: "10"},
		{Macro: `{$CONTAINER.IMAGE.AGE.MAX:"cache"}`, Value: "0"},
	}}); err != nil {
		t.Fatal(err)
	}
	// An agent from before these items: the rule says what helps, and
	// tries again once the agent is updated.
	l.mu.Lock()
	l.fail["cf.docker.container.discovery"] = "item wordt niet ondersteund"
	l.mu.Unlock()
	l.link()
	l.step(2)
	if st := l.discovery(); st.Error != "vraagt een nieuwere agent; werk de agent bij" || st.Entities != 0 || l.names("mon_items", false) != "\n\n" {
		t.Fatalf("an older agent: %+v", st)
	}
	l.mu.Lock()
	delete(l.fail, "cf.docker.container.discovery")
	l.mu.Unlock()

	// Found: six values per container, five without a health check, and
	// nothing of the container the macro leaves out.
	got := l.step(8)
	if want := `
Container cache: automatische herstarts
Container cache: image
Container cache: leeftijd van het image
Container cache: proces gestopt wegens geheugentekort
Container cache: toestand
Container db: automatische herstarts
Container db: gezondheidscontrole faalt
Container db: image
Container db: leeftijd van het image
Container db: proces gestopt wegens geheugentekort
Container db: toestand
Container web: automatische herstarts
Container web: gezondheidscontrole faalt
Container web: image
Container web: leeftijd van het image
Container web: proces gestopt wegens geheugentekort
Container web: toestand
`; l.names("mon_items", false) != want {
		t.Fatalf("items:%s", l.names("mon_items", false))
	}
	if want := `
Container cache: blijft herstarten
Container cache: image ouder dan de termijn
Container cache: proces gestopt wegens geheugentekort (OOM)
Container db: blijft herstarten
Container db: image ouder dan de termijn
Container db: niet gezond
Container db: proces gestopt wegens geheugentekort (OOM)
Container web: blijft herstarten
Container web: image ouder dan de termijn
Container web: niet gezond
Container web: proces gestopt wegens geheugentekort (OOM)
`; l.names("mon_triggers", false) != want {
		t.Fatalf("triggers:%s", l.names("mon_triggers", false))
	}
	if st := l.discovery(); st.Error != "" || st.Entities != 3 || st.Lost != 0 {
		t.Errorf("discovery: %+v", st)
	}
	if l.count(containerKey("cache", "unhealthy")) != 0 || l.count(containerKey("tmp-job", "state")) != 0 || l.count(containerKey("web", "state")) == 0 {
		t.Errorf("asked: cache unhealthy %d, tmp-job %d, web %d", l.count(containerKey("cache", "unhealthy")), l.count(containerKey("tmp-job", "state")), l.count(containerKey("web", "state")))
	}
	// The only problem: the image of web is older than a year. That of
	// cache is older still, with the rule switched off for it. The
	// problem only shows, with the image and its age.
	const stale, sick, loop, oom = "Container web: image ouder dan de termijn", "Container web: niet gezond", "Container web: blijft herstarten", "Container cache: proces gestopt wegens geheugentekort (OOM)"
	if p := got[stale]; len(got) != 1 || p.Severity != 1 || p.LastValue != "nginx:1.19 (0f5c1a9d3b7e); 366d" || p.HostName != "docker1" {
		t.Fatalf("an old image: %v %+v", problemNames(got), p)
	}

	// The health check of web fails: a problem after five minutes, with
	// what the container does, and over with the first good check.
	l.set("web", map[string]string{"unhealthy": "1", "state": "running (unhealthy)"})
	if got := l.step(3); len(got) != 1 {
		t.Fatalf("three minutes unhealthy: %v", problemNames(got))
	}
	got = l.step(3)
	if p := got[sick]; len(got) != 2 || p.Severity != 1 || p.LastValue != "running (unhealthy)" {
		t.Fatalf("six minutes unhealthy: %v %+v", problemNames(got), p)
	}
	l.set("web", map[string]string{"unhealthy": "0", "state": "running (healthy)"})
	if got := l.step(1); len(got) != 1 || got[stale].Name == "" {
		t.Fatalf("healthy again: %v", problemNames(got))
	}

	// Both start again every minute. Three times is a problem for web;
	// db may do it ten times.
	for i := 1; i <= 3; i++ {
		l.set("web", map[string]string{"restarts": fmt.Sprint(i)})
		l.set("db", map[string]string{"restarts": fmt.Sprint(7 + i)})
		got = l.step(1)
		if _, open := got[loop]; open != (i == 3) || len(got) != map[bool]int{false: 1, true: 2}[i == 3] {
			t.Fatalf("after %d restarts: %v", i, problemNames(got))
		}
	}
	if p := got[loop]; p.Severity != 1 || p.LastValue != "running (healthy)" {
		t.Errorf("restarting: %+v", p)
	}
	for i := 4; i <= 10; i++ {
		l.set("db", map[string]string{"restarts": fmt.Sprint(7 + i)})
		got = l.step(1)
		if _, open := got["Container db: blijft herstarten"]; open != (i == 10) {
			t.Fatalf("db after %d restarts: %v", i, problemNames(got))
		}
	}
	// web is made anew and counts from 0 again: that is no restart, and
	// the next one counts as one. A quarter later both are over.
	l.set("web", map[string]string{"restarts": "0"})
	l.step(1)
	l.set("web", map[string]string{"restarts": "1"})
	if got := l.step(1); len(got) != 3 {
		t.Fatalf("made anew: %v", problemNames(got))
	}
	if got := l.step(16); len(got) != 1 || got[stale].Name == "" {
		t.Fatalf("a quiet quarter later: %v", problemNames(got))
	}

	// The kernel stops a process of cache: a problem while Docker says
	// so, with how the container ended.
	l.set("cache", map[string]string{"oom": "1", "state": "exited (137)"})
	got = l.step(1)
	if p := got[oom]; len(got) != 2 || p.Severity != 1 || p.LastValue != "exited (137)" {
		t.Fatalf("out of memory: %v %+v", problemNames(got), p)
	}
	l.set("cache", map[string]string{"oom": "0", "state": "running"})
	if got := l.step(1); len(got) != 1 {
		t.Fatalf("started again: %v", problemNames(got))
	}

	// web gets a new image: the problem closes with the next reading of
	// its age, within the hour.
	l.set("web", map[string]string{"image": "nginx:1.27 (77aa88bb99cc)", "image.age": "3600"})
	if got := l.step(61); len(got) != 0 {
		t.Fatalf("a new image: %v", problemNames(got))
	}

	// Docker does not answer: the rule says so and the containers stay.
	l.mu.Lock()
	l.fail["cf.docker.container.discovery"] = "Docker antwoordt niet: Cannot connect to the Docker daemon"
	l.mu.Unlock()
	l.step(11)
	if st := l.discovery(); !strings.Contains(st.Error, "Docker antwoordt niet") || st.Entities != 3 || l.names("mon_items", true) != "\n\n" {
		t.Fatalf("Docker does not answer: %+v, lost:%s", st, l.names("mon_items", true))
	}
	l.mu.Lock()
	delete(l.fail, "cf.docker.container.discovery")
	l.mu.Unlock()

	// db is removed while it has a problem. The node no longer has it:
	// its values do not apply, which is no error, and after a day its
	// items and its problem are gone.
	l.set("db", map[string]string{"oom": "1"})
	if got := l.step(2); len(got) != 1 || got["Container db: proces gestopt wegens geheugentekort (OOM)"].Name == "" {
		t.Fatalf("db out of memory: %v", problemNames(got))
	}
	l.remove("db")
	got = l.step(11)
	if st := l.discovery(); st.Error != "" || st.Entities != 2 || len(got) != 1 {
		t.Fatalf("db removed: %+v %v", st, problemNames(got))
	}
	if lost := l.names("mon_items", true); strings.Count(lost, "Container db: ") != 6 || strings.Count(lost, "\n") != 7 {
		t.Fatalf("lost items:%s", lost)
	}
	var failing, na int
	if err := l.db.QueryRow(l.ctx, `SELECT count(*) FILTER (WHERE error <> ''), count(*) FILTER (WHERE not_applicable <> '')
		FROM mon_item_values WHERE host_id = $1 AND key LIKE 'cf.docker.container[%'`, l.host).Scan(&failing, &na); err != nil || failing != 0 || na != 6 {
		t.Fatalf("values of a container that is gone: %d errors, %d that do not apply, %v", failing, na, err)
	}
	l.now = l.now.Add(24 * time.Hour)
	if got := l.step(11); len(got) != 0 || strings.Contains(l.names("mon_items", false), "Container db: ") || strings.Contains(l.names("mon_triggers", false), "Container db: ") {
		t.Fatalf("a day later: %v %s", problemNames(got), l.names("mon_items", false))
	}

	// Docker itself goes from the node: the agent lists nothing, which is
	// no error, and the containers go the same way.
	l.remove("web")
	l.remove("cache")
	l.remove("tmp-job")
	l.step(11)
	if st := l.discovery(); st.Error != "" || st.Entities != 0 || st.Lost != 11 {
		t.Fatalf("no containers left: %+v", st)
	}
	l.now = l.now.Add(24 * time.Hour)
	l.step(11)
	if got := l.names("mon_items", false) + l.names("mon_triggers", false); got != "\n\n\n\n" {
		t.Fatalf("a day after the last container: %s", got)
	}
}
