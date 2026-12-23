package monitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The etcd template raises a problem for a member that is not healthy, a
// database that fills up and a leader that keeps changing, and cluster
// problems when no member is healthy or one is missing.
func TestShippedEtcd(t *testing.T) {
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) } // the newest value first
	const (
		health, peers       = "cf.etcd[health]", "cf.etcd[peers.down]"
		changes, pused      = "cf.etcd[leader.changes]", "cf.etcd[db.pused]"
		member, full, flaps = "etcd-lid is niet gezond", "De database van etcd raakt vol", "etcd wisselt vaak van leider"
		dead, missing       = "etcd werkt niet: geen enkel lid is gezond", "etcd mist een lid"
	)
	on, off := s("1", "1", "1", "1", "1", "1"), s("0", "0", "0", "0", "0", "0")
	quarter := func(v string) []Sample { return series(now, 5*time.Minute, v, v, v, v) }
	for _, c := range []struct {
		name, trigger string
		host          map[string][]Sample
		each          map[string][][]Sample
		want          bool
	}{
		{"healthy member", member, map[string][]Sample{health: on}, nil, false},
		{"member down", member, map[string][]Sample{health: off}, nil, true},
		{"one bad answer", member, map[string][]Sample{health: s("0", "1", "1", "1")}, nil, false},
		{"member back", member, map[string][]Sample{health: s("1", "0", "0", "0")}, nil, false},
		{"database half full", full, map[string][]Sample{pused: quarter("50")}, nil, false},
		{"database nearly full", full, map[string][]Sample{pused: quarter("85.5")}, nil, true},
		{"a single peak", full, map[string][]Sample{pused: series(now, 5*time.Minute, "85", "40", "40", "40")}, nil, false},
		{"no leader change", flaps, map[string][]Sample{changes: s("0", "0", "0", "0", "0")}, nil, false},
		{"one failover", flaps, map[string][]Sample{changes: s("0", "1", "0", "0", "0")}, nil, false},
		{"the leader keeps changing", flaps, map[string][]Sample{changes: s("1", "0", "1", "0", "2")}, nil, true},
		{"all members healthy", dead, nil, map[string][][]Sample{health: {on, on, on}}, false},
		{"one member down", dead, nil, map[string][][]Sample{health: {on, off, on}}, false},
		{"no member healthy", dead, nil, map[string][][]Sample{health: {off, off, off}}, true},
		{"the majority came back a minute ago", dead, nil, map[string][][]Sample{health: {s("1", "0", "0", "0"), off, off}}, false},
		{"only one member reports", dead, nil, map[string][][]Sample{health: {off}}, false},
		{"every member reaches the others", missing, nil, map[string][][]Sample{peers: {off, off, off}}, false},
		{"a member is gone", missing, nil, map[string][][]Sample{peers: {on, on}}, true},
		{"a member restarts", missing, nil, map[string][][]Sample{peers: {s("0", "1", "1", "0", "0", "0"), s("0", "1", "0", "0", "0", "0")}}, false},
		{"only one member sees it", missing, nil, map[string][][]Sample{peers: {on, off, off}}, true},
	} {
		got, ok := evalTrigger(t, TemplateEtcd, shippedTrigger(t, TemplateEtcd, c.trigger), now, c.host, c.each)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}

	// The cluster problem without any healthy member stands in for the
	// problem of each member, so it is at least as severe.
	if m, d := shippedTrigger(t, TemplateEtcd, member), shippedTrigger(t, TemplateEtcd, dead); d.Scope != "cluster" || *d.Severity < *m.Severity {
		t.Errorf("severity: member %d, cluster %d (%s)", *m.Severity, *d.Severity, d.Scope)
	}
	// The database template brings etcd along, and the counter of leader
	// changes is kept as the change since the previous measurement.
	for _, st := range shippedTemplates() {
		switch st.input.Name {
		case "ClusterForge database":
			if !slices.Contains(st.input.Linked, TemplateEtcd) {
				t.Errorf("the database template links %v", st.input.Linked)
			}
		case TemplateEtcd:
			for _, it := range st.items {
				if it.Type != "agent" {
					t.Errorf("%s is %s", it.Key, it.Type)
				}
				if it.Key == changes && (len(it.Preprocessing) != 1 || it.Preprocessing[0].Type != "SIMPLE_CHANGE") {
					t.Errorf("%s: preprocessing %+v", it.Key, it.Preprocessing)
				}
			}
		}
	}
}

// TestShippedEtcdProblems runs the shipped etcd template through the engine
// on a cluster of three members: a member that is not healthy raises a
// problem on its node, and when no member is healthy the cluster problem
// stands in for the members.
func TestShippedEtcdProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('db', 'DB', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-1", "db-2", "db-3"} {
		if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ($1, $2, 'db')`, name, cluster); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tplID := map[string]uuid.UUID{}
	for _, tpl := range templates {
		tplID[tpl.Name] = tpl.ID
	}
	// Linking the database template brings etcd along.
	link, err := s.CreateLink(ctx, admin, tplID["ClusterForge database"], LinkInput{ClusterID: &cluster})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range cfg.hosts {
		if !containsID(h.templates, tplID[TemplateEtcd]) {
			t.Fatalf("%s: the database template did not bring etcd: %v", h.name, h.templates)
		}
	}
	// The rest of the test only needs etcd itself.
	if err := s.DeleteLink(ctx, admin, link.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tplID[TemplateEtcd], LinkInput{ClusterID: &cluster}); err != nil {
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
	health := map[string]string{"db-1": "1", "db-2": "1", "db-3": "1"}
	peers := map[string]string{"db-1": "0", "db-2": "0", "db-3": "0"}
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			for h, v := range health {
				s.Record(ctx, hostID[h], "cf.etcd[health]", now, v, "")
				s.Record(ctx, hostID[h], "cf.etcd[peers.down]", now, peers[h], "")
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
			where := p.HostName
			if p.HostID == nil {
				where = p.ClusterName
			}
			out[p.Name+"@"+where] = p
		}
		return out
	}
	if got := step(4); len(got) != 0 {
		t.Fatalf("healthy cluster: %+v", got)
	}

	// The etcd of one member stops: its node gets the problem, and after
	// five minutes the cluster misses a member.
	health["db-2"], peers["db-1"], peers["db-3"] = "0", "1", "1"
	got := step(4)
	if p, ok := got["etcd-lid is niet gezond@db-2"]; !ok || p.Suppressed != "" || len(got) != 1 {
		t.Fatalf("one member down: %+v", got)
	}
	got = step(2)
	if p, ok := got["etcd mist een lid@DB"]; !ok || p.Suppressed != "" || p.ClusterID == nil || len(got) != 2 {
		t.Fatalf("after five minutes: %+v", got)
	}

	// A second member goes: no member answers healthy any more. The
	// cluster problem alerts, the problems of the members stay silent.
	health["db-1"], health["db-3"] = "0", "0"
	got = step(4)
	dead, ok := got["etcd werkt niet: geen enkel lid is gezond@DB"]
	if !ok || dead.Suppressed != "" || dead.Severity != 5 {
		t.Fatalf("no member healthy: %+v", got)
	}
	for _, h := range []string{"db-1", "db-3"} {
		if p, ok := got["etcd-lid is niet gezond@"+h]; !ok || p.Suppressed == "" {
			t.Errorf("%s: the member problem should be covered by the cluster problem: %+v", h, p)
		}
	}

	// Everything comes back: all problems close.
	health = map[string]string{"db-1": "1", "db-2": "1", "db-3": "1"}
	peers = map[string]string{"db-1": "0", "db-2": "0", "db-3": "0"}
	if got = step(6); len(got) != 0 {
		t.Fatalf("recovered: %+v", got)
	}
}
