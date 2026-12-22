package monitor

import (
	"testing"
	"time"
)

// Right after a start the history holds only the values since then: a
// window over more time than that is unknown, not the average of one
// spike.
func TestWindowAfterStart(t *testing.T) {
	now := time.Now()
	hist := func(string) ([]Sample, bool) { return []Sample{{At: now, Value: "99"}}, true }
	for _, c := range []struct {
		expr    string
		since   time.Duration
		ok, res bool
	}{
		{"avg(/H/cpu,10m)>90", 2 * time.Minute, false, false},
		{"max(/H/cpu,10m)>90", 2 * time.Minute, false, false},
		{"count(/H/cpu,10m)<3", 2 * time.Minute, false, false},
		{"avg(/H/cpu,#1)>90", 2 * time.Minute, true, true},
		{"last(/H/cpu)>90", 2 * time.Minute, true, true},
		{"avg(/H/cpu,10m)>90", 20 * time.Minute, true, true},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		res, _, ok := e.Eval(now, now.Add(-c.since), hist, nil)
		if ok != c.ok || (ok && res != c.res) {
			t.Errorf("%s after %v: %v %v", c.expr, c.since, res, ok)
		}
	}
}
