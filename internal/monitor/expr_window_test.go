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

// The same for a cluster: right after a start no node has a full window,
// and that is not a cluster without nodes. A count over the nodes is
// unknown then, so a problem that is open stays open instead of closing
// and coming back a few minutes later.
func TestForeachAfterStart(t *testing.T) {
	now := time.Now()
	down := []Sample{{At: now, Value: "0"}}
	each := func(string) [][]Sample { return [][]Sample{down, down, down} }
	none := func(string) ([]Sample, bool) { return nil, false }
	for _, c := range []struct {
		expr    string
		since   time.Duration
		ok, res bool
	}{
		// The guard "at least two nodes say so" used to be a known no.
		{"max(max_foreach(/T/up,3m))=0 and count(max_foreach(/T/up,3m))>=2", time.Minute, false, false},
		{"max(max_foreach(/T/up,3m))=0 and count(max_foreach(/T/up,3m))>=2", 5 * time.Minute, true, true},
		{"count(count_foreach(/T/up,3m),\"gt\",0)=0", time.Minute, false, false},
		{"count(count_foreach(/T/up,3m),\"gt\",0)=0", 5 * time.Minute, true, false},
		{"sum(count_foreach(/T/up,3m))=0", time.Minute, false, false},
		// A number of values and the last value need no time to pass.
		{"count(count_foreach(/T/up,#1),\"gt\",0)=3", time.Minute, true, true},
		{"count(last_foreach(/T/up))=3", time.Minute, true, true},
		{"count(last_foreach(/T/up,3m))=3", time.Minute, true, true},
		// A part that is known decides as before.
		{"count(count_foreach(/T/up,3m))>=2 and count(last_foreach(/T/up))=0", time.Minute, true, false},
		{"count(count_foreach(/T/up,3m))>=2 or count(last_foreach(/T/up))=3", time.Minute, true, true},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		res, _, ok := e.EvalEach(now, now.Add(-c.since), none, each, nil, nil)
		if ok != c.ok || (ok && res != c.res) {
			t.Errorf("%s, %v after the start: %v (known %v), want %v (known %v)", c.expr, c.since, res, ok, c.res, c.ok)
		}
	}
}
