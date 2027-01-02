package drp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

const gib = int64(1) << 30

// site is a small site to work the scenarios out on: five Proxmox hosts,
// local storage and shared ceph, six clusters and the loose machines around
// them.
//
//   - shop (prod): shop-01 on pve1 and shop-02 on pve2, with a VIP. It does
//     not work without shared-db and login.
//   - shared-db (prod): db-01, db-02 and db-03 on pve1, pve2 and pve3.
//   - login (prod): only login-01 on pve3, on ceph and under HA.
//   - wiki (prod): only wiki-01 on pve4; it can do without shared-db.
//   - staging (test): staging-01 on pve5.
//   - clusterforge (prod): cf-01, cf-02 and cf-03 on pve1, pve2 and pve3;
//     cf-03 on ceph and under HA. This server runs on cf-01.
//   - fw1 (the firewall) on pve4, pbs1 (the backup server) on pve5, nas1
//     (a storage server, its own machine) and printer on pve5.
//   - Outside the plan: the VM windows on pve4 and the stopped container
//     scratch on pve1. A template and a sandbox are nothing to plan for.
type site struct {
	conn uuid.UUID
	ids  map[string]uuid.UUID
	m    topo.Model
	w    deps.World
	in   []AppInput
	// candidates are the nodes that can take over the VIP of shop.
	candidates []string
	// databases are the databases the what-if knows.
	databases []risk.Database
	// self is the VMID of the guest this server runs on; 0 when nobody
	// knows where ClusterForge runs.
	self int
	// as are the assumed durations an administrator chose; nil is what the
	// plan proposes.
	as Assumptions
}

func (s *site) id(name string) uuid.UUID {
	if _, ok := s.ids[name]; !ok {
		s.ids[name] = uuid.New()
	}
	return s.ids[name]
}

func (s *site) ptr(name string) *uuid.UUID {
	id := s.id(name)
	return &id
}

func newSite() *site {
	s := &site{conn: uuid.New(), ids: map[string]uuid.UUID{}, candidates: []string{"shop-01", "shop-02"}, self: 151}
	s.m.Connections = []topo.Connection{{ID: s.conn, Name: "home", Read: true}}
	for _, h := range []string{"pve1", "pve2", "pve3", "pve4", "pve5"} {
		s.m.Hosts = append(s.m.Hosts, topo.Host{Conn: s.conn, Name: h, Online: true, MaxMem: 64 * gib, Mem: 24 * gib})
		s.m.Storages = append(s.m.Storages,
			topo.Storage{Conn: s.conn, Name: "local-lvm", Host: h},
			topo.Storage{Conn: s.conn, Name: "ceph", Host: h, Shared: true})
	}
	s.cluster("shop", "prod", "", deps.VIP{Address: "10.42.20.10", Owner: s.id("shop-01")})
	s.cluster("shared-db", "prod", "")
	s.cluster("login", "prod", "")
	s.cluster("wiki", "prod", "")
	s.cluster("staging", "test", "")
	s.cluster("clusterforge", "prod", "clusterforge")
	s.in[len(s.in)-1].System = SystemSelf

	s.guest(101, "shop-01", "shop", "pve1", "local-lvm", "")
	s.guest(102, "shop-02", "shop", "pve2", "local-lvm", "")
	s.guest(111, "db-01", "shared-db", "pve1", "local-lvm", "")
	s.guest(112, "db-02", "shared-db", "pve2", "local-lvm", "")
	s.guest(113, "db-03", "shared-db", "pve3", "local-lvm", "")
	s.guest(121, "login-01", "login", "pve3", "ceph", "started")
	s.guest(131, "wiki-01", "wiki", "pve4", "local-lvm", "")
	s.guest(141, "staging-01", "staging", "pve5", "local-lvm", "")
	s.guest(151, "cf-01", "clusterforge", "pve1", "local-lvm", "")
	s.guest(152, "cf-02", "clusterforge", "pve2", "local-lvm", "")
	s.guest(153, "cf-03", "clusterforge", "pve3", "ceph", "started")
	s.guest(161, "fw1", "", "pve4", "local-lvm", "")
	s.guest(162, "pbs1", "", "pve5", "local-lvm", "")
	s.guest(163, "printer", "", "pve5", "local-lvm", "")
	s.loose("fw1", SystemFirewall)
	s.loose("pbs1", SystemBackup)
	s.loose("printer", "")
	// nas1 is a machine of its own: no host takes it along.
	s.w.Nodes = append(s.w.Nodes, deps.Node{ID: s.id("nas1"), Hostname: "nas1", Active: true, Fresh: true, Units: map[string]string{}, Status: status.Healthy})
	s.in = append(s.in, AppInput{Kind: KindNode, ID: s.id("nas1"), Name: "nas1", System: SystemStorage, Nodes: []AppNode{{ID: s.id("nas1"), Hostname: "nas1"}}})

	s.m.Guests = append(s.m.Guests,
		topo.Guest{Conn: s.conn, VMID: 140, Type: "qemu", Name: "windows", Host: "pve4", Status: "running", MaxMem: 8 * gib,
			Config: &topo.Config{Disks: []proxmox.Disk{{Key: "scsi0", Storage: "local-lvm"}}}},
		topo.Guest{Conn: s.conn, VMID: 120, Type: "lxc", Name: "scratch", Host: "pve1", Status: "stopped"},
		topo.Guest{Conn: s.conn, VMID: 9000, Type: "qemu", Name: "debian-template", Host: "pve1", Status: "stopped", Template: true},
		topo.Guest{Conn: s.conn, VMID: 9100, Type: "lxc", Name: "sandbox", Host: "pve1", Status: "running", Pool: proxmox.SandboxPool})

	s.units("nginx", "shop-01", "shop-02")
	s.units("keepalived", "shop-01", "shop-02")
	s.units("mariadb", "db-01", "db-02", "db-03")
	s.units("authentik", "login-01")
	s.units("wiki", "wiki-01")
	s.units("app", "staging-01")
	s.svc("shop", "web", "web", "nginx")
	s.svc("shop", "vip", "vip", "keepalived")
	s.svc("shared-db", "mariadb", "database", "mariadb")
	s.svc("login", "sso", "app", "authentik")
	s.svc("wiki", "wiki", "app", "wiki")
	s.svc("staging", "app", "app", "app")
	s.dep("shop/web", "shared-db/mariadb", deps.Hard)
	s.dep("shop/web", "login/sso", deps.Hard)
	s.dep("wiki/wiki", "shared-db/mariadb", deps.Soft)
	return s
}

func (s *site) cluster(name, env, template string, vips ...deps.VIP) {
	s.w.Clusters = append(s.w.Clusters, deps.Cluster{ID: s.id(name), Name: name, Slug: name, Environment: env, Type: "keepalived", Status: status.Healthy, VIPs: vips})
	s.in = append(s.in, AppInput{Kind: KindCluster, ID: s.id(name), Name: name, Environment: env, Template: template})
}

// guest adds a VM with its node. Without a cluster the node is an app of its
// own, which loose adds.
func (s *site) guest(vmid int, name, cluster, host, storage, ha string) {
	g := topo.Guest{Conn: s.conn, VMID: vmid, Type: "qemu", Name: name, Host: host, Status: "running", HAState: ha, MaxMem: 2 * gib,
		NodeID: s.ptr(name), Hostname: name,
		Config: &topo.Config{Disks: []proxmox.Disk{{Key: "scsi0", Storage: storage}}, NICs: []proxmox.NIC{{Key: "net0", Bridge: "vmbr0"}}, OnBoot: true}}
	s.m.Guests = append(s.m.Guests, g)
	n := deps.Node{ID: s.id(name), Hostname: name, Active: true, Fresh: true, Units: map[string]string{}, Status: status.Healthy}
	if cluster != "" {
		n.ClusterID = s.ptr(cluster)
		for i := range s.in {
			if s.in[i].Name == cluster {
				s.in[i].Nodes = append(s.in[i].Nodes, AppNode{ID: s.id(name), Hostname: name, Host: host})
			}
		}
	}
	s.w.Nodes = append(s.w.Nodes, n)
}

func (s *site) loose(name, system string) {
	host := ""
	for _, g := range s.m.Guests {
		if g.Name == name {
			host = g.Host
		}
	}
	a := AppInput{Kind: KindNode, ID: s.id(name), Name: name, System: system, Nodes: []AppNode{{ID: s.id(name), Hostname: name, Host: host}}}
	s.in = append(s.in, a)
}

func (s *site) units(unit string, nodes ...string) {
	for i := range s.w.Nodes {
		if slices.Contains(nodes, s.w.Nodes[i].Hostname) {
			s.w.Nodes[i].Units[unit] = "active"
		}
	}
}

func (s *site) svc(cluster, name, kind, unit string) {
	s.w.Services = append(s.w.Services, deps.Svc{ID: s.id(cluster + "/" + name), ClusterID: s.ptr(cluster), Name: name, Kind: kind, Unit: unit,
		Source: deps.SourceManual, State: deps.StateConfirmed})
}

func (s *site) dep(from, to, strength string) {
	s.w.Deps = append(s.w.Deps, deps.Dep{ID: uuid.New(), From: s.id(from), To: s.id(to), Strength: strength, Source: deps.SourceManual, State: deps.StateConfirmed})
}

func (s *site) world() *risk.WhatIfWorld {
	m := s.m
	if s.self != 0 {
		m.Self = topo.Self{Source: "auto", Conn: s.conn, VMID: s.self}
	}
	var cands []uuid.UUID
	for _, n := range s.candidates {
		cands = append(cands, s.id(n))
	}
	dbs := map[uuid.UUID][]risk.Database{}
	for _, d := range s.databases {
		dbs[d.ClusterID] = append(dbs[d.ClusterID], d)
	}
	return &risk.WhatIfWorld{Topo: m, Graph: deps.Build(s.w), Databases: dbs,
		Candidates: map[uuid.UUID]map[string][]uuid.UUID{s.id("shop"): {"10.42.20.10": cands}}}
}

// guestOf gives the guest of a node, to change where it runs.
func (s *site) guestOf(name string) *topo.Guest {
	for i := range s.m.Guests {
		if s.m.Guests[i].Name == name {
			return &s.m.Guests[i]
		}
	}
	return nil
}

// move puts the guest of a node on another host and storage.
func (s *site) move(name, host, storage string) {
	g := s.guestOf(name)
	g.Host, g.Config.Disks[0].Storage = host, storage
	for i := range s.in {
		for j := range s.in[i].Nodes {
			if s.in[i].Nodes[j].Hostname == name {
				s.in[i].Nodes[j].Host = host
			}
		}
	}
}

// node gives the node in the dependency graph.
func (s *site) node(name string) *deps.Node {
	for i := range s.w.Nodes {
		if s.w.Nodes[i].Hostname == name {
			return &s.w.Nodes[i]
		}
	}
	return nil
}

func (s *site) key(name string) string { return topo.NodeKey(s.id(name)) }

func (s *site) app(name string) string {
	for _, a := range s.in {
		if a.Name == name {
			return Key(a.Kind, a.ID)
		}
	}
	return ""
}

// apps is the plan of the site, as the service works it out.
func (s *site) apps() []App {
	w := s.world()
	return Plan(s.in, needs(s.in, w))
}

func (s *site) host(name string) string { return topo.HostKey(s.conn, name) }

// line says in one line what happens to an app.
func line(o AppOutcome) string {
	l := o.Name + " " + o.State
	if o.Returns != "" {
		l += " (" + o.Returns
		if o.After != "" {
			l += "→" + o.After
		}
		l += ")"
	}
	if len(o.NodesDown) > 0 {
		var ns []string
		for _, n := range o.NodesDown {
			t := n.Hostname
			if n.Reason != "" {
				t += ": " + n.Reason
			}
			if n.RestartHost != "" {
				t += " → " + n.RestartHost
			}
			ns = append(ns, t)
		}
		l += fmt.Sprintf(" [%d/%d %s]", len(o.NodesDown), o.Nodes, strings.Join(ns, " | "))
	}
	for _, sv := range o.Services {
		l += fmt.Sprintf(" {%s %s: %s}", sv.Name, sv.State, sv.Reason)
	}
	if o.Reason != "" {
		l += ": " + o.Reason
	}
	return l
}

func lines(out Outcome) string {
	var l []string
	for _, o := range out.Apps {
		if o.State != StateWorking {
			l = append(l, line(o))
		}
	}
	return strings.Join(l, "\n")
}

func working(out Outcome) string {
	var l []string
	for _, o := range out.Apps {
		if o.State == StateWorking {
			l = append(l, o.Name)
		}
	}
	return strings.Join(l, " ")
}

func guestNames(gs []GuestDown) string {
	var l []string
	for _, g := range gs {
		t := fmt.Sprintf("%s(%d)", g.Name, g.VMID)
		if g.Reason != "" {
			t += ": " + g.Reason
		}
		if g.RestartHost != "" {
			t += " → " + g.RestartHost
		}
		l = append(l, t)
	}
	return strings.Join(l, " | ")
}

func (s *site) predict(t *testing.T, scenario, target string) Outcome {
	t.Helper()
	out, err := Predict(s.apps(), s.world(), scenario, target)
	if err != nil {
		t.Fatalf("%s %s: %v", scenario, target, err)
	}
	if out.Down+out.Degraded+out.Working != len(out.Apps) || len(out.Apps) != len(s.in) {
		t.Fatalf("%s: %d down, %d degraded and %d working of %d apps, the plan has %d", scenario, out.Down, out.Degraded, out.Working, len(out.Apps), len(s.in))
	}
	if out.Scenario != scenario || (out.Target == nil) != (target == "") || (out.Target != nil && out.Target.Key != target) {
		t.Fatalf("%s %s: the outcome is for %s %+v", scenario, target, out.Scenario, out.Target)
	}
	for _, o := range out.Apps {
		if o.NodesDown == nil || o.Services == nil {
			t.Fatalf("%s: %s has a list that is null in JSON: %+v", scenario, o.Name, o)
		}
	}
	if out.Guests == nil || out.Lost == nil || out.Notes == nil {
		t.Fatalf("%s: a list that is null in JSON: %+v", scenario, out)
	}
	return out
}

// same compares what a scenario does with what the test expects.
func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got: %s\nwant: %s", what, strings.ReplaceAll(got, "\n", "\n      "), strings.ReplaceAll(want, "\n", "\n      "))
	}
}

// targets says in one line what can be chosen in a scenario.
func targets(sc ScenarioInfo) string {
	var ts []string
	for _, tg := range sc.Targets {
		name := tg.Name
		if tg.Host != "" {
			name += "@" + tg.Host
		}
		if tg.Group != "" {
			name = tg.Group + "/" + name
		}
		ts = append(ts, strings.TrimSpace(tg.Kind+" "+name))
	}
	return fmt.Sprintf("%s %v: %s", sc.Key, sc.NeedsTarget, strings.Join(ts, ", "))
}

func TestScenarioList(t *testing.T) {
	s := newSite()
	apps, w := s.apps(), s.world()
	list := ScenarioList(apps, w)
	want := []string{
		"node true: node clusterforge/cf-01, node clusterforge/cf-02, node clusterforge/cf-03, node fw1/fw1, node login/login-01, node pbs1/pbs1, " +
			"node shared-db/db-01, node shared-db/db-02, node shared-db/db-03, node nas1/nas1, node shop/shop-01, node shop/shop-02, node wiki/wiki-01, " +
			"node printer/printer, node staging/staging-01",
		"host true: host home/pve1, host home/pve2, host home/pve3, host home/pve4, host home/pve5",
		"storage true: storage home/ceph, storage home/local-lvm@pve1, storage home/local-lvm@pve2, storage home/local-lvm@pve3, " +
			"storage home/local-lvm@pve4, storage home/local-lvm@pve5",
		// First what has a database ClusterForge knows, then the other apps.
		// The firewall, the backup server and the storage server are not
		// among them.
		"database true: database shared-db, app clusterforge, app login, app shop, app wiki, app printer, app staging",
		"network true: network, firewall fw1, bridge home/vmbr0@pve1, bridge home/vmbr0@pve2, bridge home/vmbr0@pve3, bridge home/vmbr0@pve4, bridge home/vmbr0@pve5",
		"power false: ",
		"ransomware false: ",
		"site false: ",
		"self false: ",
	}
	if len(list) != len(want) {
		t.Fatalf("%d scenarios, want %d", len(list), len(want))
	}
	for i, sc := range list {
		same(t, "scenario "+sc.Key, targets(sc), want[i])
		if sc.Targets == nil {
			t.Errorf("%s: the targets are null in JSON", sc.Key)
		}
		// What is offered can be worked out.
		for _, tg := range sc.Targets {
			if _, err := Predict(apps, w, sc.Key, tg.Key); err != nil {
				t.Errorf("%s %s %s: %v", sc.Key, tg.Kind, tg.Name, err)
			}
		}
	}
}

// The keys of the apps are those of the what-if: a cluster or a node of the
// plan is chosen there under the same key.
func TestAppKeysAreWhatIfKeys(t *testing.T) {
	id := uuid.New()
	if Key(KindCluster, id) != topo.ClusterKey(id) || Key(KindNode, id) != topo.NodeKey(id) {
		t.Fatalf("app keys %s and %s, the what-if has %s and %s", Key(KindCluster, id), Key(KindNode, id), topo.ClusterKey(id), topo.NodeKey(id))
	}
}

// Without the infrastructure there is nothing to choose, except the whole
// network: that needs no what-if.
func TestScenarioListWithoutTheWorld(t *testing.T) {
	s := newSite()
	for _, sc := range ScenarioList(s.apps(), nil) {
		want := sc.Key + " " + fmt.Sprint(sc.NeedsTarget) + ": "
		if sc.Key == ScenarioNetwork {
			want += "network"
		}
		same(t, "scenario "+sc.Key, targets(sc), want)
	}
}

func TestPredictNode(t *testing.T) {
	s := newSite()
	// One of three nodes: the cluster works on with the other two.
	out := s.predict(t, ScenarioNode, s.key("db-01"))
	same(t, "db-01", lines(out), "shared-db degraded [1/3 db-01] {mariadb degraded: draait nog op db-02 en db-03}")
	same(t, "db-01 working", working(out), "clusterforge fw1 login pbs1 nas1 shop wiki printer staging")
	if out.Down != 0 || out.Degraded != 1 || out.Working != 9 || out.Self != StateWorking || len(out.Guests) != 0 || len(out.Lost) != 1 || len(out.Notes) != 0 {
		t.Errorf("db-01: %+v", out)
	}
	if tg := out.Target; tg.Kind != TargetNode || tg.Name != "db-01" || tg.Group != "shared-db" {
		t.Errorf("db-01: target %+v", tg)
	}
	// The outcome carries the targets of the plan.
	if o := out.Apps[0]; o.Name != "shared-db" || o.Tier != Critical || o.RTOMinutes != 60 || o.RPOHours != 26 || o.Kind != KindCluster || o.Key != s.app("shared-db") {
		t.Errorf("db-01: %+v", o)
	}

	// The only node of a cluster, and a node that is an app of its own.
	same(t, "wiki-01", lines(s.predict(t, ScenarioNode, s.key("wiki-01"))), "wiki down [1/1 wiki-01]")
	same(t, "printer", lines(s.predict(t, ScenarioNode, s.key("printer"))), "printer down [1/1 printer]")

	// A node of ClusterForge itself.
	out = s.predict(t, ScenarioNode, s.key("cf-01"))
	same(t, "cf-01", lines(out), "clusterforge degraded [1/3 cf-01]")
	if out.Self != StateDegraded {
		t.Errorf("cf-01: ClusterForge itself is %q", out.Self)
	}
}

func TestPredictHost(t *testing.T) {
	s := newSite()
	// pve1 carries one node of three clusters: all three work on. The
	// stopped container, the template and the sandbox on it do not count.
	out := s.predict(t, ScenarioHost, s.host("pve1"))
	same(t, "pve1", lines(out), "clusterforge degraded [1/3 cf-01: draait op pve1]\n"+
		"shared-db degraded [1/3 db-01: draait op pve1] {mariadb degraded: draait nog op db-02 en db-03}\n"+
		"shop degraded [1/2 shop-01: draait op pve1] {vip degraded: VIP 10.42.20.10 verhuist naar shop-02} {web degraded: draait nog op shop-02}")
	same(t, "pve1 working", working(out), "fw1 login pbs1 nas1 wiki printer staging")
	if out.Self != StateDegraded || len(out.Guests) != 0 || len(out.Notes) != 0 {
		t.Errorf("pve1: %+v", out)
	}
	if tg := out.Target; tg.Kind != TargetHost || tg.Name != "pve1" || tg.Group != "home" {
		t.Errorf("pve1: target %+v", tg)
	}

	// pve3 carries the only node of login, under HA on shared storage:
	// Proxmox starts it elsewhere, and the shop that waits for it comes back
	// with it. The node of ClusterForge under HA returns too; the database
	// node on local storage does not.
	out = s.predict(t, ScenarioHost, s.host("pve3"))
	same(t, "pve3", lines(out), "login down (ha→working) [1/1 login-01: draait op pve3 → pve1]\n"+
		"shop down (ha→working) {web down: hangt hard af van sso in login · handmatig}\n"+
		"clusterforge degraded (ha→working) [1/3 cf-03: draait op pve3 → pve2]\n"+
		"shared-db degraded [1/3 db-03: draait op pve3] {mariadb degraded: draait nog op db-01 en db-02}")
	same(t, "pve3 notes", strings.Join(out.Notes, "|"), "HA-groepen en voorkeurshosts zijn niet bekend: HA kan een VM ook op een andere host starten dan hier staat.")

	// pve4 carries the firewall, the only node of the wiki and a VM nobody
	// put in the plan.
	out = s.predict(t, ScenarioHost, s.host("pve4"))
	same(t, "pve4", lines(out), "fw1 down [1/1 fw1: draait op pve4]\nwiki down [1/1 wiki-01: draait op pve4]")
	same(t, "pve4 guests", guestNames(out.Guests), "windows(140): draait op pve4")
	if g := out.Guests[0]; g.Connection != "home" || g.Host != "pve4" || g.Type != "qemu" || !g.Running {
		t.Errorf("pve4: guest %+v", g)
	}
	if out.Self != StateWorking {
		t.Errorf("pve4: ClusterForge itself is %q", out.Self)
	}
}

// HA only helps a VM whose disks are on shared storage: the plan says why a
// VM under HA stays down, and what waits for it waits on.
func TestPredictHAThatCannotRestart(t *testing.T) {
	s := newSite()
	s.move("login-01", "pve3", "local-lvm")
	out := s.predict(t, ScenarioHost, s.host("pve3"))
	same(t, "pve3", lines(out), "login down [1/1 login-01: draait op pve3; HA kan hem niet herstarten: scsi0 staat niet op gedeelde storage]\n"+
		"shop down (follows→working) {web down: hangt hard af van sso in login · handmatig}\n"+
		"clusterforge degraded (ha→working) [1/3 cf-03: draait op pve3 → pve1]\n"+
		"shared-db degraded [1/3 db-03: draait op pve3] {mariadb degraded: draait nog op db-01 en db-02}")
}

// A cluster can stop while some of its nodes still run: the reason says what
// the list of nodes does not.
func TestPredictClusterThatStopsWithNodesLeft(t *testing.T) {
	// Only shop-01 has the VIP in keepalived: nobody takes it over.
	vip := newSite()
	vip.candidates = []string{"shop-01"}
	out := vip.predict(t, ScenarioHost, vip.host("pve1"))
	same(t, "vip", lines(out), "shop down [1/2 shop-01: draait op pve1]: VIP 10.42.20.10 heeft geen eigenaar\n"+
		"clusterforge degraded [1/3 cf-01: draait op pve1]\n"+
		"shared-db degraded [1/3 db-01: draait op pve1] {mariadb degraded: draait nog op db-02 en db-03}")

	// A database of three keeps its majority without one node.
	db := newSite()
	db.databases = []risk.Database{{ClusterID: db.id("shared-db"), Title: "MariaDB shared-db", Unit: "mariadb",
		Nodes: []uuid.UUID{db.id("db-01"), db.id("db-02"), db.id("db-03")}}}
	out = db.predict(t, ScenarioHost, db.host("pve1"))
	same(t, "one of three", line(out.Apps[1]), "shared-db degraded [1/3 db-01: draait op pve1] {mariadb degraded: draait nog op db-02 en db-03}: "+
		"MariaDB shared-db: db-01 valt uit; nog 2 van de 3 leden, genoeg voor een meerderheid")

	// With two of its nodes on one host it does not: the database stops on
	// the node that is left, and everything that needs it stops too. The
	// shop waits for it and has lost a node of its own: once the database
	// is back it works with less.
	db.move("db-02", "pve1", "local-lvm")
	out = db.predict(t, ScenarioHost, db.host("pve1"))
	same(t, "two of three", lines(out), "shared-db down [2/3 db-01: draait op pve1 | db-02: draait op pve1]: "+
		"MariaDB shared-db: zonder db-01 en db-02 is er geen meerderheid (1 van de 3 leden), dus MariaDB stopt\n"+
		"shop down (follows→degraded) [1/2 shop-01: draait op pve1] {web down: hangt hard af van mariadb in shared-db · handmatig} {vip degraded: VIP 10.42.20.10 verhuist naar shop-02}\n"+
		"clusterforge degraded [1/3 cf-01: draait op pve1]\n"+
		"wiki degraded (follows→working) {wiki degraded: hangt zacht af van mariadb in shared-db · handmatig}")
}

// A node in maintenance does not count: it saves nothing, and losing it
// changes nothing.
func TestPredictNodeThatDoesNotCount(t *testing.T) {
	s := newSite()
	s.guest(132, "wiki-02", "wiki", "pve5", "local-lvm", "")
	s.node("wiki-02").Active = false
	out := s.predict(t, ScenarioHost, s.host("pve4"))
	same(t, "pve4", lines(out), "fw1 down [1/1 fw1: draait op pve4]\n"+
		"wiki down [1/2 wiki-01: draait op pve4]: wat overblijft, doet nu niet mee: in onderhoud of nog niet in gebruik")

	out = s.predict(t, ScenarioNode, s.key("wiki-02"))
	same(t, "wiki-02", lines(out), "")
	for _, o := range out.Apps {
		if o.Name == "wiki" && (o.State != StateWorking || len(o.NodesDown) != 1 || o.NodesDown[0].Hostname != "wiki-02" || o.Returns != "") {
			t.Errorf("wiki-02: %+v", o)
		}
	}
}

func TestPredictStorage(t *testing.T) {
	s := newSite()
	// The shared storage carries the two VMs under HA; HA has nowhere to
	// start them without their disks.
	out := s.predict(t, ScenarioStorage, topo.StorageKey(s.conn, "ceph", "", true))
	same(t, "ceph", lines(out), "login down [1/1 login-01: schijf scsi0 staat op ceph]\n"+
		"shop down (follows→working) {web down: hangt hard af van sso in login · handmatig}\n"+
		"clusterforge degraded [1/3 cf-03: schijf scsi0 staat op ceph]")
	if tg := out.Target; tg.Kind != TargetStorage || tg.Name != "ceph" || tg.Host != "" || tg.Group != "home" {
		t.Errorf("ceph: target %+v", tg)
	}
	if len(out.Lost) != 1 || len(out.Notes) != 0 {
		t.Errorf("ceph: %+v", out)
	}

	out = s.predict(t, ScenarioStorage, topo.StorageKey(s.conn, "local-lvm", "pve2", false))
	same(t, "local-lvm on pve2", lines(out), "clusterforge degraded [1/3 cf-02: schijf scsi0 staat op local-lvm]\n"+
		"shared-db degraded [1/3 db-02: schijf scsi0 staat op local-lvm] {mariadb degraded: draait nog op db-01 en db-03}\n"+
		"shop degraded [1/2 shop-02: schijf scsi0 staat op local-lvm] {vip degraded: minder reserve: keepalived draait nog op shop-01} {web degraded: draait nog op shop-01}")
	if tg := out.Target; tg.Name != "local-lvm" || tg.Host != "pve2" {
		t.Errorf("local-lvm: target %+v", tg)
	}
}

// Damaged data is not a node that fails: every node runs on with the same
// damage, so no node is listed and nothing comes back by itself.
func TestPredictDatabase(t *testing.T) {
	s := newSite()
	out := s.predict(t, ScenarioDatabase, s.app("shared-db"))
	same(t, "shared-db", lines(out), "shared-db down: de data is kapot: replicatie kopieert de fout naar elke node, dus een andere node of HA helpt niet\n"+
		"shop down (follows→working) {web down: hangt hard af van mariadb in shared-db · handmatig}\n"+
		"wiki degraded (follows→working) {wiki degraded: hangt zacht af van mariadb in shared-db · handmatig}")
	if o := out.Apps[0]; o.Nodes != 3 || len(o.NodesDown) != 0 || len(o.Services) != 0 || o.Returns != "" || o.RTOMinutes != 60 {
		t.Errorf("shared-db: %+v", o)
	}
	if tg := out.Target; tg.Kind != TargetDatabase || tg.Name != "shared-db" {
		t.Errorf("shared-db: target %+v", tg)
	}
	same(t, "shared-db lost", strings.Join(out.Lost, "|"), "De data van de app sinds haar laatste bruikbare back-up.")

	// An app without a database ClusterForge knows has data all the same.
	out = s.predict(t, ScenarioDatabase, s.app("wiki"))
	same(t, "wiki", lines(out), "wiki down: de data is kapot: replicatie kopieert de fout naar elke node, dus een andere node of HA helpt niet")
	if out.Target.Kind != TargetApp {
		t.Errorf("wiki: target %+v", out.Target)
	}

	// What is broken itself comes before what only waits for it, whatever
	// the names: recovery starts there.
	s.dep("login/sso", "shared-db/mariadb", deps.Hard)
	out = s.predict(t, ScenarioDatabase, s.app("shared-db"))
	same(t, "the cause first", lines(out), "shared-db down: de data is kapot: replicatie kopieert de fout naar elke node, dus een andere node of HA helpt niet\n"+
		"login down (follows→working) {sso down: hangt hard af van mariadb in shared-db · handmatig}\n"+
		"shop down (follows→working) {web down: hangt hard af van mariadb in shared-db · handmatig}\n"+
		"wiki degraded (follows→working) {wiki degraded: hangt zacht af van mariadb in shared-db · handmatig}")
}

func TestPredictNetwork(t *testing.T) {
	s := newSite()
	// The whole network: nothing is broken, nobody reaches anything.
	out := s.predict(t, ScenarioNetwork, NetworkAll)
	if out.Down != 10 || out.Self != StateDown || len(out.Guests) != 0 || len(out.Lost) != 2 || len(out.Notes) != 1 || out.Target.Kind != TargetNetwork {
		t.Errorf("the whole network: %+v", out)
	}
	for _, o := range out.Apps {
		if o.State != StateDown || o.Returns != ReturnsFollows || o.After != StateWorking || o.Reason != reasonNoNetwork || len(o.NodesDown) != 0 {
			t.Errorf("the whole network: %+v", o)
		}
	}

	// The firewall: everything else runs on behind it.
	out = s.predict(t, ScenarioNetwork, s.app("fw1"))
	same(t, "fw1", line(out.Apps[0]), "fw1 down [1/1 fw1]: de firewall is weg")
	if out.Down != 1 || out.Degraded != 9 || out.Self != StateDegraded || len(out.Lost) != 2 || len(out.Notes) != 0 || out.Target.Kind != TargetFirewall {
		t.Errorf("fw1: %+v", out)
	}
	for _, o := range out.Apps[1:] {
		if o.State != StateDegraded || o.Returns != ReturnsFollows || o.After != StateWorking || o.Reason != reasonNoFirewall {
			t.Errorf("fw1: %+v", o)
		}
	}

	// A bridge on one host is what the what-if knows: the guests on it.
	out = s.predict(t, ScenarioNetwork, topo.BridgeKey(s.conn, "pve4", "vmbr0"))
	same(t, "vmbr0 on pve4", lines(out), "fw1 down [1/1 fw1: net0 hangt aan vmbr0]\nwiki down [1/1 wiki-01: net0 hangt aan vmbr0]")
	if tg := out.Target; tg.Kind != TargetBridge || tg.Name != "vmbr0" || tg.Host != "pve4" || len(out.Lost) != 0 {
		t.Errorf("vmbr0: %+v", out)
	}

	// With a second firewall the first one is not all there is.
	s.guest(164, "fw2", "", "pve5", "local-lvm", "")
	s.loose("fw2", SystemFirewall)
	out = s.predict(t, ScenarioNetwork, s.app("fw1"))
	same(t, "two firewalls", working(out), "fw2")
	same(t, "two firewalls notes", strings.Join(out.Notes, "|"), "Er is nog een firewall (fw2): neemt die het over, dan blijft het netwerk werken.")
}

// The power, ransomware and the site take everything: every app with all
// its nodes, and what runs outside the plan.
func TestPredictEverything(t *testing.T) {
	s := newSite()
	for scenario, want := range map[string]struct {
		reason string
		lost   int
		notes  []string
	}{
		ScenarioPower:      {reasonPower, 1, []string{noteOneSite}},
		ScenarioRansomware: {reasonRansomware, 3, []string{noteOneSite, noteWorstCase}},
		ScenarioSite:       {reasonSite, 3, []string{noteOneSite}},
	} {
		out := s.predict(t, scenario, "")
		if out.Down != 10 || out.Self != StateDown || len(out.Lost) != want.lost || !slices.Equal(out.Notes, want.notes) {
			t.Errorf("%s: %+v", scenario, out)
		}
		for _, o := range out.Apps {
			if o.State != StateDown || o.Returns != "" || o.Reason != want.reason || len(o.NodesDown) != o.Nodes || o.Nodes == 0 {
				t.Errorf("%s: %+v", scenario, o)
			}
		}
		// Most important first: what the plan recovers first.
		if out.Apps[0].Tier != Critical || out.Apps[9].Tier != Deferrable {
			t.Errorf("%s: order %s … %s", scenario, out.Apps[0].Name, out.Apps[9].Name)
		}
		// The running VM outside the plan goes down too; the stopped
		// container was not running anyway.
		same(t, scenario+" guests", guestNames(out.Guests), "windows(140)")

		// These need no what-if, so they work without the infrastructure.
		blind, err := Predict(s.apps(), nil, scenario, "")
		if err != nil || blind.Down != 10 || len(blind.Guests) != 0 {
			t.Errorf("%s without the world: %+v, %v", scenario, blind, err)
		}
	}
}

func TestPredictSelf(t *testing.T) {
	s := newSite()
	out := s.predict(t, ScenarioSelf, "")
	same(t, "self", lines(out), "clusterforge down [3/3 cf-01 | cf-02 | cf-03]: ClusterForge zelf is weg: de server en zijn database")
	same(t, "self working", working(out), "fw1 login pbs1 shared-db nas1 shop wiki printer staging")
	if out.Self != StateDown || len(out.Lost) != 3 || len(out.Notes) != 0 || out.Target != nil {
		t.Errorf("self: %+v", out)
	}

	// The guest of ClusterForge is known, but it is no node: no app stands
	// for it. A host that takes the guest still takes ClusterForge.
	s = newSite()
	s.self = 140
	for i := range s.in {
		s.in[i].System = strings.Replace(s.in[i].System, SystemSelf, "", 1)
	}
	out = s.predict(t, ScenarioSelf, "")
	if out.Working != 10 || out.Self != StateDown || !slices.Equal(out.Notes, []string{noteSelfNoNode}) {
		t.Errorf("self without a node: %+v", out)
	}
	if out = s.predict(t, ScenarioHost, s.host("pve4")); out.Self != StateDown {
		t.Errorf("pve4 with ClusterForge on it: ClusterForge itself is %q", out.Self)
	}
	if out = s.predict(t, ScenarioHost, s.host("pve1")); out.Self != StateWorking {
		t.Errorf("pve1 without ClusterForge on it: ClusterForge itself is %q", out.Self)
	}

	// Nobody knows where ClusterForge runs.
	s.self = 0
	out = s.predict(t, ScenarioSelf, "")
	if out.Working != 10 || out.Self != StateDown || !slices.Equal(out.Notes, []string{noteNoSelf}) {
		t.Errorf("self unknown: %+v", out)
	}
	if out = s.predict(t, ScenarioHost, s.host("pve1")); out.Self != "" {
		t.Errorf("pve1, ClusterForge unknown: ClusterForge itself is %q", out.Self)
	}
}

func TestPredictRefuses(t *testing.T) {
	s := newSite()
	apps, w := s.apps(), s.world()
	var field *FieldError
	for name, c := range map[string]struct {
		w                *risk.WhatIfWorld
		scenario, target string
		want             error
	}{
		"unknown scenario":               {w, "flood", "", ErrNoScenario},
		"empty scenario":                 {w, "", "", ErrNoScenario},
		"unknown node":                   {w, ScenarioNode, topo.NodeKey(uuid.New()), ErrNoTarget},
		"a host where a node is asked":   {w, ScenarioNode, s.host("pve1"), ErrNoTarget},
		"a node where a host is asked":   {w, ScenarioHost, s.key("db-01"), ErrNoTarget},
		"the firewall has no database":   {w, ScenarioDatabase, s.app("fw1"), ErrNoTarget},
		"a cluster is no firewall":       {w, ScenarioNetwork, s.app("shop"), ErrNoTarget},
		"no infrastructure, a host":      {nil, ScenarioHost, s.host("pve1"), ErrNoWorld},
		"no infrastructure, itself":      {nil, ScenarioSelf, "", ErrNoWorld},
		"no dependencies, a host":        {&risk.WhatIfWorld{Topo: w.Topo}, ScenarioHost, s.host("pve1"), ErrNoWorld},
		"no dependencies, itself":        {&risk.WhatIfWorld{Topo: w.Topo}, ScenarioSelf, "", ErrNoWorld},
		"no infrastructure, the network": {nil, ScenarioNetwork, NetworkAll, nil},
	} {
		_, err := Predict(apps, c.w, c.scenario, c.target)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	for _, scenario := range []string{ScenarioNode, ScenarioHost, ScenarioStorage, ScenarioDatabase, ScenarioNetwork} {
		if _, err := Predict(apps, w, scenario, ""); !errors.As(err, &field) {
			t.Errorf("%s without a target: %v", scenario, err)
		}
	}
	// A target is ignored where none is asked.
	if out, err := Predict(apps, w, ScenarioPower, s.host("pve1")); err != nil || out.Target != nil || out.Down != 10 {
		t.Errorf("power with a target: %+v, %v", out, err)
	}
}

// texts collects every sentence an outcome shows.
func texts(out Outcome, into map[string]bool) {
	add := func(s string) {
		if s != "" {
			into[s] = true
		}
	}
	for _, o := range out.Apps {
		add(o.Reason)
		for _, n := range o.NodesDown {
			add(n.Reason)
		}
		for _, sv := range o.Services {
			add(sv.Reason)
		}
	}
	for _, g := range out.Guests {
		add(g.Reason)
	}
	for _, l := range out.Lost {
		add(l)
	}
	for _, n := range out.Notes {
		add(n)
	}
	if out.Recovery != nil {
		for _, st := range out.Recovery.Steps {
			add(st.Title)
			add(st.Detail)
		}
		for _, n := range out.Recovery.Notes {
			add(n)
		}
	}
}

// dutch are words only Dutch has: an English sentence that still holds one
// was translated in pieces.
var dutch = strings.Fields("de het een niet op van en als zijn naar dus nog geen wat dan ook maar draait valt staat hangt zonder elke deze dit weg er")

func hasDutch(s string) string {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if slices.Contains(dutch, w) {
			return w
		}
	}
	return ""
}

// Every sentence of a scenario reads in English as a whole: those of the
// plan, and those it takes over from the what-if.
func TestScenarioTextsInEnglish(t *testing.T) {
	seen := map[string]bool{}
	facts := Facts{}
	all := func(s *site) {
		apps, w := s.apps(), s.world()
		for _, sc := range ScenarioList(apps, w) {
			if !sc.NeedsTarget {
				texts(s.recover(t, sc.Key, "", facts), seen)
			}
			for _, tg := range sc.Targets {
				texts(s.recover(t, sc.Key, tg.Key, facts), seen)
			}
		}
	}
	s := newSite()
	all(s)
	// With backups and timed restores, with a guest on shared storage that
	// HA does not manage and one that does not start at boot, and with
	// backups that could not be read.
	s.withBackupServer()
	facts = s.facts()
	s.guestOf("cf-03").HAState = ""
	s.guestOf("wiki-01").Config.OnBoot = false
	all(s)
	s.guestOf("cf-03").HAState = "started"
	// The last read of the backups failed, with a list from before it.
	for id, nf := range facts.Nodes {
		nf.Stale = true
		facts.Nodes[id] = nf
	}
	all(s)
	// A copy elsewhere that no server here can delete: of two nodes only,
	// so the plan has both to say.
	facts = s.facts()
	for _, n := range []string{"fw1", "wiki-01"} {
		s.backup(&facts, n, "elders", "pve1", 24)
	}
	mark(&facts, "elders", true, true)
	all(s)
	facts = Facts{Unread: true}
	all(s)
	s.move("login-01", "pve3", "local-lvm")
	s.candidates = []string{"shop-01"}
	s.databases = []risk.Database{{ClusterID: s.id("shared-db"), Title: "MariaDB shared-db", Unit: "mariadb",
		Nodes: []uuid.UUID{s.id("db-01"), s.id("db-02"), s.id("db-03")}}}
	all(s)
	s.move("db-02", "pve1", "local-lvm")
	s.guest(132, "wiki-02", "wiki", "pve5", "local-lvm", "")
	s.node("wiki-02").Active = false
	s.guest(164, "fw2", "", "pve5", "local-lvm", "")
	s.loose("fw2", SystemFirewall)
	all(s)
	for i := range s.in {
		s.in[i].System = strings.Replace(s.in[i].System, SystemSelf, "", 1)
	}
	s.self = 140
	all(s)
	s.self = 0
	all(s)
	for _, text := range []string{ErrNoScenario.Error(), ErrNoTarget.Error(), ErrNoWorld.Error(), fieldNoTarget, noteNoWorldList, noteNoWorldOutcome} {
		seen[text] = true
	}
	if len(seen) < 60 {
		t.Fatalf("only %d sentences: the scenarios were not all worked out", len(seen))
	}
	for _, must := range []string{noteNoSelf, noteSelfNoNode, noteSplit, noteWorstCase, reasonRestIdle, reasonFirewall, reasonNoFirewall, reasonNoNetwork,
		stepLookHost, stepLookStorage, stepHA, stepHAHow, stepWholeHow, stepMoveHow, stepRebuildHow, stepFollow, stepFollowHow, stepStopHow, stepDataHow,
		stepNetwork, stepNetworkHow, stepApps, stepAppsNetwork, stepAppsPower, stepFirewallHow, stepBridgeHow, stepPower, stepPowerHow, stepBoot,
		stepBootHow, stepByHand, stepByHandOK, stepIsolate, stepIsolateHow, stepWhen, stepWhenHow, stepReinstall, stepReinstallHow, stepSecrets,
		stepSecretsHow, stepHardware, stepHardwareHow, stepInstall, stepOffsite, fmt.Sprintf(stepOffsiteHow, "elders"), stepSelfHow, stepSelfInstall, stepSelfKey,
		noteOneByOne, noteRoom, noteAfterHost, noteAfterStorage, noteNoOffsite, noteNoImmutable, noteInfection, noteOffsiteSlow, noteUnread, noteStale,
		noteOutside, noteBackupServer, noteUntimedOne} {
		if !seen[must] {
			t.Errorf("no scenario said %q", must)
		}
	}
	for nl := range seen {
		en := locale.Translate("en", nl)
		if w := hasDutch(en); en == nl || w != "" {
			t.Errorf("%q\n reads in English as %q (%q)", nl, en, w)
		}
	}

	// Some sentences word for word, with those of the what-if that this
	// site does not come to.
	for nl, want := range map[string]string{
		reasonDatabase:                            "the data is damaged: replication copies the error to every node, so another node or HA does not help",
		fmt.Sprintf(stepRestore, "shared-db"):     "Restore shared-db from the backup",
		fmt.Sprintf(stepData, "shared-db"):        "Restore the data of shared-db",
		fmt.Sprintf(stepClean, "shared-db"):       "Restore shared-db from a backup from before the infection",
		fmt.Sprintf(stepFromOffsite, "shared-db"): "Restore shared-db from the off-site copy",
		fmt.Sprintf(stepWhole, "shared-db"):       "Make shared-db whole again",
		fmt.Sprintf(stepMove, "login"):            "Start login on a host that works",
		fmt.Sprintf(stepRebuild, "printer"):       "Build printer again",
		fmt.Sprintf(stepStop, "shared-db"):        "Stop shared-db",
		fmt.Sprintf(stepLook, "pve1"):             "See whether pve1 can be brought back quickly",
		fmt.Sprintf(stepRepair, "solo"):           "Repair or replace solo",
		fmt.Sprintf(stepOtherHost, "pve1"):        "On another host: pve1 is broken.",
		fmt.Sprintf(stepOtherStore, "ceph"):       "On other storage: ceph is broken.",
		fmt.Sprintf(stepBridge, "vmbr0", "pve4"):  "Repair bridge vmbr0 on pve4",
		fmt.Sprintf(noteUntimedMany, 12):          "The recovery time of 12 nodes was never measured: a backup check measures it, and for a container a restore test in Proxmox.",
		stepRepairAlone:                           "There is no other host in this Proxmox cluster to start the guests on: the host has to come back first.",
		reasonNoFirewall:                          "keeps running, but cannot be reached from outside or from other networks while the firewall is gone",
		fmt.Sprintf(noteOtherFW, "fw2"):           "There is another firewall (fw2): if it takes over, the network keeps working.",
		"draait op pve3; HA kan hem niet herstarten: scsi0 staat niet op gedeelde storage":                                                                     "runs on pve3; HA cannot restart it: scsi0 is not on shared storage",
		"draait op pve3; HA kan hem niet herstarten: scsi0 en scsi1 staan niet op gedeelde storage":                                                            "runs on pve3; HA cannot restart it: scsi0 and scsi1 are not on shared storage",
		"draait op pve3; HA kan hem niet herstarten: geen andere host heeft genoeg vrij geheugen":                                                              "runs on pve3; HA cannot restart it: no other host has enough free memory",
		"draait op pve3; HA herstart hem misschien, maar zijn configuratie is nog niet gelezen":                                                                "runs on pve3; HA may restart it, but its configuration has not been read yet",
		"schijf scsi0 staat op ceph; schijf scsi1 staat op ceph":                                                                                               "disk scsi0 is on ceph; disk scsi1 is on ceph",
		"hangt hard af van sso in login · handmatig":                                                                                                           "depends hard on sso in login · manual",
		"hangt zacht af van redis · ontdekt":                                                                                                                   "depends softly on redis · discovered",
		"hangt hard af van mariadb in shared-db · template":                                                                                                    "depends hard on mariadb in shared-db · template",
		"draait nog op db-02 en db-03":                                                                                                                         "still runs on db-02 and db-03",
		"draait nog op db-01, db-02 en db-03":                                                                                                                  "still runs on db-01, db-02 and db-03",
		"minder reserve: keepalived draait nog op shop-02 en shop-03":                                                                                          "less reserve: keepalived still runs on shop-02 and shop-03",
		"VIP 10.42.20.10 verhuist naar shop-02 of shop-03":                                                                                                     "VIP 10.42.20.10 moves to shop-02 or shop-03",
		"db-01 en db-02 zijn alle actieve nodes van shared-db":                                                                                                 "db-01 and db-02 are all active nodes of shared-db",
		"MariaDB shared-db: db-01 valt uit; nog 2 van de 3 leden, genoeg voor een meerderheid":                                                                 "MariaDB shared-db: db-01 fails; 2 of the 3 members left, enough for a majority",
		"MariaDB shared-db: zonder db-01 en db-02 is er geen meerderheid (1 van de 3 leden), dus MariaDB stopt":                                                "MariaDB shared-db: without db-01 and db-02 there is no majority (1 of the 3 members), so MariaDB stops",
		"zonder db-01 is er geen meerderheid (1 van de 2 leden)":                                                                                               "without db-01 there is no majority (1 of the 2 members)",
		"PostgreSQL pg: zonder pg-01 en pg-02 heeft etcd geen meerderheid (1 van de 3 leden), dus PostgreSQL stopt met schrijven":                              "PostgreSQL pg: without pg-01 and pg-02 etcd has no majority (1 of the 3 members), so PostgreSQL stops writing",
		"zonder pg-01 heeft etcd geen meerderheid (1 van de 2 leden)":                                                                                          "without pg-01 etcd has no majority (1 of the 2 members)",
		"Van windows (140) is de configuratie nog niet gelezen: waar de schijven en netwerkkaarten zitten en of HA hem herstart, is onbekend.":                 "The configuration of windows (140) has not been read yet: where the disks and network cards are and whether HA restarts it is unknown.",
		"Van windows (140) en scratch (120) is de configuratie nog niet gelezen: waar de schijven en netwerkkaarten zitten en of HA ze herstart, is onbekend.": "The configuration of windows (140) and scratch (120) has not been read yet: where the disks and network cards are and whether HA restarts them is unknown.",
	} {
		same(t, nl, locale.Translate("en", nl), want)
	}
}
