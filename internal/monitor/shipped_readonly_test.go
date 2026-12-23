package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// readOnlyQuery is what cf.fs.readonly asks VictoriaMetrics for a mount
// point: per device 0, 1, or 2 when the file system is read-only now and
// was writable in the last day.
func readOnlyQuery(mount string) string {
	ro := `node_filesystem_readonly{mountpoint="` + mount + `"}`
	return `max by (node_id) (` + ro + ` * (2 - min_over_time(` + ro + `[1d])))`
}

// cf.fs.readonly gives what the measurements of the file system say, and
// does not apply on a node with an agent that does not report it yet or
// for a mount point the node does not have.
func TestFilesystemReadOnly(t *testing.T) {
	ids := map[string]uuid.UUID{}
	for _, n := range []string{"writable", "always", "became", "old", "silent"} {
		ids[n] = uuid.New()
	}
	answers := map[string]map[string]string{
		readOnlyQuery("/"):     {"writable": "0", "always": "1", "became": "2"},
		readOnlyQuery("/var"):  {},
		readOnlyQuery("/gone"): {},
		// Every node but the silent one sends measurements, and the old
		// agent measures the size of / as well.
		"max by (node_id) (node_load1)":                                    {"writable": "1", "always": "1", "became": "1", "old": "1"},
		`max by (node_id) (node_filesystem_size_bytes{mountpoint="/"})`:    {"writable": "1", "always": "1", "became": "1", "old": "1"},
		`max by (node_id) (node_filesystem_size_bytes{mountpoint="/var"})`: {},
	}
	var mu sync.Mutex
	var unknown []string
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		per, ok := answers[q]
		if !ok {
			mu.Lock()
			unknown = append(unknown, q)
			mu.Unlock()
		}
		var res []string
		for name, v := range per {
			res = append(res, fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,%q]}`, ids[name], v))
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	facts := map[uuid.UUID]*protocol.Facts{}
	for _, id := range ids {
		facts[id] = &protocol.Facts{Filesystems: []protocol.Filesystem{{Mount: "/", Type: "ext4", SizeBytes: 1}, {Mount: "/var", Type: "ext4", SizeBytes: 1}}}
	}
	value := func(node, key string) (string, error) {
		r := s.newBuiltinRun(context.Background(), time.Now())
		r.factsCache = facts
		id := ids[node]
		return r.value(&engHost{nodeID: &id}, key)
	}
	for node, want := range map[string]string{"writable": "0", "always": "1", "became": "2"} {
		if got, err := value(node, "cf.fs.readonly[/]"); err != nil || got != want {
			t.Errorf("%s: %q %v, want %s", node, got, err, want)
		}
	}
	for _, c := range []struct {
		node, key, reason string
		na                bool
	}{
		// The agent measures the file system, but not how it is mounted.
		{"old", "cf.fs.readonly[/]", "werk de agent", true},
		{"writable", "cf.fs.readonly[/gone]", "dit koppelpunt is er niet", true},
		// The node has it, but there is no measurement at all: an error.
		{"writable", "cf.fs.readonly[/var]", "", false},
		{"silent", "cf.fs.readonly[/]", "", false},
		{"writable", "cf.fs.readonly", "", false},
		{"writable", `cf.fs.readonly["/a\"b"]`, "", false},
	} {
		got, err := value(c.node, c.key)
		if err == nil {
			t.Errorf("%s on %s: %q, want no value", c.key, c.node, got)
			continue
		}
		if reason := naReason(err); (reason != "") != c.na || !strings.Contains(reason, c.reason) {
			t.Errorf("%s on %s: %v (not applicable: %q), want not applicable %v with %q", c.key, c.node, err, reason, c.na, c.reason)
		}
	}
	for _, q := range unknown {
		t.Errorf("a query the test does not know: %s", q)
	}
}

// The rule opens when a file system that was writable is read-only now,
// and stays until it can be written again: not when the day in which the
// item says so has passed.
func TestShippedReadOnlyRule(t *testing.T) {
	rule := shippedRule(t, linuxBase, "vfs.fs.discovery")
	var ro TriggerInput
	for _, tr := range rule.TriggerPrototypes {
		if tr.Name == "{#FSNAME}: alleen-lezen geworden" {
			ro = tr
		}
	}
	if ro.Name == "" {
		t.Fatalf("no rule for a read-only file system: %+v", rule.TriggerPrototypes)
	}
	if !ro.ManualClose || *ro.Severity != 4 || ro.RecoveryExpression == "" {
		t.Errorf("rule %+v", ro)
	}
	item := false
	for _, it := range rule.ItemPrototypes {
		item = item || (it.Key == "cf.fs.readonly[{#FSNAME}]" && it.Type == "builtin" && it.ValueType == "unsigned")
	}
	if !item {
		t.Errorf("no item prototype cf.fs.readonly[{#FSNAME}]: %+v", rule.ItemPrototypes)
	}
	// The data set of a storage pool keeps this rule: the pool does not say
	// how a data set is mounted.
	for _, o := range rule.Overrides {
		for _, op := range o.Operations {
			if strings.Contains(op.Value, "alleen-lezen") {
				t.Errorf("override %q leaves out %q", o.Name, op.Value)
			}
		}
	}

	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	on := func(expression string) string { return strings.ReplaceAll(expression, "{#FSNAME}", "/data") }
	state := func(values ...string) map[string][]Sample {
		return map[string][]Sample{"cf.fs.readonly[/data]": series(now, time.Minute, values...)}
	}
	for _, c := range []struct {
		name            string
		values          []string
		host            map[string]string
		opens, recovers bool
	}{
		{"writable", []string{"0", "0"}, nil, false, true},
		{"read-only as long as it is measured", []string{"1", "1"}, nil, false, false},
		{"became read-only", []string{"2", "0"}, nil, true, false},
		// The first value after a restart of the server is enough.
		{"the only value", []string{"2"}, nil, true, false},
		{"a day later", []string{"1", "2", "2"}, nil, false, false},
		{"writable again", []string{"0", "2"}, nil, false, true},
		{"writable again after more than a day", []string{"0", "1"}, nil, false, true},
		{"switched off", []string{"2", "0"}, map[string]string{"{$VFS.FS.READONLY.CONTROL}": "0"}, false, true},
	} {
		fired, known, _ := nodeRule(t, on(ro.Expression), now, state(c.values...), c.host)
		if !known || fired != c.opens {
			t.Errorf("%s: opens %v (known %v), want %v", c.name, fired, known, c.opens)
		}
		back, known, _ := nodeRule(t, on(ro.RecoveryExpression), now, state(c.values...), c.host)
		if !known || back != c.recovers {
			t.Errorf("%s: recovers %v (known %v), want %v", c.name, back, known, c.recovers)
		}
	}
	// Without a value there is nothing to say.
	if fired, known, _ := nodeRule(t, on(ro.Expression), now, map[string][]Sample{}, nil); known && fired {
		t.Error("the rule opens without a value")
	}
}

// TestShippedReadOnlyProblem runs the Linux templates on a node through
// the engine: the discovery makes the item and the rule per file system,
// and the problem follows what the measurements say.
func TestShippedReadOnlyProblem(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('web1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	raw, _ := json.Marshal(protocol.Facts{Hostname: "web1", Virtualization: "kvm", Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/sda1", Type: "ext4", SizeBytes: 100},
		{Mount: "/data", Device: "/dev/sdb1", Type: "ext4", SizeBytes: 100},
		{Mount: "/mnt/archive", Device: "/dev/sdc1", Type: "ext4", SizeBytes: 100},
	}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, raw)

	// How each file system is mounted; the archive is read-only on purpose.
	var mu sync.Mutex
	mounted := map[string]string{"/": "0", "/data": "0", "/mnt/archive": "1"}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		v := "1"
		mu.Lock()
		for mount, state := range mounted {
			if q == readOnlyQuery(mount) {
				v = state
			}
		}
		mu.Unlock()
		if strings.Contains(q, "100 * (") {
			v = "40"
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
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
	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	set := func(mount, state string) {
		mu.Lock()
		mounted[mount] = state
		mu.Unlock()
	}
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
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
			if strings.Contains(p.Name, "alleen-lezen") {
				out[p.Name] = p
			}
		}
		return out
	}
	names := func(m map[string]Problem) []string {
		out := []string{}
		for n := range m {
			out = append(out, n)
		}
		return out
	}

	// A node as it is: nothing, also not for the archive.
	if got := step(5); len(got) != 0 {
		t.Fatalf("quiet node: %v", names(got))
	}
	var rules int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_triggers WHERE host_id = $1 AND name LIKE '%: alleen-lezen geworden'`, host).Scan(&rules); err != nil || rules != 3 {
		t.Fatalf("rules for a read-only file system: %d %v, want one per file system", rules, err)
	}
	var value string
	if err := pool.QueryRow(ctx, `SELECT value FROM mon_item_values WHERE host_id = $1 AND key = 'cf.fs.readonly[/mnt/archive]' AND error = ''`, host).Scan(&value); err != nil || value != "1" {
		t.Fatalf("the archive: %q %v, want 1", value, err)
	}

	// The kernel remounts /data read-only.
	set("/data", "2")
	got := step(2)
	p, ok := got["/data: alleen-lezen geworden"]
	if !ok || len(got) != 1 {
		t.Fatalf("after the remount: %v", names(got))
	}
	if p.Severity != 4 {
		t.Errorf("severity %d, want 4", p.Severity)
	}
	// A day later the item says 1: the problem stays.
	set("/data", "1")
	if got := step(3); len(got) != 1 {
		t.Fatalf("a day later: %v", names(got))
	}
	// Writable again: recovered, and it stays that way.
	set("/data", "0")
	if got := step(2); len(got) != 0 {
		t.Fatalf("writable again: %v", names(got))
	}

	// Somebody mounts / read-only on purpose and says so for this file
	// system: the problem closes and does not come back.
	set("/", "2")
	if got := step(2); len(got) != 1 || got["/: alleen-lezen geworden"].Name == "" {
		t.Fatalf("/ read-only: %v", names(got))
	}
	if _, err := s.UpdateHost(ctx, admin, host, HostInput{Name: hosts[0].Name, Address: hosts[0].Address, Mode: hosts[0].Mode,
		Macros: []Macro{{Macro: `{$VFS.FS.READONLY.CONTROL:"/"}`, Value: "0"}}}); err != nil {
		t.Fatal(err)
	}
	if got := step(2); len(got) != 0 {
		t.Fatalf("switched off for /: %v", names(got))
	}
	// The switch is of / alone.
	set("/data", "2")
	if got := step(2); len(got) != 1 || got["/data: alleen-lezen geworden"].Name == "" {
		t.Fatalf("/data after the switch for /: %v", names(got))
	}
}
