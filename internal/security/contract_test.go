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
	got := keys(ContractDrafts(open, plan))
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
	if ds := ContractDrafts(safe, plan[2:]); len(ds) != 0 {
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
	got = keys(ContractDrafts(nil, lan))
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
	if ds := ContractDrafts(mount, nil); len(ds) != 0 {
		t.Fatalf("mount only: %v", keys(ds))
	}
	if ds := ContractDrafts(nil, nil); len(ds) != 0 {
		t.Fatalf("nothing: %v", keys(ds))
	}
}
