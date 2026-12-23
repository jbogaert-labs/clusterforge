package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Every name and description of the application templates and of the new
// checks has an English text.
func TestShippedAppsTranslated(t *testing.T) {
	check := func(tpl string, texts ...string) {
		for _, s := range texts {
			// Proper names stay the same.
			if strings.Contains(s, " ") && locale.Translate("en", s) == s && !strings.HasPrefix(s, "ClusterForge") {
				t.Errorf("%s: no English for %q", tpl, s)
			}
		}
	}
	for _, st := range appTemplates("ClusterForge Linux-node", "ClusterForge database") {
		check(st.input.Name, st.input.Description)
		for _, it := range st.items {
			check(st.input.Name, it.Name)
		}
		for _, tr := range st.triggers {
			check(st.input.Name, tr.Name, tr.Description)
		}
	}
}

// Standby nodes, a skipped backup and a short restart are fine; a stopped
// or unhealthy API and a missing backup are not.
func TestShippedAppTriggers(t *testing.T) {
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	up, down := s("200", "200", "200", "200", "200"), s("0", "0", "0", "0", "0")
	sick := s("503", "503", "503", "503", "503")
	on, off := s("1", "1", "1", "1", "1", "1"), s("0", "0", "0", "0", "0", "0")
	const (
		api, vip = "cf.service.active[cf-platform]", "cf.vip.main"
		health   = "cf.http.local[80,/health/ready]"
		hpAge    = "cf.file.age[/var/backups/homepage/homepage-*.dump]"
		hpResult = "systemd.unit.info[cf-homepage-backup.service,Result]"
		trip     = "cf.seaweed.roundtrip"
		misplace = "cf.db.vip.misplaced"
	)
	for _, c := range []struct {
		name, template, trigger string
		host                    map[string][]Sample
		each                    map[string][][]Sample
		want                    bool
	}{
		{"active node", TemplateMedia, "Media draait niet op de node met de VIP", map[string][]Sample{api: on, vip: on}, nil, false},
		{"stopped on the VIP node", TemplateMedia, "Media draait niet op de node met de VIP", map[string][]Sample{api: off, vip: on}, nil, true},
		{"standby", TemplateMedia, "Media draait niet op de node met de VIP", map[string][]Sample{api: off, vip: off}, nil, false},
		{"sick", TemplateMedia, "Media antwoordt niet gezond op deze node", map[string][]Sample{api: on, health: sick}, nil, true},
		{"standby without answer", TemplateMedia, "Media antwoordt niet gezond op deze node", map[string][]Sample{api: off, health: down}, nil, false},
		{"one bad answer", TemplateMedia, "Media antwoordt niet gezond op deze node", map[string][]Sample{api: on, health: s("503", "200", "200", "200")}, nil, false},
		{"one healthy node is enough", TemplateMedia, "Media antwoordt op geen enkele node gezond", nil, map[string][][]Sample{health: {down, up, down}}, false},
		{"no healthy node", TemplateMedia, "Media antwoordt op geen enkele node gezond", nil, map[string][][]Sample{health: {down, sick, down}}, true},
		{"backup skipped on a standby", TemplateHomepage, "De back-up van Homepage mislukte", map[string][]Sample{hpResult: s("exec-condition")}, nil, false},
		{"backup failed", TemplateHomepage, "De back-up van Homepage mislukte", map[string][]Sample{hpResult: s("exit-code")}, nil, true},
		{"backup on one node", TemplateHomepage, "Homepage heeft geen recente back-up", nil, map[string][][]Sample{hpAge: {s("-1"), s("3600"), s("900000")}}, false},
		{"old backups only", TemplateHomepage, "Homepage heeft geen recente back-up", nil, map[string][][]Sample{hpAge: {s("-1"), s("100000"), s("900000")}}, true},
		{"no backup at all", TemplateHomepage, "Homepage heeft geen recente back-up", nil, map[string][][]Sample{hpAge: {s("-1"), s("-1")}}, true},
		{"storage works", "ClusterForge Linux-node", "Nodes kunnen niet in SeaweedFS schrijven en teruglezen", nil, map[string][][]Sample{trip: {s("ok", "ok"), s("ok", "node-b: 401"), s("ok", "ok")}}, false},
		{"one node refused twice", "ClusterForge Linux-node", "Nodes kunnen niet in SeaweedFS schrijven en teruglezen", nil, map[string][][]Sample{trip: {s("ok", "ok"), s("node-b: 401", "node-b: 401")}}, true},
		{"VIP moves in a failover", "ClusterForge database", "VIP van de database staat niet bij de Patroni-leider", nil, map[string][][]Sample{misplace: {s("0", "1", "0", "0"), off}}, false},
		{"VIP on a replica", "ClusterForge database", "VIP van de database staat niet bij de Patroni-leider", nil, map[string][][]Sample{misplace: {on, on, off}}, true},
	} {
		got, ok := evalTrigger(t, c.template, shippedTrigger(t, c.template, c.trigger), now, c.host, c.each)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
}

// The worker belongs on the node with the main VIP alone. One that keeps
// running after the VIP left, or on two nodes at once, is a problem; a
// failover in progress is not.
func TestShippedWorkerPlacement(t *testing.T) {
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	on, off := s("1", "1", "1", "1", "1", "1"), s("0", "0", "0", "0", "0", "0")
	started, stopped := s("1", "1", "0", "0", "0", "0"), s("0", "0", "1", "1", "1", "1")
	const (
		worker, vip = "cf.service.active[cf-homepage-worker]", "cf.vip.main"
		stray       = "De worker van Homepage draait op een node zonder de VIP"
		double      = "De worker van Homepage draait op meer dan één node"
	)
	for _, c := range []struct {
		name, trigger string
		host          map[string][]Sample
		each          map[string][][]Sample
		want          bool
	}{
		{"worker on the VIP node", stray, map[string][]Sample{worker: on, vip: on}, nil, false},
		{"worker left behind", stray, map[string][]Sample{worker: on, vip: off}, nil, true},
		{"the VIP left two minutes ago", stray, map[string][]Sample{worker: on, vip: stopped}, nil, false},
		{"standby", stray, map[string][]Sample{worker: off, vip: off}, nil, false},
		{"first value", stray, map[string][]Sample{worker: s("1"), vip: s("0")}, nil, false},
		{"one worker", double, nil, map[string][][]Sample{worker: {on, off, off}}, false},
		{"two workers", double, nil, map[string][][]Sample{worker: {on, on, off}}, true},
		{"worker moves in a failover", double, nil, map[string][][]Sample{worker: {stopped, started, off}}, false},
		{"second worker for two minutes", double, nil, map[string][][]Sample{worker: {on, started, off}}, false},
	} {
		got, ok := evalTrigger(t, TemplateHomepage, shippedTrigger(t, TemplateHomepage, c.trigger), now, c.host, c.each)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	// An application without a worker has neither rule.
	for _, st := range appTemplates("ClusterForge Linux-node", "ClusterForge database") {
		for _, tr := range st.triggers {
			if st.input.Name == TemplateVaultX && strings.Contains(tr.Name, "worker") {
				t.Errorf("%s has %q", st.input.Name, tr.Name)
			}
		}
	}
}

// The dump items look at the cluster of the host, and the VIP item compares
// the leader with the node that carries the VIP.
func TestDBClusterItems(t *testing.T) {
	now := time.Now()
	cl, other, off := uuid.New(), uuid.New(), uuid.New()
	ago := func(h float64) *time.Time { x := now.Add(-time.Duration(h * float64(time.Hour))); return &x }
	leader, replica := uuid.New(), uuid.New()
	ka := &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.155"}}
	facts := map[uuid.UUID]*protocol.Facts{
		leader:  {Keepalived: ka, Interfaces: []protocol.Interface{{Name: "eth0", Addresses: []string{"192.0.2.11/24"}}}},
		replica: {Keepalived: ka, Interfaces: []protocol.Interface{{Name: "eth0", Addresses: []string{"192.0.2.12/24", "192.0.2.155/32"}}}},
	}
	const primary = `max by (node_id) (node_db_primary{engine="postgresql"})`
	r := &builtinRun{s: &Service{}, now: now, factsCache: facts, dumpsDone: true, errs: map[string]error{},
		dumps: []DBDump{
			{ClusterID: cl, Database: "app", Latest: ago(5)}, {ClusterID: cl, Database: "old", Latest: ago(30), Stale: true},
			{ClusterID: cl, Database: "broken", Latest: ago(20), Failed: true}, {ClusterID: cl, Database: "new"},
			{ClusterID: other, Database: "x", Latest: ago(1)}, {ClusterID: off, Database: "y", Off: true},
		},
		dbVIPs: map[uuid.UUID]string{cl: "192.0.2.155", other: ""},
		prom:   map[string]promResult{primary: {v: map[string]float64{leader.String(): 1, replica.String(): 0}}}}
	r.s.metrics = metrics.NewClient("http://192.0.2.1") // never asked: the answer is in prom
	check := func(cluster, node uuid.UUID, key, want string) {
		t.Helper()
		if got, err := r.value(&engHost{nodeID: &node, clusterID: &cluster}, key); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	check(cl, leader, "cf.db.dump.bad", "2")
	check(cl, leader, "cf.db.dump.missing", "1")
	check(cl, leader, "cf.db.dump.age", "30")
	check(cl, leader, "cf.db.dump.list", "mislukt: broken; te oud: old; geen dump: new")
	check(other, leader, "cf.db.dump.bad", "0")
	if _, err := r.value(&engHost{nodeID: &leader, clusterID: &off}, "cf.db.dump.bad"); naReason(err) == "" {
		t.Errorf("dumps turned off: %v", err)
	}
	// The VIP is on the replica: both nodes say so.
	check(cl, leader, "cf.db.vip.misplaced", "1")
	check(cl, replica, "cf.db.vip.misplaced", "1")
	facts[leader].Interfaces, facts[replica].Interfaces = facts[replica].Interfaces, facts[leader].Interfaces
	check(cl, leader, "cf.db.vip.misplaced", "0")
	check(cl, replica, "cf.db.vip.misplaced", "0")
	if _, err := r.value(&engHost{nodeID: &leader, clusterID: &other}, "cf.db.vip.misplaced"); naReason(err) == "" {
		t.Errorf("no VIP: %v", err)
	}
}

func TestAgentNA(t *testing.T) {
	for _, c := range []struct {
		key  string
		v    protocol.ItemValue
		want bool
	}{
		{"cf.keepalived.state[VI_1]", protocol.ItemValue{Error: "item wordt niet ondersteund"}, true},
		{"custom.key", protocol.ItemValue{Error: "item wordt niet ondersteund"}, false},
		{"cf.seaweed.roundtrip", protocol.ItemValue{Error: "no storage", NotApplicable: true}, true},
		{"cf.http.local[80,/]", protocol.ItemValue{Value: "200"}, false},
	} {
		if got := agentNA(c.key, c.v); (got != "") != c.want {
			t.Errorf("%s %+v: %q", c.key, c.v, got)
		}
	}
}
