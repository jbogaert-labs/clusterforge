package publish

import (
	"strings"
	"testing"
)

// The plan names the target and every NPM node with its address, so the
// firewall rule can allow all of them, not only the node with the VIP.
func TestReachNeed(t *testing.T) {
	nodes := []nodeRow{{Hostname: "npm-01", PrimaryIP: "10.42.0.11", VIPs: []string{"10.42.0.10"}}, {Hostname: "npm-02", PrimaryIP: "10.42.0.12"}}
	got := reachNeed(nodes, "strike.example.com", "10.42.5.20", 8090)
	for _, want := range []string{"strike.example.com", "10.42.5.20 poort 8090 (TCP)", "npm-01 (10.42.0.11)", "npm-02 (10.42.0.12)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if reachNeed(nodes, "x.example.com", "", 80) != "" || reachNeed(nil, "x.example.com", "10.42.5.20", 80) != "" {
		t.Error("line without a target or without nodes")
	}
}
