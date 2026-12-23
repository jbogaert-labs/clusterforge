package monitor

import (
	"testing"
	"time"
)

// A container whose health check keeps failing, or that Docker starts again
// and again, raises a problem on its node; a single bad check or one
// restart does not.
func TestShippedContainerHealth(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) } // the newest value first
	const (
		unhealthy, restarting, restarts = "cf.docker.health[unhealthy]", "cf.docker.health[restarting]", "cf.docker.health[restarts]"
		sick, loop                      = "Container is niet gezond", "Container blijft herstarten"
	)
	zero := s("0", "0", "0", "0", "0", "0")
	for _, c := range []struct {
		name, trigger string
		hist          map[string][]Sample
		want          bool
	}{
		{"all healthy", sick, map[string][]Sample{unhealthy: zero}, false},
		{"unhealthy for five minutes", sick, map[string][]Sample{unhealthy: s("1", "1", "2", "1", "1", "1")}, true},
		{"one failed check", sick, map[string][]Sample{unhealthy: s("1", "0", "0", "0", "0", "0")}, false},
		{"healthy again", sick, map[string][]Sample{unhealthy: s("0", "1", "1", "1", "1", "1")}, false},
		{"nothing restarts", loop, map[string][]Sample{restarting: zero, restarts: zero}, false},
		{"stuck in a restart loop", loop, map[string][]Sample{restarting: s("1", "1", "1", "1"), restarts: zero}, true},
		{"one restart", loop, map[string][]Sample{restarting: s("0", "1", "0", "0"), restarts: s("0", "1", "0", "0")}, false},
		{"restarts every few minutes", loop, map[string][]Sample{restarting: zero, restarts: s("1", "0", "0", "1", "0", "0", "1", "0")}, true},
	} {
		got, ok := evalTrigger(t, ln, shippedTrigger(t, ln, c.trigger), now, c.hist, nil)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	// The counter of restarts is kept as the change since the last time.
	for _, st := range shippedTemplates() {
		if st.input.Name != ln {
			continue
		}
		for _, it := range st.items {
			if it.Key == restarts && (it.Type != "agent" || len(it.Preprocessing) != 1 || it.Preprocessing[0].Type != "SIMPLE_CHANGE") {
				t.Errorf("%s: %+v", it.Key, it)
			}
		}
	}
}
