package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// causeWorld is a small installation for the tests of cause above
// consequence: nodes with their hosts in the monitoring, a template with a
// ping, and a clock that the test moves. The clock runs ahead of the real
// one; after every round the problems that opened in it get the simulated
// time, so "opened before the outage began" means what it says.
type causeWorld struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	s     *Service
	admin events.Actor
	now   time.Time
	node  map[string]uuid.UUID
	host  map[string]uuid.UUID
	ping  map[string]string
	down  map[string]bool
	on    bool
	began time.Time
	tplID uuid.UUID
	other map[string]map[string]string
}

func newCauseWorld(t *testing.T) *causeWorld {
	t.Helper()
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	w := &causeWorld{t: t, ctx: context.Background(), pool: pool, s: NewService(pool, events.NewWriter(store.New(pool), log), log),
		admin: events.Actor{Type: "user", ID: uuid.NewString()}, node: map[string]uuid.UUID{}, host: map[string]uuid.UUID{},
		ping: map[string]string{}, down: map[string]bool{}, on: true, began: time.Now(), other: map[string]map[string]string{}}
	w.now = w.began.Add(time.Hour)
	w.s.eng.started = w.now.Add(-time.Hour)
	w.s.SetCauses(func() bool { return w.on })
	// No grouping of the same problem on several hosts: these tests look
	// at each problem by itself.
	if _, err := w.s.SaveSettings(w.ctx, w.admin, Settings{}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *causeWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *causeWorld) cluster(slug, name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ($1, $2, 'generic', 'prod', 'healthy') RETURNING id`, slug, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// addNode adds a node with the facts its agent would send.
func (w *causeWorld) addNode(name string, cluster *uuid.UUID, facts map[string]any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ($1, $2, 'web') RETURNING id`, name, cluster).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	if facts != nil {
		raw, _ := json.Marshal(facts)
		w.exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, $2, $3, now())`, id, name, raw)
	}
	w.node[name] = id
	w.ping[name] = "1"
	return id
}

// monitor makes the hosts of the nodes and a template with a ping on all of
// them: a problem of average severity per host that does not answer.
func (w *causeWorld) monitor() {
	w.t.Helper()
	if err := w.s.SyncNodes(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	tpl, err := w.s.CreateTemplate(w.ctx, w.admin, TemplateInput{Name: "Ping"})
	if err != nil {
		w.t.Fatal(err)
	}
	w.tplID = tpl.ID
	if _, err := w.s.CreateItem(w.ctx, w.admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.s.CreateTrigger(w.ctx, w.admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} weg", Expression: "last(/Ping/icmpping)=0", Severity: sev(3)}); err != nil {
		w.t.Fatal(err)
	}
	hosts, err := w.s.ListHosts(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, h := range hosts {
		w.host[h.Name] = h.ID
		id := h.ID
		if _, err := w.s.CreateLink(w.ctx, w.admin, tpl.ID, LinkInput{HostID: &id}); err != nil {
			w.t.Fatal(err)
		}
	}
}

// step moves the clock a minute: the nodes that are up send a heartbeat,
// the values come in and the engine runs a round.
func (w *causeWorld) step() map[string]Problem {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	for name, id := range w.node {
		if !w.down[name] {
			w.exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, $2)
				ON CONFLICT (node_id) DO UPDATE SET heartbeat_at = excluded.heartbeat_at`, id, w.now.Add(-5*time.Second))
		}
	}
	for name, v := range w.ping {
		w.s.Record(w.ctx, w.host[name], "icmpping", w.now, v, "")
	}
	for name, kv := range w.other {
		for key, v := range kv {
			w.s.Record(w.ctx, w.host[name], key, w.now, v, "")
		}
	}
	if err := w.s.Tick(w.ctx, w.now); err != nil {
		w.t.Fatal(err)
	}
	// A problem that opened in this round opened at the simulated time.
	w.exec(`UPDATE mon_problems SET opened_at = $1 WHERE opened_at < $2`, w.now, w.began.Add(30*time.Minute))
	return w.problems()
}

func (w *causeWorld) problems() map[string]Problem {
	w.t.Helper()
	list, err := w.s.ListProblems(w.ctx, false, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	out := map[string]Problem{}
	for _, p := range list {
		out[p.Name] = p
	}
	return out
}

// sent counts the events of an action about a problem that went out as a
// message, and gives the payload of the last one.
func (w *causeWorld) sent(action, name string) (int, map[string]any) {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id`, action)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	var last map[string]any
	for rows.Next() {
		var p map[string]any
		if err := rows.Scan(&p); err != nil {
			w.t.Fatal(err)
		}
		if p["name"] == name && p["notify"] == true {
			n++
			last = p
		}
	}
	return n, last
}

func (w *causeWorld) alerts(name string) int {
	n, _ := w.sent(EventProblemOpened, name)
	return n
}

// TestCause covers a Proxmox host that goes away with its guests: one
// problem for the outage that alerts, what follows hangs below it without
// alerting, a worse consequence alerts again, a problem that was there
// before stays on its own, one that alerted just before keeps its alert but
// not its reminders, and after the outage what is still there alerts.
func TestCause(t *testing.T) {
	w := newCauseWorld(t)
	web, db := w.cluster("web", "Web"), w.cluster("db", "DB")
	conn := uuid.New()
	w.exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'Lab', 'https://pve.example.com:8006', 't', 'x', 'k')`, conn)
	guest := func(name string, cluster uuid.UUID, vmid int, on string) {
		id := w.addNode(name, &cluster, map[string]any{"virtualization": "lxc"})
		w.exec(`UPDATE nodes SET proxmox_id = $2, pve_vmid = $3 WHERE id = $1`, id, conn, vmid)
		w.exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at)
			VALUES ($1, $2, 'lxc', $3, $4, $5, 'running', '{}', now())`, conn, "lxc/"+name, on, vmid, name)
	}
	w.addNode("pve-1", nil, map[string]any{"proxmox": map[string]any{"node": "pve-1"}})
	w.addNode("pve-2", nil, map[string]any{"proxmox": map[string]any{"node": "pve-2"}})
	guest("web-1", web, 101, "pve-1")
	guest("web-2", web, 102, "pve-1")
	guest("db-1", db, 103, "pve-1")
	guest("web-3", web, 104, "pve-2")
	w.monitor()
	// A check over the whole cluster, in a template of its own: a cluster
	// problem stands in for the node problems of its own template, which
	// is not what this test is about.
	whole, err := w.s.CreateTemplate(w.ctx, w.admin, TemplateInput{Name: "Samen"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.CreateItem(w.ctx, w.admin, whole.ID, ItemInput{Key: "up", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.CreateTrigger(w.ctx, w.admin, whole.ID, TriggerInput{Name: "{HOST.NAME}: alles weg", Scope: "cluster",
		Expression: `count(last_foreach(/*/up),"eq",0)>=3`, Severity: sev(5)}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.CreateLink(w.ctx, w.admin, whole.ID, LinkInput{ClusterID: &web}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web-1", "web-2", "web-3"} {
		w.other[n] = map[string]string{"up": "1"}
	}
	// Every alert to every channel, and again every five minutes until
	// someone acknowledges it.
	if _, err := w.s.SaveAction(w.ctx, w.admin, nil, ActionInput{Name: "Alles", Conditions: ActionConditions{MinSeverity: 2},
		Steps: []ActionStep{{RepeatMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	reminders := func(name string) int {
		n, _ := w.sent(EventProblemEscalated, name)
		return n
	}
	cause := func(got map[string]Problem) Problem {
		t.Helper()
		p, ok := got[causeHostName]
		if !ok {
			t.Fatalf("no problem for the outage: %+v", got)
		}
		return p
	}

	// A problem from before the outage: it alerts, and stays on its own.
	w.ping["db-1"] = "0"
	got := w.step()
	if p := got["db-1 weg"]; p.Suppressed != "" || w.alerts("db-1 weg") != 1 {
		t.Fatalf("before the outage: %+v", p)
	}
	w.step()

	// The host and its guests go away. The engine does not call that an
	// outage at once: a problem that opens in between alerts on its own.
	for _, n := range []string{"pve-1", "web-1", "web-2", "db-1"} {
		w.down[n] = true
	}
	w.ping["web-2"] = "0"
	got = w.step()
	if _, ok := got[causeHostName]; ok || got["web-2 weg"].Suppressed != "" || w.alerts("web-2 weg") != 1 {
		t.Fatalf("a minute after the host went: %+v", got)
	}

	// Now it is an outage. What opens from here hangs below it and does not
	// alert; the outage alerts once, as severe as the worst below it.
	w.ping["web-1"] = "0"
	got = w.step()
	c := cause(got)
	if c.Source != SourceCause || c.HostName != "pve-1" || c.Severity != 3 || c.Suppressed != "" || c.ManualClose || c.Consequences != 2 || c.CauseID != nil {
		t.Fatalf("the outage: %+v", c)
	}
	if c.LastValue != "2 problemen op 2 hosts volgen hieruit: web-1: web-1 weg; web-2: web-2 weg" {
		t.Fatalf("text of the outage: %q", c.LastValue)
	}
	if p := got["web-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || p.CauseID == nil || *p.CauseID != c.ID || w.alerts("web-1 weg") != 0 {
		t.Fatalf("what follows: %+v", p)
	}
	// It alerted before the engine saw the outage: it keeps that alert and
	// hangs below the outage from now on.
	if p := got["web-2 weg"]; p.Suppressed != "" || p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("alerted just before: %+v", p)
	}
	// It was there before the host went: it has another cause.
	if p := got["db-1 weg"]; p.CauseID != nil || p.Suppressed != "" {
		t.Fatalf("from before the outage: %+v", p)
	}
	if n, last := w.sent(EventProblemOpened, causeHostName); n != 1 || last["host"] != "pve-1" || last["source"] != SourceCause || last["severity"] != float64(3) {
		t.Fatalf("alert of the outage: %d %+v", n, last)
	}
	// The outage cannot be closed by hand: the engine would open it again.
	if _, err := w.s.AckProblem(w.ctx, w.admin, nil, "admin", c.ID, "", true); err == nil {
		t.Fatal("closing the outage by hand went through")
	}

	// More of the same below it: no new alert, the text follows.
	w.ping["pve-1"] = "0"
	got = w.step()
	if c = cause(got); c.Consequences != 3 || !strings.HasPrefix(c.LastValue, "3 problemen op 3 hosts volgen hieruit: ") || w.alerts(causeHostName) != 1 {
		t.Fatalf("a third consequence: %+v", c)
	}
	if p := got["pve-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" {
		t.Fatalf("the problem of the host itself: %+v", p)
	}

	// The reminders: the outage and the problem from before get them, what
	// hangs below the outage does not, also the one that alerted before.
	below := func() int { return reminders("web-2 weg") + reminders("web-1 weg") + reminders("pve-1 weg") }
	was := map[string]int{"outage": reminders(causeHostName), "before": reminders("db-1 weg"), "below": below()}
	for i := 0; i < 6; i++ {
		got = w.step()
	}
	if reminders(causeHostName) == was["outage"] || reminders("db-1 weg") == was["before"] {
		t.Fatalf("reminders: outage %d, from before %d", reminders(causeHostName), reminders("db-1 weg"))
	}
	if n := below() - was["below"]; n != 0 {
		t.Fatalf("%d reminders for what hangs below the outage", n)
	}

	// Something worse follows: the whole cluster. The node on the other
	// host is not part of the outage and alerts for itself; the cluster
	// lost members to it, so its problem hangs below the outage, which
	// alerts again, now as a disaster.
	w.ping["web-3"] = "0"
	for _, n := range []string{"web-1", "web-2", "web-3"} {
		w.other[n]["up"] = "0"
	}
	got = w.step()
	if p := got["web-3 weg"]; p.Suppressed != "" || p.CauseID != nil || w.alerts("web-3 weg") != 1 {
		t.Fatalf("a node on another host: %+v", p)
	}
	if p := got["Web: alles weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || w.alerts("Web: alles weg") != 0 {
		t.Fatalf("the cluster: %+v", p)
	}
	if c = cause(got); c.Severity != 5 {
		t.Fatalf("severity of the outage: %+v", c)
	}
	if n, last := w.sent(EventProblemOpened, causeHostName); n != 2 || last["severity"] != float64(5) || last["reason"] != "het werd ernstiger" {
		t.Fatalf("second alert of the outage: %d %+v", n, last)
	}
	// It does not become lighter again while it is open.
	w.ping["web-3"], w.other["web-3"]["up"] = "1", "1"
	got = w.step()
	if _, ok := got["Web: alles weg"]; ok {
		t.Fatalf("the cluster problem stayed: %+v", got)
	}
	if c = cause(got); c.Severity != 5 || w.alerts(causeHostName) != 2 {
		t.Fatalf("after the worst is over: %+v", c)
	}

	// The host is back. The outage is over at once and says so; what hung
	// below it gets a few minutes to come back.
	for n := range w.down {
		delete(w.down, n)
	}
	w.ping["web-1"] = "1"
	got = w.step()
	if _, ok := got[causeHostName]; ok {
		t.Fatalf("the outage is still open: %+v", got)
	}
	if n, last := w.sent(EventProblemResolved, causeHostName); n != 1 || last["reason"] != "de uitval is voorbij" {
		t.Fatalf("message that the outage is over: %d %+v", n, last)
	}
	if n, _ := w.sent(EventProblemResolved, "web-1 weg"); n != 0 {
		t.Fatal("a problem that never alerted said that it is over")
	}
	if p := got["pve-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("still below the outage in the grace: %+v", p)
	}
	if p := got["web-2 weg"]; p.CauseID == nil || w.alerts("pve-1 weg") != 0 {
		t.Fatalf("still below the outage in the grace: %+v", p)
	}
	// A problem that opens in those minutes on a guest that is not back
	// yet waits too.
	w.ping["web-1"] = "0"
	got = w.step()
	if p := got["web-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("opened in the grace: %+v", p)
	}
	w.ping["web-1"] = "1"
	before := reminders("web-2 weg")
	for i := 0; i < 5; i++ {
		got = w.step()
	}
	// The minutes are over: what is still there alerts after all, and
	// goes its own way again.
	if p := got["pve-1 weg"]; p.Suppressed != "" || p.CauseID != nil {
		t.Fatalf("after the grace: %+v", p)
	}
	if n, last := w.sent(EventProblemOpened, "pve-1 weg"); n != 1 || last["reason"] != "nog steeds na uitval van pve-1" {
		t.Fatalf("alert after the grace: %d %+v", n, last)
	}
	if p := got["web-2 weg"]; p.CauseID != nil {
		t.Fatalf("after the grace: %+v", p)
	}
	for i := 0; i < 6; i++ {
		w.step()
	}
	if reminders("web-2 weg") == before {
		t.Fatal("the reminders of a problem that left the outage did not go on")
	}
	// In the list of resolved problems the consequences still point at
	// their outage.
	var kept int
	if err := w.pool.QueryRow(w.ctx, `SELECT count(*) FROM mon_problems WHERE cause_id = $1 AND resolved_at IS NOT NULL`, c.ID).Scan(&kept); err != nil || kept == 0 {
		t.Fatalf("resolved consequences that still point at the outage: %d %v", kept, err)
	}
}

// TestCausePlanned covers planned work on the cause: the outage is listed
// and quiet, and so is everything below it; when the work is over and the
// host is still gone, the outage alerts. It also covers the plugin that is
// turned off, and an engine that just started.
func TestCausePlanned(t *testing.T) {
	w := newCauseWorld(t)
	web := w.cluster("web", "Web")
	conn := uuid.New()
	w.exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'Lab', 'https://pve.example.com:8006', 't', 'x', 'k')`, conn)
	w.addNode("pve-1", nil, map[string]any{"proxmox": map[string]any{"node": "pve-1"}})
	for i, name := range []string{"web-1", "web-2"} {
		id := w.addNode(name, &web, nil)
		w.exec(`UPDATE nodes SET proxmox_id = $2, pve_vmid = $3 WHERE id = $1`, id, conn, 101+i)
		w.exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at)
			VALUES ($1, $2, 'lxc', 'pve-1', $3, $4, 'running', '{}', now())`, conn, "lxc/"+name, 101+i, name)
	}
	w.monitor()
	w.step()

	// The host is rebooted in maintenance: its guests go with it.
	w.exec(`UPDATE nodes SET lifecycle = 'maintenance' WHERE id = $1`, w.node["pve-1"])
	for _, n := range []string{"pve-1", "web-1", "web-2"} {
		w.down[n] = true
	}
	w.step()
	w.ping["web-1"], w.ping["web-2"] = "0", "0"
	got := w.step()
	c, ok := got[causeHostName]
	if !ok || c.Suppressed != "onderhoud: node in onderhoud" || c.Severity != 3 || w.alerts(causeHostName) != 0 {
		t.Fatalf("outage during maintenance: %+v", got)
	}
	if p := got["web-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || w.alerts("web-1 weg")+w.alerts("web-2 weg") != 0 {
		t.Fatalf("below a planned outage: %+v", p)
	}
	// No reminders either while it is planned.
	if _, err := w.s.SaveAction(w.ctx, w.admin, nil, ActionInput{Name: "Alles", Conditions: ActionConditions{MinSeverity: 2},
		Steps: []ActionStep{{RepeatMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		w.step()
	}
	if n, _ := w.sent(EventProblemEscalated, causeHostName); n != 0 || w.alerts(causeHostName) != 0 {
		t.Fatalf("a planned outage sent %d reminders", n)
	}

	// The maintenance is over and the host is still gone: now it alerts.
	w.exec(`UPDATE nodes SET lifecycle = 'active' WHERE id = $1`, w.node["pve-1"])
	got = w.step()
	if c = got[causeHostName]; c.Suppressed != "" {
		t.Fatalf("after the maintenance: %+v", c)
	}
	if n, last := w.sent(EventProblemOpened, causeHostName); n != 1 || last["reason"] != "nog steeds na node in onderhoud" {
		t.Fatalf("alert after the maintenance: %d %+v", n, last)
	}
	if w.alerts("web-1 weg") != 0 {
		t.Fatal("a consequence alerted")
	}

	// A job of ClusterForge on the host keeps it quiet the same way.
	w.exec(`INSERT INTO jobs (kind, title, status, node_id, started_at) VALUES ('node.reboot', 'Herstarten', 'running', $1, now())`, w.node["pve-1"])
	got = w.step()
	if c = got[causeHostName]; c.Suppressed != "taak bezig: Herstarten" {
		t.Fatalf("during a job: %+v", c)
	}
	w.exec(`UPDATE jobs SET status = 'succeeded'`)
	got = w.step()
	if n, last := w.sent(EventProblemOpened, causeHostName); got[causeHostName].Suppressed != "" || n != 2 || last["reason"] != "nog steeds na Herstarten" {
		t.Fatalf("after the job: %d %+v", n, last)
	}

	// An engine that just started cannot tell what is out: what hangs
	// below an outage stays there, and nothing new is held back.
	w.s.eng.started = w.now
	w.ping["pve-1"] = "0"
	got = w.step()
	if p := got["web-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || p.CauseID == nil {
		t.Fatalf("held back while the engine cannot tell: %+v", p)
	}
	if _, ok := got[causeHostName]; !ok {
		t.Fatal("the outage ended while the engine could not tell")
	}
	if p := got["pve-1 weg"]; p.Suppressed != "" || w.alerts("pve-1 weg") != 1 {
		t.Fatalf("a new problem while the engine cannot tell: %+v", p)
	}
	w.s.eng.started = w.now.Add(-time.Hour)
	got = w.step()
	if _, ok := got[causeHostName]; !ok || got["web-1 weg"].CauseID == nil {
		t.Fatalf("after the warm-up: %+v", got)
	}

	// The plugin is turned off: the outage leaves the list without a
	// message, and what it held back alerts as without the plugin.
	w.on = false
	got = w.step()
	if _, ok := got[causeHostName]; ok {
		t.Fatalf("the outage stayed with the plugin off: %+v", got)
	}
	if n, _ := w.sent(EventProblemResolved, causeHostName); n != 0 {
		t.Fatal("turning the plugin off said that the outage is over")
	}
	var reason string
	if err := w.pool.QueryRow(w.ctx, `SELECT closed_reason FROM mon_problems WHERE source = $1 ORDER BY resolved_at DESC LIMIT 1`, SourceCause).Scan(&reason); err != nil || !strings.Contains(reason, "staat uit") {
		t.Fatalf("why it closed: %q %v", reason, err)
	}
	for _, name := range []string{"web-1 weg", "web-2 weg"} {
		if p := got[name]; p.Suppressed != "" || p.CauseID != nil {
			t.Fatalf("%s with the plugin off: %+v", name, p)
		}
		if n, last := w.sent(EventProblemOpened, name); n != 1 || last["reason"] != "nog steeds na uitval van pve-1" {
			t.Fatalf("%s alert with the plugin off: %d %+v", name, n, last)
		}
	}
	// Off from the start: the engine does nothing with outages at all.
	w.ping["web-2"] = "1"
	w.step()
	w.ping["web-2"] = "0"
	got = w.step()
	if p := got["web-2 weg"]; p.Suppressed != "" || p.CauseID != nil {
		t.Fatalf("plugin off: %+v", p)
	}
}

// TestCauseFirewall covers the firewalls that go away with everything
// behind their address: the addresses come from the facts of the firewalls
// (their own and the virtual ones) and the gateway of every node.
func TestCauseFirewall(t *testing.T) {
	w := newCauseWorld(t)
	fw := func(own string) map[string]any {
		return map[string]any{
			"interfaces": []map[string]any{{"name": "vtnet1", "addresses": []string{own + "/24", "fe80::1/64"}}},
			"opnsense": map[string]any{"version": "26.1",
				"interfaces": []map[string]any{{"name": "lan", "addresses": []string{own + "/24"}}},
				"vips":       []map[string]any{{"interface": "lan", "address": "10.42.20.1/24", "mode": "carp", "state": "MASTER"}}},
		}
	}
	w.addNode("fw-1", nil, fw("10.42.20.2"))
	w.addNode("fw-2", nil, fw("10.42.20.3"))
	w.addNode("cam-1", nil, map[string]any{"default_gateway": "10.42.20.1"})
	w.addNode("cam-2", nil, map[string]any{"default_gateway": "10.42.20.1"})
	// On the network of ClusterForge itself, behind another gateway.
	w.addNode("cf-1", nil, map[string]any{"default_gateway": "10.42.10.1"})
	w.monitor()
	w.step()

	// One firewall goes: the other one still routes, so a node that stops
	// answering has its own problem.
	w.down["fw-1"], w.down["cam-1"] = true, true
	w.step()
	w.ping["cam-1"] = "0"
	got := w.step()
	if p := got["cam-1 weg"]; p.Suppressed != "" || w.alerts("cam-1 weg") != 1 {
		t.Fatalf("one firewall gone: %+v", got)
	}
	w.ping["cam-1"] = "1"
	w.step()

	// Both go, and so does everything behind their address.
	w.down["fw-2"], w.down["cam-2"] = true, true
	w.step()
	w.ping["cam-1"], w.ping["cam-2"], w.ping["cf-1"], w.ping["fw-2"] = "0", "0", "0", "0"
	got = w.step()
	c, ok := got[causeFirewallName]
	if !ok || c.HostName != "fw-1" || c.Severity != 3 || c.Consequences != 3 || w.alerts(causeFirewallName) != 1 {
		t.Fatalf("the outage: %+v", got)
	}
	for _, name := range []string{"cam-1 weg", "cam-2 weg", "fw-2 weg"} {
		if p := got[name]; p.Suppressed != "gevolg van: uitval van fw-1 en fw-2" || p.CauseID == nil || *p.CauseID != c.ID {
			t.Fatalf("%s: %+v", name, p)
		}
	}
	// Not behind these firewalls: its own problem.
	if p := got["cf-1 weg"]; p.Suppressed != "" || p.CauseID != nil || w.alerts("cf-1 weg") != 1 {
		t.Fatalf("a node elsewhere: %+v", p)
	}
}

// TestCauseService covers a service that a cluster depends on, by the
// dependency graph: what the apps of that cluster say hangs below the
// outage of the service, what its machines say does not.
func TestCauseService(t *testing.T) {
	w := newCauseWorld(t)
	app, db := w.cluster("app", "App"), w.cluster("db", "DB")
	w.addNode("app-1", &app, map[string]any{"virtualization": "lxc"})
	w.addNode("db-1", &db, map[string]any{"virtualization": "lxc"})
	w.monitor()
	// The template of the app, linked to its cluster, and one for the
	// machine, linked to every container.
	mk := func(name, key, trigger string, severity int) uuid.UUID {
		tpl, err := w.s.CreateTemplate(w.ctx, w.admin, TemplateInput{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.s.CreateItem(w.ctx, w.admin, tpl.ID, ItemInput{Key: key, ValueType: "unsigned"}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.s.CreateTrigger(w.ctx, w.admin, tpl.ID, TriggerInput{Name: trigger, Expression: "last(/" + name + "/" + key + ")=0", Severity: sev(severity)}); err != nil {
			t.Fatal(err)
		}
		return tpl.ID
	}
	appTpl := mk("App", "app.up", "{HOST.NAME}: de app antwoordt niet", 4)
	if _, err := w.s.CreateLink(w.ctx, w.admin, appTpl, LinkInput{ClusterID: &app}); err != nil {
		t.Fatal(err)
	}
	machine := mk("Machine", "disk.ok", "{HOST.NAME}: schijf vol", 3)
	kind := KindLXC
	if _, err := w.s.CreateLink(w.ctx, w.admin, machine, LinkInput{NodeKind: &kind}); err != nil {
		t.Fatal(err)
	}
	w.other["app-1"] = map[string]string{"app.up": "1", "disk.ok": "1"}
	w.step()

	// The database is down, and the graph says the app cannot work
	// without it.
	var dbSvc, appSvc uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `INSERT INTO services (cluster_id, name, kind, source, state, status) VALUES ($1, 'postgresql', 'database', 'template', 'confirmed', 'down') RETURNING id`, db).Scan(&dbSvc); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(w.ctx, `INSERT INTO services (cluster_id, name, kind, source, state, status, impact, impact_cause_id, impact_since)
		VALUES ($1, 'homepage', 'app', 'template', 'confirmed', 'healthy', 'down', $2, $3) RETURNING id`, app, dbSvc, w.now).Scan(&appSvc); err != nil {
		t.Fatal(err)
	}
	w.other["app-1"] = map[string]string{"app.up": "0", "disk.ok": "0"}
	got := w.step()
	const name = "postgresql ligt plat: wat ervan afhangt valt mee uit"
	c, ok := got[name]
	if !ok || c.HostID != nil || c.ClusterName != "DB" || c.Severity != 4 || c.Consequences != 1 || w.alerts(name) != 1 {
		t.Fatalf("the outage: %+v", got)
	}
	if p := got["app-1: de app antwoordt niet"]; p.Suppressed != "gevolg van: uitval van postgresql op DB" || p.CauseID == nil || *p.CauseID != c.ID ||
		w.alerts("app-1: de app antwoordt niet") != 0 {
		t.Fatalf("what the app says: %+v", p)
	}
	// The disk of the machine has nothing to do with the database.
	if p := got["app-1: schijf vol"]; p.Suppressed != "" || p.CauseID != nil || w.alerts("app-1: schijf vol") != 1 {
		t.Fatalf("what the machine says: %+v", p)
	}
	// A dependency that only makes the app worse does not count: the app
	// still works.
	w.exec(`UPDATE services SET impact = 'degraded' WHERE id = $1`, appSvc)
	got = w.step()
	if _, ok := got[name]; ok {
		t.Fatalf("an outage for a soft dependency: %+v", got)
	}

	// The database is back: the outage is over, and after the grace the
	// app alerts for itself when it still does not answer.
	w.exec(`UPDATE services SET impact = 'none', impact_cause_id = NULL, impact_since = NULL WHERE id = $1`, appSvc)
	for i := 0; i < 6; i++ {
		got = w.step()
	}
	if p := got["app-1: de app antwoordt niet"]; p.Suppressed != "" || p.CauseID != nil {
		t.Fatalf("after the grace: %+v", p)
	}
	if n, last := w.sent(EventProblemOpened, "app-1: de app antwoordt niet"); n != 1 || last["reason"] != "nog steeds na uitval van postgresql op DB" {
		t.Fatalf("alert after the grace: %d %+v", n, last)
	}
}

// pveWorld is a Proxmox host pve-1 with the given guests in one cluster,
// and an alert action that repeats every five minutes.
func pveWorld(t *testing.T, guests ...string) *causeWorld {
	t.Helper()
	w := newCauseWorld(t)
	web := w.cluster("web", "Web")
	conn := uuid.New()
	w.exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'Lab', 'https://pve.example.com:8006', 't', 'x', 'k')`, conn)
	w.addNode("pve-1", nil, map[string]any{"proxmox": map[string]any{"node": "pve-1"}})
	for i, name := range guests {
		id := w.addNode(name, &web, nil)
		w.exec(`UPDATE nodes SET proxmox_id = $2, pve_vmid = $3 WHERE id = $1`, id, conn, 101+i)
		w.exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at)
			VALUES ($1, $2, 'lxc', 'pve-1', $3, $4, 'running', '{}', now())`, conn, "lxc/"+name, 101+i, name)
	}
	w.monitor()
	if _, err := w.s.SaveAction(w.ctx, w.admin, nil, ActionInput{Name: "Alles", Conditions: ActionConditions{MinSeverity: 2},
		Steps: []ActionStep{{RepeatMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	return w
}

// TestCauseGrouped covers problems that alerted as one group before the
// engine saw the outage: they hang below the outage, which alerts as severe
// as they are and has the reminders from then on.
func TestCauseGrouped(t *testing.T) {
	guests := []string{"web-1", "web-2", "web-3"}
	w := pveWorld(t, guests...)
	if _, err := w.s.SaveSettings(w.ctx, w.admin, Settings{GroupThreshold: 3}); err != nil {
		t.Fatal(err)
	}
	w.step()
	reminders := func(name string) int {
		n, _ := w.sent(EventProblemEscalated, name)
		return n
	}

	// The host goes with its guests, and their checks fail at once, before
	// the engine calls it an outage: one alert for the three of them.
	w.down["pve-1"] = true
	for _, n := range guests {
		w.down[n], w.ping[n] = true, "0"
	}
	got := w.step()
	const grouped = "samengevoegd: weg op 3 hosts"
	if _, ok := got[causeHostName]; ok || got["web-1 weg"].Suppressed != grouped {
		t.Fatalf("before the engine saw the outage: %+v", got)
	}
	if n, _ := w.sent(EventProblemGrouped, "weg"); n != 1 {
		t.Fatalf("%d group alerts", n)
	}

	// Now it is an outage. The three hang below it; they alerted, so the
	// outage is as severe as they are and alerts too.
	got = w.step()
	c, ok := got[causeHostName]
	if !ok || c.Severity != 3 || c.Suppressed != "" || c.Consequences != 3 || w.alerts(causeHostName) != 1 {
		t.Fatalf("the outage: %+v", got)
	}
	for _, n := range guests {
		if p := got[n+" weg"]; p.Suppressed != grouped || p.CauseID == nil || *p.CauseID != c.ID {
			t.Fatalf("%s: %+v", n, p)
		}
	}
	// The reminders come from the outage, not from the group any more.
	was := reminders(causeHostName)
	for i := 0; i < 7; i++ {
		w.step()
	}
	if n := reminders("weg"); n != 0 {
		t.Fatalf("%d reminders of the group below the outage", n)
	}
	if reminders(causeHostName) == was {
		t.Fatal("no reminder of the outage")
	}
}

// TestCauseAdopts covers what joins an outage that is on: a problem whose
// own maintenance ends while its host is out, and a problem that ClusterForge
// itself reported on a guest.
func TestCauseAdopts(t *testing.T) {
	w := pveWorld(t, "web-1", "web-2")
	// A heavy check on web-2 that someone muted.
	heavy, err := w.s.CreateTemplate(w.ctx, w.admin, TemplateInput{Name: "Zwaar"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.CreateItem(w.ctx, w.admin, heavy.ID, ItemInput{Key: "heavy", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	trig, err := w.s.CreateTrigger(w.ctx, w.admin, heavy.ID, TriggerInput{Name: "{HOST.NAME} zwaar", Expression: "last(/Zwaar/heavy)=0", Severity: sev(5)})
	if err != nil {
		t.Fatal(err)
	}
	web2Host := w.host["web-2"]
	if _, err := w.s.CreateLink(w.ctx, w.admin, heavy.ID, LinkInput{HostID: &web2Host}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.CreateMute(w.ctx, w.admin, "admin", MuteInput{TriggerID: &trig.ID, Until: time.Now().Add(6 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	w.other["web-2"] = map[string]string{"heavy": "1"}
	w.step()
	reminders := func(name string) int {
		n, _ := w.sent(EventProblemEscalated, name)
		return n
	}

	// web-1 is in maintenance and does not answer: listed, no alert.
	w.exec(`UPDATE nodes SET lifecycle = 'maintenance' WHERE id = $1`, w.node["web-1"])
	w.ping["web-1"] = "0"
	got := w.step()
	if p := got["web-1 weg"]; p.Suppressed != "onderhoud: node in onderhoud" {
		t.Fatalf("in maintenance: %+v", p)
	}
	w.step()
	// The host goes away with its guests.
	for _, n := range []string{"pve-1", "web-1", "web-2"} {
		w.down[n] = true
	}
	w.step()
	w.step()
	w.ping["web-2"] = "0"
	got = w.step()
	c, ok := got[causeHostName]
	if !ok || c.Severity != 3 || w.alerts(causeHostName) != 1 {
		t.Fatalf("the outage: %+v", got)
	}
	// It was there before the outage, held back by its own maintenance.
	if p := got["web-1 weg"]; p.Suppressed != "onderhoud: node in onderhoud" || p.CauseID != nil {
		t.Fatalf("in maintenance during the outage: %+v", p)
	}

	// The muted check fires on a guest. It hangs below the outage, but it
	// would not have alerted without it: the outage stays as severe as it
	// was and does not alert again.
	w.other["web-2"]["heavy"] = "0"
	w.step()
	got = w.step()
	if p := got["web-2 zwaar"]; !strings.HasPrefix(p.Suppressed, suppressMuted) || p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("a muted problem during the outage: %+v", p)
	}
	if c = got[causeHostName]; c.Severity != 3 || w.alerts(causeHostName) != 1 {
		t.Fatalf("the outage after a muted problem: %+v", c)
	}

	// The maintenance of web-1 ends while its host is still out: it does
	// not alert "still there after the maintenance" about a machine that
	// cannot answer, it waits below the outage.
	w.exec(`UPDATE nodes SET lifecycle = 'active' WHERE id = $1`, w.node["web-1"])
	got = w.step()
	if p := got["web-1 weg"]; p.Suppressed != "gevolg van: uitval van pve-1" || w.alerts("web-1 weg") != 0 {
		t.Fatalf("after its maintenance, host still out: %+v", p)
	}
	got = w.step()
	if p := got["web-1 weg"]; p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("after its maintenance, host still out: %+v", p)
	}

	// ClusterForge itself reports something on a guest during the outage.
	// That alert came from ClusterForge; the problem hangs below the outage
	// and its reminders wait. It is worse than what was there, so the
	// outage alerts again.
	web2 := w.node["web-2"]
	const backup = "Back-up mislukt"
	if _, _, err := w.s.OpenExternal(w.ctx, External{Source: SourceCore, Key: "event:backup.failed:web-2", Name: backup, Severity: 4, Node: &web2}); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE mon_problems SET opened_at = $1 WHERE name = $2`, w.now, backup)
	got = w.step()
	if p := got[backup]; p.Source != SourceCore || p.Suppressed != "" || p.CauseID == nil || *p.CauseID != c.ID {
		t.Fatalf("a problem of ClusterForge itself: %+v", p)
	}
	if c = got[causeHostName]; c.Severity != 4 || w.alerts(causeHostName) != 2 {
		t.Fatalf("the outage after something worse: %+v", c)
	}
	was := reminders(backup)
	for i := 0; i < 7; i++ {
		w.step()
	}
	if n := reminders(backup) - was; n != 0 {
		t.Fatalf("%d reminders for a problem below the outage", n)
	}

	// The host is back and the grace is over: the reminders go on.
	for n := range w.down {
		delete(w.down, n)
	}
	for i := 0; i < 7; i++ {
		got = w.step()
	}
	if p := got[backup]; p.CauseID != nil {
		t.Fatalf("after the outage: %+v", p)
	}
	was = reminders(backup)
	for i := 0; i < 7; i++ {
		w.step()
	}
	if reminders(backup) == was {
		t.Fatal("the reminders of a problem of ClusterForge itself did not go on")
	}
}

// TestCauseSLA: the problem of an outage stands for the problems below it
// and is no downtime of its own; what follows from it counts as any problem.
func TestCauseSLA(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "pve-1", Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "app", Value: "hv"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMonService(ctx, admin, nil, MonServiceInput{Name: "Hypervisor", ProblemTags: []Tag{{Tag: "app", Value: "hv"}}}); err != nil {
		t.Fatal(err)
	}
	state := func() MonService {
		t.Helper()
		list, err := s.Services(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, err)
		}
		return list[0]
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at, source, source_key)
		VALUES ($1, $2, 5, now() - interval '2 hours', $3, 'host:x')`, h.ID, causeHostName, SourceCause); err != nil {
		t.Fatal(err)
	}
	if sv := state(); sv.Down || sv.SLA30 != 100 {
		t.Fatalf("the problem of the outage counts as downtime: %+v", sv)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at, suppressed)
		VALUES ($1, 'pve-1 weg', 4, now() - interval '1 hour', $2)`, h.ID, suppressCause+"uitval van pve-1"); err != nil {
		t.Fatal(err)
	}
	if sv := state(); !sv.Down || sv.SLA30 == 100 {
		t.Fatalf("what follows from the outage does not count: %+v", sv)
	}
}

// TestSuppressionEndsUnderAnother: a problem whose maintenance ends alerts
// only when nothing else holds it back at that moment. A trigger that was
// muted in the meantime stays quiet, with or without the plugin.
func TestSuppressionEndsUnderAnother(t *testing.T) {
	w := newCauseWorld(t)
	w.on = false
	w.addNode("web-1", nil, nil)
	w.monitor()
	w.step()
	w.exec(`UPDATE nodes SET lifecycle = 'maintenance' WHERE id = $1`, w.node["web-1"])
	w.ping["web-1"] = "0"
	got := w.step()
	if p := got["web-1 weg"]; p.Suppressed != "onderhoud: node in onderhoud" {
		t.Fatalf("in maintenance: %+v", p)
	}
	host := w.host["web-1"]
	mute, err := w.s.CreateMute(w.ctx, w.admin, "admin", MuteInput{HostID: &host, Until: time.Now().Add(6 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE nodes SET lifecycle = 'active' WHERE id = $1`, w.node["web-1"])
	got = w.step()
	if p := got["web-1 weg"]; !strings.HasPrefix(p.Suppressed, suppressMuted) || w.alerts("web-1 weg") != 0 {
		t.Fatalf("after the maintenance, muted meanwhile: %+v (%d alerts)", p, w.alerts("web-1 weg"))
	}
	// The mute goes: now it alerts.
	if err := w.s.DeleteMute(w.ctx, w.admin, mute.ID); err != nil {
		t.Fatal(err)
	}
	got = w.step()
	if n, last := w.sent(EventProblemOpened, "web-1 weg"); got["web-1 weg"].Suppressed != "" || n != 1 || last["reason"] != "de demping is afgelopen" {
		t.Fatalf("after the mute: %d %+v", n, last)
	}
}

// TestCauseRestart: what the engine remembers about outages is from before
// it started (again). An outage that ended while it could not tell is over
// after that, and what is still there alerts without minutes of grace from
// an old memory.
func TestCauseRestart(t *testing.T) {
	w := pveWorld(t, "web-1", "web-2")
	w.step()
	for _, n := range []string{"pve-1", "web-1", "web-2"} {
		w.down[n] = true
	}
	w.step()
	w.step()
	w.ping["web-1"] = "0"
	got := w.step()
	if _, ok := got[causeHostName]; !ok || got["web-1 weg"].Suppressed != "gevolg van: uitval van pve-1" {
		t.Fatalf("the outage: %+v", got)
	}

	// The engine starts again, and meanwhile the host comes back. The
	// check of web-1 still fails.
	w.s.eng.started = w.now
	for n := range w.down {
		delete(w.down, n)
	}
	got = w.step()
	if _, ok := got[causeHostName]; !ok || got["web-1 weg"].Suppressed != "gevolg van: uitval van pve-1" {
		t.Fatalf("while the engine cannot tell: %+v", got)
	}
	w.s.eng.started = w.now.Add(-time.Hour)
	got = w.step()
	if _, ok := got[causeHostName]; ok {
		t.Fatalf("the outage is still open: %+v", got)
	}
	if n, last := w.sent(EventProblemOpened, "web-1 weg"); got["web-1 weg"].Suppressed != "" || n != 1 || last["reason"] != "nog steeds na uitval van pve-1" {
		t.Fatalf("after the restart: %+v, %d alerts %+v", got["web-1 weg"], n, last)
	}

	// This server ran the engine during an outage of the same host a day
	// ago, and still remembers it. When it gets the engine again during a
	// new outage, that memory does not date the new one back: a problem
	// from before it stays on its own.
	w.ping["web-2"] = "0"
	w.step()
	w.step()
	key := causeHost + ":" + w.node["pve-1"].String()
	w.s.causes.mu.Lock()
	w.s.causes.recent = map[string]*outage{key: {key: key, kind: causeHost, since: w.now.Add(-24 * time.Hour)}}
	w.s.causes.mu.Unlock()
	w.s.eng.started = w.now
	for _, n := range []string{"pve-1", "web-1", "web-2"} {
		w.down[n] = true
	}
	w.step()
	w.s.eng.started = w.now.Add(-time.Hour)
	w.step()
	w.ping["pve-1"] = "0"
	got = w.step()
	c, ok := got[causeHostName]
	if !ok || c.Consequences != 1 {
		t.Fatalf("the new outage: %+v", got)
	}
	if p := got["web-2 weg"]; p.CauseID != nil {
		t.Fatalf("a problem from before the new outage hangs below it: %+v", p)
	}
}
