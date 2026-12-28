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

// find() looks at every value within its period, not only at the last one.
func TestFindWindow(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration, v string) Sample { return Sample{At: now.Add(-d), Value: v} }
	hists := map[string][]Sample{
		"log":   {ago(time.Minute, "all fine"), ago(4*time.Minute, "disk error 5"), ago(20*time.Minute, "fatal")},
		"code":  {ago(time.Minute, "200"), ago(4*time.Minute, "503"), ago(20*time.Minute, "404")},
		"empty": {},
	}
	hist := func(key string) ([]Sample, bool) { h, ok := hists[key]; return h, ok }
	for _, c := range []struct {
		expr    string
		since   time.Duration
		ok, res bool
	}{
		// Without a period: the last value only.
		{`find(/H/log,,"like","error")=1`, time.Hour, true, false},
		{`find(/H/log,,"like","fine")=1`, time.Hour, true, true},
		{`find(/H/log)=1`, time.Hour, true, true},
		// A period in time: the value of four minutes ago counts, the one
		// of twenty minutes ago does not.
		{`find(/H/log,10m,"like","error")=1`, time.Hour, true, true},
		{`find(/H/log,10m,"like","fatal")=1`, time.Hour, true, false},
		{`find(/H/log,30m,"like","fatal")=1`, time.Hour, true, true},
		{`find(/H/log,10m,"regexp","^disk .* [0-9]+$")=1`, time.Hour, true, true},
		// A number of values.
		{`find(/H/log,#2,"like","error")=1`, time.Hour, true, true},
		{`find(/H/log,#2,"like","fatal")=1`, time.Hour, true, false},
		{`find(/H/log,#3,"like","fatal")=1`, time.Hour, true, true},
		// Right after a start a match is a match, and no match says
		// nothing yet about the part of the period before the start.
		{`find(/H/log,10m,"like","error")=1`, 5 * time.Minute, true, true},
		{`find(/H/log,10m,"like","nothing")=0`, 5 * time.Minute, false, false},
		{`find(/H/log,10m,"like","nothing")=0`, 15 * time.Minute, true, true},
		// Without an operator: like for a text, eq for a number.
		{`find(/H/log,10m,,"error")=1`, time.Hour, true, true},
		{`find(/H/code,10m,,"503")=1`, time.Hour, true, true},
		{`find(/H/code,10m,,"50")=1`, time.Hour, true, false},
		{`find(/H/code,10m,"like","50")=1`, time.Hour, true, true},
		{`find(/H/code,10m,"ge","500")=1`, time.Hour, true, true},
		{`count(/H/code,30m,,"404")=1`, time.Hour, true, true},
		{`count(/H/log,30m,,"error")=1`, time.Hour, true, true},
		{`count(/H/code,30m)=3`, time.Hour, true, true},
		// No value at all, and a period that cannot be read.
		{`find(/H/empty,10m,"like","x")=0`, time.Hour, false, false},
		{`find(/H/log,{$NOT.SET},"like","error")=1`, time.Hour, false, false},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		res, _, ok := e.Eval(now, now.Add(-c.since), hist, func(string, string) (string, bool) { return "", false })
		if ok != c.ok || (ok && res != c.res) {
			t.Errorf("%s, %v after the start: %v (known %v), want %v (known %v)", c.expr, c.since, res, ok, c.res, c.ok)
		}
	}
}

// A period counts as known when the values of the item were read back that
// far, also right after a start.
func TestWindowReach(t *testing.T) {
	now := time.Now()
	hist := func(string) ([]Sample, bool) {
		return []Sample{{At: now, Value: "99"}, {At: now.Add(-8 * time.Minute), Value: "95"}}, true
	}
	each := func(string) [][]Sample { h, _ := hist(""); return [][]Sample{h, h} }
	started := now.Add(-time.Minute)
	reach := func(d time.Duration) Reach {
		return func(key string) time.Time {
			if key != "cpu" {
				return time.Time{}
			}
			return now.Add(-d)
		}
	}
	for _, c := range []struct {
		expr    string
		reach   Reach
		ok, res bool
	}{
		{"avg(/H/cpu,10m)>90", nil, false, false},
		{"avg(/H/cpu,10m)>90", reach(12 * time.Minute), true, true},
		{"min(/H/cpu,10m)>96", reach(12 * time.Minute), true, false},
		{"count(/H/cpu,10m)=2", reach(12 * time.Minute), true, true},
		// Not far enough back for this period, and another item.
		{"avg(/H/cpu,10m)>90", reach(5 * time.Minute), false, false},
		{"avg(/H/mem,10m)>90", reach(12 * time.Minute), false, false},
		{"find(/H/cpu,10m,\"eq\",\"1\")=0", reach(12 * time.Minute), true, true},
		{"find(/H/mem,10m,\"eq\",\"1\")=0", reach(12 * time.Minute), false, false},
		{"count(max_foreach(/H/cpu,10m))=2", reach(12 * time.Minute), true, true},
		{"count(max_foreach(/H/cpu,10m))=2", nil, false, false},
		// nodata() counts from the start: nothing came in while the
		// engine was away.
		{"nodata(/H/cpu,5m)=1", reach(12 * time.Minute), true, false},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		res, _, ok := e.evalIn(&evalCtx{now: now, started: started, hist: hist, each: each, reach: c.reach})
		if ok != c.ok || (ok && res != c.res) {
			t.Errorf("%s: %v (known %v), want %v (known %v)", c.expr, res, ok, c.res, c.ok)
		}
	}
	// A value that is too old says that data is missing only after the
	// engine has run for the period.
	old := func(string) ([]Sample, bool) { return []Sample{{At: now.Add(-time.Hour), Value: "1"}}, true }
	e, _ := ParseExpression("nodata(/H/cpu,5m)=1")
	if _, _, ok := e.evalIn(&evalCtx{now: now, started: started, hist: old, reach: reach(2 * time.Hour)}); ok {
		t.Error("nodata() right after a start is known")
	}
}
