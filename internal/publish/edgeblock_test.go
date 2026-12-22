package publish

import (
	"strings"
	"testing"
)

func TestWithEdge(t *testing.T) {
	own := "client_max_body_size 50m;"
	on := withEdge(own, true)
	if !strings.HasPrefix(on, edgeBegin+"\n"+edgeRule+"\n"+edgeEnd+"\n") || !strings.HasSuffix(on, own) {
		t.Fatalf("on:\n%s", on)
	}
	if withEdge(on, true) != on {
		t.Error("turning it on twice changed Advanced")
	}
	if off := withEdge(on, false); off != own {
		t.Errorf("off: %q", off)
	}
	if withEdge("", true) != edgeBegin+"\n"+edgeRule+"\n"+edgeEnd+"\n" {
		t.Errorf("empty: %q", withEdge("", true))
	}
	if ownAdvanced(on) != own {
		t.Errorf("own Advanced shows the block: %q", ownAdvanced(on))
	}
}

// Editing the own Advanced keeps the block, and the block cannot be typed
// in by hand.
func TestEdgeKeptOnEdit(t *testing.T) {
	cur := withEdge("proxy_read_timeout 60s;", true)
	got, err := keepSnippet(cur, "proxy_read_timeout 120s;")
	if err != nil || !HasEdgeBlock(got) || !strings.Contains(got, "120s") || strings.Contains(got, "60s") {
		t.Fatalf("%v\n%s", err, got)
	}
	if _, err := keepSnippet(cur, edgeBegin+"\n"+edgeRule+"\n"+edgeEnd); err == nil {
		t.Error("block typed by hand accepted")
	}
}

// Any other change keeps the block on a host that has it.
func TestKeepEdge(t *testing.T) {
	byID := map[int]NPMHost{1: {ID: 1, AdvancedConfig: withEdge("", true)}, 2: {ID: 2, AdvancedConfig: ""}}
	p := Plan{Hosts: []PlannedHost{
		{HostID: 1, Body: map[string]any{"advanced_config": "location /x { return 204; }"}},
		{HostID: 2, Body: map[string]any{"advanced_config": "location /y { return 204; }"}},
	}}
	keepEdge(byID, &p)
	if !HasEdgeBlock(p.Hosts[0].Body["advanced_config"].(string)) {
		t.Error("host with blocking lost it")
	}
	if HasEdgeBlock(p.Hosts[1].Body["advanced_config"].(string)) {
		t.Error("host without blocking got it")
	}
}
