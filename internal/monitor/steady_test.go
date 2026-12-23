package monitor

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// minuteSeries builds a history of one value per minute, newest first,
// from the values in the order of time.
func minuteSeries(now time.Time, values ...float64) []Sample {
	out := make([]Sample, len(values))
	for i, v := range values {
		out[len(values)-1-i] = Sample{At: now.Add(-time.Duration(len(values)-1-i) * time.Minute), Value: strconv.FormatFloat(v, 'f', 4, 64)}
	}
	return out
}

// The fit "steady" of timeleft only counts a value that moved towards the
// limit during the whole window: a disk that keeps filling, not one large
// file.
func TestTimeleftSteady(t *testing.T) {
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	ramp := func(from, perMinute float64, n int) []float64 {
		out := make([]float64, n)
		for i := range out {
			out[i] = from + perMinute*float64(i)
		}
		return out
	}
	flat := func(v float64, n int) []float64 { return ramp(v, 0, n) }
	join := func(parts ...[]float64) []float64 {
		var out []float64
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	for _, c := range []struct {
		name   string
		values []float64
		expr   string
		want   bool
		known  bool
	}{
		// 0.1 % per minute from 80 %: 31 values, now 83 %, 170 minutes left.
		{"keeps filling", ramp(80, 0.1, 31), `timeleft(/h/k,30m,100,"steady")>=0 and timeleft(/h/k,30m,100,"steady")<3h`, true, true},
		{"keeps filling, not yet within the hour", ramp(80, 0.1, 31), `timeleft(/h/k,30m,100,"steady")>=0 and timeleft(/h/k,30m,100,"steady")<1h`, false, true},
		// One file of 3 % in five minutes, then nothing: the plain fit
		// still sees a line to 100 %, the steady fit does not.
		{"burst, plain fit", join(flat(90, 10), ramp(90.6, 0.6, 5), flat(93, 16)), `timeleft(/h/k,30m,100)>=0 and timeleft(/h/k,30m,100)<6h`, true, true},
		{"burst, steady fit", join(flat(90, 10), ramp(90.6, 0.6, 5), flat(93, 16)), `timeleft(/h/k,30m,100,"steady")=-1`, true, true},
		// A burst while the disk creeps up a little all the time.
		{"burst on a slow creep", join(ramp(90, 0.0001, 10), ramp(90.6, 0.6, 5), ramp(93.0001, 0.0001, 16)), `timeleft(/h/k,30m,100,"steady")=-1`, true, true},
		// Filling that started ten minutes ago: not the whole window yet.
		{"just started", join(flat(80, 21), ramp(80.5, 0.5, 10)), `timeleft(/h/k,30m,100,"steady")=-1`, true, true},
		// Faster and faster still counts: every third brings its share.
		{"speeding up", join(ramp(80, 0.05, 10), ramp(80.5, 0.1, 10), ramp(81.5, 0.3, 11)), `timeleft(/h/k,30m,100,"steady")>0`, true, true},
		{"emptying", ramp(90, -0.1, 31), `timeleft(/h/k,30m,100,"steady")=-1`, true, true},
		// Towards a lower limit: free space that keeps shrinking.
		{"shrinking towards zero", ramp(20, -0.1, 31), `timeleft(/h/k,30m,0,"steady")>0 and timeleft(/h/k,30m,0,"steady")<3h`, true, true},
		{"flat", flat(90, 31), `timeleft(/h/k,30m,100,"steady")=-1`, true, true},
		// Too little history for the window says nothing.
		{"half a window", ramp(80, 0.1, 15), `timeleft(/h/k,30m,100,"steady")>=0`, false, true},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		hist := func(k string) ([]Sample, bool) { return minuteSeries(now, c.values...), k == "k" }
		got, _, known := e.Eval(now, now.Add(-24*time.Hour), hist, func(string, string) (string, bool) { return "", false })
		if got != c.want || known != c.known {
			t.Errorf("%s: %s = %v (known %v), want %v (known %v)", c.name, c.expr, got, known, c.want, c.known)
		}
	}
	// Right after a start the window is not full: unknown, not "never".
	e, _ := ParseExpression(`timeleft(/h/k,30m,100,"steady")=-1`)
	hist := func(string) ([]Sample, bool) { return minuteSeries(now, ramp(80, 0.1, 31)...), true }
	if _, _, known := e.Eval(now, now.Add(-10*time.Minute), hist, func(string, string) (string, bool) { return "", false }); known {
		t.Error("a window that started before the engine did is known")
	}
}

// info() names what a problem shows: the last value of an item in its
// units, or a computed value such as the time left. It never decides
// whether the problem is there.
func TestInfoFunction(t *testing.T) {
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	// 40 minutes from 90 % at 0.05 % per minute: 91.95 % now, full in
	// 161 minutes.
	fill := make([]float64, 40)
	for i := range fill {
		fill[i] = 90 + 0.05*float64(i)
	}
	data := map[string][]Sample{
		"used":   {{At: now, Value: "97.1234"}},
		"detail": {{At: now, Value: "top: vm-101-disk-0 512 GiB"}},
		"fill":   minuteSeries(now, fill...),
		"flat":   minuteSeries(now, make([]float64, 40)...),
	}
	hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
	none := func(string, string) (string, bool) { return "", false }
	units := func(k string) string {
		if k == "used" || k == "fill" {
			return "%"
		}
		return ""
	}
	for _, c := range []struct {
		expr      string
		want      bool
		info      string
		wantFirst string
	}{
		{"last(/h/used)>95 and info(/h/detail)", true, "top: vm-101-disk-0 512 GiB", "97.1234"},
		{"last(/h/used)>99 and info(/h/detail)", false, "top: vm-101-disk-0 512 GiB", "97.1234"},
		{"last(/h/used)>95 and info(/h/used) and info(/h/detail)", true, "97.12 %; top: vm-101-disk-0 512 GiB", "97.1234"},
		// An item that is missing or has no value does not stop the alarm
		// and is left out.
		{"last(/h/used)>95 and info(/h/missing) and info(/h/detail)", true, "top: vm-101-disk-0 512 GiB", "97.1234"},
		{"info(/h/missing)", true, "", ""},
		// A computed value, in the units given.
		{`timeleft(/h/fill,30m,100,"steady")<6h and info(timeleft(/h/fill,30m,100,"steady"),"s") and info(/h/fill)`, true, "2h 41m; 91.95 %", "91.9500"},
		{`info(last(/h/used)*2)`, true, "194.25", "97.1234"},
		{`info(last(/h/used),"%") or last(/h/used)>99`, true, "97.12 %", "97.1234"},
		// A value that is not heading to its limit is left out.
		{`last(/h/used)>95 and info(timeleft(/h/flat,30m,100,"steady"),"s") and info(/h/used)`, true, "97.12 %", "97.1234"},
		{`last(/h/used)>95 and info(last(/h/missing),"s")`, true, "", "97.1234"},
		{"last(/h/used)>95", true, "", "97.1234"},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		got, last, known := e.Eval(now, now.Add(-time.Hour), hist, none)
		if got != c.want || !known {
			t.Errorf("%s = %v (known %v), want %v", c.expr, got, known, c.want)
		}
		if e.HasInfo() != strings.Contains(c.expr, "info(") {
			t.Errorf("%s: HasInfo %v", c.expr, e.HasInfo())
		}
		if text := e.InfoText(now, now.Add(-time.Hour), hist, nil, none, units); text != c.info {
			t.Errorf("%s: info %q, want %q", c.expr, text, c.info)
		}
		if last != c.wantFirst {
			t.Errorf("%s: value of the first item %q, want %q", c.expr, last, c.wantFirst)
		}
	}
	for _, bad := range []string{"info()", "info(,\"s\")=1 and"} {
		if _, err := ParseExpression(bad); err == nil {
			t.Errorf("%s parses", bad)
		}
	}
}

func TestDisplayValue(t *testing.T) {
	for _, c := range []struct{ value, units, want string }{
		{"9840", "s", "2h 44m"},
		{"45", "s", "45s"},
		{"3600", "s", "1h"},
		{"183600", "s", "2d 3h"},
		{"172860", "s", "2d"},
		{"0", "s", "0s"},
		{"-1", "s", "-1"},
		{"696909070336", "B", "649 GiB"},
		{"1610612736", "B", "1.5 GiB"},
		{"512", "B", "512 B"},
		{"92.4321", "%", "92.43 %"},
		{"1250000000", "bps", "1.3 Gbps"},
		{"3", "", "3"},
		{"2.5000", "", "2.5"},
		{"17", "°C", "17 °C"},
		{" top: vm-101-disk-0 512 GiB ", "", "top: vm-101-disk-0 512 GiB"},
		{"", "s", ""},
	} {
		if got := displayValue(c.value, c.units); got != c.want {
			t.Errorf("displayValue(%q, %q) = %q, want %q", c.value, c.units, got, c.want)
		}
	}
	long := displayValue(string(make([]rune, 0)), "")
	if long != "" {
		t.Errorf("empty value: %q", long)
	}
	var b []rune
	for range displayMax + 50 {
		b = append(b, 'x')
	}
	if got := []rune(displayValue(string(b), "")); len(got) != displayMax+1 {
		t.Errorf("long text kept %d runes", len(got))
	}
}
