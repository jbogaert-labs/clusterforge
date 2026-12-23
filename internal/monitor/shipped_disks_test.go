package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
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

// The four rules of space that runs out, on the file systems of the base
// template: which one is true for a level that creeps, runs or stands
// still, what the alert shows, and when a pace problem is over.
func TestFillRules(t *testing.T) {
	rule := shippedRule(t, linuxBase, "vfs.fs.discovery")
	byName := map[string]TriggerInput{}
	for _, tr := range rule.TriggerPrototypes {
		tr.Expression = strings.ReplaceAll(tr.Expression, "{#FSNAME}", "/")
		tr.RecoveryExpression = strings.ReplaceAll(tr.RecoveryExpression, "{#FSNAME}", "/")
		byName[strings.ReplaceAll(tr.Name, "{#FSNAME}", "/")] = tr
	}
	const high, slow, fast, full = "/: schijf bijna vol", "/: schijf loopt vol", "/: schijf loopt snel vol", "/: schijf is vol"
	for name, severity := range map[string]int{high: 4, slow: 4, fast: 5, full: 5, "/: schijf raakt vol": 2} {
		if tr, ok := byName[name]; !ok || *tr.Severity != severity {
			t.Fatalf("%s: %+v, want severity %d", name, tr, severity)
		}
	}
	// A rule is evaluated after the rules it depends on: those with fewer
	// dependencies go first.
	for _, tr := range rule.TriggerPrototypes {
		for _, d := range tr.DependsOn {
			for _, other := range rule.TriggerPrototypes {
				if other.Name == d && len(other.DependsOn) >= len(tr.DependsOn) {
					t.Errorf("%s depends on %s, which has as many dependencies", tr.Name, d)
				}
			}
		}
	}

	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	started := now.Add(-24 * time.Hour)
	macroValues := map[string]string{
		"{$VFS.FS.PUSED.MAX.WARN}": "80", "{$VFS.FS.PUSED.MAX.CRIT}": "90", "{$VFS.FS.PUSED.MAX.FULL}": "98",
		"{$VFS.FS.FULL.TIME.CRIT}": "6h", "{$VFS.FS.FULL.TIME.WARN}": "1d",
	}
	macros := func(name, _ string) (string, bool) { v, ok := macroValues[name]; return v, ok }
	units := func(string) string { return "%" }
	// series gives one value per minute: a start level and then, for each
	// part, a number of minutes at a pace in percent per minute.
	type part struct {
		minutes int
		pace    float64
	}
	series := func(level float64, parts ...part) History {
		values := []float64{level}
		for _, p := range parts {
			for range p.minutes {
				level += p.pace
				values = append(values, level)
			}
		}
		s := minuteSeries(now, values...)
		return func(k string) ([]Sample, bool) {
			if k == "vfs.fs.size[/,pused]" {
				return s, true
			}
			return nil, false
		}
	}
	eval := func(expr string, hist History) (bool, bool, string) {
		t.Helper()
		e, err := ParseExpression(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		got, _, known := e.Eval(now, started, hist, macros)
		return got, known, e.InfoText(now, started, hist, nil, macros, units)
	}
	for _, c := range []struct {
		name string
		hist History
		// open are the rules that are true; info is what the first shows.
		open []string
		info string
	}{
		{"quiet at 40 %", series(40, part{400, 0}), nil, ""},
		{"quiet at 85 %", series(85, part{400, 0}), []string{"/: schijf raakt vol"}, ""},
		{"quiet at 93 %", series(93, part{400, 0}), []string{high, "/: schijf raakt vol"}, "93 %"},
		// 0.05 % a minute for seven hours: 61 % now, full in 13 hours.
		{"creeps for seven hours", series(40, part{420, 0.05}), []string{slow}, "13h; 61 %"},
		// 0.5 % a minute for forty minutes: 60 % now, full in 80 minutes.
		{"runs for forty minutes", series(40, part{40, 0.5}), []string{fast}, "1h 20m; 60 %"},
		// The same after a quiet day: the six hours before it were flat.
		{"runs after a quiet day", series(40, part{400, 0}, part{40, 0.5}), []string{fast}, "1h 20m; 60 %"},
		// One large file: 20 % in five minutes, then nothing.
		{"one large file", series(40, part{30, 0}, part{5, 4}, part{10, 0}), nil, ""},
		// Too slow to matter: 0.01 % a minute is full in four days.
		{"slow leak", series(40, part{420, 0.01}), nil, ""},
		{"full", series(99, part{10, 0}), []string{full, high, "/: schijf raakt vol"}, "99 %"},
		{"empties", series(90, part{420, -0.05}), nil, ""},
	} {
		var open []string
		for _, name := range []string{full, fast, slow, high, "/: schijf raakt vol"} {
			got, known, info := eval(byName[name].Expression, c.hist)
			if !known {
				t.Errorf("%s: %s is unknown", c.name, name)
			}
			if got {
				if len(open) == 0 && c.info != "" && info != c.info {
					t.Errorf("%s: %s shows %q, want %q", c.name, name, info, c.info)
				}
				open = append(open, name)
			}
		}
		if strings.Join(open, "|") != strings.Join(c.open, "|") {
			t.Errorf("%s: open %v, want %v", c.name, open, c.open)
		}
	}

	// A pace problem is over when the level stopped rising for a while,
	// not at the first pause, and never while the disk is at the full mark.
	for _, c := range []struct {
		name string
		hist History
		over bool
	}{
		{"still running", series(40, part{60, 0.5}), false},
		{"a pause of ten minutes", series(40, part{50, 0.5}, part{10, 0}), false},
		{"quiet for an hour", series(40, part{40, 0.5}, part{61, 0}), true},
		{"somebody made room", series(40, part{40, 0.5}, part{2, -1}), true},
		{"a dip of half a percent", series(40, part{40, 0.5}, part{1, -0.5}, part{5, 0.5}), false},
		{"stands still because it is full", series(79, part{40, 0.5}, part{61, 0}), false},
	} {
		got, known, _ := eval(byName[fast].RecoveryExpression, c.hist)
		if got != c.over || (!known && c.over) {
			t.Errorf("%s: over %v (known %v), want %v", c.name, got, known, c.over)
		}
	}

	// A term of 0 turns a pace rule off.
	macroValues["{$VFS.FS.FULL.TIME.CRIT}"] = "0"
	if got, known, _ := eval(byName[fast].Expression, series(40, part{40, 0.5})); got || !known {
		t.Errorf("term 0: %v (known %v)", got, known)
	}

	// Right after a start of the server the pace is not known yet: the
	// rule waits instead of guessing from a few values.
	e, _ := ParseExpression(byName[fast].Expression)
	if _, _, known := e.Eval(now, now.Add(-10*time.Minute), series(40, part{40, 0.5}), macros); known {
		t.Error("the pace counts ten minutes after a start")
	}
}

// The storage rules of Proxmox stay silent while the agent of the node
// reports the pool or the file system the storage is on.
func TestStorageRulesLeaveRoomForThePool(t *testing.T) {
	const pv = "ClusterForge Proxmox VE"
	rule := shippedRule(t, pv, "pve.storage.discovery")
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	macros := func(name, _ string) (string, bool) {
		v, ok := map[string]string{"{$PVE.STORAGE.PUSED.MAX}": "90", "{$PVE.STORAGE.PUSED.MAX.FULL}": "98",
			"{$PVE.STORAGE.FULL.TIME.CRIT}": "6h", "{$PVE.STORAGE.FULL.TIME.WARN}": "1d"}[name]
		return v, ok
	}
	full := make([]float64, 30)
	for i := range full {
		full[i] = 99
	}
	for _, c := range []struct {
		name        string
		pool, mount string
		extra       map[string][]Sample
		want        bool
	}{
		{"a network storage", "", "", nil, true},
		{"a pool the agent does not report", "tank", "", nil, true},
		{"a pool the agent reports", "tank", "", map[string][]Sample{"cf.pool[tank,pused]": minuteSeries(now, 99)}, false},
		{"a pool the agent stopped reporting", "tank", "", map[string][]Sample{"cf.pool[tank,pused]": minuteSeries(now.Add(-20*time.Minute), 99)}, true},
		{"a thin pool the agent reports", "pve/data", "", map[string][]Sample{"cf.pool[pve/data,pused]": minuteSeries(now, 99)}, false},
		{"a directory on a disk of the node", "", "/", map[string][]Sample{"vfs.fs.size[/,pused]": minuteSeries(now, 99)}, false},
		{"another pool reports", "tank", "", map[string][]Sample{"cf.pool[rpool,pused]": minuteSeries(now, 99)}, true},
	} {
		data := map[string][]Sample{"pve.storage.pused[pve1,store]": minuteSeries(now, full...)}
		for k, v := range c.extra {
			data[k] = v
		}
		hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
		for _, tr := range rule.TriggerPrototypes {
			if !strings.HasSuffix(tr.Name, " is vol") && !strings.HasSuffix(tr.Name, " bijna vol") {
				continue
			}
			expr := strings.NewReplacer("{#NODE}", "pve1", "{#STORAGE}", "store", "{#POOL}", c.pool, "{#FSNAME}", c.mount).Replace(tr.Expression)
			e, err := ParseExpression(expr)
			if err != nil {
				t.Fatalf("%s: %v", expr, err)
			}
			if got, _, known := e.Eval(now, now.Add(-time.Hour), hist, macros); got != c.want || !known {
				t.Errorf("%s: %s = %v (known %v), want %v", c.name, tr.Name, got, known, c.want)
			}
		}
	}
	// Every storage rule waits for the Proxmox node itself.
	for _, tr := range rule.TriggerPrototypes {
		if len(tr.DependsOn) == 0 || tr.DependsOn[0] != "Proxmox-node offline" {
			t.Errorf("%s does not depend on the node being online: %v", tr.Name, tr.DependsOn)
		}
	}
}

// A ZFS dataset on the node that holds the pool shares the space of that
// pool; inside a container it is the disk of the container.
func TestPoolSpace(t *testing.T) {
	for _, c := range []struct {
		fsType    string
		container bool
		want      bool
	}{
		{"ext4", false, false}, {"xfs", true, false}, {"btrfs", false, false},
		{"zfs", false, true},
		// The root of a container is a dataset with its own quota.
		{"zfs", true, false},
	} {
		if got := poolSpace(c.fsType, c.container); got != c.want {
			t.Errorf("poolSpace(%q, container %v) = %v, want %v", c.fsType, c.container, got, c.want)
		}
	}
}

// pveFixture is a builtinRun over a Proxmox inventory and an API that are
// held in memory.
func pveFixture(resources []pveResource, api map[string]string, facts map[uuid.UUID]*protocol.Facts) *builtinRun {
	s := &Service{pveAPI: func(_ context.Context, _ uuid.UUID, path string) (json.RawMessage, error) {
		if v, ok := api[path]; ok {
			return json.RawMessage(v), nil
		}
		return nil, fmt.Errorf("path %s", path)
	}}
	return &builtinRun{s: s, ctx: context.Background(), now: time.Now(), pve: &pveData{resources: resources}, factsCache: facts}
}

// The storage discovery knows what holds a storage, and which node
// reports a storage that all nodes share.
func TestPVEStorageDiscovery(t *testing.T) {
	conn, other := uuid.New(), uuid.New()
	node := uuid.New()
	st := func(c uuid.UUID, n, name, typ string, shared float64) pveResource {
		return pveResource{conn: c, typ: "storage", node: n, storage: name, data: map[string]any{"storage": name, "plugintype": typ, "shared": shared}}
	}
	resources := []pveResource{
		{conn: conn, typ: "node", node: "pve1", status: "online"},
		{conn: conn, typ: "node", node: "pve2", status: "online"},
		{conn: conn, typ: "node", node: "pve0", status: "offline"},
		{conn: other, typ: "node", node: "alpha", status: "online"},
		st(conn, "pve1", "local", "dir", 0), st(conn, "pve1", "local-zfs", "zfspool", 0), st(conn, "pve1", "local-lvm", "lvmthin", 0),
		st(conn, "pve1", "vmdata", "dir", 0), st(conn, "pve1", "scratch", "dir", 0), st(conn, "pve1", "san", "lvm", 0),
		st(conn, "pve1", "usb", "dir", 0), st(conn, "pve1", "again", "dir", 0), st(conn, "pve1", "data", "dir", 0),
		st(conn, "pve1", "nas", "nfs", 1), st(conn, "pve2", "nas", "nfs", 1), st(conn, "pve0", "nas", "nfs", 1),
		st(conn, "pve2", "local", "dir", 0),
		// Another cluster with a storage of the same name.
		st(other, "alpha", "nas", "nfs", 1),
	}
	api := map[string]string{"/storage": `[
		{"storage":"local","type":"dir","path":"/var/lib/vz"},
		{"storage":"local-zfs","type":"zfspool","pool":"rpool/data"},
		{"storage":"local-lvm","type":"lvmthin","vgname":"pve","thinpool":"data"},
		{"storage":"vmdata","type":"dir","path":"/tank/vmdata/images"},
		{"storage":"scratch","type":"dir","path":"/mnt/scratch/dump/"},
		{"storage":"usb","type":"dir","path":"/tank/usb"},
		{"storage":"again","type":"dir","path":"/srv/again"},
		{"storage":"data","type":"dir","path":"/mnt/data"},
		{"storage":"san","type":"lvm","vgname":"san"},
		{"storage":"nas","type":"nfs","path":"/mnt/pve/nas","server":"nas.example.com","export":"/export"}]`}
	// The agent measures the disks of the node, and names what else is
	// mounted: a share, a disk with a file system it does not measure, and
	// a second mount of a disk.
	facts := map[uuid.UUID]*protocol.Facts{node: {Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/mapper/pve-root", Type: "ext4", SizeBytes: 100},
		{Mount: "/tank", Device: "tank", Type: "zfs", SizeBytes: 100},
		{Mount: "/tank/vmdata", Device: "tank/vmdata", Type: "zfs", SizeBytes: 100},
		{Mount: "/mnt/data", Device: "/dev/sdb1", Type: "xfs", SizeBytes: 100},
	}, Mounts: &protocol.MountFacts{Other: []string{"/mnt/scratch", "/mnt/pve/nas", "/tank/usb", "/srv/again"}}}}
	r := pveFixture(resources, api, facts)
	rows := func(h *engHost) map[string]map[string]string {
		t.Helper()
		v, err := r.value(h, "pve.storage.discovery")
		if err != nil {
			t.Fatal(err)
		}
		var list []map[string]string
		if err := json.Unmarshal([]byte(v), &list); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]string{}
		for _, row := range list {
			out[row["{#STORAGE}"]] = row
		}
		return out
	}
	got := rows(&engHost{name: "pve1", nodeID: &node})
	for name, want := range map[string][3]string{
		// pool, file system, primary
		"local":     {"", "/", "1"},
		"local-zfs": {"rpool", "", "1"},
		"local-lvm": {"pve/data", "", "1"},
		"vmdata":    {"tank", "", "1"},
		"data":      {"", "/mnt/data", "1"},
		// A directory on a share that was mounted by hand, on a disk the
		// agent does not measure, and on a second mount of a disk: nobody
		// else reports that space, so the storage is not placed on the disk
		// or the pool above it.
		"scratch": {"", "", "1"},
		"usb":     {"", "", "1"},
		"again":   {"", "", "1"},
		"san":     {"", "", "1"},
		// pve0 comes first by name but is offline.
		"nas": {"", "", "1"},
	} {
		row := got[name]
		if row == nil || row["{#POOL}"] != want[0] || row["{#FSNAME}"] != want[1] || row["{#PRIMARY}"] != want[2] {
			t.Errorf("%s: %v, want pool %q, file system %q, primary %q", name, row, want[0], want[1], want[2])
		}
	}
	if len(got) != 10 || got["nas"]["{#SHARED}"] != "1" || got["san"]["{#TYPE}"] != "lvm" {
		t.Errorf("rows: %v", got)
	}
	// An agent from before the list of other mounts cannot rule out a share
	// in between: only a storage that is a mount point itself is placed.
	old := *facts[node]
	old.Mounts = nil
	r = pveFixture(resources, api, map[uuid.UUID]*protocol.Facts{node: &old})
	got = rows(&engHost{name: "pve1", nodeID: &node})
	for name, want := range map[string][2]string{
		"local": {"", ""}, "vmdata": {"", ""}, "scratch": {"", ""}, "usb": {"", ""},
		"data": {"", "/mnt/data"}, "local-zfs": {"rpool", ""}, "local-lvm": {"pve/data", ""},
	} {
		if row := got[name]; row == nil || row["{#POOL}"] != want[0] || row["{#FSNAME}"] != want[1] {
			t.Errorf("older agent, %s: %v, want pool %q, file system %q", name, row, want[0], want[1])
		}
	}
	r = pveFixture(resources, api, facts)
	// The second node leaves the shared storage to the first; without an
	// agent a directory storage is not placed.
	got = rows(&engHost{name: "pve2"})
	if got["nas"]["{#PRIMARY}"] != "0" || got["local"]["{#PRIMARY}"] != "1" || got["local"]["{#FSNAME}"] != "" {
		t.Errorf("pve2: %v", got)
	}
	// When the first node goes offline the next one takes over.
	for i := range resources {
		if resources[i].typ == "node" && resources[i].node == "pve1" {
			resources[i].status = "offline"
		}
	}
	if got = rows(&engHost{name: "pve2"}); got["nas"]["{#PRIMARY}"] != "1" {
		t.Errorf("pve2 with pve1 offline: %v", got["nas"])
	}
	// With every node offline the first by name keeps it.
	for i := range resources {
		if resources[i].typ == "node" {
			resources[i].status = "offline"
		}
	}
	if got = rows(&engHost{name: "pve2"}); got["nas"]["{#PRIMARY}"] != "0" {
		t.Errorf("pve2 with all offline: %v", got["nas"])
	}
	// Without the storage configuration the storages are still found.
	r = pveFixture(resources, nil, facts)
	if got = rows(&engHost{name: "pve1", nodeID: &node}); len(got) != 10 || got["local-zfs"]["{#POOL}"] != "" {
		t.Errorf("without /storage: %v", got)
	}
}

// A guest that QEMU stopped is counted on its Proxmox node, also a VM
// without an agent.
func TestPVEGuestsStandingStill(t *testing.T) {
	conn := uuid.New()
	id := func(n int32) *int32 { return &n }
	r := pveFixture([]pveResource{
		{conn: conn, typ: "node", node: "pve1", status: "online"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(104), name: "ha", status: "io-error"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(101), name: "win11", status: "running", data: map[string]any{"qmpstatus": "io-error"}},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(102), name: "", status: "paused"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(103), name: "web", status: "running"},
		{conn: conn, typ: "lxc", node: "pve1", vmid: id(110), name: "db", status: "stopped"},
		{conn: conn, typ: "qemu", node: "pve2", vmid: id(201), name: "far", status: "io-error"},
	}, nil, nil)
	h := &engHost{name: "PVE1"}
	for key, want := range map[string]string{
		"pve.guests.count[io-error,internal-error]": "2",
		"pve.guests.list[io-error,internal-error]":  "101 (win11): io-error, 104 (ha): io-error",
		"pve.guests.count[paused]":                  "1",
		"pve.guests.list[paused]":                   "102: paused",
		"pve.guests.count[internal-error]":          "0",
		"pve.guests.list[internal-error]":           "",
		"pve.guests.count[Paused, stopped]":         "2",
	} {
		if got, err := r.value(h, key); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	if _, err := r.value(h, "pve.guests.count"); err == nil {
		t.Error("no state given")
	}
	if _, err := r.value(&engHost{name: "elsewhere"}, "pve.guests.count[paused]"); err == nil {
		t.Error("a host that is no Proxmox node gave a count")
	}
}

// TestShippedDiskProblems runs the shipped templates on a Proxmox node
// through the engine: the file systems come from the facts of the agent
// and a stand-in VictoriaMetrics, the storage and the guests from the
// Proxmox inventory.
func TestShippedDiskProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	conn := uuid.New()
	var node uuid.UUID
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at) VALUES ($1, 'pve', 'https://pve.example.com:8006', 't', 'x', 'k', now())`, conn)
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('pve1', 'proxmox') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	facts, _ := json.Marshal(protocol.Facts{Hostname: "pve1", Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/mapper/pve-root", Type: "ext4", SizeBytes: 100},
		{Mount: "/tank", Device: "tank", Type: "zfs", SizeBytes: 100},
	}, Mounts: &protocol.MountFacts{Other: []string{"/mnt/pve/nas"}}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, facts)
	storage := func(name, typ string, used int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"storage": name, "plugintype": typ, "disk": used, "maxdisk": 1000, "shared": 0})
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'storage', 'pve1', NULL, $3, 'available', $4, now())
			ON CONFLICT (connection_id, pve_id) DO UPDATE SET data = $4`, conn, "storage/pve1/"+name, name, data)
	}
	guest := func(vmid int, name, status string) {
		t.Helper()
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'qemu', 'pve1', $3, $4, $5, '{}', now())
			ON CONFLICT (connection_id, pve_id) DO UPDATE SET status = $5`, conn, fmt.Sprintf("qemu/%d", vmid), vmid, name, status)
	}
	exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{"cpu": 0.1, "mem": 1, "maxmem": 4}', now())`, conn)
	storage("local", "dir", 300)
	storage("tank-vm", "zfspool", 400)
	storage("backup", "pbs", 500)
	guest(101, "win11", "running")
	guest(102, "db", "running")

	// The stand-in VictoriaMetrics answers the occupancy of / and of
	// /tank; everything else is quiet.
	var mu sync.Mutex
	root, tank := 40.0, 40.0
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		v := "1"
		switch {
		case strings.Contains(q, "100 * (") && strings.Contains(q, `mountpoint="/"`):
			v = fmt.Sprintf("%.4f", root)
		case strings.Contains(q, "100 * (") && strings.Contains(q, `mountpoint="/tank"`):
			v = fmt.Sprintf("%.4f", tank)
		}
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetProxmoxAPI(func(_ context.Context, _ uuid.UUID, path string) (json.RawMessage, error) {
		if path == "/storage" {
			return json.RawMessage(`[{"storage":"local","type":"dir","path":"/var/lib/vz"},{"storage":"tank-vm","type":"zfspool","pool":"tank/vm"},{"storage":"backup","type":"pbs"}]`), nil
		}
		return nil, fmt.Errorf("path %s", path)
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
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := hosts[0].ID
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge Proxmox VE" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	// The disk rules of this test: everything else the templates raise on
	// a node made of test data is left out.
	mine := regexp.MustCompile(`schijf|Opslag|Gast`)
	step := func(minutes int, each func()) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if each != nil {
				each()
			}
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
	names := func(m map[string]Problem) []string {
		var out []string
		for n := range m {
			out = append(out, n)
		}
		return out
	}
	if got := step(8, nil); len(got) != 0 {
		t.Fatalf("quiet node: %v", names(got))
	}

	// What the discovery made: the full set of rules for the disk of the
	// node, only the level rules for the dataset of a pool and for a
	// share, and a rule set per storage.
	var triggers []string
	rows, err := pool.Query(ctx, `SELECT name FROM mon_triggers WHERE host_id = $1 AND discovered_by IS NOT NULL ORDER BY name`, host)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		triggers = append(triggers, n)
	}
	rows.Close()
	all := "\n" + strings.Join(triggers, "\n") + "\n"
	for _, want := range []string{
		"/: schijf is vol", "/: schijf loopt snel vol", "/: schijf loopt vol", "/: schijf bijna vol", "/: schijf raakt vol",
		"/tank: schijf bijna vol",
		"Opslag tank-vm op pve1 is vol", "Opslag tank-vm op pve1 loopt snel vol", "Opslag tank-vm op pve1 loopt vol", "Opslag tank-vm op pve1 bijna vol",
		"Opslag backup op pve1 is vol",
	} {
		if !strings.Contains(all, "\n"+want+"\n") {
			t.Errorf("no trigger %q", want)
		}
	}
	for _, not := range []string{"/tank: schijf is vol", "/tank: schijf loopt snel vol", "/tank: schijf loopt vol", "/mnt/pve/nas: schijf bijna vol"} {
		if strings.Contains(all, "\n"+not+"\n") {
			t.Errorf("trigger %q should not be there", not)
		}
	}
	if t.Failed() {
		t.Fatalf("triggers:%s", all)
	}

	// The disk of the node starts to fill: 0.5 % a minute. Twenty minutes
	// of that is not a pace yet; when it filled the last half hour, the
	// pace rule raises a disaster with the time left.
	got := step(20, func() { mu.Lock(); root += 0.5; mu.Unlock() })
	if len(got) != 0 {
		t.Fatalf("20 minutes of filling: %v", names(got))
	}
	got = step(12, func() { mu.Lock(); root += 0.5; mu.Unlock() })
	fast, ok := got["/: schijf loopt snel vol"]
	if !ok || fast.Severity != 5 || fast.Suppressed != "" || len(got) != 1 {
		t.Fatalf("half an hour of filling: %+v", got)
	}
	if !regexp.MustCompile(`^1h \d+m; 5\d(\.\d+)? %$`).MatchString(fast.LastValue) {
		t.Errorf("the alert shows %q, want the time left and the level", fast.LastValue)
	}
	// It goes on until the disk is full: the pace problem stays and the
	// full disk is a new alert. The lower levels were passed while the
	// pace problem was open: they are in the list, without an alert.
	got = step(90, func() {
		mu.Lock()
		root = min(root+0.5, 99.5)
		mu.Unlock()
	})
	for name, sev := range map[string]int{"/: schijf is vol": 5, "/: schijf loopt snel vol": 5} {
		if p, ok := got[name]; !ok || p.Severity != sev || p.Suppressed != "" {
			t.Errorf("full disk: %s = %+v", name, p)
		}
	}
	for name, sev := range map[string]int{"/: schijf bijna vol": 4, "/: schijf raakt vol": 2} {
		if p, ok := got[name]; !ok || p.Severity != sev || !strings.Contains(p.Suppressed, "/: schijf loopt snel vol") {
			t.Errorf("full disk: %s = %+v, want it behind the pace problem", name, p)
		}
	}
	if p := got["/: schijf is vol"]; p.LastValue != "99.5 %" {
		t.Errorf("full disk shows %q", p.LastValue)
	}
	// The storage "local" lives on that disk: its own rules stay silent.
	storage("local", "dir", 995)
	if got = step(20, nil); len(got) != 4 {
		t.Errorf("storage on a disk the agent reports: %v", names(got))
	}
	// Space is made: everything closes.
	mu.Lock()
	root = 40
	mu.Unlock()
	storage("local", "dir", 300)
	if got = step(4, nil); len(got) != 0 {
		t.Fatalf("after cleaning up: %v", names(got))
	}

	// The pool behind tank-vm fills up while the agent does not report
	// pools: the storage rule of Proxmox raises it.
	used := 400
	got = step(40, func() { used += 10; storage("tank-vm", "zfspool", used) })
	if p, ok := got["Opslag tank-vm op pve1 loopt snel vol"]; !ok || p.Severity != 5 || p.Suppressed != "" || len(got) != 1 ||
		!regexp.MustCompile(`^\d+m; 80 %$`).MatchString(p.LastValue) {
		t.Fatalf("storage filling: %+v", got)
	}
	storage("tank-vm", "zfspool", 990)
	got = step(8, nil)
	if p, ok := got["Opslag tank-vm op pve1 is vol"]; !ok || p.Severity != 5 || p.Suppressed != "" || p.LastValue != "99 %" {
		t.Fatalf("storage full: %+v", got)
	}
	// A VM on it stops with an io-error; another one is paused by hand.
	guest(101, "win11", "io-error")
	guest(102, "db", "paused")
	got = step(4, nil)
	if p, ok := got["Gast staat stil met een fout"]; !ok || p.Severity != 4 || p.Suppressed != "" || p.LastValue != "101 (win11): io-error" {
		t.Fatalf("guest with an io-error: %+v", got)
	}
	if _, ok := got["Gast staat op pauze"]; ok {
		t.Error("a pause of four minutes is a problem already")
	}
	got = step(14, nil)
	if p, ok := got["Gast staat op pauze"]; !ok || p.Severity != 2 || p.LastValue != "102 (db): paused" {
		t.Fatalf("guest paused for a quarter of an hour: %+v", got)
	}
	// By now the storage is above its high mark for a quarter of an hour
	// too: that problem opens behind the full one, without an alert.
	if p, ok := got["Opslag tank-vm op pve1 bijna vol"]; !ok || p.Suppressed == "" {
		t.Errorf("the lower level should stay behind the full one: %+v", p)
	}
	// Now the agent reports the pool itself: the storage rules hand over.
	got = step(3, func() { s.Record(ctx, host, "cf.pool[tank,pused]", now, "99", "") })
	for name := range got {
		if strings.HasPrefix(name, "Opslag tank-vm") && !strings.Contains(name, "loopt") {
			t.Errorf("%s stays while the pool is reported", name)
		}
	}
	// Everything is put right.
	storage("tank-vm", "zfspool", 400)
	guest(101, "win11", "running")
	guest(102, "db", "running")
	if got = step(70, nil); len(got) != 0 {
		t.Fatalf("at the end: %v", names(got))
	}
}
