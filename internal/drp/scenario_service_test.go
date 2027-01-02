package drp

import (
	"context"
	"errors"
	"slices"
	"testing"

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
	conn := uuid.New()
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
		"storage true: ",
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
