package bootorder

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseStartup(t *testing.T) {
	for in, want := range map[string]Startup{
		"":                      {},
		"order=2":               {Order: 2},
		"order=2,up=30":         {Order: 2, Up: 30},
		"order=2,up=30,down=60": {Order: 2, Up: 30, Down: 60},
		"2":                     {Order: 2},
		"2,up=30":               {Order: 2, Up: 30},
		"up=30,down=60":         {Up: 30, Down: 60},
		" order = 4 , up = 5 ":  {Order: 4, Up: 5},
		"order=x,up=30":         {Up: 30},
		"order=-1":              {},
		"any":                   {},
	} {
		if got := ParseStartup(in); got != want {
			t.Errorf("ParseStartup(%q) = %+v, want %+v", in, got, want)
		}
	}
	for in, want := range map[Startup]string{
		{}:                             "",
		{Order: 2}:                     "order=2",
		{Order: 2, Up: 30}:             "order=2,up=30",
		{Order: 2, Up: 30, Down: 60}:   "order=2,up=30,down=60",
		{Up: 30}:                       "up=30",
		{Order: 3, Down: 120}:          "order=3,down=120",
		ParseStartup("3,up=10,down=5"): "order=3,up=10,down=5",
	} {
		if got := in.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", in, got, want)
		}
	}
}

// world is a small set of guests for a test.
type world struct {
	conn   uuid.UUID
	guests []Guest
	nodes  map[string]uuid.UUID
	edges  []Edge
	svc    map[string]uuid.UUID
}

func newWorld() *world {
	return &world{conn: uuid.New(), nodes: map[string]uuid.UUID{}, svc: map[string]uuid.UUID{}}
}

// guest adds a guest that starts at boot and runs a node of the same name.
func (w *world) guest(host string, vmid int, name string, change ...func(*Guest)) {
	id := uuid.New()
	w.nodes[name] = id
	g := Guest{Conn: w.conn, VMID: vmid, Type: "lxc", Label: name, Host: host, NodeID: &id, OnBoot: true, Read: true}
	for _, c := range change {
		c(&g)
	}
	w.guests = append(w.guests, g)
}

// needs says that the node consumer uses the service, which runs on the
// nodes providers.
func (w *world) needs(consumer, service string, providers ...string) {
	id, ok := w.svc[service]
	if !ok {
		id = uuid.New()
		w.svc[service] = id
	}
	for _, p := range providers {
		w.edges = append(w.edges, Edge{Consumer: w.nodes[consumer], Provider: w.nodes[p], Service: id, What: consumer + " → " + service})
	}
}

func (w *world) plan(t *testing.T, delay int) map[string]HostPlan {
	t.Helper()
	out := map[string]HostPlan{}
	for _, hp := range Plan(w.guests, w.edges, delay) {
		if hp.Conn == w.conn {
			out[hp.Host] = hp
		}
	}
	return out
}

func item(t *testing.T, hp HostPlan, name string) Item {
	t.Helper()
	for _, it := range hp.Items {
		if it.Label == name {
			return it
		}
	}
	t.Fatalf("no guest %s in the plan of %s", name, hp.Host)
	return Item{}
}

func labels(hp HostPlan) string {
	var out []string
	for _, it := range hp.Items {
		out = append(out, it.Label)
	}
	return strings.Join(out, " ")
}

func links(ls []Link) string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Guest+"["+strings.Join(l.What, "; ")+"]")
	}
	return strings.Join(out, " ")
}

func TestPlanChain(t *testing.T) {
	w := newWorld()
	// The VMIDs run against the dependencies on purpose: without an order
	// Proxmox would start the application first.
	w.guest("pve1", 101, "web")
	w.guest("pve1", 102, "app", func(g *Guest) { g.Current = Startup{Up: 5, Down: 90} })
	w.guest("pve1", 103, "db")
	w.guest("pve1", 104, "alone", func(g *Guest) { g.Current = Startup{Order: 7, Up: 12} })
	w.needs("web", "app-api", "app")
	w.needs("app", "postgresql", "db")
	hp := w.plan(t, 30)["pve1"]

	if got := labels(hp); got != "db app web alone" {
		t.Fatalf("start order = %s, want db app web alone", got)
	}
	db, app, web, alone := item(t, hp, "db"), item(t, hp, "app"), item(t, hp, "web"), item(t, hp, "alone")
	if db.Proposed != (Startup{Order: 2, Up: 30}) || db.State != StateChange {
		t.Errorf("db: %+v %s, want order 2 with a wait of 30 and a change", db.Proposed, db.State)
	}
	// The application is waited for too, so it gets the wait; its own wait at
	// shutdown stays.
	if app.Proposed != (Startup{Order: 3, Up: 30, Down: 90}) || app.State != StateChange {
		t.Errorf("app: %+v %s", app.Proposed, app.State)
	}
	// Nothing waits for the web server: no wait.
	if web.Proposed != (Startup{Order: 4}) || web.State != StateChange {
		t.Errorf("web: %+v %s", web.Proposed, web.State)
	}
	// A guest outside the dependencies keeps what it has.
	if alone.Proposed != alone.Current || alone.State != StateFree {
		t.Errorf("alone: %+v %s, want its own setting and free", alone.Proposed, alone.State)
	}
	if hp.Changes != 3 {
		t.Errorf("changes = %d, want 3", hp.Changes)
	}
	if got := links(app.Needs); got != "db[app → postgresql]" {
		t.Errorf("app needs %s", got)
	}
	if got := links(app.NeededBy); got != "web[web → app-api]" {
		t.Errorf("app is needed by %s", got)
	}
	if len(db.Needs) != 0 || len(web.NeededBy) != 0 {
		t.Errorf("db needs %v, web is needed by %v; want nothing", db.Needs, web.NeededBy)
	}
}

func TestPlanApplied(t *testing.T) {
	w := newWorld()
	// The setting already is what the plan wants; a different wait at
	// shutdown is no change.
	w.guest("pve1", 101, "app", func(g *Guest) { g.Current = Startup{Order: 3, Down: 300} })
	w.guest("pve1", 102, "db", func(g *Guest) { g.Current = Startup{Order: 2, Up: 30} })
	w.needs("app", "postgresql", "db")
	hp := w.plan(t, 30)["pve1"]
	if hp.Changes != 0 {
		t.Fatalf("changes = %d, want 0", hp.Changes)
	}
	for _, it := range hp.Items {
		if it.State != StateOK {
			t.Errorf("%s: %s, want ok", it.Label, it.State)
		}
	}
	// Another wait in the settings is a change for the guest that is waited
	// for, and only for that one.
	hp = w.plan(t, 45)["pve1"]
	if hp.Changes != 1 || item(t, hp, "db").Proposed.Up != 45 || item(t, hp, "app").State != StateOK {
		t.Errorf("with a wait of 45: %d changes, db %+v, app %s", hp.Changes, item(t, hp, "db").Proposed, item(t, hp, "app").State)
	}
	// Without a wait only the order remains.
	hp = w.plan(t, 0)["pve1"]
	if got := item(t, hp, "db").Proposed; got != (Startup{Order: 2}) {
		t.Errorf("without a wait: db %+v", got)
	}
}

func TestPlanClusterOverHosts(t *testing.T) {
	w := newWorld()
	w.guest("pve1", 201, "db-1")
	w.guest("pve2", 202, "db-2")
	w.guest("pve3", 203, "db-3")
	w.guest("pve1", 110, "app-1")
	w.guest("pve2", 111, "app-2")
	w.guest("pve4", 112, "app-4")
	for _, app := range []string{"app-1", "app-2", "app-4"} {
		w.needs(app, "postgresql", "db-1", "db-2", "db-3")
	}
	plans := w.plan(t, 30)

	// On a host with a database node the application waits for that node,
	// and the nodes on the other hosts are no reason for a remark.
	for host, want := range map[string][2]string{"pve1": {"db-1", "app-1"}, "pve2": {"db-2", "app-2"}} {
		hp := plans[host]
		db, app := item(t, hp, want[0]), item(t, hp, want[1])
		if db.Proposed.Order != 2 || db.Proposed.Up != 30 || app.Proposed.Order != 3 {
			t.Errorf("%s: db %+v, app %+v", host, db.Proposed, app.Proposed)
		}
		if len(app.Notes) != 0 {
			t.Errorf("%s: notes %v, want none", host, app.Notes)
		}
		if got := labels(hp); got != want[0]+" "+want[1] {
			t.Errorf("%s: start order %s", host, got)
		}
	}
	// A database node without anything that waits for it on its host is
	// left alone.
	if db := item(t, plans["pve3"], "db-3"); db.State != StateFree || db.Proposed != (Startup{}) {
		t.Errorf("db-3: %s %+v", db.State, db.Proposed)
	}
	// Without a database node on the host the order cannot help, and the
	// plan says so.
	app := item(t, plans["pve4"], "app-4")
	if app.State != StateFree || len(app.Notes) != 1 {
		t.Fatalf("app-4: %s %v", app.State, app.Notes)
	}
	if want := "app-4 → postgresql: draait op een andere host (pve1, pve2, pve3); tussen hosts kan Proxmox geen volgorde afdwingen"; app.Notes[0] != want {
		t.Errorf("note = %q\nwant   %q", app.Notes[0], want)
	}
}

func TestPlanCircle(t *testing.T) {
	w := newWorld()
	w.guest("pve1", 101, "a")
	w.guest("pve1", 102, "b")
	w.guest("pve1", 103, "c")
	w.guest("pve1", 104, "base")
	w.needs("a", "svc-b", "b")
	w.needs("b", "svc-a", "a")
	w.needs("a", "svc-base", "base")
	w.needs("c", "svc-a", "a")
	hp := w.plan(t, 20)["pve1"]
	a, b, c, base := item(t, hp, "a"), item(t, hp, "b"), item(t, hp, "c"), item(t, hp, "base")
	if base.Proposed.Order != 2 || a.Proposed.Order != 3 || b.Proposed.Order != 3 || c.Proposed.Order != 4 {
		t.Fatalf("orders base %d a %d b %d c %d, want 2 3 3 4", base.Proposed.Order, a.Proposed.Order, b.Proposed.Order, c.Proposed.Order)
	}
	if len(a.Notes) != 1 || !strings.Contains(a.Notes[0], "kring") || !strings.Contains(a.Notes[0], "b") {
		t.Errorf("a: notes %v", a.Notes)
	}
	if len(b.Notes) != 1 || !strings.Contains(b.Notes[0], "a") {
		t.Errorf("b: notes %v", b.Notes)
	}
	if len(c.Notes) != 0 || len(base.Notes) != 0 {
		t.Errorf("c %v base %v: want no notes", c.Notes, base.Notes)
	}
	if got := labels(hp); got != "base a b c" {
		t.Errorf("start order = %s", got)
	}
}

func TestPlanPins(t *testing.T) {
	w := newWorld()
	w.guest("pve1", 100, "router", func(g *Guest) { g.Pin = PinFirst; g.Current = Startup{Down: 45} })
	w.guest("pve1", 101, "app")
	w.guest("pve1", 102, "db")
	w.guest("pve1", 103, "legacy", func(g *Guest) { g.Pin = PinKeep; g.Current = Startup{Order: 9, Up: 3} })
	w.guest("pve1", 104, "tool")
	w.needs("app", "postgresql", "db")
	w.needs("app", "dns", "router")
	w.needs("tool", "legacy-api", "legacy")
	hp := w.plan(t, 30)["pve1"]
	router, app, db, legacy, tool := item(t, hp, "router"), item(t, hp, "app"), item(t, hp, "db"), item(t, hp, "legacy"), item(t, hp, "tool")

	if router.Proposed != (Startup{Order: FirstOrder, Up: 30, Down: 45}) || router.State != StateChange {
		t.Errorf("router: %+v %s", router.Proposed, router.State)
	}
	// The numbers of the others do not depend on the pin.
	if db.Proposed.Order != 2 || app.Proposed.Order != 3 {
		t.Errorf("db %d app %d, want 2 and 3", db.Proposed.Order, app.Proposed.Order)
	}
	// The pinned guest is no link in the graph: it starts first anyway.
	if got := links(app.Needs); got != "db[app → postgresql]" {
		t.Errorf("app needs %s", got)
	}
	if legacy.State != StateKeep || legacy.Proposed != legacy.Current {
		t.Errorf("legacy: %s %+v", legacy.State, legacy.Proposed)
	}
	if tool.State != StateFree || len(tool.Notes) != 1 || !strings.Contains(tool.Notes[0], "legacy") || !strings.Contains(tool.Notes[0], "met rust") {
		t.Errorf("tool: %s %v", tool.State, tool.Notes)
	}
	// By order, then a guest without an order last: legacy has order 9.
	if got := labels(hp); got != "router db app legacy tool" {
		t.Errorf("start order = %s", got)
	}

	// Without the pin the same guests keep their numbers.
	w2 := newWorld()
	w2.guest("pve1", 101, "app")
	w2.guest("pve1", 102, "db")
	w2.needs("app", "postgresql", "db")
	hp2 := w2.plan(t, 30)["pve1"]
	if item(t, hp2, "db").Proposed.Order != db.Proposed.Order || item(t, hp2, "app").Proposed.Order != app.Proposed.Order {
		t.Errorf("numbers moved with the pin")
	}
}

func TestPlanGuestsThatDoNotTakePart(t *testing.T) {
	w := newWorld()
	w.guest("pve1", 101, "app")
	w.guest("pve1", 102, "db-off", func(g *Guest) { g.OnBoot = false; g.Current = Startup{Order: 1} })
	// Proxmox HA starts its guest whatever "start at boot" says, and before
	// the configuration is read that setting is not known.
	w.guest("pve1", 103, "db-ha", func(g *Guest) { g.HA, g.OnBoot = true, false })
	w.guest("pve1", 104, "db-unread", func(g *Guest) { g.Read, g.OnBoot = false, false })
	w.guest("pve1", 105, "db")
	w.guest("pve1", 106, "off-app", func(g *Guest) { g.OnBoot = false })
	w.needs("app", "one", "db-off")
	w.needs("app", "two", "db-ha")
	w.needs("app", "three", "db-unread")
	w.needs("app", "four", "db")
	w.needs("off-app", "four", "db")
	hp := w.plan(t, 30)["pve1"]

	app := item(t, hp, "app")
	if got := links(app.Needs); got != "db[app → four]" {
		t.Errorf("app needs %s", got)
	}
	want := []string{
		"app → one: kan niet wachten op db-off, want die start niet bij het opstarten",
		"app → two: kan niet wachten op db-ha, want die wordt door Proxmox HA gestart",
		"app → three: kan niet wachten op db-unread, want zijn configuratie is nog niet gelezen",
	}
	if !slices.Equal(app.Notes, want) {
		t.Errorf("notes:\n%s\nwant:\n%s", strings.Join(app.Notes, "\n"), strings.Join(want, "\n"))
	}
	for name, state := range map[string]string{"db-off": StateOff, "db-ha": StateHA, "db-unread": StateUnread, "off-app": StateOff, "db": StateChange, "app": StateChange} {
		it := item(t, hp, name)
		if it.State != state {
			t.Errorf("%s: %s, want %s", name, it.State, state)
		}
		if state != StateChange && it.Proposed != it.Current {
			t.Errorf("%s: proposed %+v, want its own %+v", name, it.Proposed, it.Current)
		}
	}
	// A guest that does not start at boot waits for nothing, so the database
	// is only waited for by the application.
	if got := links(item(t, hp, "db").NeededBy); got != "app[app → four]" {
		t.Errorf("db is needed by %s", got)
	}
	// What Proxmox starts comes first, in its order; then the guest whose
	// configuration is unknown, the one under HA, and the ones that stay off.
	if got := labels(hp); got != "db app db-unread db-ha db-off off-app" {
		t.Errorf("order = %s", got)
	}
	if hp.Changes != 2 {
		t.Errorf("changes = %d, want 2", hp.Changes)
	}
}

func TestPlanSeveralNeeds(t *testing.T) {
	w := newWorld()
	w.guest("pve1", 101, "app")
	w.guest("pve1", 102, "db")
	// Two services of the application use two services on the same guest, and
	// one of them twice.
	w.needs("app", "postgresql", "db")
	w.needs("app", "redis", "db")
	w.edges = append(w.edges, w.edges[0])
	hp := w.plan(t, 30)["pve1"]
	if got := links(item(t, hp, "app").Needs); got != "db[app → postgresql; app → redis]" {
		t.Errorf("app needs %s", got)
	}
	if got := links(item(t, hp, "db").NeededBy); got != "app[app → postgresql; app → redis]" {
		t.Errorf("db is needed by %s", got)
	}
	// A guest that needs itself is no link.
	w.needs("db", "postgresql", "db")
	hp = w.plan(t, 30)["pve1"]
	if db := item(t, hp, "db"); len(db.Needs) != 0 || len(db.Notes) != 0 || db.Proposed.Order != 2 {
		t.Errorf("db: needs %v notes %v order %d", db.Needs, db.Notes, db.Proposed.Order)
	}
}

func TestPlanHostsAndConnections(t *testing.T) {
	w := newWorld()
	w.guest("pve2", 101, "b")
	w.guest("pve1", 102, "a")
	other := uuid.New()
	id := uuid.New()
	w.guests = append(w.guests, Guest{Conn: other, VMID: 101, Label: "elsewhere", Host: "pve1", NodeID: &id, OnBoot: true, Read: true})
	// A guest without a node cannot be in a dependency; it is listed.
	w.guests = append(w.guests, Guest{Conn: w.conn, VMID: 300, Label: "appliance", Host: "pve1", OnBoot: true, Read: true})
	plans := Plan(w.guests, nil, 30)
	if len(plans) != 3 {
		t.Fatalf("%d plans, want 3", len(plans))
	}
	for i := 1; i < len(plans); i++ {
		a, b := plans[i-1], plans[i]
		if a.Conn.String() > b.Conn.String() || (a.Conn == b.Conn && a.Host >= b.Host) {
			t.Errorf("plans not sorted by connection and host")
		}
	}
	for _, hp := range plans {
		if hp.Changes != 0 {
			t.Errorf("%s: %d changes without dependencies", hp.Host, hp.Changes)
		}
		for _, it := range hp.Items {
			if it.State != StateFree {
				t.Errorf("%s: %s, want free", it.Label, it.State)
			}
			if it.Needs == nil || it.NeededBy == nil || it.Notes == nil {
				t.Errorf("%s: a nil list would be null in the API", it.Label)
			}
		}
	}
	if got := labels(w.plan(t, 30)["pve1"]); got != "a appliance" {
		t.Errorf("pve1: %s", got)
	}
}
