package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Which items count as an item without value: one whose checks still run
// and fail for half an hour and two of its intervals, on a host that is
// there to be checked.
func TestItemsWithoutValue(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	nodeIDs := map[string]uuid.UUID{}
	node := func(name, lifecycle, heartbeat string) {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, lifecycle) VALUES ($1, 'node', $2::node_lifecycle) RETURNING id`, name, lifecycle).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now() - $2::interval)`, id, heartbeat)
		raw, _ := json.Marshal(protocol.Facts{Hostname: name, Virtualization: "kvm"})
		exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, raw)
		nodeIDs[name] = id
	}
	node("web1", "active", "0 seconds")
	node("quiet1", "active", "0 seconds")
	node("off1", "active", "1 hour")
	node("work1", "maintenance", "0 seconds")
	node("drain1", "draining", "0 seconds")
	node("window1", "active", "0 seconds")

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	// A device without an agent, and a template with items that are made
	// from another item.
	if _, err := s.CreateHost(ctx, admin, HostInput{Name: "sw1", Address: "192.0.2.10", Mode: "cf"}); err != nil {
		t.Fatal(err)
	}
	hostIDs := map[string]uuid.UUID{}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		hostIDs[h.Name] = h.ID
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	link := func(template, host string) {
		t.Helper()
		id := hostIDs[host]
		for _, tpl := range templates {
			if tpl.Name == template {
				if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &id}); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("no template %q", template)
	}
	app, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "App"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ItemInput{
		{Key: "app.raw", Name: "Raw", Type: "agent", ValueType: "text", Delay: "1m"},
		{Key: "app.used", Name: "Used", Type: "dependent", MasterKey: "app.raw", ValueType: "float"},
		{Key: "app.stats", Name: "Stats", Type: "agent", ValueType: "text", Delay: "1h"},
		{Key: "app.count", Name: "Count", Type: "dependent", MasterKey: "app.stats", ValueType: "float"},
	} {
		if _, err := s.CreateItem(ctx, admin, app.ID, it); err != nil {
			t.Fatal(err)
		}
	}
	templates = append(templates, app)
	link("App", "web1")
	link(TemplatePing, "sw1")
	start := time.Now().Add(-time.Minute)
	if _, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Updates", HostIDs: []uuid.UUID{hostIDs["window1"]},
		Periods: []Period{{Type: "once", Start: &start, Duration: "1h"}}}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	// row writes what the engine keeps of an item: without a value since
	// silent ago, last checked idle ago.
	row := func(host, key, errText, na string, silent, idle time.Duration) {
		t.Helper()
		exec(`INSERT INTO mon_item_values (host_id, key, value, clock, error, not_applicable, checked_at)
			VALUES ($1, $2, '', $3, $4, $5, now() - make_interval(secs => $6))
			ON CONFLICT (host_id, key) DO UPDATE SET clock = EXCLUDED.clock, error = EXCLUDED.error,
				not_applicable = EXCLUDED.not_applicable, checked_at = EXCLUDED.checked_at`,
			hostIDs[host], key, now.Add(-silent), errText, na, idle.Seconds())
	}
	const min, hour = time.Minute, time.Hour
	long := "geen antwoord\n  op poort 8088 " + strings.Repeat("x", 200)
	// web1: what counts and what does not.
	row("web1", "system.cpu.util", long, "", 45*min, 0)
	row("web1", "system.cpu.load[all,avg1]", "geen meetwaarde van de agent", "", 10*min, 0) // too short
	row("web1", "vm.memory.size[total]", "geen meetwaarde van de agent", "", 90*min, 0)     // an hourly item: two intervals
	row("web1", "system.swap.size[,total]", "geen meetwaarde van de agent", "", 3*hour, 0)  // hourly, long enough
	row("web1", "system.uptime", "geen meetwaarde van de agent", "", 45*min, 20*min)        // nothing checks it any more
	row("web1", "vm.memory.utilization", "", "de node heeft dit niet", 45*min, 0)           // does not apply
	row("web1", "system.cpu.util[,iowait]", "", "", 45*min, 0)                              // has a value
	row("web1", "old.key", "onbekende sleutel", "", 5*hour, 0)                              // not an item of the host
	row("web1", "app.raw", "de agent kent dit item niet", "", 45*min, 0)                    // counts
	row("web1", "app.used", "het item waaruit dit volgt heeft geen waarde", "", 45*min, 0)  // follows from app.raw
	row("web1", "app.count", "geen getal", "", 3*hour, 30*min)                              // its source is read every hour
	row("sw1", "icmpping", "geen proxy bereikbaar", "", 45*min, 0)                          // a device: counts
	row("quiet1", "system.cpu.util", "geen meetwaarde van de agent", "", 29*min, 0)         // not yet
	row("off1", "system.cpu.util", "geen meetwaarde van de agent", "", 45*min, 0)           // the agent is silent
	row("work1", "system.cpu.util", "geen meetwaarde van de agent", "", 45*min, 0)          // in maintenance
	row("drain1", "system.cpu.util", "geen meetwaarde van de agent", "", 45*min, 0)         // being drained
	row("window1", "system.cpu.util", "geen meetwaarde van de agent", "", 45*min, 0)        // in a maintenance window

	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*engHost{}
	for _, h := range cfg.hosts {
		byName[h.name] = h
	}
	// Every key of the test is an item of its host, but old.key.
	for host, keys := range map[string][]string{
		"web1": {"system.cpu.util", "system.cpu.load[all,avg1]", "vm.memory.size[total]", "system.swap.size[,total]", "system.uptime", "vm.memory.utilization", "app.raw", "app.used", "app.count"},
		"sw1":  {"icmpping"},
	} {
		for _, k := range keys {
			if cfg.hostItems(byName[host]).byKey[k] == nil {
				t.Fatalf("%s has no item %s", host, k)
			}
		}
	}
	value := func(h *engHost, key string) string {
		t.Helper()
		r := s.newBuiltinRun(ctx, now)
		r.cfg = cfg
		v, err := r.value(h, key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return v
	}
	if got := value(byName["quiet1"], "cf.mon.items.failing"); got != "5" {
		t.Errorf("items without value: %s, want 5", got)
	}
	wantList := "web1: 4 (app.count: geen getal); sw1: 1 (icmpping: geen proxy bereikbaar)"
	if got := value(byName["quiet1"], "cf.mon.items.failing.list"); got != wantList {
		t.Errorf("list:\n got %s\nwant %s", got, wantList)
	}

	// The first item of a host shows its error on one line, and not all
	// of a long one.
	row("web1", "app.count", "", "", 0, 0)
	row("web1", "app.raw", "", "", 0, 0)
	row("web1", "app.used", "", "", 0, 0)
	list := value(byName["quiet1"], "cf.mon.items.failing.list")
	wantStart := "web1: 2 (system.cpu.util: geen antwoord op poort 8088 xxx"
	if !strings.HasPrefix(list, wantStart) || !strings.Contains(list, "x…); sw1: 1 (") || strings.Count(list, "x") != noValueError-len("geen antwoord op poort 8088 ")+1 {
		t.Errorf("list with a long error: %s", list)
	}

	// In a cluster the node with the main VIP reports, the others give
	// nothing: the problem shows once.
	cluster := uuid.New()
	on := func(addrs ...string) *protocol.Facts {
		return &protocol.Facts{Keepalived: &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.154/24"}},
			Interfaces: []protocol.Interface{{Name: "eth0", Up: true, Addresses: append([]string{"192.0.2.10/24"}, addrs...)}}}
	}
	for name, want := range map[string][2]string{"web1": {"3", "web1: 2 ("}, "quiet1": {"0", ""}} {
		r := s.newBuiltinRun(ctx, now)
		r.cfg = cfg
		r.vipCache = map[uuid.UUID]*clusterVIPs{cluster: {main: "192.0.2.154", nodes: []uuid.UUID{nodeIDs["web1"], nodeIDs["quiet1"]}}}
		r.factsCache = map[uuid.UUID]*protocol.Facts{nodeIDs["web1"]: on("192.0.2.154/32"), nodeIDs["quiet1"]: on()}
		member := *byName[name]
		member.clusterID = &cluster
		count, err := r.value(&member, "cf.mon.items.failing")
		if err != nil || count != want[0] {
			t.Errorf("%s in a cluster: %q (%v), want %s", name, count, err, want[0])
		}
		if list, err := r.value(&member, "cf.mon.items.failing.list"); err != nil || !strings.HasPrefix(list, want[1]) || (want[1] == "" && list != "") {
			t.Errorf("%s in a cluster: list %q (%v)", name, list, err)
		}
	}

	if l := silentList([]silentHost{{name: "a", items: []silentItem{{"k", "e"}}}, {name: "b", items: []silentItem{{"k", "e"}}}, {name: "c", items: []silentItem{{"k", "e"}}}}, 2); l != "a: 1 (k: e); b: 1 (k: e) en nog 1 andere" {
		t.Errorf("long list: %q", l)
	}
}

// TestShippedItemsWithoutValueProblem runs the engine on a node with a
// file system that gives no measurements: the items of it count once they
// have been without a value long enough, the self-monitoring raises one
// problem that names the node, and it goes when the values are back.
func TestShippedItemsWithoutValueProblem(t *testing.T) {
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
	}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, raw)

	// VictoriaMetrics has every measurement of the node, but none of
	// /data while it is broken.
	broken := true
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		res := fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,"1"]}`, node.String())
		if broken && strings.Contains(q, `mountpoint="/data"`) {
			res = ""
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, res)
	}))
	defer vm.Close()

	// The node runs a monitoring proxy, as a ClusterForge server does: the
	// items of the self-monitoring about it have a value.
	exec(`INSERT INTO mon_proxies (name, hostname, address, version, started_at, last_seen, logs_ok, stats)
		VALUES ('web1', 'web1', '192.0.2.20', 'x', now(), now(), true,
		'{"checks": 5, "failures": 0, "nats_pending": 0, "metrics_disk": {"data": 100, "free": 400000000000}, "logs_disk": {"data": 100, "free": 400000000000}}')`)

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	// The agent has none of the items it is asked, so only /data fails.
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, NotApplicable: true, Error: "niet op deze machine"})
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
		if tpl.Name == "ClusterForge zelfbewaking" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	step := func(minutes int) (Problem, bool) {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			// The agent of the node keeps answering.
			exec(`UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, node, now)
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.Name == "Items zonder waarde" {
				return p, true
			}
		}
		return Problem{}, false
	}
	stored := func(key string) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, `SELECT value FROM mon_item_values WHERE host_id = $1 AND key = $2 AND error = ''`, host, key).Scan(&v); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return v
	}

	// Twenty minutes without a value is not long enough.
	if p, ok := step(20); ok {
		t.Fatalf("after 20 minutes: %+v", p)
	}
	if got := stored("cf.mon.items.failing"); got != "0" {
		t.Fatalf("after 20 minutes: %s items, want 0; list %q", got, stored("cf.mon.items.failing.list"))
	}
	// After half an hour the items of /data count: its use, its free space,
	// its inodes and how it is mounted. Its size is read every hour and
	// does not count yet. The count has to stand for a quarter of an hour
	// before there is a problem.
	if p, ok := step(20); ok {
		t.Fatalf("after 40 minutes: %+v", p)
	}
	const four = "web1: 4 (cf.fs.readonly[/data]: geen meetwaarde van de agent)"
	if count, list := stored("cf.mon.items.failing"), stored("cf.mon.items.failing.list"); count != "4" || list != four {
		t.Fatalf("after 40 minutes: %s items, list %q", count, list)
	}
	p, ok := step(20)
	if !ok {
		t.Fatalf("no problem after an hour: %s items, list %q", stored("cf.mon.items.failing"), stored("cf.mon.items.failing.list"))
	}
	if p.Severity != 2 || p.LastValue != four {
		t.Errorf("problem %+v", p)
	}
	// After two hours the size counts as well.
	step(75)
	if got := stored("cf.mon.items.failing"); got != "5" {
		t.Errorf("after 135 minutes: %s items, want 5; list %q", got, stored("cf.mon.items.failing.list"))
	}

	// The measurements are back. The engine reads an item without a
	// measurement again after a minute, also one with an interval of an
	// hour, so every item has a value at the next count and the problem
	// goes.
	broken = false
	if p, ok := step(12); ok {
		t.Fatalf("after the repair: %+v, %s items, list %q", p, stored("cf.mon.items.failing"), stored("cf.mon.items.failing.list"))
	}
	if count, list := stored("cf.mon.items.failing"), stored("cf.mon.items.failing.list"); count != "0" || list != "" {
		t.Errorf("after the repair: %s items, list %q", count, list)
	}
}
