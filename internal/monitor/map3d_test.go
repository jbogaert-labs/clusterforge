package monitor

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// Map3D puts hosts and devices on the layer of their network (VLAN from
// network discovery, else a subnet rule, else the /24), links cluster
// members, proxies and firewalls, and carries the worst open problem.
func TestMap3D(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'database', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO nodes (hostname, cluster_id, role, primary_ip) VALUES ('db-01', $1, 'galera', '192.0.2.11'), ('db-02', $1, 'galera', '192.0.2.12')`, cluster)
	sw, err := s.CreateHost(ctx, admin, HostInput{Name: "switch", Address: "198.51.100.2", Mode: "cf", Tags: []Tag{{Tag: "team", Value: "net"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateHost(ctx, admin, HostInput{Name: "web", Address: "web.example.org", Mode: "cf"}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO mon_net_devices (firewall, mac, interface, ip, vlan, cidr, vendor, hostname, last_seen)
		VALUES ('fw', 'aa:aa:aa:aa:aa:01', 'vlan10', '192.0.2.50', 10, '192.0.2.0/24', 'Printer Co', 'printer', now()),
		       ('fw', 'aa:aa:aa:aa:aa:02', 'vlan10', '192.0.2.11', 10, '192.0.2.0/24', '', 'db-01', now()),
		       ('fw', 'aa:aa:aa:aa:aa:03', 'vlan10', '192.0.2.60', 10, '192.0.2.0/24', '', 'old', now() - interval '30 days')`)
	var rule uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO mon_subnet_rules (name, cidr) VALUES ('lab', '198.51.100.0/25') RETURNING id`).Scan(&rule); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO mon_subnet_found (rule_id, ip, snmp_name, up) VALUES ($1, '198.51.100.9', 'ups', true), ($1, '198.51.100.2', '', true)`, rule)
	exec(`INSERT INTO mon_proxies (name, hostname, address, version, started_at, last_seen, logs_ok, stats, networks)
		VALUES ('cf-01', 'cf-01', '192.0.2.5', '1.0', now(), now(), true, '{}', '{192.0.2.0/24}')`)
	exec(`INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'Poort down', 4), ($1, 'Traag', 2)`, sw.ID)
	exec(`INSERT INTO mon_problems (cluster_id, name, severity) VALUES ($1, 'Geen quorum', 5)`, cluster)

	m, err := s.Map3D(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]Map3DNode{}
	for _, n := range m.Nodes {
		nodes[n.ID] = n
	}
	layers := map[string]Map3DLayer{}
	for _, l := range m.Layers {
		layers[l.ID] = l
	}
	vlan10, lab := layers["net:192.0.2.0/24"], layers["net:198.51.100.0/25"]
	if len(m.Layers) != 2 || vlan10.VLAN == nil || *vlan10.VLAN != 10 || vlan10.Hosts != 2 || vlan10.Devices != 1 || lab.Hosts != 1 || lab.Devices != 1 || lab.Severity != 4 {
		t.Fatalf("layers: %+v", m.Layers)
	}
	if m.Layers[0].ID != "net:192.0.2.0/24" {
		t.Errorf("layer order: %+v", m.Layers)
	}
	count := map[string]int{}
	for _, n := range m.Nodes {
		count[n.Kind]++
	}
	// db-01, db-02, switch, web; printer and ups (db-01 and the switch are
	// hosts, the old device is stale); one cluster, proxy and firewall.
	if count[Map3DHost] != 4 || count[Map3DDevice] != 2 || count[Map3DCluster] != 1 || count[Map3DProxy] != 1 || count[Map3DFirewall] != 1 || count[Map3DNetwork] != 2 {
		t.Fatalf("kinds: %v", count)
	}
	if n := nodes["host:"+sw.ID.String()]; n.Severity != 4 || n.Problems != 2 || n.Layer != lab.ID {
		t.Errorf("switch: %+v", n)
	}
	if n := nodes["cluster:"+cluster.String()]; n.Severity != 5 || n.Label != "database" {
		t.Errorf("cluster: %+v", n)
	}
	if n := nodes["device:192.0.2.50"]; n.Label != "printer" || n.Detail != "Printer Co" || n.Layer != vlan10.ID {
		t.Errorf("printer: %+v", n)
	}
	for _, n := range m.Nodes {
		if n.Kind == Map3DHost && n.Label == "web" && n.Layer != "" {
			t.Errorf("a name has no layer: %+v", n)
		}
		if n.Kind == Map3DHost && n.Label != "web" && n.Severity == 0 {
			t.Errorf("no problem reads as severity 0: %+v", n)
		}
	}
	links := map[string]int{}
	for _, l := range m.Links {
		links[l.Kind]++
	}
	if links["member"] != 5 || links["cluster"] != 2 || links["proxy"] != 1 || links["gateway"] != 1 {
		t.Errorf("links: %v", links)
	}

	// A user limited to the team tag sees the switch and its layer only.
	sc := &Scope{HostTags: []Tag{{Tag: "team", Value: "net"}}, restricted: true}
	lim, err := s.Map3D(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	if len(lim.Nodes) != 2 || len(lim.Layers) != 1 {
		t.Fatalf("restricted: %+v", lim)
	}
}
