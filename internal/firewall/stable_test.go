package firewall

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// proxmoxHostInput is a Proxmox VE host as the nightly check saw it:
// rpcbind through socket activation, corosync, the web UI, a few clients
// with ephemeral UDP ports, keepalived peers and units in some order.
func proxmoxHostInput() Input {
	return Input{
		Settings:   testSettings,
		Units:      []string{"pveproxy", "corosync", "rpcbind.socket", "ssh", "keepalived"},
		Keepalived: true,
		Unicast:    []string{"192.0.2.12", "192.0.2.11"},
		Peers:      []string{"192.0.2.11", "192.0.2.12", "192.0.2.13"},
		VIPs:       []string{"192.0.2.10"},
		Ports: []Port{
			{Proto: "tcp", Addr: "0.0.0.0", Port: 22, Process: "sshd", Listening: true},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 111, Process: "systemd", Listening: true},
			{Proto: "udp", Addr: "0.0.0.0", Port: 111, Process: "rpcbind", Listening: true},
			{Proto: "udp", Addr: "192.0.2.11", Port: 5405, Process: "corosync", Listening: true},
			{Proto: "tcp", Addr: "::", Port: 8006, Process: "pveproxy worker", Listening: true},
			{Proto: "tcp", Addr: "::", Port: 3128, Process: "spiceproxy", Listening: true},
			{Proto: "udp", Addr: "0.0.0.0", Port: 41234, Process: "chronyd", Listening: true},
			{Proto: "udp", Addr: "0.0.0.0", Port: 52011, Process: "pvestatd"},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 9100, Process: "node_exporter", Listening: true},
			{Proto: "tcp", Addr: "0.0.0.0", Port: 9100, Process: "node_exporter", Unit: "prometheus-node-exporter"},
			{Proto: "udp", Addr: "0.0.0.0", Port: 51820, Listening: true}, // WireGuard in the kernel
		},
	}
}

func shuffled(in Input, r *rand.Rand) Input {
	out := in
	out.Ports, out.Units, out.Peers, out.Unicast = slices.Clone(in.Ports), slices.Clone(in.Units), slices.Clone(in.Peers), slices.Clone(in.Unicast)
	r.Shuffle(len(out.Ports), func(i, j int) { out.Ports[i], out.Ports[j] = out.Ports[j], out.Ports[i] })
	r.Shuffle(len(out.Units), func(i, j int) { out.Units[i], out.Units[j] = out.Units[j], out.Units[i] })
	r.Shuffle(len(out.Peers), func(i, j int) { out.Peers[i], out.Peers[j] = out.Peers[j], out.Peers[i] })
	r.Shuffle(len(out.Unicast), func(i, j int) { out.Unicast[i], out.Unicast[j] = out.Unicast[j], out.Unicast[i] })
	return out
}

// Two plans for the same node one after the other must be the same, also
// when the agent reports the same things in another order, and when the
// ephemeral ports of clients change between the two.
func TestPlanIsStableBetweenRounds(t *testing.T) {
	in := proxmoxHostInput()
	first := Build(in)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 50 {
		next := shuffled(in, r)
		// The clients got new ephemeral ports in the meantime.
		for j := range next.Ports {
			switch next.Ports[j].Process {
			case "chronyd":
				next.Ports[j].Port = 33000 + i
			case "pvestatd":
				next.Ports[j].Port = 60000 - i
			}
		}
		p := Build(next)
		if p.Hash != first.Hash {
			t.Fatalf("round %d: hash %s, first %s\nfirst: %v\nnow:   %v", i, p.Hash, first.Hash, ruleStrings(first), ruleStrings(p))
		}
		if !slices.Equal(ruleStrings(p), ruleStrings(first)) {
			t.Fatalf("round %d: rules differ", i)
		}
	}
	// The ephemeral client ports are listed as ignored, not opened.
	for _, port := range []string{"41234", "52011"} {
		if e := findEntry(first, "udp", port); e == nil || e.State != "ignored" {
			t.Errorf("udp/%s: %+v", port, e)
		}
	}
	// A kernel socket (no process) in the high range stays.
	if e := findEntry(first, "udp", "51820"); e == nil || e.State != "open" {
		t.Errorf("udp/51820 (WireGuard): %+v", e)
	}
	// The rules come in port order.
	ports := []int{}
	for _, rule := range first.Rules {
		if rule.Port != "" {
			ports = append(ports, portStart(rule.Port))
		}
	}
	if !slices.IsSorted(ports) {
		t.Errorf("rules not in port order: %v", ports)
	}
}

// rpcbind (also through systemd socket activation) and corosync are
// Proxmox cluster software: open for the cluster members, not unknown.
func TestProxmoxClusterSoftwareIsKnown(t *testing.T) {
	p := Build(proxmoxHostInput())
	for _, c := range []struct{ proto, port, software string }{
		{"tcp", "111", "rpcbind"}, {"udp", "111", "rpcbind"}, {"udp", "5405", "Corosync (Proxmox-cluster)"},
	} {
		e := findEntry(p, c.proto, c.port)
		if e == nil || e.Unknown || e.Software != c.software || e.State != "open" {
			t.Fatalf("%s/%s: %+v", c.port, c.proto, e)
		}
		if !slices.Equal(e.From, []string{"192.0.2.11", "192.0.2.12", "192.0.2.13", "192.0.2.10"}) {
			t.Errorf("%s/%s open for %v, want the cluster members", c.port, c.proto, e.From)
		}
	}
	for _, w := range p.Warnings {
		if slices.Contains([]string{"111/tcp", "111/udp", "5405/udp"}, w[:min(len(w), 8)]) {
			t.Errorf("warning for known software: %s", w)
		}
	}
	// Without known cluster members corosync must not be closed: that
	// would break the Proxmox cluster. It falls back to the LAN.
	in := proxmoxHostInput()
	in.Peers, in.VIPs, in.Unicast, in.Keepalived = nil, nil, nil, false
	in.Units = slices.DeleteFunc(in.Units, func(u string) bool { return u == "keepalived" })
	lone := Build(in)
	if e := findEntry(lone, "udp", "5405"); e == nil || e.State != "open" || !slices.Equal(e.From, testSettings.LAN) {
		t.Errorf("corosync without known members: %+v", e)
	}
	if !slices.ContainsFunc(lone.Warnings, func(w string) bool { return strings.Contains(w, "clustergroep") }) {
		t.Errorf("no hint to group the Proxmox hosts: %v", lone.Warnings)
	}
	if slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, "clustergroep") }) {
		t.Errorf("group hint while the host has members: %v", p.Warnings)
	}
	// On an NFS server the clients need the portmapper: 111 stays LAN.
	nfs := Build(Input{Settings: testSettings, Units: []string{"nfs-server", "rpcbind"}, Peers: []string{"192.0.2.11"},
		Ports: []Port{{Proto: "tcp", Addr: "0.0.0.0", Port: 111, Process: "rpcbind", Listening: true}}})
	if e := findEntry(nfs, "tcp", "111"); e == nil || e.State != "open" || !slices.Equal(e.From, testSettings.LAN) {
		t.Errorf("NFS server 111/tcp: %+v", e)
	}
}

// The "plan keeps changing" message is cleared once its hour is over.
func TestLoopErrorIsCleared(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	s := NewService(pool, ev, jobs.NewRunner(pool, ev, log), newFakeBus(), log)
	id := seed(t, pool, "host1", "192.0.2.10", nil, protocol.FirewallSince, "ssh")
	if _, err := pool.Exec(ctx, `INSERT INTO firewall_nodes (node_id, mode, apply_error, apply_failed_at) VALUES ($1, 'off', $2, now() - interval '2 hours')`, id, loopError); err != nil {
		t.Fatal(err)
	}
	other := seed(t, pool, "host2", "192.0.2.11", nil, protocol.FirewallSince, "ssh")
	if _, err := pool.Exec(ctx, `INSERT INTO firewall_nodes (node_id, mode, apply_error, apply_failed_at) VALUES ($1, 'off', 'ufw: kapot', now() - interval '2 hours')`, other); err != nil {
		t.Fatal(err)
	}
	fresh := seed(t, pool, "host3", "192.0.2.12", nil, protocol.FirewallSince, "ssh")
	if _, err := pool.Exec(ctx, `INSERT INTO firewall_nodes (node_id, mode, apply_error, apply_failed_at) VALUES ($1, 'off', $2, now() - interval '10 minutes')`, fresh, loopError); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now() }
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	for nid, want := range map[any]string{id: "", other: "ufw: kapot", fresh: loopError} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT apply_error FROM firewall_nodes WHERE node_id = $1`, nid).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("node %v: apply_error %q, want %q", nid, got, want)
		}
	}
}
