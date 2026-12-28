package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestNATSDown: cf.mon.nats.down says whether the NATS of the server
// works. In a cluster only the node with the main VIP reports it, so that
// the problem shows once.
func TestNATSDown(t *testing.T) {
	s := NewService(nil, events.NewWriter(nil, nil), nil)
	ctx, now := context.Background(), time.Now()
	node := uuid.New()
	alone := &engHost{id: uuid.New(), name: "cf1", nodeID: &node}
	const key = "cf.mon.nats.down"

	// A server that does not say how its NATS is doing: the item does not
	// apply, which is not a failed check.
	var na notApplicable
	if v, err := s.newBuiltinRun(ctx, now).value(alone, key); !errors.As(err, &na) {
		t.Fatalf("without the bus: %q %v", v, err)
	}

	healthy := true
	s.SetBusHealth(func() bool { return healthy })
	for _, want := range []string{"0", "1"} {
		if v, err := s.newBuiltinRun(ctx, now).value(alone, key); err != nil || v != want {
			t.Fatalf("healthy %v: %q %v, want %s", healthy, v, err, want)
		}
		// A host that is not a node of ClusterForge gives the same.
		if v, err := s.newBuiltinRun(ctx, now).value(&engHost{id: uuid.New(), name: "switch"}, key); err != nil || v != want {
			t.Fatalf("healthy %v, host without a node: %q %v, want %s", healthy, v, err, want)
		}
		healthy = false
	}

	// NATS is down and the server runs on the node with the main VIP.
	cluster, standby := uuid.New(), uuid.New()
	on := func(addrs ...string) *protocol.Facts {
		return &protocol.Facts{Keepalived: &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.154/24"}},
			Interfaces: []protocol.Interface{{Name: "eth0", Up: true, Addresses: append([]string{"192.0.2.10/24"}, addrs...)}}}
	}
	for _, c := range []struct {
		name string
		node uuid.UUID
		want string
	}{{"main", node, "1"}, {"standby", standby, "0"}} {
		r := s.newBuiltinRun(ctx, now)
		r.vipCache = map[uuid.UUID]*clusterVIPs{cluster: {main: "192.0.2.154", nodes: []uuid.UUID{node, standby}}}
		r.factsCache = map[uuid.UUID]*protocol.Facts{node: on("192.0.2.154/32"), standby: on()}
		h := &engHost{id: uuid.New(), name: c.name, nodeID: &c.node, clusterID: &cluster}
		if v, err := r.value(h, key); err != nil || v != c.want {
			t.Errorf("%s: %q %v, want %s", c.name, v, err, c.want)
		}
	}
}

// TestShippedNATSProblem runs the self-monitoring on a ClusterForge node
// while NATS goes down: one problem after three minutes, the proxy that
// falls silent with it stays below it, and both sort themselves out when
// NATS is back.
func TestShippedNATSProblem(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('cf1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	raw, _ := json.Marshal(protocol.Facts{Hostname: "cf1", Virtualization: "kvm"})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, raw)
	exec(`INSERT INTO mon_proxies (name, hostname, address, version, started_at, last_seen, logs_ok, stats)
		VALUES ('cf1', 'cf1', '192.0.2.20', 'x', now(), now(), true,
		'{"checks": 5, "failures": 0, "nats_pending": 0, "metrics_disk": {"data": 100, "free": 400000000000}, "logs_disk": {"data": 100, "free": 400000000000}}')`)

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	healthy := true
	s.SetBusHealth(func() bool { return healthy })
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := hosts[0].ID
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge zelfbewaking" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	const nats, proxy = "NATS van ClusterForge werkt niet", "Monitoringproxy meldt zich niet"
	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	// step runs the engine for some minutes and gives the open problems by
	// name.
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			exec(`UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, node, now)
			if healthy {
				// The proxy reports through NATS.
				exec(`UPDATE mon_proxies SET last_seen = now()`)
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
			out[p.Name] = p
		}
		return out
	}

	if open := step(5); len(open) != 0 {
		t.Fatalf("while everything works: %+v", open)
	}
	// NATS goes down, and the proxy is not heard any more.
	healthy = false
	exec(`UPDATE mon_proxies SET last_seen = now() - interval '1 hour'`)
	if open := step(2); len(open) != 0 {
		t.Fatalf("after two minutes: %+v", open)
	}
	open := step(4)
	if p, ok := open[nats]; !ok || p.Severity != 4 || p.Suppressed != "" {
		t.Fatalf("no problem for NATS after six minutes: %+v", open)
	}
	// The proxy that fell silent is what follows from it.
	if p, ok := open[proxy]; ok && p.Suppressed == "" {
		t.Errorf("the proxy alerts next to NATS: %+v", p)
	}
	// NATS is back and the proxy reports again: nothing stays open.
	healthy = true
	if open := step(5); len(open) != 0 {
		t.Fatalf("after NATS came back: %+v", open)
	}
	// A proxy that stays silent while NATS works is a problem of its own.
	exec(`UPDATE mon_proxies SET last_seen = now() - interval '1 hour'`)
	healthy = false // only so that step leaves last_seen alone
	s.SetBusHealth(func() bool { return true })
	if p, ok := step(5)[proxy]; !ok || p.Suppressed != "" {
		t.Fatalf("no problem for a silent proxy: %+v", p)
	}
}
