package monitor

import (
	"strings"
	"testing"
	"time"
)

// An agent that keeps many connections open for five minutes alerts and
// says where they go; a short peak, such as a scan, does not.
func TestAgentConnectionsRule(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	rule := shippedTrigger(t, ln, "Agent heeft veel verbindingen open")
	if *rule.Severity != 3 || shippedMacro(ln, "{$AGENT.CONNECTIONS.MAX}") != "100" {
		t.Errorf("severity %d, macro %q", *rule.Severity, shippedMacro(ln, "{$AGENT.CONNECTIONS.MAX}"))
	}
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	const top = "127.0.0.1:9000 980×, 192.0.2.10:4222 1×"
	for _, c := range []struct {
		name   string
		values []string
		macros map[string]string
		want   bool
	}{
		{"a leak", []string{"981", "975", "969", "963", "957"}, nil, true},
		{"normal use", []string{"3", "4", "3", "3", "5"}, nil, false},
		{"at the limit", []string{"100", "100", "100", "100", "100"}, nil, false},
		{"a peak", []string{"3", "400", "400", "3", "3"}, nil, false},
		{"just started", []string{"400"}, nil, false},
		{"a higher limit on the host", []string{"400", "400", "400", "400", "400"}, map[string]string{"{$AGENT.CONNECTIONS.MAX}": "500"}, false},
	} {
		fired, known, shown := nodeRule(t, rule.Expression, now, map[string][]Sample{
			agentConnsKey:    series(now, time.Minute, c.values...),
			agentConnsTopKey: series(now, time.Minute, top),
		}, c.macros)
		if !known || fired != c.want {
			t.Errorf("%s: fired %v (known %v), want %v", c.name, fired, known, c.want)
		}
		// nodeRule shows every number as seconds; the destinations count here.
		if c.want && !strings.HasSuffix(shown, "; "+top) {
			t.Errorf("%s: the problem shows %q", c.name, shown)
		}
	}
}
