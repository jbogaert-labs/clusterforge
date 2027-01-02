package drp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// fixture is a small site: a shop that needs a shared database, ClusterForge
// itself, a wiki nobody depends on, a test cluster, and the loose machines
// around them.
type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	s    *Service
	user uuid.UUID
	// cluster and node are the ids by name.
	cluster, node map[string]uuid.UUID
	world         risk.WhatIfWorld
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) addCluster(name, env, template string) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	var tpl *string
	if template != "" {
		tpl = &template
	}
	err := f.pool.QueryRow(context.Background(), `INSERT INTO clusters (slug, name, type, environment, template_name)
		VALUES ($1, $1, 'generic', $2::environment, $3) RETURNING id`, name, env, tpl).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.cluster[name] = id
	return id
}

// addNode adds a node; cluster is empty for a node without one, and facts
// is what the agent found on it.
func (f *fixture) addNode(host, cluster, lifecycle, facts string) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	var c *uuid.UUID
	if cluster != "" {
		cid := f.cluster[cluster]
		c = &cid
	}
	err := f.pool.QueryRow(context.Background(), `INSERT INTO nodes (hostname, cluster_id, lifecycle) VALUES ($1, $2, $3::node_lifecycle) RETURNING id`,
		host, c, lifecycle).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	if facts != "" {
		f.exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'h', $2::jsonb, now())`, id, facts)
	}
	f.node[host] = id
	return id
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := &fixture{t: t, pool: pool, cluster: map[string]uuid.UUID{}, node: map[string]uuid.UUID{}}
	f.s = NewService(pool, events.NewWriter(store.New(pool), log), log)
	f.s.World = func(context.Context) (risk.WhatIfWorld, error) { return f.world, nil }
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (username, password_hash, role) VALUES ('morgan', 'x', 'admin') RETURNING id`).Scan(&f.user); err != nil {
		t.Fatal(err)
	}

	f.addCluster("shop", "prod", "")
	f.addCluster("shared-db", "prod", "")
	f.addCluster("clusterforge", "prod", "clusterforge")
	f.addCluster("wiki", "prod", "")
	f.addCluster("staging", "test", "")
	f.addNode("shop-01", "shop", "active", "")
	f.addNode("db-01", "shared-db", "active", "")
	f.addNode("db-02", "shared-db", "active", "")
	f.addNode("cf-01", "clusterforge", "active", "")
	f.addNode("fw1", "", "active", `{"opnsense": {"version": "25.1"}}`)
	f.addNode("pbs1", "", "active", `{"pbs": {"version": "3.4"}}`)
	f.addNode("nas1", "", "active", `{"truenas": {"version": "25.04"}}`)
	f.addNode("pve1", "", "active", `{"proxmox": {"node": "pve1"}}`)
	f.addNode("printer", "", "active", `{"os": {"name": "Debian"}}`)
	f.addNode("old", "", "decommissioned", "")

	// db-01 is a guest on the host pve1; the plan shows where a node runs.
	conn := uuid.New()
	f.exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'pve', 'https://pve.example.com:8006', 't', 'x', 'k')`, conn)
	f.exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at)
		VALUES ($1, 'lxc/101', 'lxc', 'pve1', 101, 'db-01', 'running', '{}', now())`, conn)
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 101 WHERE id = $2`, conn, f.node["db-01"])

	// The shop does not work without the database; the wiki only might, and
	// staging can do without.
	svc := func(cluster, name, state string) deps.Svc {
		c := f.cluster[cluster]
		return deps.Svc{ID: uuid.New(), ClusterID: &c, Name: name, Kind: "app", State: state}
	}
	web, db := svc("shop", "web", deps.StateConfirmed), svc("shared-db", "mariadb", deps.StateConfirmed)
	wiki, stage := svc("wiki", "wiki", deps.StateConfirmed), svc("staging", "app", deps.StateConfirmed)
	guess := svc("wiki", "search", "suggested")
	f.world = risk.WhatIfWorld{Graph: deps.Build(deps.World{
		Services: []deps.Svc{web, db, wiki, stage, guess},
		Deps: []deps.Dep{
			{ID: uuid.New(), From: web.ID, To: db.ID, Strength: deps.Hard, State: deps.StateConfirmed},
			{ID: uuid.New(), From: wiki.ID, To: db.ID, Strength: deps.Hard, State: "suggested"},
			{ID: uuid.New(), From: guess.ID, To: db.ID, Strength: deps.Hard, State: deps.StateConfirmed},
			{ID: uuid.New(), From: stage.ID, To: db.ID, Strength: deps.Soft, State: deps.StateConfirmed},
		},
	})}
	return f
}

func (f *fixture) apps() AppsView {
	f.t.Helper()
	v, err := f.s.Apps(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) app(name string) App {
	f.t.Helper()
	for _, a := range f.apps().Apps {
		if a.Name == name {
			return a
		}
	}
	f.t.Fatalf("no app %s", name)
	return App{}
}

// event is a line of the event log.
type event struct {
	Action, SubjectType, SubjectID, ActorID string
	ClusterID                               *uuid.UUID
	Payload                                 map[string]any
}

func (f *fixture) events() []event {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT action, subject_type, subject_id, actor_id, cluster_id, payload FROM events WHERE action LIKE 'drp.%' ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []event
	for rows.Next() {
		var e event
		var raw []byte
		if err := rows.Scan(&e.Action, &e.SubjectType, &e.SubjectID, &e.ActorID, &e.ClusterID, &raw); err != nil {
			f.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &e.Payload); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// targets reads the targets of a cluster as the DR rehearsal sees them.
func (f *fixture) targets(cluster string) (rto, rpo *int) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), `SELECT rto_target_minutes, rpo_target_hours FROM clusters WHERE id = $1`, f.cluster[cluster]).Scan(&rto, &rpo); err != nil {
		f.t.Fatal(err)
	}
	return rto, rpo
}

func (f *fixture) rows() int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM drp_apps) + (SELECT count(*) FROM drp_storages) + (SELECT count(*) FROM drp_assumptions)
		+ (SELECT count(*) FROM drp_offsite_excluded)`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func appNames(apps []App) string {
	var out []string
	for _, a := range apps {
		out = append(out, a.Name)
	}
	return strings.Join(out, " ")
}

func TestApps(t *testing.T) {
	f := newFixture(t)
	v := f.apps()

	// Critical first, by name; a Proxmox host, a node in a cluster and a
	// node that is gone are no apps.
	if got, want := appNames(v.Apps), "clusterforge fw1 pbs1 shared-db nas1 shop wiki printer staging"; got != want {
		t.Fatalf("apps:\n got %s\nwant %s", got, want)
	}
	if v.Open != len(v.Apps) || len(v.Notes) != 0 || len(v.Tiers) != 3 || v.MaxRTOMinutes != 10080 || v.MaxRPOHours != 8760 {
		t.Fatalf("view: %+v", v)
	}
	for name, want := range map[string]struct {
		kind, system, tier string
		rto, rpo           int
	}{
		"clusterforge": {KindCluster, SystemSelf, Critical, 60, 26},
		"fw1":          {KindNode, SystemFirewall, Critical, 60, 26},
		"pbs1":         {KindNode, SystemBackup, Critical, 60, 26},
		"shared-db":    {KindCluster, "", Critical, 60, 26},
		"nas1":         {KindNode, SystemStorage, Important, 240, 26},
		"shop":         {KindCluster, "", Important, 240, 26},
		"wiki":         {KindCluster, "", Important, 240, 26},
		"printer":      {KindNode, "", Deferrable, 4320, 192},
		"staging":      {KindCluster, "", Deferrable, 4320, 192},
	} {
		a := f.app(name)
		if a.Kind != want.kind || a.System != want.system || a.Tier != want.tier || a.RTOMinutes != want.rto || a.RPOHours != want.rpo {
			t.Errorf("%s: %+v, want %+v", name, a, want)
		}
		if a.Chosen != (Chosen{}) || a.Proposal.Tier != want.tier || a.Proposal.Reason == "" {
			t.Errorf("%s is a proposal: %+v", name, a)
		}
	}

	// Only the confirmed hard dependency counts: the shop needs the
	// database, the wiki and staging do not.
	db := f.app("shared-db")
	if len(db.NeededBy) != 1 || db.NeededBy[0].Name != "shop" || db.Proposal.Reason != "de prod-app shop werkt niet zonder" {
		t.Fatalf("shared-db: %+v", db)
	}
	if shop := f.app("shop"); len(shop.Needs) != 1 || shop.Needs[0].Key != db.Key || shop.Environment != "prod" {
		t.Fatalf("shop: %+v", shop)
	}
	if len(db.Nodes) != 2 || db.Nodes[0].Hostname != "db-01" || db.Nodes[0].Host != "pve1" || db.Nodes[1].Host != "" {
		t.Fatalf("nodes of shared-db: %+v", db.Nodes)
	}
	if fw := f.app("fw1"); len(fw.Nodes) != 1 || fw.Nodes[0].ID != f.node["fw1"] || fw.Environment != "" {
		t.Fatalf("fw1: %+v", fw)
	}

	// Reading changes nothing.
	if f.rows() != 0 || len(f.events()) != 0 {
		t.Fatalf("reading wrote: %d rows, %v", f.rows(), f.events())
	}
}

// A ClusterForge that was installed by hand has no template: the plan knows
// it from where this server runs.
func TestAppsFindClusterForgeByItsGuest(t *testing.T) {
	f := newFixture(t)
	f.exec(`UPDATE clusters SET template_name = NULL WHERE id = $1`, f.cluster["clusterforge"])
	if a := f.app("clusterforge"); a.System != "" || a.Tier != Important {
		t.Fatalf("without a template and a place: %+v", a)
	}
	conn := uuid.New()
	cf := f.node["cf-01"]
	f.world.Topo = topo.Model{
		Guests: []topo.Guest{{Conn: conn, VMID: 118, NodeID: &cf}},
		Self:   topo.Self{Source: "auto", Conn: conn, VMID: 118},
	}
	if a := f.app("clusterforge"); a.System != SystemSelf || a.Tier != Critical {
		t.Fatalf("found by its guest: %+v", a)
	}

	// The same for a ClusterForge on a node without a cluster.
	printer := f.node["printer"]
	f.world.Topo.Guests[0].NodeID = &printer
	if a := f.app("printer"); a.System != SystemSelf || a.Tier != Critical {
		t.Fatalf("a loose node: %+v", a)
	}
}

// A guest in Proxmox that no app covers is named apart: the plan cannot say
// how much it matters, and nobody should find that out in a disaster.
func TestAppsListGuestsOutsideThePlan(t *testing.T) {
	f := newFixture(t)
	if v := f.apps(); v.Unplanned == nil || len(v.Unplanned) != 0 {
		t.Fatalf("without guests: %+v", v.Unplanned)
	}
	conn, other := uuid.New(), uuid.New()
	db, old, host := f.node["db-01"], f.node["old"], f.node["pve1"]
	f.world.Topo = topo.Model{
		Connections: []topo.Connection{{ID: conn, Name: "home", Read: true}, {ID: other, Name: "attic", Read: true}},
		Guests: []topo.Guest{
			// In the plan: the node of a cluster runs on it.
			{Conn: conn, VMID: 101, Type: "lxc", Name: "db-01", Host: "pve1", Status: "running", NodeID: &db},
			// No node at all.
			{Conn: conn, VMID: 140, Type: "qemu", Name: "windows", Host: "pve2", Status: "running"},
			{Conn: conn, VMID: 120, Type: "lxc", Name: "scratch", Host: "pve1", Status: "stopped"},
			// Its node was decommissioned, or is a Proxmox host: no app.
			{Conn: conn, VMID: 130, Type: "lxc", Name: "old", Host: "pve1", Status: "stopped", NodeID: &old},
			{Conn: other, VMID: 100, Type: "qemu", Name: "nested", Host: "pve9", Status: "running", NodeID: &host},
			// Nothing to plan for.
			{Conn: conn, VMID: 9000, Type: "qemu", Name: "debian-template", Host: "pve1", Status: "stopped", Template: true},
			{Conn: conn, VMID: 9100, Type: "lxc", Name: "cf-sandbox-101", Host: "pve1", Status: "running", Pool: proxmox.SandboxPool},
		},
	}
	got := f.apps().Unplanned
	want := []Guest{
		{Connection: "attic", VMID: 100, Name: "nested", Host: "pve9", Type: "qemu", Running: true},
		{Connection: "home", VMID: 120, Name: "scratch", Host: "pve1", Type: "lxc"},
		{Connection: "home", VMID: 130, Name: "old", Host: "pve1", Type: "lxc"},
		{Connection: "home", VMID: 140, Name: "windows", Host: "pve2", Type: "qemu", Running: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("guests outside the plan:\n got %+v\nwant %+v", got, want)
	}

	// Accepting answers with the same list.
	v, err := f.s.Accept(context.Background(), events.User(f.user))
	if err != nil || !slices.Equal(v.Unplanned, want) {
		t.Fatalf("after accept: %+v %v", v.Unplanned, err)
	}

	// Without the infrastructure there is nothing to list, and the note
	// says why.
	f.s.World = func(context.Context) (risk.WhatIfWorld, error) { return risk.WhatIfWorld{}, errors.New("boom") }
	if v := f.apps(); len(v.Unplanned) != 0 || v.Unplanned == nil || len(v.Notes) != 1 {
		t.Fatalf("without the world: %+v %v", v.Unplanned, v.Notes)
	}
}

func TestAppsWithoutDependencies(t *testing.T) {
	f := newFixture(t)
	f.s.World = func(context.Context) (risk.WhatIfWorld, error) { return risk.WhatIfWorld{}, errors.New("no database") }
	v := f.apps()
	if len(v.Notes) != 1 || v.Notes[0] != noteNoWorld {
		t.Fatalf("notes: %v", v.Notes)
	}
	// The plan is still there, without what the dependencies add.
	if a := f.app("shared-db"); a.Tier != Important || len(a.NeededBy) != 0 {
		t.Fatalf("shared-db: %+v", a)
	}
	// Accepting now would keep other proposals than the page showed.
	if _, err := f.s.Accept(context.Background(), events.User(f.user)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("accept: %v", err)
	}
	if f.rows() != 0 || len(f.events()) != 0 {
		t.Fatalf("a refused accept wrote: %d rows, %v", f.rows(), f.events())
	}
	// Choosing for one app says everything itself and still works.
	if _, err := f.s.Set(context.Background(), events.User(f.user), KindCluster, f.cluster["wiki"], Update{Tier: Deferrable, RTOMinutes: 600, RPOHours: 48}); err != nil {
		t.Fatal(err)
	}

	// Not wired at all is not a failure: no note, and accepting works.
	f.s.World = nil
	if v := f.apps(); len(v.Notes) != 0 {
		t.Fatalf("notes without a world: %v", v.Notes)
	}
	if _, err := f.s.Accept(context.Background(), events.User(f.user)); err != nil {
		t.Fatal(err)
	}
}

func TestSetCluster(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	actor := events.User(f.user)
	id := f.cluster["shop"]

	a, err := f.s.Set(ctx, actor, KindCluster, id, Update{Tier: Critical, RTOMinutes: 30, RPOHours: 4})
	if err != nil {
		t.Fatal(err)
	}
	if a.Tier != Critical || a.RTOMinutes != 30 || a.RPOHours != 4 || !a.Chosen.All() {
		t.Fatalf("after set: %+v", a)
	}
	// The proposal stays what the plan thinks, with the targets of the tier
	// that counts now.
	if a.Proposal.Tier != Important || a.Proposal.RTOMinutes != 60 || a.Proposal.RPOHours != 26 {
		t.Fatalf("proposal: %+v", a.Proposal)
	}
	// The targets are those of the cluster itself, where the DR rehearsal
	// reads them.
	if rto, rpo := f.targets("shop"); rto == nil || *rto != 30 || rpo == nil || *rpo != 4 {
		t.Fatalf("targets of the cluster: %v %v", rto, rpo)
	}
	var tier string
	var by *uuid.UUID
	var rtoRow, rpoRow *int
	if err := f.pool.QueryRow(ctx, `SELECT tier, updated_by, rto_minutes, rpo_hours FROM drp_apps WHERE cluster_id = $1`, id).Scan(&tier, &by, &rtoRow, &rpoRow); err != nil {
		t.Fatal(err)
	}
	if tier != Critical || by == nil || *by != f.user || rtoRow != nil || rpoRow != nil {
		t.Fatalf("row: %s %v %v %v", tier, by, rtoRow, rpoRow)
	}
	ev := f.events()
	if len(ev) != 1 || ev[0].Action != "drp.app_updated" || ev[0].SubjectType != "cluster" || ev[0].SubjectID != id.String() ||
		ev[0].ClusterID == nil || *ev[0].ClusterID != id || ev[0].ActorID != f.user.String() {
		t.Fatalf("events: %+v", ev)
	}
	p := ev[0].Payload
	if p["name"] != "shop" || p["tier"] != Critical || p["rto_minutes"] != float64(30) || p["rpo_hours"] != float64(4) {
		t.Fatalf("payload: %v", p)
	}
	changes := p["changes"].(map[string]any)
	if got := changes["tier"].(map[string]any); got["from"] != Important || got["to"] != Critical {
		t.Fatalf("change of tier: %v", changes)
	}
	if got := changes["rto_minutes"].(map[string]any); got["from"] != float64(240) || got["to"] != float64(30) {
		t.Fatalf("change of rto: %v", changes)
	}

	// The same again says nothing new.
	if _, err := f.s.Set(ctx, actor, KindCluster, id, Update{Tier: Critical, RTOMinutes: 30, RPOHours: 4}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.events()); n != 1 {
		t.Fatalf("events after the same again: %d", n)
	}

	// Zero is no target, and it is kept as zero: not the same as not chosen.
	a, err = f.s.Set(ctx, actor, KindCluster, id, Update{Tier: Deferrable, RTOMinutes: 0, RPOHours: 0})
	if err != nil {
		t.Fatal(err)
	}
	if a.RTOMinutes != 0 || a.RPOHours != 0 || !a.Chosen.All() || a.Tier != Deferrable {
		t.Fatalf("no target: %+v", a)
	}
	if rto, rpo := f.targets("shop"); rto == nil || *rto != 0 || rpo == nil || *rpo != 0 {
		t.Fatalf("targets of the cluster: %v %v", rto, rpo)
	}
	if f.rows() != 1 {
		t.Fatalf("rows: %d", f.rows())
	}

	// A target someone set on the page of the cluster shows as chosen, and
	// the tier is then still a proposal.
	f.exec(`UPDATE clusters SET rto_target_minutes = 15 WHERE id = $1`, f.cluster["wiki"])
	if w := f.app("wiki"); w.RTOMinutes != 15 || w.RPOHours != 26 || w.Chosen != (Chosen{RTO: true}) || w.Tier != Important {
		t.Fatalf("wiki: %+v", w)
	}
}

func TestSetNode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	actor := events.User(f.user)
	id := f.node["printer"]

	a, err := f.s.Set(ctx, actor, KindNode, id, Update{Tier: Important, RTOMinutes: 120, RPOHours: 72})
	if err != nil {
		t.Fatal(err)
	}
	if a.Tier != Important || a.RTOMinutes != 120 || a.RPOHours != 72 || !a.Chosen.All() || a.Kind != KindNode {
		t.Fatalf("after set: %+v", a)
	}
	var rto, rpo int
	if err := f.pool.QueryRow(ctx, `SELECT rto_minutes, rpo_hours FROM drp_apps WHERE node_id = $1`, id).Scan(&rto, &rpo); err != nil || rto != 120 || rpo != 72 {
		t.Fatalf("row: %d %d %v", rto, rpo, err)
	}
	ev := f.events()
	if len(ev) != 1 || ev[0].SubjectType != "node" || ev[0].SubjectID != id.String() || ev[0].ClusterID != nil {
		t.Fatalf("events: %+v", ev)
	}
	// A second time changes the row, it does not add one.
	if _, err := f.s.Set(ctx, actor, KindNode, id, Update{Tier: Critical, RTOMinutes: 0, RPOHours: 1}); err != nil {
		t.Fatal(err)
	}
	if a := f.app("printer"); a.Tier != Critical || a.RTOMinutes != 0 || a.RPOHours != 1 || f.rows() != 1 {
		t.Fatalf("after the second set: %+v, %d rows", a, f.rows())
	}

	// The system takes part too, without a user to name.
	if _, err := f.s.Set(ctx, events.System(), KindNode, f.node["nas1"], Update{Tier: Critical, RTOMinutes: 60, RPOHours: 26}); err != nil {
		t.Fatal(err)
	}
	var by *uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT updated_by FROM drp_apps WHERE node_id = $1`, f.node["nas1"]).Scan(&by); err != nil || by != nil {
		t.Fatalf("updated_by of the system: %v %v", by, err)
	}
}

func TestSetRefuses(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	actor := events.User(f.user)
	ok := Update{Tier: Critical, RTOMinutes: 60, RPOHours: 26}

	for what, u := range map[string]Update{
		"unknown tier": {Tier: "urgent", RTOMinutes: 60, RPOHours: 26},
		"no tier":      {RTOMinutes: 60, RPOHours: 26},
		"negative rto": {Tier: Critical, RTOMinutes: -1, RPOHours: 26},
		"rto too long": {Tier: Critical, RTOMinutes: MaxRTOMinutes + 1, RPOHours: 26},
		"negative rpo": {Tier: Critical, RTOMinutes: 60, RPOHours: -1},
		"rpo too long": {Tier: Critical, RTOMinutes: 60, RPOHours: MaxRPOHours + 1},
	} {
		var fe *FieldError
		if _, err := f.s.Set(ctx, actor, KindCluster, f.cluster["shop"], u); !errors.As(err, &fe) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// The bounds themselves are allowed.
	if _, err := f.s.Set(ctx, actor, KindCluster, f.cluster["shop"], Update{Tier: Critical, RTOMinutes: MaxRTOMinutes, RPOHours: MaxRPOHours}); err != nil {
		t.Fatal(err)
	}

	for what, tc := range map[string]struct {
		kind string
		id   uuid.UUID
	}{
		"a node in a cluster":   {KindNode, f.node["db-01"]},
		"a Proxmox host":        {KindNode, f.node["pve1"]},
		"a node that is gone":   {KindNode, f.node["old"]},
		"no such cluster":       {KindCluster, uuid.New()},
		"no such node":          {KindNode, uuid.New()},
		"a cluster as a node":   {KindNode, f.cluster["shop"]},
		"a node as a cluster":   {KindCluster, f.node["printer"]},
		"a kind that is no app": {"host", f.node["pve1"]},
	} {
		if _, err := f.s.Set(ctx, actor, tc.kind, tc.id, ok); !errors.Is(err, ErrNotFound) {
			t.Errorf("set %s: %v", what, err)
		}
		if _, err := f.s.Reset(ctx, actor, tc.kind, tc.id); !errors.Is(err, ErrNotFound) {
			t.Errorf("reset %s: %v", what, err)
		}
	}
	if f.rows() != 1 || len(f.events()) != 1 {
		t.Fatalf("what was refused wrote: %d rows, %+v", f.rows(), f.events())
	}
}

func TestReset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	actor := events.User(f.user)

	// Nothing chosen: nothing to forget, nothing to say.
	a, err := f.s.Reset(ctx, actor, KindCluster, f.cluster["shop"])
	if err != nil || a.Chosen != (Chosen{}) || len(f.events()) != 0 {
		t.Fatalf("reset of a proposal: %+v %v %+v", a, err, f.events())
	}

	if _, err := f.s.Set(ctx, actor, KindCluster, f.cluster["shop"], Update{Tier: Critical, RTOMinutes: 30, RPOHours: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Set(ctx, actor, KindNode, f.node["printer"], Update{Tier: Critical, RTOMinutes: 30, RPOHours: 4}); err != nil {
		t.Fatal(err)
	}
	a, err = f.s.Reset(ctx, actor, KindCluster, f.cluster["shop"])
	if err != nil {
		t.Fatal(err)
	}
	if a.Tier != Important || a.RTOMinutes != 240 || a.RPOHours != 26 || a.Chosen != (Chosen{}) {
		t.Fatalf("after reset: %+v", a)
	}
	// The cluster follows its environment again everywhere else.
	if rto, rpo := f.targets("shop"); rto != nil || rpo != nil {
		t.Fatalf("targets of the cluster: %v %v", rto, rpo)
	}
	a, err = f.s.Reset(ctx, actor, KindNode, f.node["printer"])
	if err != nil || a.Tier != Deferrable || a.Chosen != (Chosen{}) {
		t.Fatalf("reset of a node: %+v %v", a, err)
	}
	if f.rows() != 0 {
		t.Fatalf("rows: %d", f.rows())
	}
	ev := f.events()
	if len(ev) != 4 || ev[2].Action != "drp.app_reset" || ev[2].SubjectType != "cluster" || ev[2].Payload["name"] != "shop" ||
		ev[3].Action != "drp.app_reset" || ev[3].SubjectType != "node" {
		t.Fatalf("events: %+v", ev)
	}

	// Only a target from the page of the cluster: that goes too.
	f.exec(`UPDATE clusters SET rpo_target_hours = 2 WHERE id = $1`, f.cluster["wiki"])
	if a, err := f.s.Reset(ctx, actor, KindCluster, f.cluster["wiki"]); err != nil || a.RPOHours != 26 || a.Chosen != (Chosen{}) {
		t.Fatalf("reset of a target: %+v %v", a, err)
	}
	if n := len(f.events()); n != 5 {
		t.Fatalf("events: %d", n)
	}
}

func TestAccept(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	actor := events.User(f.user)

	// Someone chose for the shop before, and set one target of the wiki on
	// the page of the cluster.
	if _, err := f.s.Set(ctx, actor, KindCluster, f.cluster["shop"], Update{Tier: Deferrable, RTOMinutes: 500, RPOHours: 50}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE clusters SET rto_target_minutes = 15 WHERE id = $1`, f.cluster["wiki"])

	v, err := f.s.Accept(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	if v.Open != 0 || len(v.Apps) != 9 {
		t.Fatalf("after accept: open %d of %d", v.Open, len(v.Apps))
	}
	for _, a := range v.Apps {
		if !a.Chosen.All() {
			t.Errorf("%s is still a proposal: %+v", a.Name, a)
		}
	}
	// What was chosen stays; what was a proposal is kept as it showed.
	if a := f.app("shop"); a.Tier != Deferrable || a.RTOMinutes != 500 || a.RPOHours != 50 {
		t.Fatalf("shop: %+v", a)
	}
	if a := f.app("wiki"); a.Tier != Important || a.RTOMinutes != 15 || a.RPOHours != 26 {
		t.Fatalf("wiki: %+v", a)
	}
	if a := f.app("shared-db"); a.Tier != Critical || a.RTOMinutes != 60 || a.RPOHours != 26 {
		t.Fatalf("shared-db: %+v", a)
	}
	if rto, rpo := f.targets("staging"); rto == nil || *rto != 4320 || rpo == nil || *rpo != 192 {
		t.Fatalf("targets of staging: %v %v", rto, rpo)
	}
	if a := f.app("printer"); a.Tier != Deferrable || a.RTOMinutes != 4320 || a.RPOHours != 192 {
		t.Fatalf("printer: %+v", a)
	}
	if f.rows() != 9 {
		t.Fatalf("rows: %d", f.rows())
	}
	ev := f.events()
	last := ev[len(ev)-1]
	if len(ev) != 2 || last.Action != "drp.proposals_accepted" || last.SubjectType != "drp" || last.SubjectID != "apps" || last.Payload["apps"] != float64(8) {
		t.Fatalf("events: %+v", ev)
	}
	if names := last.Payload["names"].([]any); len(names) != 8 || names[0] != "clusterforge" {
		t.Fatalf("names: %v", names)
	}

	// Nothing open: nothing to do, nothing to say.
	if v, err := f.s.Accept(ctx, actor); err != nil || v.Open != 0 || len(f.events()) != 2 {
		t.Fatalf("a second accept: %+v %v %d", v.Open, err, len(f.events()))
	}

	// A confirmed tier stays when the dependencies change later: the plan
	// then only proposes something else.
	f.world = risk.WhatIfWorld{}
	if a := f.app("shared-db"); a.Tier != Critical || a.Proposal.Tier != Important || !a.Chosen.All() {
		t.Fatalf("shared-db without the dependency: %+v", a)
	}
}

// Accepting reads the plan and then writes. A target someone sets on the
// page of the cluster in between stays: only the empty one gets the
// proposal.
func TestAcceptKeepsATargetSetMeanwhile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// The wiki as the plan read it: both targets are still a proposal.
	read := f.app("wiki")
	if read.Chosen != (Chosen{}) || read.RTOMinutes != 240 || read.RPOHours != 26 {
		t.Fatalf("wiki before: %+v", read)
	}
	f.exec(`UPDATE clusters SET rto_target_minutes = 15 WHERE id = $1`, f.cluster["wiki"])
	if err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error { return confirm(ctx, tx, read, &f.user) }); err != nil {
		t.Fatal(err)
	}
	if a := f.app("wiki"); a.Tier != Important || a.RTOMinutes != 15 || a.RPOHours != 26 || !a.Chosen.All() {
		t.Fatalf("wiki after: %+v", a)
	}
	// A node has its targets in the plan itself, where nobody else writes.
	read = f.app("printer")
	if err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error { return confirm(ctx, tx, read, &f.user) }); err != nil {
		t.Fatal(err)
	}
	if a := f.app("printer"); a.Tier != Deferrable || a.RTOMinutes != 4320 || a.RPOHours != 192 || !a.Chosen.All() {
		t.Fatalf("printer after: %+v", a)
	}
}

// A cluster or node that goes away takes its row along.
func TestRowsGoWithTheirApp(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.s.Accept(ctx, events.User(f.user)); err != nil {
		t.Fatal(err)
	}
	f.exec(`DELETE FROM nodes WHERE id = $1`, f.node["printer"])
	f.exec(`DELETE FROM clusters WHERE id = $1`, f.cluster["staging"])
	if f.rows() != 7 {
		t.Fatalf("rows: %d", f.rows())
	}
	// And the user who chose may go: the choice stays.
	f.exec(`DELETE FROM users WHERE id = $1`, f.user)
	if f.rows() != 7 || f.apps().Open != 0 {
		t.Fatalf("after the user left: %d rows, %d open", f.rows(), f.apps().Open)
	}
}
