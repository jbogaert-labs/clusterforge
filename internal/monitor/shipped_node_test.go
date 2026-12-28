package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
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

// nodeRule evaluates a trigger of the Linux templates on a history, with
// the macros of both templates and those of the host on top, and gives
// what the problem would show.
func nodeRule(t *testing.T, expression string, now time.Time, hist map[string][]Sample, host map[string]string) (fired, known bool, shown string) {
	t.Helper()
	e, err := ParseExpression(expression)
	if err != nil {
		t.Fatalf("%s: %v", expression, err)
	}
	h := func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }
	macros := func(name, _ string) (string, bool) {
		if v, ok := host[name]; ok {
			return v, true
		}
		for _, tpl := range []string{"ClusterForge Linux-node", linuxBase} {
			if v := shippedMacro(tpl, name); v != "" {
				return v, true
			}
		}
		return "", false
	}
	started := now.Add(-24 * time.Hour)
	fired, _, known = e.EvalEach(now, started, h, nil, nil, macros)
	units := func(key string) string {
		if strings.HasSuffix(key, ",speed]") {
			return "bps"
		}
		return "s"
	}
	return fired, known, e.InfoText(now, started, h, nil, macros, units)
}

// The clock of a node against that of the server: a few seconds for ten
// minutes is a warning, more than a minute for some minutes is worse,
// ahead or behind alike. One measurement is not enough: a machine without
// a battery clock starts on an old time and corrects itself in seconds.
func TestShippedClockRules(t *testing.T) {
	const ln, key = "ClusterForge Linux-node", "cf.clock.offset"
	strong, warn := shippedTrigger(t, ln, "Klok wijkt sterk af"), shippedTrigger(t, ln, "Klok wijkt af")
	if *strong.Severity != 3 || *warn.Severity != 2 {
		t.Errorf("severities: %d and %d", *strong.Severity, *warn.Severity)
	}
	if len(warn.DependsOn) <= len(strong.DependsOn) || !strings.Contains(strings.Join(warn.DependsOn, "|"), strong.Name) {
		t.Errorf("the warning does not wait for the strong rule: %v", warn.DependsOn)
	}
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	repeat := func(v string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = v
		}
		return out
	}
	for _, c := range []struct {
		name   string
		rule   TriggerInput
		values []string
		want   bool
		shown  string
	}{
		{"a minute ahead", strong, repeat("75.2", 5), true, "1m 15s"},
		{"a minute behind", strong, repeat("-75.2", 5), true, "1m 15s"},
		{"half a minute", strong, repeat("30", 5), false, ""},
		{"one measurement after a start", strong, repeat("86400", 1), false, ""},
		{"two measurements", strong, repeat("86400", 2), false, ""},
		{"three measurements", strong, repeat("86400", 3), true, "1d"},
		{"corrected since", strong, []string{"0.1", "86400", "86400", "86400"}, false, ""},
		{"ahead and behind in turn", strong, []string{"75", "-75", "75", "-75", "75"}, false, ""},
		{"seconds ahead", warn, repeat("7.4", 10), true, "7s"},
		{"seconds behind", warn, repeat("-7.4", 10), true, "7s"},
		{"seconds for four minutes", warn, repeat("7.4", 4), false, ""},
		{"a good minute in between", warn, []string{"7", "7", "7", "0.2", "7", "7", "7", "7", "7", "7"}, false, ""},
		{"within the margin", warn, repeat("3", 10), false, ""},
		{"a strong offset is a warning too", warn, repeat("-75", 10), true, "1m 15s"},
	} {
		fired, known, shown := nodeRule(t, c.rule.Expression, now, map[string][]Sample{key: series(now, time.Minute, c.values...)}, nil)
		if !known || fired != c.want {
			t.Errorf("%s (%s): fired %v (known %v), want %v", c.name, c.rule.Name, fired, known, c.want)
		}
		if c.want && shown != c.shown {
			t.Errorf("%s: the problem shows %q, want %q", c.name, shown, c.shown)
		}
	}
	// A wider margin on the host counts.
	if fired, _, _ := nodeRule(t, warn.Expression, now, map[string][]Sample{key: series(now, time.Minute, repeat("7.4", 10)...)},
		map[string]string{"{$CLOCK.OFFSET.WARN}": "10"}); fired {
		t.Error("a margin of 10 seconds on the host still warns at 7")
	}
}

// A container shows the load and the clock of its host, so neither item
// has a value there: the host reports them once. Hardware, a VM and WSL
// run their own kernel.
func TestLoadAndClockOfAContainer(t *testing.T) {
	ids := map[string]uuid.UUID{}
	facts := map[uuid.UUID]*protocol.Facts{}
	nodes := map[uuid.UUID]*nodeInfo{}
	now := time.Now()
	fresh, stale := now.Add(-5*time.Second), now.Add(-5*time.Minute)
	for name, virt := range map[string]string{"hardware": "none", "vm": "kvm", "wsl": "wsl", "old": "", "lxc": "lxc", "nspawn": "systemd-nspawn", "docker": "docker", "silent": "kvm"} {
		id := uuid.New()
		ids[name] = id
		facts[id] = &protocol.Facts{Virtualization: virt}
		nodes[id] = &nodeInfo{hostname: name, heartbeat: &fresh, clockOffset: 7500 * time.Millisecond}
	}
	nodes[ids["vm"]].clockOffset = -90 * time.Second
	nodes[ids["silent"]].heartbeat = &stale
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var res []string
		for _, id := range ids {
			res = append(res, fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,"2.5"]}`, id))
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	value := func(name, key string) (string, error) {
		r := s.newBuiltinRun(context.Background(), now)
		r.factsCache, r.nodes = facts, nodes
		id := ids[name]
		return r.value(&engHost{nodeID: &id}, key)
	}
	for _, c := range []struct {
		node, key, want string
		na              bool
	}{
		{"hardware", "cf.clock.offset", "7.500", false},
		{"vm", "cf.clock.offset", "-90.000", false},
		{"wsl", "cf.clock.offset", "7.500", false},
		{"old", "cf.clock.offset", "7.500", false},
		{"lxc", "cf.clock.offset", "", true},
		{"nspawn", "cf.clock.offset", "", true},
		{"docker", "cf.clock.offset", "", true},
		{"hardware", "system.cpu.load[percpu,avg1]", "2.5", false},
		{"vm", "system.cpu.load[percpu,avg5]", "2.5", false},
		{"wsl", "system.cpu.load[percpu,avg1]", "2.5", false},
		{"lxc", "system.cpu.load[percpu,avg1]", "", true},
		{"docker", "system.cpu.load[percpu,avg15]", "", true},
		// The load of the host itself stays readable in a container.
		{"lxc", "system.cpu.load[all,avg1]", "2.5", false},
		{"lxc", "system.cpu.load", "2.5", false},
	} {
		got, err := value(c.node, c.key)
		switch {
		case c.na:
			if err == nil || naReason(err) == "" {
				t.Errorf("%s on %s: %q %v, want not applicable", c.key, c.node, got, err)
			}
		case err != nil || !strings.HasPrefix(got, c.want):
			t.Errorf("%s on %s: %q %v, want %q", c.key, c.node, got, err, c.want)
		}
	}
	// A node that sends no heartbeat has no clock to compare: an error, so
	// the last offset does not stand as if it were measured now.
	if got, err := value("silent", "cf.clock.offset"); err == nil || naReason(err) != "" {
		t.Errorf("silent node: %q %v, want an error", got, err)
	}
}

// The link of a network card: a problem when it goes from a link to none,
// not for a port that never had one, and when it comes back at a lower
// speed. Only a card and a bond have a link of their own.
func TestShippedLinkRules(t *testing.T) {
	rule := shippedRule(t, linuxBase, "net.if.discovery")
	var down, slower TriggerInput
	for _, tr := range rule.TriggerPrototypes {
		switch tr.Name {
		case "{#IFNAME}: geen link meer":
			down = tr
		case "{#IFNAME}: lagere snelheid dan voorheen":
			slower = tr
		}
	}
	if down.Name == "" || slower.Name == "" {
		t.Fatalf("link rules missing: %+v", rule.TriggerPrototypes)
	}
	if !down.ManualClose || !slower.ManualClose || *down.Severity != 3 || *slower.Severity != 2 {
		t.Errorf("down %+v, slower %+v", down, slower)
	}

	// What the discovery makes per kind of interface.
	left := func(kind string) map[string]bool {
		out := map[string]bool{}
		for _, o := range rule.Overrides {
			ok, err := o.Filter.matches(map[string]string{"{#IFNAME}": "x", "{#IFKIND}": kind}, func(s string) string { return s })
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				continue
			}
			for _, op := range o.Operations {
				if op.Discover != nil && !*op.Discover {
					out[op.Object+" "+op.Value] = true
				}
			}
		}
		return out
	}
	const (
		linkItem  = "item_prototype {#IFNAME}: link"
		speedItem = "item_prototype {#IFNAME}: snelheid van de link"
		downRule  = "trigger_prototype {#IFNAME}: geen link meer"
		slowRule  = "trigger_prototype {#IFNAME}: lagere snelheid dan voorheen"
		busyRule  = "trigger_prototype {#IFNAME}: link bijna vol"
	)
	for kind, want := range map[string][]string{
		"physical":  {},
		"bond":      {speedItem, slowRule, busyRule},
		"bridge":    {linkItem, speedItem, downRule, slowRule, busyRule},
		"vlan":      {linkItem, speedItem, downRule, slowRule, busyRule},
		"veth":      {linkItem, speedItem, downRule, slowRule, busyRule},
		"wireguard": {linkItem, speedItem, downRule, slowRule, busyRule},
		"other":     {linkItem, speedItem, downRule, slowRule, busyRule},
		"":          {linkItem, speedItem, downRule, slowRule, busyRule},
	} {
		got := left(kind)
		if len(got) != len(want) {
			t.Errorf("kind %q leaves out %v, want %v", kind, got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("kind %q keeps %q", kind, w)
			}
		}
	}
	// The names the overrides use are those of the prototypes.
	names := map[string]bool{}
	for _, it := range rule.ItemPrototypes {
		names["item_prototype "+it.Name] = true
	}
	for _, tr := range rule.TriggerPrototypes {
		names["trigger_prototype "+tr.Name] = true
	}
	for _, n := range []string{linkItem, speedItem, downRule, slowRule} {
		if !names[n] {
			t.Errorf("no prototype %q", n)
		}
	}

	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	on := func(expression string) string { return strings.ReplaceAll(expression, "{#IFNAME}", "eno2") }
	state := func(values ...string) map[string][]Sample {
		return map[string][]Sample{"cf.net.link[eno2,state]": series(now, time.Minute, values...)}
	}
	for _, c := range []struct {
		name            string
		values          []string
		host            map[string]string
		opens, recovers bool
	}{
		{"the link drops", []string{"down", "up", "up"}, nil, true, false},
		{"still down a minute later", []string{"down", "down", "up"}, nil, false, false},
		{"back", []string{"up", "down", "down"}, nil, false, true},
		{"never had a link", []string{"down", "down", "down"}, nil, false, false},
		{"the card is gone", []string{"notpresent", "up"}, nil, true, false},
		{"gone since", []string{"notpresent", "notpresent"}, nil, false, false},
		{"from unknown to down", []string{"down", "unknown"}, nil, true, false},
		{"dormant is not down", []string{"dormant", "up"}, nil, false, true},
		{"switched off for this interface", []string{"down", "up"}, map[string]string{"{$IF.LINK.CONTROL}": "0"}, false, true},
	} {
		fired, known, _ := nodeRule(t, on(down.Expression), now, state(c.values...), c.host)
		if !known || fired != c.opens {
			t.Errorf("%s: opens %v (known %v), want %v", c.name, fired, known, c.opens)
		}
		back, known, _ := nodeRule(t, on(down.RecoveryExpression), now, state(c.values...), c.host)
		if !known || back != c.recovers {
			t.Errorf("%s: recovers %v (known %v), want %v", c.name, back, known, c.recovers)
		}
	}
	// One measurement says nothing about a change.
	if fired, known, _ := nodeRule(t, on(down.Expression), now, state("down"), nil); fired || known {
		t.Errorf("one measurement: fired %v, known %v", fired, known)
	}

	speed := func(values ...string) map[string][]Sample {
		return map[string][]Sample{"cf.net.link[eno2,speed]": series(now, 5*time.Minute, values...)}
	}
	for _, c := range []struct {
		name            string
		values          []string
		opens, recovers bool
		shown           string
	}{
		{"from 1 Gbps to 100 Mbps", []string{"100000000", "1000000000", "1000000000"}, true, false, "100 Mbps"},
		{"stays at 100 Mbps", []string{"100000000", "100000000", "1000000000"}, false, false, ""},
		{"back at 1 Gbps", []string{"1000000000", "100000000"}, false, true, ""},
		{"steady", []string{"1000000000", "1000000000"}, false, false, ""},
		{"from 10 Gbps to 2.5 Gbps", []string{"2500000000", "10000000000"}, true, false, "2.5 Gbps"},
	} {
		fired, known, shown := nodeRule(t, on(slower.Expression), now, speed(c.values...), nil)
		if !known || fired != c.opens {
			t.Errorf("%s: opens %v (known %v), want %v", c.name, fired, known, c.opens)
		}
		if c.opens && shown != c.shown {
			t.Errorf("%s: the problem shows %q, want %q", c.name, shown, c.shown)
		}
		back, known, _ := nodeRule(t, on(slower.RecoveryExpression), now, speed(c.values...), nil)
		if !known || back != c.recovers {
			t.Errorf("%s: recovers %v (known %v), want %v", c.name, back, known, c.recovers)
		}
	}
}

// The clock, the load and the links of a machine through the whole engine,
// with a stand-in agent: what the discovery makes per interface, each rule
// opening and closing on hardware, and a container on that hardware that
// stays silent about all three.
func TestShippedNodeProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var hw, ct uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('hw1', 'node') RETURNING id`).Scan(&hw); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('ct1', 'node') RETURNING id`).Scan(&ct); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at, clock_offset_ms) VALUES ($1, now(), 200), ($2, now(), 200)`, hw, ct)
	for id, f := range map[uuid.UUID]protocol.Facts{
		hw: {Hostname: "hw1", Virtualization: "none", Interfaces: []protocol.Interface{
			{Name: "lo"}, {Name: "eno1", Kind: "physical", Master: "bond0"}, {Name: "eno2", Kind: "physical", Master: "bond0"},
			{Name: "bond0", Kind: "bond", Master: "vmbr0"}, {Name: "vmbr0", Kind: "bridge"},
			{Name: "vmbr0.20", Kind: "vlan", Parent: "vmbr0", VLANID: 20}, {Name: "wg0", Kind: "wireguard"},
		}},
		ct: {Hostname: "ct1", Virtualization: "lxc", Interfaces: []protocol.Interface{{Name: "lo"}, {Name: "eth0", Kind: "veth"}}},
	} {
		raw, _ := json.Marshal(f)
		exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, raw)
	}

	// What the nodes report: the load (through the stand-in VictoriaMetrics),
	// the links (through the stand-in agent) and the clock (with each
	// heartbeat).
	var mu sync.Mutex
	load := map[uuid.UUID]string{hw: "0.4", ct: "0.4"}
	const gbit, mbit100 = "1000000000", "100000000"
	link := map[string]string{
		"cf.net.link[eno1,state]": "up", "cf.net.link[eno1,speed]": gbit,
		"cf.net.link[eno2,state]": "up", "cf.net.link[eno2,speed]": gbit,
		"cf.net.link[bond0,state]": "up",
	}
	asked := map[string]int{}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		var res []string
		for _, id := range []uuid.UUID{hw, ct} {
			v := "1"
			if strings.Contains(q, "node_load1") && strings.Contains(q, "count by") {
				v = load[id]
			}
			res = append(res, fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,%q]}`, id.String(), v))
		}
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetAgentItems(func(_ context.Context, node uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		name := map[uuid.UUID]string{hw: "hw1", ct: "ct1"}[node]
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			asked[name+" "+q.Key]++
			v, ok := link[q.Key]
			switch {
			case node == hw && ok && v == "":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "geen snelheid", NotApplicable: true})
			case node == hw && ok:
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
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 2 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := map[string]uuid.UUID{}
	for _, h := range hosts {
		host[h.Name] = h.ID
	}
	for name, tplName := range map[string]string{"hw1": "ClusterForge Linux-node", "ct1": "ClusterForge LXC-container"} {
		id := host[name]
		for _, tpl := range templates {
			if tpl.Name == tplName {
				if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &id}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	offset := map[uuid.UUID]int{hw: 200, ct: 200}
	mine := regexp.MustCompile(`Klok|Load|link|snelheid`)
	// step lets minutes pass, with a heartbeat of both nodes in each, and
	// gives the open problems of these rules as "host: name".
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			mu.Lock()
			for id, ms := range offset {
				exec(`UPDATE node_status SET heartbeat_at = $2, clock_offset_ms = $3 WHERE node_id = $1`, id, now, ms)
			}
			mu.Unlock()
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
				out[p.HostName+": "+p.Name] = p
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
	if got := step(12); len(got) != 0 {
		t.Fatalf("quiet nodes: %s", names(got))
	}

	// What the discovery made of the interfaces: a link for the cards and
	// the bond, a speed for the cards, nothing for what follows a card and
	// nothing in the container.
	list := func(table, name string) string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT name FROM `+table+` WHERE host_id = $1 AND discovered_by IS NOT NULL ORDER BY name`, host[name])
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(n, "link") || strings.Contains(n, "snelheid") {
				out = append(out, n)
			}
		}
		return strings.Join(out, " | ")
	}
	if got, want := list("mon_items", "hw1"), "bond0: link | eno1: link | eno1: snelheid van de link | eno2: link | eno2: snelheid van de link"; got != want {
		t.Errorf("link items on hardware:\n%s\nwant\n%s", got, want)
	}
	if got, want := list("mon_triggers", "hw1"), "bond0: geen link meer | eno1: geen link meer | eno1: lagere snelheid dan voorheen | eno1: link bijna vol | eno2: geen link meer | eno2: lagere snelheid dan voorheen | eno2: link bijna vol"; got != want {
		t.Errorf("link rules on hardware:\n%s\nwant\n%s", got, want)
	}
	if got := list("mon_items", "ct1") + list("mon_triggers", "ct1"); got != "" {
		t.Errorf("link items or rules in the container: %s", got)
	}
	var traffic int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_items WHERE host_id = $1 AND name = 'eth0: inkomend'`, host["ct1"]).Scan(&traffic); err != nil || traffic != 1 {
		t.Errorf("the interface of the container itself: %d %v", traffic, err)
	}
	mu.Lock()
	for key, n := range asked {
		if strings.HasPrefix(key, "ct1 cf.net.link") || strings.Contains(key, "vmbr0") || strings.Contains(key, "wg0") || key == "hw1 cf.net.link[bond0,speed]" {
			t.Errorf("%s was asked %d times", key, n)
		}
	}
	if asked["hw1 cf.net.link[eno1,state]"] < 8 || asked["hw1 cf.net.link[eno2,speed]"] < 2 || asked["hw1 cf.net.link[bond0,state]"] < 8 {
		t.Errorf("the agent was asked: %v", asked)
	}
	mu.Unlock()
	// The container has no value for the load per CPU or for the clock,
	// and that is not an error.
	for _, key := range []string{"cf.clock.offset", "system.cpu.load[percpu,avg1]"} {
		var na, errText, value string
		if err := pool.QueryRow(ctx, `SELECT not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host["ct1"], key).Scan(&na, &errText); err != nil || na == "" || errText != "" {
			t.Errorf("%s in the container: not applicable %q, error %q (%v)", key, na, errText, err)
		}
		if err := pool.QueryRow(ctx, `SELECT value, not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host["hw1"], key).Scan(&value, &na, &errText); err != nil || value == "" || na != "" || errText != "" {
			t.Errorf("%s on hardware: value %q, not applicable %q, error %q (%v)", key, value, na, errText, err)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// The clock of both nodes runs 7 seconds ahead. Ten minutes later the
	// hardware warns; the container shares that clock and says nothing.
	set(func() { offset[hw], offset[ct] = 7300, 7300 })
	if got := step(8); len(got) != 0 {
		t.Fatalf("7 seconds ahead for 8 minutes: %s", names(got))
	}
	got := step(4)
	if names(got) != "hw1: Klok wijkt af" || got["hw1: Klok wijkt af"].LastValue != "7s" || got["hw1: Klok wijkt af"].Severity != 2 {
		t.Fatalf("7 seconds ahead: %s %+v", names(got), got["hw1: Klok wijkt af"])
	}
	// Synchronised again: the first good measurement closes it.
	set(func() { offset[hw], offset[ct] = -150, -150 })
	if got = step(2); len(got) != 0 {
		t.Fatalf("synchronised: %s", names(got))
	}
	if got = step(10); len(got) != 0 {
		t.Fatalf("synchronised for ten minutes: %s", names(got))
	}
	// Then the clock falls a minute and a half behind. The strong rule
	// opens once five minutes hold nothing else and names the offset; the
	// warning follows after ten minutes, silent behind it.
	set(func() { offset[hw], offset[ct] = -90000, -90000 })
	if got = step(3); len(got) != 0 {
		t.Fatalf("90 seconds behind for 3 minutes: %s", names(got))
	}
	got = step(4)
	if names(got) != "hw1: Klok wijkt sterk af" || got["hw1: Klok wijkt sterk af"].LastValue != "1m 30s" || got["hw1: Klok wijkt sterk af"].Severity != 3 {
		t.Fatalf("90 seconds behind: %s %+v", names(got), got["hw1: Klok wijkt sterk af"])
	}
	if got = step(6); names(got) != "hw1: Klok wijkt af (stil) | hw1: Klok wijkt sterk af" {
		t.Fatalf("90 seconds behind for a quarter: %s", names(got))
	}
	set(func() { offset[hw], offset[ct] = 150, 150 })
	if got = step(2); len(got) != 0 {
		t.Fatalf("synchronised after the jump: %s", names(got))
	}

	// Both nodes show a load of 2.4 per CPU: it is the load of the
	// hardware, and only the hardware reports it.
	set(func() { load[hw], load[ct] = "2.4", "2.4" })
	if got = step(3); len(got) != 0 {
		t.Fatalf("load for 3 minutes: %s", names(got))
	}
	got = step(4)
	if names(got) != "hw1: Load hoog" || got["hw1: Load hoog"].Severity != 2 {
		t.Fatalf("load for 7 minutes: %s %+v", names(got), got["hw1: Load hoog"])
	}
	set(func() { load[hw], load[ct] = "0.3", "0.3" })
	if got = step(2); len(got) != 0 {
		t.Fatalf("load gone: %s", names(got))
	}

	// One leg of the bond loses its link: a problem at once, which stays
	// while the link is down, with the speed of that card not applicable.
	set(func() { link["cf.net.link[eno2,state]"], link["cf.net.link[eno2,speed]"] = "down", "" })
	got = step(2)
	if names(got) != "hw1: eno2: geen link meer" || got["hw1: eno2: geen link meer"].Severity != 3 || !got["hw1: eno2: geen link meer"].ManualClose {
		t.Fatalf("eno2 down: %s %+v", names(got), got["hw1: eno2: geen link meer"])
	}
	if got = step(12); names(got) != "hw1: eno2: geen link meer" {
		t.Fatalf("eno2 down for a quarter: %s", names(got))
	}
	// It comes back at 100 Mbps: the link problem closes and the speed is
	// reported, with the new speed.
	set(func() { link["cf.net.link[eno2,state]"], link["cf.net.link[eno2,speed]"] = "up", mbit100 })
	got = step(7)
	if names(got) != "hw1: eno2: lagere snelheid dan voorheen" || got["hw1: eno2: lagere snelheid dan voorheen"].LastValue != "100 Mbps" {
		t.Fatalf("eno2 back at 100 Mbps: %s %+v", names(got), got["hw1: eno2: lagere snelheid dan voorheen"])
	}
	if got = step(12); names(got) != "hw1: eno2: lagere snelheid dan voorheen" {
		t.Fatalf("eno2 at 100 Mbps for a quarter: %s", names(got))
	}
	set(func() { link["cf.net.link[eno2,speed]"] = gbit })
	if got = step(7); len(got) != 0 {
		t.Fatalf("eno2 back at 1 Gbps: %s", names(got))
	}
	// The other card falls off the bus and takes the bond down with it.
	set(func() {
		link["cf.net.link[eno1,state]"], link["cf.net.link[eno1,speed]"] = "notpresent", ""
		link["cf.net.link[eno2,state]"], link["cf.net.link[eno2,speed]"] = "down", ""
		link["cf.net.link[bond0,state]"] = "down"
	})
	if got = step(2); names(got) != "hw1: bond0: geen link meer | hw1: eno1: geen link meer | hw1: eno2: geen link meer" {
		t.Fatalf("everything down: %s", names(got))
	}
	set(func() {
		link["cf.net.link[eno1,state]"], link["cf.net.link[eno1,speed]"] = "up", gbit
		link["cf.net.link[eno2,state]"], link["cf.net.link[eno2,speed]"] = "up", gbit
		link["cf.net.link[bond0,state]"] = "up"
	})
	if got = step(7); len(got) != 0 {
		t.Fatalf("at the end: %s", names(got))
	}
}
