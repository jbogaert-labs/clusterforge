package drp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// site gives the what-if the clusters and nodes of the fixture, as the risk
// service reads them: shop-01 and db-01 are guests of the host pve1, next to
// a VM nobody put in the plan. It returns the key of that host.
func (f *fixture) site() string {
	f.t.Helper()
	var conn uuid.UUID
	if err := f.pool.QueryRow(context.Background(), `SELECT id FROM proxmox_connections`).Scan(&conn); err != nil {
		f.t.Fatal(err)
	}
	var w deps.World
	for _, c := range []struct{ name, env string }{{"shop", "prod"}, {"shared-db", "prod"}, {"clusterforge", "prod"}, {"wiki", "prod"}, {"staging", "test"}} {
		w.Clusters = append(w.Clusters, deps.Cluster{ID: f.cluster[c.name], Name: c.name, Slug: c.name, Environment: c.env, Status: status.Healthy})
	}
	member := map[string]string{"shop-01": "shop", "db-01": "shared-db", "db-02": "shared-db", "cf-01": "clusterforge"}
	for _, name := range []string{"shop-01", "db-01", "db-02", "cf-01", "fw1", "pbs1", "nas1", "pve1", "printer"} {
		n := deps.Node{ID: f.node[name], Hostname: name, Active: true, Fresh: true, Units: map[string]string{}, Status: status.Healthy}
		if c, ok := member[name]; ok {
			id := f.cluster[c]
			n.ClusterID = &id
		}
		w.Nodes = append(w.Nodes, n)
	}
	w.Services, w.Deps = f.world.Graph.Services, f.world.Graph.Deps
	m := topo.Model{
		Connections: []topo.Connection{{ID: conn, Name: "pve", Read: true}},
		Hosts:       []topo.Host{{Conn: conn, Name: "pve1", Online: true}},
		Storages:    []topo.Storage{{Conn: conn, Name: "local", Host: "pve1"}, {Conn: conn, Name: "pbs", Host: "pve1", Shared: true, Type: "pbs"}},
		Guests:      []topo.Guest{{Conn: conn, VMID: 140, Type: "qemu", Name: "windows", Host: "pve1", Status: "running"}},
	}
	for vmid, name := range map[int]string{101: "db-01", 102: "shop-01"} {
		id := f.node[name]
		m.Guests = append(m.Guests, topo.Guest{Conn: conn, VMID: vmid, Type: "lxc", Name: name, Host: "pve1", Status: "running", NodeID: &id, Hostname: name})
	}
	f.world = risk.WhatIfWorld{Topo: m, Graph: deps.Build(w)}
	return topo.HostKey(conn, "pve1")
}

func TestScenarios(t *testing.T) {
	f := newFixture(t)
	f.site()
	v, err := f.s.Scenarios(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"node true: node clusterforge/cf-01, node fw1/fw1, node pbs1/pbs1, node shared-db/db-01, node shared-db/db-02, node nas1/nas1, node shop/shop-01, node printer/printer",
		"host true: host pve/pve1",
		"storage true: storage pve/local@pve1, storage pve/pbs",
		"database true: app clusterforge, app shared-db, app shop, app wiki, app printer, app staging",
		"network true: network, firewall fw1",
		"power false: ",
		"ransomware false: ",
		"site false: ",
		"self false: ",
	}
	if len(v.Scenarios) != len(want) || len(v.Notes) != 0 {
		t.Fatalf("scenarios: %+v", v)
	}
	for i, sc := range v.Scenarios {
		same(t, "scenario "+sc.Key, targets(sc), want[i])
	}
}

func TestScenario(t *testing.T) {
	f := newFixture(t)
	host := f.site()
	ctx := context.Background()

	// What an administrator chose for an app is what the scenario shows.
	shop := f.app("shop")
	if _, err := f.s.Set(ctx, events.User(f.user), shop.Kind, shop.ID, Update{Tier: Critical, RTOMinutes: 30, RPOHours: 4}); err != nil {
		t.Fatal(err)
	}
	rows, logged := f.rows(), len(f.events())

	out, err := f.s.Scenario(ctx, ScenarioHost, host)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "pve1", lines(out), "shop down [1/1 shop-01: draait op pve1]\nshared-db degraded [1/2 db-01: draait op pve1]")
	same(t, "pve1 working", working(out), "clusterforge fw1 pbs1 nas1 wiki printer staging")
	same(t, "pve1 guests", guestNames(out.Guests), "windows(140): draait op pve1")
	if o := out.Apps[0]; o.Tier != Critical || o.RTOMinutes != 30 || o.RPOHours != 4 {
		t.Errorf("shop: %+v", o)
	}
	if out.Target == nil || out.Target.Name != "pve1" || out.Target.Group != "pve" || out.Self != StateWorking {
		t.Errorf("pve1: %+v", out)
	}

	// A scenario that takes everything, and ClusterForge itself by its
	// template.
	if out, err = f.s.Scenario(ctx, ScenarioSite, ""); err != nil || out.Down != 9 || out.Self != StateDown || guestNames(out.Guests) != "windows(140)" {
		t.Errorf("site: %+v, %v", out, err)
	}
	if out, err = f.s.Scenario(ctx, ScenarioSelf, ""); err != nil || lines(out) != "clusterforge down [1/1 cf-01]: "+reasonSelf || len(out.Notes) != 0 {
		t.Errorf("self: %s, %+v, %v", lines(out), out, err)
	}

	// What cannot be worked out says why.
	var field *FieldError
	if _, err = f.s.Scenario(ctx, "flood", ""); !errors.Is(err, ErrNoScenario) {
		t.Errorf("unknown scenario: %v", err)
	}
	if _, err = f.s.Scenario(ctx, ScenarioHost, topo.HostKey(uuid.New(), "pve9")); !errors.Is(err, ErrNoTarget) {
		t.Errorf("unknown host: %v", err)
	}
	if _, err = f.s.Scenario(ctx, ScenarioHost, ""); !errors.As(err, &field) {
		t.Errorf("no host: %v", err)
	}

	// Working a scenario out reads: it keeps nothing and logs nothing.
	if f.rows() != rows || len(f.events()) != logged {
		t.Errorf("a scenario wrote: %d rows and %d events, before %d and %d", f.rows(), len(f.events()), rows, logged)
	}
}

// Without the infrastructure the scenarios that take everything still work:
// they need the plan only.
func TestScenariosWithoutTheWorld(t *testing.T) {
	f := newFixture(t)
	host := f.site()
	ctx := context.Background()
	for name, world := range map[string]func(context.Context) (risk.WhatIfWorld, error){
		"reading fails": func(context.Context) (risk.WhatIfWorld, error) { return risk.WhatIfWorld{}, errors.New("boom") },
		"no reader":     nil,
	} {
		f.s.World = world
		v, err := f.s.Scenarios(ctx)
		if err != nil || !slices.Equal(v.Notes, []string{noteNoWorldList}) {
			t.Fatalf("%s: %+v, %v", name, v, err)
		}
		for _, sc := range v.Scenarios {
			if n := len(sc.Targets); n != 0 && !(sc.Key == ScenarioNetwork && n == 1 && sc.Targets[0].Key == NetworkAll) {
				t.Errorf("%s: %s offers %+v", name, sc.Key, sc.Targets)
			}
		}
		out, err := f.s.Scenario(ctx, ScenarioPower, "")
		if err != nil || out.Down != 9 || len(out.Guests) != 0 || !slices.Equal(out.Notes, []string{noteOneSite, noteNoWorldOutcome}) {
			t.Errorf("%s, power: %+v, %v", name, out, err)
		}
		if out, err = f.s.Scenario(ctx, ScenarioNetwork, NetworkAll); err != nil || out.Down != 9 {
			t.Errorf("%s, network: %+v, %v", name, out, err)
		}
		if _, err = f.s.Scenario(ctx, ScenarioHost, host); !errors.Is(err, ErrNoWorld) {
			t.Errorf("%s, a host: %v", name, err)
		}
		if _, err = f.s.Scenario(ctx, ScenarioSelf, ""); !errors.Is(err, ErrNoWorld) {
			t.Errorf("%s, itself: %v", name, err)
		}
	}
}

// The recovery reads what the page Backups reads: the backups Proxmox lists
// and the backup checks that put a node back and timed that.
func TestScenarioRecovery(t *testing.T) {
	f := newFixture(t)
	host := f.site()
	ctx := context.Background()
	f.s.Now = func() time.Time { return noon }
	var conn uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM proxmox_connections`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 102 WHERE id = $2`, conn, f.node["shop-01"])
	rows, logged := f.rows(), len(f.events())
	recover := func() Outcome {
		t.Helper()
		out, err := f.s.Scenario(ctx, ScenarioHost, host)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// The backups of the connection were never read: that no backup is
	// listed then proves nothing. pve1 is the only host, so it comes back
	// first.
	out := recover()
	same(t, "never read", steps(out), `1 check "Kijk of pve1 snel terug te krijgen is"
2 manual "Herstel of vervang pve1" 240m assumed !
3 restore "Zet shop terug uit de back-up" [shop] {shop-01 restore no:unread ?} ? ! @backups
4 restore "Maak shared-db weer volledig" [shared-db] {db-01 restore no:unread ?} ? ! @backups`)
	same(t, "never read", recovered(out), "shop back=3@240m+ whole=- rto=unknown loss=unknown rpo=unknown\nshared-db back=- whole=4@240m+ rto= loss=none rpo=met")

	backup := func(vmid int, volid, storage string, age time.Duration, size int64, verify string) {
		f.exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at)
			VALUES ($1, $2, $3, 'pve1', $4, 'lxc', $5, $6, $7, now())`, conn, volid, storage, vmid, noon.Add(-age), size, verify)
	}
	check := func(node, result string, age time.Duration, measurements string) {
		f.exec(`INSERT INTO test_runs (kind, node_id, hostname, definition, result, measurements, finished_at)
			VALUES ('backup.verify', $1, $2, '{}', $3, $4, $5)`, f.node[node], node, result, measurements, noon.Add(-age))
	}
	f.exec(`UPDATE proxmox_connections SET backup_checked_at = now()`)
	// The newest backup of shop-01 stands on the local storage of pve1 and
	// is gone with the host. On the backup server are two: the newest of
	// those is put back.
	backup(102, "local:backup/vzdump-lxc-102-a.tar.zst", "local", 3*time.Hour, gib, "")
	backup(102, "pbs:backup/ct/102/b", "pbs", 44*time.Hour, 2*gib, "ok")
	backup(102, "pbs:backup/ct/102/a", "pbs", 20*time.Hour, 3*gib, "ok")
	// db-01 has no backup, and the backup of a guest that is no node is
	// nobody's.
	backup(140, "pbs:backup/vm/140/a", "pbs", time.Hour, gib, "")
	// shop-01 was put back three times. The last check that passed counts:
	// not the older one, and not the newer one that failed.
	check("shop-01", "pass", 30*24*time.Hour, `{"restore_seconds": 900, "boot_seconds": 60}`)
	check("shop-01", "warning", 48*time.Hour, `{"restore_seconds": 300, "boot_seconds": 45.5}`)
	check("shop-01", "fail", 2*time.Hour, `{"restore_seconds": 10}`)
	// A check that passed without a timing is no measurement, and a
	// rehearsal of the cluster is no check of the node.
	check("db-01", "pass", 24*time.Hour, `{}`)
	f.exec(`INSERT INTO test_runs (kind, node_id, hostname, definition, result, measurements, finished_at)
		VALUES ('dr.rehearsal', $1, 'db-01', '{}', 'pass', '{"restore_seconds": 5}', $2)`, f.node["db-01"], noon)
	out = recover()
	same(t, "read", steps(out), `1 check "Kijk of pve1 snel terug te krijgen is"
2 manual "Herstel of vervang pve1" 240m assumed !
3 restore "Zet shop terug uit de back-up" [shop] {shop-01 restore 20h@pbs 6m measured} 6m measured ! @backups
4 manual "Maak shared-db weer volledig" [shared-db] {db-01 rebuild no:none ?} ? !`)
	// Four hours may pass for the shop: with the host to repair first that
	// is missed by six minutes.
	same(t, "read", recovered(out), "shop back=3@246m whole=- rto=missed loss=backup:20h rpo=met\nshared-db back=- whole=4@246m+ rto= loss=none rpo=met")
	if n := out.Recovery.Steps[2].Nodes[0]; n.SizeBytes != 3*gib || n.Verify != "ok" || n.CheckedAt == nil || !n.CheckedAt.Equal(noon.Add(-48*time.Hour)) || n.ID != f.node["shop-01"] {
		t.Errorf("shop-01 in the step: %+v", n)
	}
	// The node broken by itself keeps the backup on its host.
	if out, err := f.s.Scenario(ctx, ScenarioNode, topo.NodeKey(f.node["shop-01"])); err != nil || steps(out) != `1 restore "Zet shop terug uit de back-up" [shop] {shop-01 restore 3h@local 6m measured} 6m measured ! @backups` {
		t.Errorf("node: %s, %v", steps(out), err)
	}

	// The last read of the backups failed, as it may when things are broken.
	// The plan keeps what it read before and says so; of a node without a
	// backup in that list it cannot say whether it has one.
	f.exec(`UPDATE proxmox_connections SET backup_error = 'timeout'`)
	out = recover()
	if got := steps(out); !strings.Contains(got, "{shop-01 restore 20h@pbs 6m measured}") || !strings.Contains(got, "{db-01 restore no:unread ?}") {
		t.Errorf("read failed: %s", got)
	}
	if !slices.Contains(out.Recovery.Notes, noteStale) {
		t.Errorf("read failed: the notes do not say so: %q", out.Recovery.Notes)
	}

	// Working the recovery out reads: it keeps nothing and logs nothing.
	if f.rows() != rows || len(f.events()) != logged {
		t.Errorf("a recovery wrote: %d rows and %d events, before %d and %d", f.rows(), len(f.events()), rows, logged)
	}
}
