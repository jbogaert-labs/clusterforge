package monitor

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestMergeNetSet(t *testing.T) {
	v10 := 10
	set := NetSet{
		Nets: []NetNet{{Interface: "vlan01", VLAN: &v10, CIDR: "192.0.2.0/24"}},
		Own:  []string{"02:00:00:00:00:01"},
		Devices: []NetSeen{
			{MAC: "02:00:00:00:00:01", IP: "192.0.2.1", Interface: "vlan01", Source: "arp"},
			{MAC: "aa:00:00:00:00:01", IP: "192.0.2.10", Interface: "vlan01", Vendor: "Acme", Source: "arp"},
			{MAC: "aa:00:00:00:00:01", IP: "2001:db8::10", Interface: "vlan01", Source: "ndp"},
			{MAC: "aa:00:00:00:00:01", IP: "192.0.2.10", Interface: "vlan01", Hostname: "cam1", Source: "lease"},
			{MAC: "aa:00:00:00:00:02", IP: "192.0.2.11", Interface: "vlan01", Source: "arp"},
			{MAC: "aa:00:00:00:00:03", IP: "192.0.2.11", Interface: "vlan01", Source: "arp"},
			{MAC: "aa:00:00:00:00:04", IP: "192.0.2.12", Source: "lease"},
		},
	}
	rows, conflicts := mergeNetSet(set)
	if len(rows) != 4 {
		t.Fatalf("rows: %+v", rows)
	}
	r := rows[0]
	if r.ip != "192.0.2.10" || r.vendor != "Acme" || r.hostname != "cam1" || r.cidr != "192.0.2.0/24" || r.vlan == nil || *r.vlan != 10 ||
		len(r.sources) != 3 {
		t.Errorf("merged: %+v", r)
	}
	if rows[3].iface != "vlan01" {
		t.Errorf("lease without interface: %+v", rows[3])
	}
	if len(conflicts) != 1 || conflicts[0].IP != "192.0.2.11" || len(conflicts[0].MACs) != 2 {
		t.Errorf("conflicts: %+v", conflicts)
	}
	if _, err := sweepPrefix("10.0.0.0/16"); err == nil {
		t.Error("/16 sweep accepted")
	}
	if p, err := sweepPrefix("192.0.2.7/24"); err != nil || p.String() != "192.0.2.0/24" {
		t.Errorf("sweep prefix %v %v", p, err)
	}
}

func TestNetDiscovery(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if _, err := s.ScanNetwork(ctx); err == nil {
		t.Fatal("scan without OPNsense must fail")
	}
	var fwNode, srvNode uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, primary_ip) VALUES ('fw1', 'opnsense', '192.0.2.1') RETURNING id`).Scan(&fwNode); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, primary_ip) VALUES ('srv1', 'docker', '192.0.2.50') RETURNING id`).Scan(&srvNode); err != nil {
		t.Fatal(err)
	}
	nets := []NetNet{{Interface: "vlan01", CIDR: "192.0.2.0/24"}, {Interface: "vlan02", CIDR: "198.51.100.0/24"}}
	seen := []NetSeen{
		{MAC: "aa:00:00:00:00:01", IP: "192.0.2.10", Interface: "vlan01", Source: "arp"},
		{MAC: "aa:00:00:00:00:02", IP: "192.0.2.11", Interface: "vlan01", Source: "arp"},
	}
	s.SetNeighbours(func(context.Context) ([]NetSet, error) {
		return []NetSet{{Firewall: "fw", NodeID: fwNode, Nets: nets, Devices: seen}}, nil
	})
	// First scan: the baseline, everything is known.
	res, err := s.ScanNetwork(ctx)
	if err != nil || res.Devices != 2 || res.New != 0 {
		t.Fatalf("first scan: %+v %v", res, err)
	}
	// A new device, a known one in another VLAN, a node and an IP conflict.
	seen = append(seen,
		NetSeen{MAC: "aa:00:00:00:00:09", IP: "192.0.2.99", Interface: "vlan01", Vendor: "Unknown Inc", Source: "arp"},
		NetSeen{MAC: "aa:00:00:00:00:01", IP: "198.51.100.10", Interface: "vlan02", Source: "arp"},
		NetSeen{MAC: "aa:00:00:00:00:50", IP: "192.0.2.50", Interface: "vlan01", Source: "arp"},
		NetSeen{MAC: "aa:00:00:00:00:03", IP: "192.0.2.11", Interface: "vlan01", Source: "arp"},
	)
	if _, err := s.SaveNetSettings(ctx, admin, NetSettings{Sweep: []string{"10.0.0.0/8"}}); err == nil {
		t.Fatal("big sweep accepted")
	}
	if st, err := s.SaveNetSettings(ctx, admin, NetSettings{Sweep: []string{"192.0.2.0/24", "192.0.2.5/24"}}); err != nil || len(st.Sweep) != 1 {
		t.Fatalf("settings: %+v %v", st, err)
	}
	res, err = s.ScanNetwork(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The sweep fails without a proxy, the scan goes on.
	if res.Devices != 6 || res.New != 3 || res.Conflicts != 1 || len(res.Errors) != 1 {
		t.Fatalf("second scan: %+v", res)
	}
	if len(res.Sweeps) != 1 || res.Sweeps[0].Error == "" {
		t.Fatalf("failed sweep not reported: %+v", res.Sweeps)
	}
	v, err := s.Network(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byMAC := map[string]NetDevice{}
	for _, d := range v.Devices {
		byMAC[d.MAC+"/"+d.Interface] = d
	}
	if d := byMAC["aa:00:00:00:00:50/vlan01"]; !d.Known || d.NodeID == nil || *d.NodeID != srvNode || d.NodeName != "srv1" {
		t.Errorf("node device: %+v", d)
	}
	if d := byMAC["aa:00:00:00:00:01/vlan02"]; d.Known || !d.Moved || !d.Online {
		t.Errorf("moved device: %+v", d)
	}
	if d := byMAC["aa:00:00:00:00:09/vlan01"]; d.Known || d.Moved || d.Vendor != "Unknown Inc" {
		t.Errorf("unknown device: %+v", d)
	}
	if len(v.Scans) != 1 || len(v.Scans[0].Conflicts) != 1 || len(v.Scans[0].Nets) != 2 {
		t.Errorf("scans: %+v", v.Scans)
	}

	// The items on the firewall host.
	r := s.newBuiltinRun(ctx, time.Now())
	h := &engHost{name: "fw1", nodeID: &fwNode}
	for key, want := range map[string]string{"net.unknown": "2", "net.moved": "1", "net.ip.conflicts": "1", "net.devices": "6"} {
		got, err := builtins[key].fn(r, h, nil)
		if err != nil || got != want {
			t.Errorf("%s = %q %v, want %s", key, got, err, want)
		}
	}
	if l, _ := netUnknownList(r, h, nil); l == "" {
		t.Error("empty list")
	}
	if a, err := netScanAge(r, h, nil); err != nil || a == "-1" {
		t.Errorf("scan age %q %v", a, err)
	}
	other := uuid.New()
	if n, _ := builtins["net.unknown"].fn(r, &engHost{name: "x", nodeID: &other}, nil); n != "0" {
		t.Errorf("other host sees %s", n)
	}

	// Accept one, then the rest.
	known := true
	name := "Camera"
	d, err := s.SaveNetDevice(ctx, admin, byMAC["aa:00:00:00:00:09/vlan01"].ID, NetDeviceInput{Known: &known, Name: &name})
	if err != nil || !d.Known || d.Name != "Camera" {
		t.Fatalf("save: %+v %v", d, err)
	}
	if n, err := s.AcceptNetDevices(ctx, admin, ""); err != nil || n != 2 {
		t.Fatalf("accept: %d %v", n, err)
	}
	if err := s.DeleteNetDevice(ctx, admin, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNetDevice(ctx, admin, d.ID); err != ErrNotFound {
		t.Fatalf("delete twice: %v", err)
	}
	// Seen again after being forgotten: unknown.
	if res, _ := s.ScanNetwork(ctx); res.New != 1 {
		t.Fatalf("forgotten device not new: %+v", res)
	}
}

// The ping sweep runs without OPNsense, and its result per network (how
// many addresses answered, through which proxy, or why it failed) is kept
// for the page.
func TestNetSweepShown(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	ns, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats")
	}
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	s.SetConn(nc)
	if _, err := nc.Subscribe(SubjectCheck("p1"), func(m *nats.Msg) {
		var req CheckRequest
		_ = json.Unmarshal(m.Data, &req)
		res := CheckResult{Proxy: "p1", Value: "192.0.2.1,192.0.2.7"}
		if req.Key != "net.sweep[192.0.2.0/24]" {
			res = CheckResult{Proxy: "p1", Error: "unexpected " + req.Key}
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.hello(ctx, Hello{Name: "p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveNetSettings(ctx, admin, NetSettings{Sweep: []string{"192.0.2.0/24"}}); err != nil {
		t.Fatal(err)
	}
	// No OPNsense: the scan reports that, but the sweep ran.
	res, err := s.ScanNetwork(ctx)
	if err == nil {
		t.Fatal("scan without OPNsense must report it")
	}
	if len(res.Sweeps) != 1 || res.Sweeps[0].Alive != 2 || res.Sweeps[0].Proxy != "p1" {
		t.Fatalf("sweep result: %+v", res.Sweeps)
	}
	v, err := s.Network(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Sweeps) != 1 || v.Sweeps[0].CIDR != "192.0.2.0/24" || v.Sweeps[0].Alive != 2 || v.Sweeps[0].Error != "" {
		t.Fatalf("page sweeps: %+v", v.Sweeps)
	}
}
