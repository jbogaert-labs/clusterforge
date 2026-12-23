package crowdsec

import "testing"

// A proxy host may only use $cf_blocked once every NPM node that runs
// NPM defines it; otherwise nginx -t would fail on that node.
func TestEdgeReady(t *testing.T) {
	ok := EdgeNode{Supported: true, State: "ok", Ready: true}
	cases := []struct {
		name string
		v    EdgeView
		want string
	}{
		{"off", EdgeView{Nodes: []EdgeNode{ok}}, "off"},
		{"no NPM", EdgeView{Enabled: true}, "no_npm"},
		{"old agent", EdgeView{Enabled: true, Nodes: []EdgeNode{ok, {State: "agent_update"}}}, "agent_update"},
		{"one not ready", EdgeView{Enabled: true, Nodes: []EdgeNode{ok, {Supported: true, State: "error"}}}, "not_ready"},
		{"only skipped", EdgeView{Enabled: true, Nodes: []EdgeNode{{Supported: true, State: "skip"}}}, "not_ready"},
		{"ready", EdgeView{Enabled: true, Nodes: []EdgeNode{ok, {Supported: true, State: "skip"}, ok}}, ""},
	}
	for _, c := range cases {
		got, why := edgeReady(c.v)
		if why != c.want || got != (c.want == "") {
			t.Errorf("%s: got %v %q, want %q", c.name, got, why, c.want)
		}
	}
}
