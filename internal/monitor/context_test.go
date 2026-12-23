package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestContext covers step 8: a cluster trigger over the nodes of a
// cluster that stands in for the node problems below it, suppression
// during a job, in maintenance and in a quiet window (with the alarm
// after the job when the problem stays), weight for test clusters and
// the VIP holder, decommissioned nodes and the tags of a problem.
func TestContext(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var prod, test uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('db', 'DB', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&prod); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('lab', 'Lab', 'generic', 'test', 'healthy') RETURNING id`).Scan(&test); err != nil {
		t.Fatal(err)
	}
	nodes := map[string]uuid.UUID{}
	for _, n := range []struct{ name, lifecycle string }{{"db-1", "active"}, {"db-2", "active"}, {"db-3", "active"}, {"db-4", "maintenance"}, {"db-5", "decommissioned"}} {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role, lifecycle) VALUES ($1, $2, 'galera', $3) RETURNING id`, n.name, prod, n.lifecycle).Scan(&id); err != nil {
			t.Fatal(err)
		}
		nodes[n.name] = id
	}
	var lab uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ('lab-1', $1, 'web') RETURNING id`, test).Scan(&lab); err != nil {
		t.Fatal(err)
	}
	nodes["lab-1"] = lab
	exec(`INSERT INTO vips (cluster_id, address, owner_node_id) VALUES ($1, '192.0.2.50', $2)`, prod, nodes["db-1"])

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} weg", Expression: "last(/Ping/icmpping)=0", Severity: sev(3)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: twee nodes weg", Scope: "cluster",
		Expression: `count(last_foreach(/*/icmpping),"eq",0)>=2`, Severity: sev(4)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []uuid.UUID{prod, test} {
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{ClusterID: &c}); err != nil {
			t.Fatal(err)
		}
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostID := map[string]uuid.UUID{}
	for _, h := range hosts {
		hostID[h.Name] = h.ID
	}
	if _, err := s.UpdateHost(ctx, admin, hostID["lab-1"], HostInput{Name: "lab-1", Mode: "cf",
		Macros: []Macro{{Macro: QuietExprMacro, Value: "last(/Ping/quiet)=1"}}}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	vals := map[string]string{"db-1": "1", "db-2": "1", "db-3": "1", "db-4": "1", "db-5": "1", "lab-1": "1"}
	step := func() map[string]Problem {
		t.Helper()
		now = now.Add(time.Minute)
		for h, v := range vals {
			s.Record(ctx, hostID[h], "icmpping", now, v, "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			out[p.Name] = p
		}
		return out
	}

	// One node down: a node problem, on the VIP holder one severity higher.
	vals["db-1"] = "0"
	got := step()
	if p, ok := got["db-1 weg"]; !ok || p.Suppressed != "" || p.Severity != 4 {
		t.Fatalf("round 1: %+v", got)
	}
	tags := map[string]string{}
	for _, tg := range got["db-1 weg"].Tags {
		tags[tg.Tag] = tg.Value
	}
	if tags["role"] != "galera" || tags["cluster"] != "DB" || tags["env"] != "prod" {
		t.Fatalf("tags: %+v", got["db-1 weg"].Tags)
	}

	// A second one: the cluster problem opens and stands in for the node.
	vals["db-2"] = "0"
	got = step()
	cp, ok := got["DB: twee nodes weg"]
	if !ok || cp.Suppressed != "" || cp.HostID != nil || cp.ClusterID == nil || *cp.ClusterID != prod {
		t.Fatalf("round 2 cluster: %+v", got)
	}
	if !strings.HasPrefix(got["db-2 weg"].Suppressed, suppressCluster) {
		t.Fatalf("round 2 node: %+v", got["db-2 weg"])
	}

	// A job on db-3: its problem waits; after the job it alerts after all.
	vals["db-1"], vals["db-2"] = "1", "1"
	exec(`INSERT INTO jobs (kind, title, status, node_id, started_at) VALUES ('deploy.apply', 'Toepassen', 'running', $1, now())`, nodes["db-3"])
	vals["db-3"] = "0"
	got = step()
	if _, ok := got["DB: twee nodes weg"]; ok {
		t.Fatalf("cluster problem should be resolved: %+v", got)
	}
	if got["db-3 weg"].Suppressed != suppressTask+"Toepassen" {
		t.Fatalf("job: %+v", got["db-3 weg"])
	}
	exec(`UPDATE jobs SET status = 'succeeded'`)
	got = step()
	if got["db-3 weg"].Suppressed != "" {
		t.Fatalf("after job: %+v", got["db-3 weg"])
	}

	// Maintenance suppresses; decommissioned drops out.
	vals["db-4"], vals["db-5"] = "0", "0"
	got = step()
	if !strings.HasPrefix(got["db-4 weg"].Suppressed, suppressMaint) {
		t.Fatalf("maintenance: %+v", got["db-4 weg"])
	}
	if _, ok := got["db-5 weg"]; ok {
		t.Fatal("decommissioned node alerts")
	}

	// A test cluster: one severity lower; the quiet window suppresses.
	vals["lab-1"] = "0"
	got = step()
	if p := got["lab-1 weg"]; p.Severity != 2 || p.Suppressed != "" {
		t.Fatalf("test cluster: %+v", p)
	}
	vals["lab-1"] = "1"
	step()
	s.Record(ctx, hostID["lab-1"], "quiet", now, "1", "")
	vals["lab-1"] = "0"
	got = step()
	if got["lab-1 weg"].Suppressed != suppressQuiet+"stil venster" {
		t.Fatalf("quiet: %+v", got["lab-1 weg"])
	}
}

// TestClusterSuppressionSeverity: an open cluster problem only stands in
// for node problems of the same template that are at most as severe. A
// warning on the cluster must not silence a high node problem.
func TestClusterSuppressionSeverity(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var cl uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web-1", "web-2"} {
		if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ($1, $2, 'web')`, n, cl); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	for _, tr := range []TriggerInput{
		{Name: "{HOST.NAME} weg", Expression: "last(/Ping/icmpping)=0", Severity: sev(4)},
		{Name: "{HOST.NAME} traag", Expression: "last(/Ping/icmpping)=0", Severity: sev(2)},
		{Name: "{HOST.NAME}: back-ups te oud", Scope: "cluster", Expression: `count(last_foreach(/*/icmpping),"eq",0)>=1`, Severity: sev(2)},
	} {
		if _, err := s.CreateTrigger(ctx, admin, tpl.ID, tr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{ClusterID: &cl}); err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostID := map[string]uuid.UUID{}
	for _, h := range hosts {
		hostID[h.Name] = h.ID
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	s.Record(ctx, hostID["web-1"], "icmpping", now, "0", "")
	s.Record(ctx, hostID["web-2"], "icmpping", now, "1", "")
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListProblems(ctx, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Problem{}
	for _, p := range list {
		got[p.Name] = p
	}
	if p, ok := got["Web: back-ups te oud"]; !ok || p.Suppressed != "" {
		t.Fatalf("cluster warning: %+v", got)
	}
	if p, ok := got["web-1 weg"]; !ok || p.Suppressed != "" {
		t.Fatalf("high node problem silenced by a cluster warning: %+v", p)
	}
	if p := got["web-1 traag"]; !strings.HasPrefix(p.Suppressed, suppressCluster) {
		t.Fatalf("equal node problem should be covered: %+v", p)
	}
}
