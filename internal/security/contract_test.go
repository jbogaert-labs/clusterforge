package security

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestContractDrafts(t *testing.T) {
	open := &protocol.SeaweedFacts{Processes: []protocol.SeaweedProcess{{Role: "master"}, {Role: "volume"}, {Role: "filer"}, {Role: "mount"}}}
	keys := func(ds []Draft) []string {
		var out []string
		for _, d := range ds {
			out = append(out, d.Key+"/"+d.Severity)
		}
		return out
	}
	// SeaweedFS without keys, and a plan that lets containers reach etcd,
	// the volume server (in a range) and Patroni (allowed: read only).
	plan := []contractEntry{
		{Proto: "tcp", Port: "2379", Class: "containers", State: "open"},
		{Proto: "tcp", Port: "8000:8100", Class: "containers", State: "open"},
		{Proto: "tcp", Port: "8008", Class: "containers", State: "open"},
		{Proto: "tcp", Port: "9333", Class: "cluster", State: "open"},
		{Proto: "tcp", Port: "8888", Class: "containers", State: "closed"},
	}
	got := keys(ContractDrafts(open, plan, nil))
	want := []string{"seaweedfs-noauth/kritiek", "containers-2379/hoog", "containers-8080/hoog", "containers-8081/hoog"}
	if len(got) != len(want) {
		t.Fatalf("drafts: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("drafts: %v, want %v", got, want)
		}
	}
	// With security.toml and a clean plan nothing is left; a node that
	// only mounts is no SeaweedFS server.
	safe := &protocol.SeaweedFacts{Processes: open.Processes, Configs: []protocol.SeaweedConfig{{Kind: "security", JWT: true}}}
	if ds := ContractDrafts(safe, plan[2:], nil); len(ds) != 0 {
		t.Fatalf("safe node: %v", keys(ds))
	}
	// Security review CF-04, CF-16: internal ports open to the LAN.
	lan := []contractEntry{
		{Proto: "tcp", Port: "4567", Class: "lan", State: "open"},
		{Proto: "tcp", Port: "9428", Class: "any", State: "open"},
		{Proto: "tcp", Port: "8428", Class: "lan", State: "open", Label: "ClusterForge VictoriaMetrics"},
		{Proto: "tcp", Port: "8428", Class: "lan", State: "open"},
		{Proto: "tcp", Port: "2379", Class: "cluster", State: "open"},
		{Proto: "tcp", Port: "4444", Class: "lan", State: "closed"},
	}
	got = keys(ContractDrafts(nil, lan, nil))
	want = []string{"lan-4567/middel", "lan-9428/middel", "lan-8428/middel"}
	if len(got) != len(want) {
		t.Fatalf("lan drafts: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("lan drafts: %v, want %v", got, want)
		}
	}
	mount := &protocol.SeaweedFacts{Processes: []protocol.SeaweedProcess{{Role: "mount"}}}
	if ds := ContractDrafts(mount, nil, nil); len(ds) != 0 {
		t.Fatalf("mount only: %v", keys(ds))
	}
	if ds := ContractDrafts(nil, nil, nil); len(ds) != 0 {
		t.Fatalf("nothing: %v", keys(ds))
	}
}

// Security review CF-29: the plan protects the contract only when it is
// managed, applied and the firewall is on.
func TestContractFirewallActive(t *testing.T) {
	plan := []contractEntry{{Proto: "tcp", Port: "2379", Class: "cluster", State: "open"}}
	for _, tc := range []struct {
		fw   *contractFirewall
		want bool
	}{
		{&contractFirewall{Mode: "managed", Active: true}, false},
		{&contractFirewall{Mode: "preview", Active: true}, true},
		{&contractFirewall{Mode: "managed", Pending: true, Active: true}, true},
		{&contractFirewall{Mode: "managed"}, true},
		{nil, false},
	} {
		got := false
		for _, d := range ContractDrafts(nil, plan, tc.fw) {
			if d.Key == "firewall-inactive" {
				got = true
			}
		}
		if got != tc.want {
			t.Errorf("%+v: finding %v, want %v", tc.fw, got, tc.want)
		}
	}
	// A node without contract services gets no finding.
	web := []contractEntry{{Proto: "tcp", Port: "443", Class: "any", State: "open"}}
	if ds := ContractDrafts(nil, web, &contractFirewall{Mode: "preview"}); len(ds) != 0 {
		t.Fatalf("web node: %v", ds)
	}
}

// Security review CF-29: a listening service on a port the managed plan
// closes is not "expected", and cluster stores count as database ports.
func TestExpectedPortClosedByPlan(t *testing.T) {
	kn := &knownNode{
		listen:  map[string]string{"tcp/9428": "victoria-logs", "tcp/22": "sshd"},
		plan:    []planEntry{{Proto: "tcp", Port: "9428", State: "closed"}, {Proto: "tcp", Port: "22", State: "open"}},
		managed: true,
	}
	if rp := expectedPort(kn, "tcp", 9428); rp.Known != "dicht" || rp.Process != "victoria-logs" {
		t.Fatalf("closed and listening: %+v", rp)
	}
	if rp := expectedPort(kn, "tcp", 22); rp.Known != "luistert" {
		t.Fatalf("open and listening: %+v", rp)
	}
	kn.managed = false
	if rp := expectedPort(kn, "tcp", 9428); rp.Known != "luistert" {
		t.Fatalf("preview plan: %+v", rp)
	}
	for _, p := range []int{8428, 9428, 4567, 9333} {
		if _, ok := dbPorts[p]; !ok {
			t.Errorf("port %d missing from dbPorts", p)
		}
	}
}
