package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The four rules of space that runs out, on the file systems of the base
// template: which one is true for a level that creeps, runs or stands
// still, what the alert shows, and when a pace problem is over.
func TestFillRules(t *testing.T) {
	rule := shippedRule(t, linuxBase, "vfs.fs.discovery")
	byName := map[string]TriggerInput{}
	for _, tr := range rule.TriggerPrototypes {
		tr.Expression = strings.ReplaceAll(tr.Expression, "{#FSNAME}", "/")
		tr.RecoveryExpression = strings.ReplaceAll(tr.RecoveryExpression, "{#FSNAME}", "/")
		byName[strings.ReplaceAll(tr.Name, "{#FSNAME}", "/")] = tr
	}
	const high, slow, fast, full = "/: schijf bijna vol", "/: schijf loopt vol", "/: schijf loopt snel vol", "/: schijf is vol"
	for name, severity := range map[string]int{high: 4, slow: 4, fast: 5, full: 5, "/: schijf raakt vol": 2} {
		if tr, ok := byName[name]; !ok || *tr.Severity != severity {
			t.Fatalf("%s: %+v, want severity %d", name, tr, severity)
		}
	}
	// A rule is evaluated after the rules it depends on: those with fewer
	// dependencies go first.
	for _, tr := range rule.TriggerPrototypes {
		for _, d := range tr.DependsOn {
			for _, other := range rule.TriggerPrototypes {
				if other.Name == d && len(other.DependsOn) >= len(tr.DependsOn) {
					t.Errorf("%s depends on %s, which has as many dependencies", tr.Name, d)
				}
			}
		}
	}

	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	started := now.Add(-24 * time.Hour)
	macroValues := map[string]string{
		"{$VFS.FS.PUSED.MAX.WARN}": "80", "{$VFS.FS.PUSED.MAX.CRIT}": "90", "{$VFS.FS.PUSED.MAX.FULL}": "98",
		"{$VFS.FS.FULL.TIME.CRIT}": "6h", "{$VFS.FS.FULL.TIME.WARN}": "1d",
	}
	macros := func(name, _ string) (string, bool) { v, ok := macroValues[name]; return v, ok }
	units := func(string) string { return "%" }
	// series gives one value per minute: a start level and then, for each
	// part, a number of minutes at a pace in percent per minute.
	type part struct {
		minutes int
		pace    float64
	}
	series := func(level float64, parts ...part) History {
		values := []float64{level}
		for _, p := range parts {
			for range p.minutes {
				level += p.pace
				values = append(values, level)
			}
		}
		s := minuteSeries(now, values...)
		return func(k string) ([]Sample, bool) {
			if k == "vfs.fs.size[/,pused]" {
				return s, true
			}
			return nil, false
		}
	}
	eval := func(expr string, hist History) (bool, bool, string) {
		t.Helper()
		e, err := ParseExpression(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		got, _, known := e.Eval(now, started, hist, macros)
		return got, known, e.InfoText(now, started, hist, nil, macros, units)
	}
	for _, c := range []struct {
		name string
		hist History
		// open are the rules that are true; info is what the first shows.
		open []string
		info string
	}{
		{"quiet at 40 %", series(40, part{400, 0}), nil, ""},
		{"quiet at 85 %", series(85, part{400, 0}), []string{"/: schijf raakt vol"}, ""},
		{"quiet at 93 %", series(93, part{400, 0}), []string{high, "/: schijf raakt vol"}, "93 %"},
		// 0.05 % a minute for seven hours: 61 % now, full in 13 hours.
		{"creeps for seven hours", series(40, part{420, 0.05}), []string{slow}, "13h; 61 %"},
		// 0.5 % a minute for forty minutes: 60 % now, full in 80 minutes.
		{"runs for forty minutes", series(40, part{40, 0.5}), []string{fast}, "1h 20m; 60 %"},
		// The same after a quiet day: the six hours before it were flat.
		{"runs after a quiet day", series(40, part{400, 0}, part{40, 0.5}), []string{fast}, "1h 20m; 60 %"},
		// One large file: 20 % in five minutes, then nothing.
		{"one large file", series(40, part{30, 0}, part{5, 4}, part{10, 0}), nil, ""},
		// Too slow to matter: 0.01 % a minute is full in four days.
		{"slow leak", series(40, part{420, 0.01}), nil, ""},
		{"full", series(99, part{10, 0}), []string{full, high, "/: schijf raakt vol"}, "99 %"},
		{"empties", series(90, part{420, -0.05}), nil, ""},
	} {
		var open []string
		for _, name := range []string{full, fast, slow, high, "/: schijf raakt vol"} {
			got, known, info := eval(byName[name].Expression, c.hist)
			if !known {
				t.Errorf("%s: %s is unknown", c.name, name)
			}
			if got {
				if len(open) == 0 && c.info != "" && info != c.info {
					t.Errorf("%s: %s shows %q, want %q", c.name, name, info, c.info)
				}
				open = append(open, name)
			}
		}
		if strings.Join(open, "|") != strings.Join(c.open, "|") {
			t.Errorf("%s: open %v, want %v", c.name, open, c.open)
		}
	}

	// A pace problem is over when the level stopped rising for a while,
	// not at the first pause, and never while the disk is at the full mark.
	for _, c := range []struct {
		name string
		hist History
		over bool
	}{
		{"still running", series(40, part{60, 0.5}), false},
		{"a pause of ten minutes", series(40, part{50, 0.5}, part{10, 0}), false},
		{"quiet for an hour", series(40, part{40, 0.5}, part{61, 0}), true},
		{"somebody made room", series(40, part{40, 0.5}, part{2, -1}), true},
		{"a dip of half a percent", series(40, part{40, 0.5}, part{1, -0.5}, part{5, 0.5}), false},
		{"stands still because it is full", series(79, part{40, 0.5}, part{61, 0}), false},
	} {
		got, known, _ := eval(byName[fast].RecoveryExpression, c.hist)
		if got != c.over || (!known && c.over) {
			t.Errorf("%s: over %v (known %v), want %v", c.name, got, known, c.over)
		}
	}

	// A term of 0 turns a pace rule off.
	macroValues["{$VFS.FS.FULL.TIME.CRIT}"] = "0"
	if got, known, _ := eval(byName[fast].Expression, series(40, part{40, 0.5})); got || !known {
		t.Errorf("term 0: %v (known %v)", got, known)
	}

	// Right after a start of the server the pace is not known yet: the
	// rule waits instead of guessing from a few values.
	e, _ := ParseExpression(byName[fast].Expression)
	if _, _, known := e.Eval(now, now.Add(-10*time.Minute), series(40, part{40, 0.5}), macros); known {
		t.Error("the pace counts ten minutes after a start")
	}
}

// A ZFS dataset on the node that holds the pool sees the space of that
// pool: its level only counts when the dataset is fuller than the pool (a
// quota), or when the agent does not report the pool.
func TestDatasetWaitsForItsPool(t *testing.T) {
	rule := shippedRule(t, linuxBase, "vfs.fs.discovery")
	var override *LLDOverride
	for i, o := range rule.Overrides {
		for _, c := range o.Filter.Conditions {
			if c.Macro == "{#FSPOOL}" {
				override = &rule.Overrides[i]
			}
		}
	}
	if override == nil {
		t.Fatal("no override for the dataset of a pool")
	}
	// The override is for a row with a pool, and leaves the pace rules and
	// the full disk to the pool.
	for pool, want := range map[string]bool{"": false, "tank": true, "pve": true} {
		got, err := override.Filter.matches(map[string]string{"{#FSNAME}": "/x", "{#FSPOOL}": pool}, func(s string) string { return s })
		if err != nil || got != want {
			t.Errorf("pool %q: the override applies %v (%v), want %v", pool, got, err, want)
		}
	}
	left := map[string]bool{}
	for _, op := range override.Operations {
		if op.Object == "trigger_prototype" && op.Discover != nil && !*op.Discover {
			left[op.Value] = true
		}
	}
	for _, name := range []string{"{#FSNAME}: schijf is vol", "{#FSNAME}: schijf loopt snel vol", "{#FSNAME}: schijf loopt vol"} {
		if !left[name] {
			t.Errorf("the dataset of a pool keeps %q", name)
		}
	}
	if len(left) != 3 {
		t.Errorf("the dataset of a pool leaves out %v", left)
	}

	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	macros := func(name, _ string) (string, bool) {
		v := shippedMacro(linuxBase, name)
		return v, v != ""
	}
	flat := func(level float64) []Sample {
		values := make([]float64, 30)
		for i := range values {
			values[i] = level
		}
		return minuteSeries(now, values...)
	}
	for _, c := range []struct {
		name    string
		pool    string
		dataset float64
		data    map[string][]Sample
		want    bool
	}{
		{"a disk of the node", "", 93, nil, true},
		{"as full as its pool", "tank", 93, map[string][]Sample{"cf.pool[tank,pused]": flat(93)}, false},
		{"emptier than its pool", "tank", 93, map[string][]Sample{"cf.pool[tank,pused]": flat(97)}, false},
		{"a full pool", "tank", 100, map[string][]Sample{"cf.pool[tank,pused]": flat(100)}, false},
		{"rounding", "tank", 93.4, map[string][]Sample{"cf.pool[tank,pused]": flat(92.1)}, false},
		{"a quota that is almost used up", "tank", 96, map[string][]Sample{"cf.pool[tank,pused]": flat(60)}, true},
		{"the agent does not report pools", "tank", 93, nil, true},
		{"the agent stopped reporting the pool", "tank", 93, map[string][]Sample{"cf.pool[tank,pused]": minuteSeries(now.Add(-20*time.Minute), 93)}, true},
		{"another pool is reported", "tank", 93, map[string][]Sample{"cf.pool[rpool,pused]": flat(93)}, true},
		{"the pool item only gave errors", "tank", 93, map[string][]Sample{"cf.pool[tank,pused]": {{At: now.Add(-time.Minute), Value: silentValue}}}, true},
	} {
		data := map[string][]Sample{"vfs.fs.size[/x,pused]": flat(c.dataset)}
		for k, v := range c.data {
			data[k] = v
		}
		hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
		checked := 0
		for _, tr := range rule.TriggerPrototypes {
			if !strings.HasSuffix(tr.Name, "bijna vol") && !strings.HasSuffix(tr.Name, "raakt vol") {
				continue
			}
			checked++
			e, err := ParseExpression(strings.NewReplacer("{#FSNAME}", "/x", "{#FSPOOL}", c.pool).Replace(tr.Expression))
			if err != nil {
				t.Fatalf("%s: %v", tr.Expression, err)
			}
			if got, _, known := e.Eval(now, now.Add(-time.Hour), hist, macros); got != c.want || !known {
				t.Errorf("%s: %s = %v (known %v), want %v", c.name, tr.Name, got, known, c.want)
			}
		}
		if checked != 2 {
			t.Fatalf("%d level rules", checked)
		}
	}
}

// The rules of a storage pool: the four steps of space with the largest
// volumes in the alert, the metadata of a thin pool, the state of a ZFS
// pool and the space only its snapshots still hold.
func TestPoolRules(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	rule := shippedRule(t, ln, "cf.pool.discovery")
	if rule.Type != "agent" {
		t.Fatalf("the pools are read by the agent, not %q", rule.Type)
	}
	named := func(s string) string { return strings.ReplaceAll(s, "{#POOL}", "tank") }
	byName := map[string]TriggerInput{}
	for _, tr := range rule.TriggerPrototypes {
		tr.Expression = named(tr.Expression)
		byName[named(tr.Name)] = tr
	}
	const (
		high, slow, fast, full = "Opslagpool tank bijna vol", "Opslagpool tank loopt vol", "Opslagpool tank loopt snel vol", "Opslagpool tank is vol"
		metaHigh, metaFull     = "Opslagpool tank: metadata bijna vol", "Opslagpool tank: metadata is vol"
		degraded, failed       = "Opslagpool tank is gedegradeerd", "Opslagpool tank is uitgevallen"
		snapshots              = "Opslagpool tank: snapshots houden veel ruimte vast"
		damaged, scrubFound    = "Opslagpool tank: gegevens beschadigd", "Opslagpool tank: de laatste scrub liet fouten achter"
		diskErrors, scrubLate  = "Opslagpool tank: een schijf telt fouten", "Opslagpool tank: te lang niet gescrubd"
	)
	order := []string{full, fast, slow, high, metaFull, metaHigh, failed, degraded, snapshots, damaged, scrubFound, diskErrors, scrubLate}
	for name, severity := range map[string]int{high: 4, slow: 4, fast: 5, full: 5, metaHigh: 4, metaFull: 5, degraded: 4, failed: 5, snapshots: 2,
		damaged: 4, scrubFound: 4, diskErrors: 3, scrubLate: 2} {
		if tr, ok := byName[name]; !ok || *tr.Severity != severity {
			t.Fatalf("%s: %+v, want severity %d", name, tr, severity)
		}
	}
	if len(byName) != len(order) {
		t.Fatalf("%d rules, want %d", len(byName), len(order))
	}
	// A rule is evaluated after the rules it depends on, and every name
	// it waits for is a rule of the pool.
	for _, tr := range rule.TriggerPrototypes {
		for _, d := range tr.DependsOn {
			other, ok := byName[named(d)]
			if !ok {
				t.Errorf("%s depends on %s, which is not a rule of the pool", tr.Name, d)
			} else if len(other.DependsOn) >= len(tr.DependsOn) {
				t.Errorf("%s depends on %s, which has as many dependencies", tr.Name, d)
			}
		}
	}
	// The scrub that found errors and the disk that caused them wait for
	// the damaged data: one alert tells it.
	for name, want := range map[string][]string{
		damaged: {failed}, scrubFound: {damaged, failed}, diskErrors: {damaged, degraded, failed}, scrubLate: {failed},
	} {
		var got []string
		for _, d := range byName[name].DependsOn {
			got = append(got, named(d))
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s waits for %v, want %v", name, got, want)
		}
	}
	// What each kind of pool leaves out: a ZFS pool has no metadata of
	// its own, a thin pool no state, no space counted for snapshots, no
	// error counts and no scrub.
	itemNames := map[string]string{}
	for _, it := range rule.ItemPrototypes {
		name, params := protocol.ParseItemKey(it.Key)
		itemNames[it.Name] = params[len(params)-1]
		if it.Type != "agent" {
			t.Errorf("%s is of type %q", it.Key, it.Type)
		}
		// The errors and the scrub have a key an older agent does not
		// know, so it is asked to update instead of giving an error.
		zfsOnly := slices.Contains([]string{"errors", "scrub.errors", "device.errors", "scrub.age"}, params[len(params)-1])
		if want := map[bool]string{true: "cf.pool.zfs", false: "cf.pool"}[zfsOnly]; name != want {
			t.Errorf("%s: want the key %s", it.Key, want)
		}
	}
	kinds := map[string]map[string]bool{}
	for _, kind := range []string{"zfs", "lvmthin"} {
		out := map[string]bool{}
		for _, o := range rule.Overrides {
			if ok, err := o.Filter.matches(map[string]string{"{#POOL}": "tank", "{#POOLTYPE}": kind}, func(s string) string { return s }); err != nil {
				t.Fatal(err)
			} else if !ok {
				continue
			}
			for _, op := range o.Operations {
				if op.Discover == nil || *op.Discover || op.Operator != "EQUAL" {
					t.Errorf("%s: operation %+v", o.Name, op)
					continue
				}
				switch op.Object {
				case "item_prototype":
					what, ok := itemNames[op.Value]
					if !ok {
						t.Errorf("%s leaves out the item %q, which the rule does not have", o.Name, op.Value)
					}
					out[what] = true
				case "trigger_prototype":
					if _, ok := byName[named(op.Value)]; !ok {
						t.Errorf("%s leaves out the trigger %q, which the rule does not have", o.Name, op.Value)
					}
					out[named(op.Value)] = true
				}
			}
		}
		kinds[kind] = out
	}
	for kind, want := range map[string][]string{
		"zfs":     {"meta", metaHigh, metaFull},
		"lvmthin": {"health", "snapshots", degraded, failed, snapshots, "errors", "scrub.errors", "device.errors", "scrub.age", damaged, scrubFound, diskErrors, scrubLate},
	} {
		if len(kinds[kind]) != len(want) {
			t.Errorf("a %s pool leaves out %v, want %v", kind, kinds[kind], want)
		}
		for _, w := range want {
			if !kinds[kind][w] {
				t.Errorf("a %s pool keeps %q", kind, w)
			}
		}
	}
	// No rule that is kept reads an item that is left out.
	for kind, out := range kinds {
		for name, tr := range byName {
			if out[name] {
				continue
			}
			for what := range out {
				if strings.Contains(tr.Expression, "[tank,"+what+"]") {
					t.Errorf("a %s pool: %s reads %s, which that pool does not have", kind, name, what)
				}
			}
		}
	}

	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	started := now.Add(-24 * time.Hour)
	// scrubTerm sets the term without a scrub for the pool tank alone;
	// "" leaves the default of the template.
	scrubTerm := ""
	macros := func(name, context string) (string, bool) {
		if name == "{$POOL.SCRUB.AGE.MAX}" && context == "tank" && scrubTerm != "" {
			return scrubTerm, true
		}
		v := shippedMacro(ln, name)
		return v, v != ""
	}
	// Every macro of the rules has a default in the template.
	for _, tr := range byName {
		for _, name := range userMacro.FindAllString(tr.Expression, -1) {
			name, _, _ = strings.Cut(name, ":")
			name = strings.TrimSuffix(name, "}") + "}"
			if _, ok := macros(name, ""); !ok {
				t.Errorf("%s uses %s, which the template does not set", tr.Name, name)
			}
		}
	}
	units := func(k string) string {
		switch _, p := protocol.ParseItemKey(k); p[len(p)-1] {
		case "pused", "meta":
			return "%"
		case "size", "free", "snapshots":
			return "B"
		case "scrub.age":
			return "s"
		}
		return ""
	}
	flat := func(level float64) []Sample {
		values := make([]float64, 400)
		for i := range values {
			values[i] = level
		}
		return minuteSeries(now, values...)
	}
	rising := func(from, pace float64, minutes int) []Sample {
		values := make([]float64, minutes+1)
		for i := range values {
			values[i] = from + pace*float64(i)
		}
		return minuteSeries(now, values...)
	}
	text := func(v string) []Sample { return []Sample{{At: now.Add(-time.Minute), Value: v}} }
	const detail = "top: data/vm-101-disk-0 500 GiB; snapshots: 426 GiB (data/vm-101-disk-0 300 GiB 3× 83d)"
	const day = 24 * 3600
	days := func(n float64) []Sample { return text(strconv.Itoa(int(n * day))) }
	for _, c := range []struct {
		name string
		data map[string][]Sample
		// open are the rules that are true, with what each shows.
		open map[string]string
		// scrubTerm is the term without a scrub set for this pool.
		scrubTerm string
	}{
		// What the pool says about its own data. Each rule is looked at
		// on its own here; which one alerts is for the engine.
		{name: "a pool without errors, scrubbed ten days ago", data: map[string][]Sample{"pused": flat(40), "health": text("ONLINE"),
			"errors": text("0"), "scrub.errors": text("0"), "device.errors": text("0"), "scrub.age": days(10)}},
		{name: "damaged data", data: map[string][]Sample{"errors": text("3"), "scrub.errors": text("0"), "device.errors": text("0"), "scrub.age": days(1)},
			open: map[string]string{damaged: "3"}},
		{name: "a scrub that left errors", data: map[string][]Sample{"errors": text("0"), "scrub.errors": text("2"), "device.errors": text("0"), "scrub.age": days(1)},
			open: map[string]string{scrubFound: "2"}},
		{name: "a disk that counts errors", data: map[string][]Sample{"errors": text("0"), "scrub.errors": text("0"), "device.errors": text("16"), "scrub.age": days(1)},
			open: map[string]string{diskErrors: "16"}},
		{name: "all three", data: map[string][]Sample{"errors": text("3"), "scrub.errors": text("3"), "device.errors": text("16"), "scrub.age": days(1)},
			open: map[string]string{damaged: "3", scrubFound: "3", diskErrors: "16"}},
		{name: "one error of each kind", data: map[string][]Sample{"errors": text("1"), "scrub.errors": text("1"), "device.errors": text("1"), "scrub.age": days(1)},
			open: map[string]string{damaged: "1", scrubFound: "1", diskErrors: "1"}},
		// The term is 40 days: a scrub once a month, on the second
		// Sunday, is at most 35 days after the one before.
		{name: "scrubbed 35 days ago", data: map[string][]Sample{"scrub.age": days(35)}},
		{name: "scrubbed exactly 40 days ago", data: map[string][]Sample{"scrub.age": days(40)}},
		{name: "scrubbed 41 and a half days ago", data: map[string][]Sample{"scrub.age": days(41.5)}, open: map[string]string{scrubLate: "41d 12h"}},
		{name: "a scrub that runs", data: map[string][]Sample{"scrub.age": text("0")}},
		{name: "a term of its own for this pool", data: map[string][]Sample{"scrub.age": days(41.5)}, scrubTerm: "90d"},
		{name: "a term of a week for this pool", data: map[string][]Sample{"scrub.age": days(8)}, scrubTerm: "1w", open: map[string]string{scrubLate: "8d"}},
		{name: "the rule turned off for this pool", data: map[string][]Sample{"scrub.age": days(4000)}, scrubTerm: "0"},
		// An older agent gives none of the four: nothing is known, and
		// nothing is raised.
		{name: "an agent from before these values", data: map[string][]Sample{"pused": flat(40), "health": text("ONLINE")}},
		{name: "a quiet ZFS pool", data: map[string][]Sample{"pused": flat(40), "health": text("ONLINE"), "snapshots": text("100"), "size": text("1000"), "detail": text(detail)}},
		{name: "almost full", data: map[string][]Sample{"pused": flat(93), "health": text("ONLINE"), "detail": text(detail)},
			open: map[string]string{high: "93 %; " + detail}},
		// 0.5 % a minute for forty minutes: 60 % now, full in 80 minutes.
		{name: "fills up fast", data: map[string][]Sample{"pused": rising(40, 0.5, 40), "detail": text(detail)},
			open: map[string]string{fast: "1h 20m; 60 %; " + detail}},
		// 0.05 % a minute for seven hours: 61 % now, full in 13 hours.
		{name: "fills up", data: map[string][]Sample{"pused": rising(40, 0.05, 420), "detail": text(detail)},
			open: map[string]string{slow: "13h; 61 %; " + detail}},
		{name: "full", data: map[string][]Sample{"pused": flat(99.2), "detail": text(detail)},
			open: map[string]string{full: "99.2 %; " + detail, high: "99.2 %; " + detail}},
		// The agent of the node does not give the detail: the alarm does
		// not wait for it.
		{name: "full without detail", data: map[string][]Sample{"pused": flat(99.2)}, open: map[string]string{full: "99.2 %", high: "99.2 %"}},
		{name: "degraded", data: map[string][]Sample{"pused": flat(40), "health": text("DEGRADED")}, open: map[string]string{degraded: "DEGRADED"}},
		{name: "suspended", data: map[string][]Sample{"pused": flat(40), "health": text("SUSPENDED")}, open: map[string]string{failed: "SUSPENDED"}},
		{name: "faulted", data: map[string][]Sample{"health": text("FAULTED")}, open: map[string]string{failed: "FAULTED"}},
		{name: "snapshots hold a third", data: map[string][]Sample{"pused": flat(70), "snapshots": text("350"), "size": text("1000"), "detail": text(detail)},
			open: map[string]string{snapshots: "350 B; " + detail}},
		{name: "snapshots hold a quarter", data: map[string][]Sample{"pused": flat(70), "snapshots": text("250"), "size": text("1000")}},
		{name: "a thin pool with room", data: map[string][]Sample{"pused": flat(40), "meta": flat(12)}},
		{name: "metadata almost full", data: map[string][]Sample{"pused": flat(40), "meta": flat(85)}, open: map[string]string{metaHigh: "85 %"}},
		{name: "metadata full", data: map[string][]Sample{"pused": flat(40), "meta": flat(96.5)}, open: map[string]string{metaFull: "96.5 %", metaHigh: "96.5 %"}},
	} {
		scrubTerm = c.scrubTerm
		hist := func(k string) ([]Sample, bool) {
			_, p := protocol.ParseItemKey(k)
			if len(p) != 2 || p[0] != "tank" {
				return nil, false
			}
			s, ok := c.data[p[1]]
			return s, ok
		}
		open := map[string]string{}
		for _, name := range order {
			e, err := ParseExpression(byName[name].Expression)
			if err != nil {
				t.Fatalf("%s: %v", byName[name].Expression, err)
			}
			if got, _, _ := e.Eval(now, started, hist, macros); got {
				open[name] = e.InfoText(now, started, hist, nil, macros, units)
			}
		}
		if len(open) != len(c.open) {
			t.Errorf("%s: open %v, want %v", c.name, open, c.open)
			continue
		}
		for name, info := range c.open {
			if got, ok := open[name]; !ok || got != info {
				t.Errorf("%s: %s shows %q (open %v), want %q", c.name, name, got, ok, info)
			}
		}
	}
}

// The storage rules of Proxmox stay silent while the agent of the node
// reports the pool or the file system the storage is on.
func TestStorageRulesLeaveRoomForThePool(t *testing.T) {
	const pv = "ClusterForge Proxmox VE"
	rule := shippedRule(t, pv, "pve.storage.discovery")
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	macros := func(name, _ string) (string, bool) {
		v, ok := map[string]string{"{$PVE.STORAGE.PUSED.MAX}": "90", "{$PVE.STORAGE.PUSED.MAX.FULL}": "98",
			"{$PVE.STORAGE.FULL.TIME.CRIT}": "6h", "{$PVE.STORAGE.FULL.TIME.WARN}": "1d"}[name]
		return v, ok
	}
	full := make([]float64, 30)
	for i := range full {
		full[i] = 99
	}
	for _, c := range []struct {
		name        string
		pool, mount string
		extra       map[string][]Sample
		want        bool
	}{
		{"a network storage", "", "", nil, true},
		{"a pool the agent does not report", "tank", "", nil, true},
		{"a pool the agent reports", "tank", "", map[string][]Sample{"cf.pool[tank,pused]": minuteSeries(now, 99)}, false},
		{"a pool the agent stopped reporting", "tank", "", map[string][]Sample{"cf.pool[tank,pused]": minuteSeries(now.Add(-20*time.Minute), 99)}, true},
		{"a thin pool the agent reports", "pve/data", "", map[string][]Sample{"cf.pool[pve/data,pused]": minuteSeries(now, 99)}, false},
		{"a directory on a disk of the node", "", "/", map[string][]Sample{"vfs.fs.size[/,pused]": minuteSeries(now, 99)}, false},
		{"another pool reports", "tank", "", map[string][]Sample{"cf.pool[rpool,pused]": minuteSeries(now, 99)}, true},
	} {
		data := map[string][]Sample{"pve.storage.pused[pve1,store]": minuteSeries(now, full...)}
		for k, v := range c.extra {
			data[k] = v
		}
		hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
		for _, tr := range rule.TriggerPrototypes {
			if !strings.HasSuffix(tr.Name, " is vol") && !strings.HasSuffix(tr.Name, " bijna vol") {
				continue
			}
			expr := strings.NewReplacer("{#NODE}", "pve1", "{#STORAGE}", "store", "{#POOL}", c.pool, "{#FSNAME}", c.mount).Replace(tr.Expression)
			e, err := ParseExpression(expr)
			if err != nil {
				t.Fatalf("%s: %v", expr, err)
			}
			if got, _, known := e.Eval(now, now.Add(-time.Hour), hist, macros); got != c.want || !known {
				t.Errorf("%s: %s = %v (known %v), want %v", c.name, tr.Name, got, known, c.want)
			}
		}
	}
	// Every storage rule waits for the Proxmox node itself.
	for _, tr := range rule.TriggerPrototypes {
		if len(tr.DependsOn) == 0 || tr.DependsOn[0] != "Proxmox-node offline" {
			t.Errorf("%s does not depend on the node being online: %v", tr.Name, tr.DependsOn)
		}
	}
}

// A ZFS dataset on the node that holds the pool shares the space of that
// pool; inside a container it is the disk of the container.
func TestPoolSpace(t *testing.T) {
	for _, c := range []struct {
		fsType    string
		container bool
		want      bool
	}{
		{"ext4", false, false}, {"xfs", true, false}, {"btrfs", false, false},
		{"zfs", false, true},
		// The root of a container is a dataset with its own quota.
		{"zfs", true, false},
	} {
		if got := poolSpace(c.fsType, c.container); got != c.want {
			t.Errorf("poolSpace(%q, container %v) = %v, want %v", c.fsType, c.container, got, c.want)
		}
	}
}

// pveFixture is a builtinRun over a Proxmox inventory and an API that are
// held in memory.
func pveFixture(resources []pveResource, api map[string]string, facts map[uuid.UUID]*protocol.Facts) *builtinRun {
	s := &Service{pveAPI: func(_ context.Context, _ uuid.UUID, path string) (json.RawMessage, error) {
		if v, ok := api[path]; ok {
			return json.RawMessage(v), nil
		}
		return nil, fmt.Errorf("path %s", path)
	}}
	return &builtinRun{s: s, ctx: context.Background(), now: time.Now(), pve: &pveData{resources: resources}, factsCache: facts}
}

// The storage discovery knows what holds a storage, and which node
// reports a storage that all nodes share.
func TestPVEStorageDiscovery(t *testing.T) {
	conn, other := uuid.New(), uuid.New()
	node := uuid.New()
	st := func(c uuid.UUID, n, name, typ string, shared float64) pveResource {
		return pveResource{conn: c, typ: "storage", node: n, storage: name, data: map[string]any{"storage": name, "plugintype": typ, "shared": shared}}
	}
	resources := []pveResource{
		{conn: conn, typ: "node", node: "pve1", status: "online"},
		{conn: conn, typ: "node", node: "pve2", status: "online"},
		{conn: conn, typ: "node", node: "pve0", status: "offline"},
		{conn: other, typ: "node", node: "alpha", status: "online"},
		st(conn, "pve1", "local", "dir", 0), st(conn, "pve1", "local-zfs", "zfspool", 0), st(conn, "pve1", "local-lvm", "lvmthin", 0),
		st(conn, "pve1", "vmdata", "dir", 0), st(conn, "pve1", "scratch", "dir", 0), st(conn, "pve1", "san", "lvm", 0),
		st(conn, "pve1", "usb", "dir", 0), st(conn, "pve1", "again", "dir", 0), st(conn, "pve1", "data", "dir", 0),
		st(conn, "pve1", "nas", "nfs", 1), st(conn, "pve2", "nas", "nfs", 1), st(conn, "pve0", "nas", "nfs", 1),
		st(conn, "pve2", "local", "dir", 0),
		// Another cluster with a storage of the same name.
		st(other, "alpha", "nas", "nfs", 1),
	}
	api := map[string]string{"/storage": `[
		{"storage":"local","type":"dir","path":"/var/lib/vz"},
		{"storage":"local-zfs","type":"zfspool","pool":"rpool/data"},
		{"storage":"local-lvm","type":"lvmthin","vgname":"pve","thinpool":"data"},
		{"storage":"vmdata","type":"dir","path":"/tank/vmdata/images"},
		{"storage":"scratch","type":"dir","path":"/mnt/scratch/dump/"},
		{"storage":"usb","type":"dir","path":"/tank/usb"},
		{"storage":"again","type":"dir","path":"/srv/again"},
		{"storage":"data","type":"dir","path":"/mnt/data"},
		{"storage":"san","type":"lvm","vgname":"san"},
		{"storage":"nas","type":"nfs","path":"/mnt/pve/nas","server":"nas.example.com","export":"/export"}]`}
	// The agent measures the disks of the node, and names what else is
	// mounted: a share, a disk with a file system it does not measure, and
	// a second mount of a disk.
	facts := map[uuid.UUID]*protocol.Facts{node: {Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/mapper/pve-root", Type: "ext4", SizeBytes: 100},
		{Mount: "/tank", Device: "tank", Type: "zfs", SizeBytes: 100},
		{Mount: "/tank/vmdata", Device: "tank/vmdata", Type: "zfs", SizeBytes: 100},
		{Mount: "/mnt/data", Device: "/dev/sdb1", Type: "xfs", SizeBytes: 100},
	}, Mounts: &protocol.MountFacts{Other: []string{"/mnt/scratch", "/mnt/pve/nas", "/tank/usb", "/srv/again"}}}}
	r := pveFixture(resources, api, facts)
	rows := func(h *engHost) map[string]map[string]string {
		t.Helper()
		v, err := r.value(h, "pve.storage.discovery")
		if err != nil {
			t.Fatal(err)
		}
		var list []map[string]string
		if err := json.Unmarshal([]byte(v), &list); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]string{}
		for _, row := range list {
			out[row["{#STORAGE}"]] = row
		}
		return out
	}
	got := rows(&engHost{name: "pve1", nodeID: &node})
	for name, want := range map[string][3]string{
		// pool, file system, primary
		"local":     {"", "/", "1"},
		"local-zfs": {"rpool", "", "1"},
		"local-lvm": {"pve/data", "", "1"},
		"vmdata":    {"tank", "", "1"},
		"data":      {"", "/mnt/data", "1"},
		// A directory on a share that was mounted by hand, on a disk the
		// agent does not measure, and on a second mount of a disk: nobody
		// else reports that space, so the storage is not placed on the disk
		// or the pool above it.
		"scratch": {"", "", "1"},
		"usb":     {"", "", "1"},
		"again":   {"", "", "1"},
		"san":     {"", "", "1"},
		// pve0 comes first by name but is offline.
		"nas": {"", "", "1"},
	} {
		row := got[name]
		if row == nil || row["{#POOL}"] != want[0] || row["{#FSNAME}"] != want[1] || row["{#PRIMARY}"] != want[2] {
			t.Errorf("%s: %v, want pool %q, file system %q, primary %q", name, row, want[0], want[1], want[2])
		}
	}
	if len(got) != 10 || got["nas"]["{#SHARED}"] != "1" || got["san"]["{#TYPE}"] != "lvm" {
		t.Errorf("rows: %v", got)
	}
	// An agent from before the list of other mounts cannot rule out a share
	// in between: only a storage that is a mount point itself is placed.
	old := *facts[node]
	old.Mounts = nil
	r = pveFixture(resources, api, map[uuid.UUID]*protocol.Facts{node: &old})
	got = rows(&engHost{name: "pve1", nodeID: &node})
	for name, want := range map[string][2]string{
		"local": {"", ""}, "vmdata": {"", ""}, "scratch": {"", ""}, "usb": {"", ""},
		"data": {"", "/mnt/data"}, "local-zfs": {"rpool", ""}, "local-lvm": {"pve/data", ""},
	} {
		if row := got[name]; row == nil || row["{#POOL}"] != want[0] || row["{#FSNAME}"] != want[1] {
			t.Errorf("older agent, %s: %v, want pool %q, file system %q", name, row, want[0], want[1])
		}
	}
	r = pveFixture(resources, api, facts)
	// The second node leaves the shared storage to the first; without an
	// agent a directory storage is not placed.
	got = rows(&engHost{name: "pve2"})
	if got["nas"]["{#PRIMARY}"] != "0" || got["local"]["{#PRIMARY}"] != "1" || got["local"]["{#FSNAME}"] != "" {
		t.Errorf("pve2: %v", got)
	}
	// When the first node goes offline the next one takes over.
	for i := range resources {
		if resources[i].typ == "node" && resources[i].node == "pve1" {
			resources[i].status = "offline"
		}
	}
	if got = rows(&engHost{name: "pve2"}); got["nas"]["{#PRIMARY}"] != "1" {
		t.Errorf("pve2 with pve1 offline: %v", got["nas"])
	}
	// With every node offline the first by name keeps it.
	for i := range resources {
		if resources[i].typ == "node" {
			resources[i].status = "offline"
		}
	}
	if got = rows(&engHost{name: "pve2"}); got["nas"]["{#PRIMARY}"] != "0" {
		t.Errorf("pve2 with all offline: %v", got["nas"])
	}
	// Without the storage configuration the storages are still found.
	r = pveFixture(resources, nil, facts)
	if got = rows(&engHost{name: "pve1", nodeID: &node}); len(got) != 10 || got["local-zfs"]["{#POOL}"] != "" {
		t.Errorf("without /storage: %v", got)
	}
}

// A guest that QEMU stopped is counted on its Proxmox node, also a VM
// without an agent.
func TestPVEGuestsStandingStill(t *testing.T) {
	conn := uuid.New()
	id := func(n int32) *int32 { return &n }
	r := pveFixture([]pveResource{
		{conn: conn, typ: "node", node: "pve1", status: "online"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(104), name: "ha", status: "io-error"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(101), name: "win11", status: "running", data: map[string]any{"qmpstatus": "io-error"}},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(102), name: "", status: "paused"},
		{conn: conn, typ: "qemu", node: "pve1", vmid: id(103), name: "web", status: "running"},
		{conn: conn, typ: "lxc", node: "pve1", vmid: id(110), name: "db", status: "stopped"},
		{conn: conn, typ: "qemu", node: "pve2", vmid: id(201), name: "far", status: "io-error"},
	}, nil, nil)
	h := &engHost{name: "PVE1"}
	for key, want := range map[string]string{
		"pve.guests.count[io-error,internal-error]": "2",
		"pve.guests.list[io-error,internal-error]":  "101 (win11): io-error, 104 (ha): io-error",
		"pve.guests.count[paused]":                  "1",
		"pve.guests.list[paused]":                   "102: paused",
		"pve.guests.count[internal-error]":          "0",
		"pve.guests.list[internal-error]":           "",
		"pve.guests.count[Paused, stopped]":         "2",
	} {
		if got, err := r.value(h, key); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, err, want)
		}
	}
	if _, err := r.value(h, "pve.guests.count"); err == nil {
		t.Error("no state given")
	}
	if _, err := r.value(&engHost{name: "elsewhere"}, "pve.guests.count[paused]"); err == nil {
		t.Error("a host that is no Proxmox node gave a count")
	}
}

// TestShippedDiskProblems runs the shipped templates on a Proxmox node
// through the engine: the file systems come from the facts of the agent
// and a stand-in VictoriaMetrics, the storage and the guests from the
// Proxmox inventory.
func TestShippedDiskProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	conn := uuid.New()
	var node uuid.UUID
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at) VALUES ($1, 'pve', 'https://pve.example.com:8006', 't', 'x', 'k', now())`, conn)
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('pve1', 'proxmox') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	facts, _ := json.Marshal(protocol.Facts{Hostname: "pve1", Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/mapper/pve-root", Type: "ext4", SizeBytes: 100},
		{Mount: "/tank", Device: "tank", Type: "zfs", SizeBytes: 100},
	}, Mounts: &protocol.MountFacts{Other: []string{"/mnt/pve/nas"}}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, facts)
	storage := func(name, typ string, used int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"storage": name, "plugintype": typ, "disk": used, "maxdisk": 1000, "shared": 0})
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'storage', 'pve1', NULL, $3, 'available', $4, now())
			ON CONFLICT (connection_id, pve_id) DO UPDATE SET data = $4`, conn, "storage/pve1/"+name, name, data)
	}
	guest := func(vmid int, name, status string) {
		t.Helper()
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'qemu', 'pve1', $3, $4, $5, '{}', now())
			ON CONFLICT (connection_id, pve_id) DO UPDATE SET status = $5`, conn, fmt.Sprintf("qemu/%d", vmid), vmid, name, status)
	}
	exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{"cpu": 0.1, "mem": 1, "maxmem": 4}', now())`, conn)
	storage("local", "dir", 300)
	storage("tank-vm", "zfspool", 400)
	storage("backup", "pbs", 500)
	guest(101, "win11", "running")
	guest(102, "db", "running")

	// The stand-in VictoriaMetrics answers the occupancy of / and of
	// /tank; everything else is quiet.
	var mu sync.Mutex
	root, tank := 40.0, 40.0
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		v := "1"
		switch {
		case strings.Contains(q, "100 * (") && strings.Contains(q, `mountpoint="/"`):
			v = fmt.Sprintf("%.4f", root)
		case strings.Contains(q, "100 * (") && strings.Contains(q, `mountpoint="/tank"`):
			v = fmt.Sprintf("%.4f", tank)
		}
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetProxmoxAPI(func(_ context.Context, _ uuid.UUID, path string) (json.RawMessage, error) {
		if path == "/storage" {
			return json.RawMessage(`[{"storage":"local","type":"dir","path":"/var/lib/vz"},{"storage":"tank-vm","type":"zfspool","pool":"tank/vm"},{"storage":"backup","type":"pbs"}]`), nil
		}
		return nil, fmt.Errorf("path %s", path)
	})
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := hosts[0].ID
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge Proxmox VE" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	// The disk rules of this test: everything else the templates raise on
	// a node made of test data is left out.
	mine := regexp.MustCompile(`schijf|Opslag|Gast`)
	step := func(minutes int, each func()) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if each != nil {
				each()
			}
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			if mine.MatchString(p.Name) {
				out[p.Name] = p
			}
		}
		return out
	}
	names := func(m map[string]Problem) []string {
		var out []string
		for n := range m {
			out = append(out, n)
		}
		return out
	}
	if got := step(8, nil); len(got) != 0 {
		t.Fatalf("quiet node: %v", names(got))
	}

	// What the discovery made: the full set of rules for the disk of the
	// node, only the level rules for the dataset of a pool and for a
	// share, and a rule set per storage.
	var triggers []string
	rows, err := pool.Query(ctx, `SELECT name FROM mon_triggers WHERE host_id = $1 AND discovered_by IS NOT NULL ORDER BY name`, host)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		triggers = append(triggers, n)
	}
	rows.Close()
	all := "\n" + strings.Join(triggers, "\n") + "\n"
	for _, want := range []string{
		"/: schijf is vol", "/: schijf loopt snel vol", "/: schijf loopt vol", "/: schijf bijna vol", "/: schijf raakt vol",
		"/tank: schijf bijna vol",
		"Opslag tank-vm op pve1 is vol", "Opslag tank-vm op pve1 loopt snel vol", "Opslag tank-vm op pve1 loopt vol", "Opslag tank-vm op pve1 bijna vol",
		"Opslag backup op pve1 is vol",
	} {
		if !strings.Contains(all, "\n"+want+"\n") {
			t.Errorf("no trigger %q", want)
		}
	}
	for _, not := range []string{"/tank: schijf is vol", "/tank: schijf loopt snel vol", "/tank: schijf loopt vol", "/mnt/pve/nas: schijf bijna vol"} {
		if strings.Contains(all, "\n"+not+"\n") {
			t.Errorf("trigger %q should not be there", not)
		}
	}
	if t.Failed() {
		t.Fatalf("triggers:%s", all)
	}

	// The disk of the node starts to fill: 0.5 % a minute. Twenty minutes
	// of that is not a pace yet; when it filled the last half hour, the
	// pace rule raises a disaster with the time left.
	got := step(20, func() { mu.Lock(); root += 0.5; mu.Unlock() })
	if len(got) != 0 {
		t.Fatalf("20 minutes of filling: %v", names(got))
	}
	got = step(12, func() { mu.Lock(); root += 0.5; mu.Unlock() })
	fast, ok := got["/: schijf loopt snel vol"]
	if !ok || fast.Severity != 5 || fast.Suppressed != "" || len(got) != 1 {
		t.Fatalf("half an hour of filling: %+v", got)
	}
	if !regexp.MustCompile(`^1h \d+m; 5\d(\.\d+)? %$`).MatchString(fast.LastValue) {
		t.Errorf("the alert shows %q, want the time left and the level", fast.LastValue)
	}
	// It goes on until the disk is full: the pace problem stays and the
	// full disk is a new alert. The lower levels were passed while the
	// pace problem was open: they are in the list, without an alert.
	got = step(90, func() {
		mu.Lock()
		root = min(root+0.5, 99.5)
		mu.Unlock()
	})
	for name, sev := range map[string]int{"/: schijf is vol": 5, "/: schijf loopt snel vol": 5} {
		if p, ok := got[name]; !ok || p.Severity != sev || p.Suppressed != "" {
			t.Errorf("full disk: %s = %+v", name, p)
		}
	}
	for name, sev := range map[string]int{"/: schijf bijna vol": 4, "/: schijf raakt vol": 2} {
		if p, ok := got[name]; !ok || p.Severity != sev || !strings.Contains(p.Suppressed, "/: schijf loopt snel vol") {
			t.Errorf("full disk: %s = %+v, want it behind the pace problem", name, p)
		}
	}
	if p := got["/: schijf is vol"]; p.LastValue != "99.5 %" {
		t.Errorf("full disk shows %q", p.LastValue)
	}
	// The storage "local" lives on that disk: its own rules stay silent.
	storage("local", "dir", 995)
	if got = step(20, nil); len(got) != 4 {
		t.Errorf("storage on a disk the agent reports: %v", names(got))
	}
	// Space is made: everything closes.
	mu.Lock()
	root = 40
	mu.Unlock()
	storage("local", "dir", 300)
	if got = step(4, nil); len(got) != 0 {
		t.Fatalf("after cleaning up: %v", names(got))
	}

	// The pool behind tank-vm fills up while the agent does not report
	// pools: the storage rule of Proxmox raises it.
	used := 400
	got = step(40, func() { used += 10; storage("tank-vm", "zfspool", used) })
	if p, ok := got["Opslag tank-vm op pve1 loopt snel vol"]; !ok || p.Severity != 5 || p.Suppressed != "" || len(got) != 1 ||
		!regexp.MustCompile(`^\d+m; 80 %$`).MatchString(p.LastValue) {
		t.Fatalf("storage filling: %+v", got)
	}
	storage("tank-vm", "zfspool", 990)
	got = step(8, nil)
	if p, ok := got["Opslag tank-vm op pve1 is vol"]; !ok || p.Severity != 5 || p.Suppressed != "" || p.LastValue != "99 %" {
		t.Fatalf("storage full: %+v", got)
	}
	// A VM on it stops with an io-error; another one is paused by hand.
	guest(101, "win11", "io-error")
	guest(102, "db", "paused")
	got = step(4, nil)
	if p, ok := got["Gast staat stil met een fout"]; !ok || p.Severity != 4 || p.Suppressed != "" || p.LastValue != "101 (win11): io-error" {
		t.Fatalf("guest with an io-error: %+v", got)
	}
	if _, ok := got["Gast staat op pauze"]; ok {
		t.Error("a pause of four minutes is a problem already")
	}
	got = step(14, nil)
	if p, ok := got["Gast staat op pauze"]; !ok || p.Severity != 2 || p.LastValue != "102 (db): paused" {
		t.Fatalf("guest paused for a quarter of an hour: %+v", got)
	}
	// By now the storage is above its high mark for a quarter of an hour
	// too: that problem opens behind the full one, without an alert.
	if p, ok := got["Opslag tank-vm op pve1 bijna vol"]; !ok || p.Suppressed == "" {
		t.Errorf("the lower level should stay behind the full one: %+v", p)
	}
	// Now the agent reports the pool itself: the storage rules hand over.
	got = step(3, func() { s.Record(ctx, host, "cf.pool[tank,pused]", now, "99", "") })
	for name := range got {
		if strings.HasPrefix(name, "Opslag tank-vm") && !strings.Contains(name, "loopt") {
			t.Errorf("%s stays while the pool is reported", name)
		}
	}
	// Everything is put right.
	storage("tank-vm", "zfspool", 400)
	guest(101, "win11", "running")
	guest(102, "db", "running")
	if got = step(70, nil); len(got) != 0 {
		t.Fatalf("at the end: %v", names(got))
	}
}

// A storage pool through the whole engine, with a stand-in agent: what
// the discovery makes for a ZFS pool and for a thin pool, a pool that
// fills up (one alert, with the largest volumes, and none for the
// datasets on it), snapshots, metadata and a pool that loses a disk.
func TestShippedPoolProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('store1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node)
	facts, _ := json.Marshal(protocol.Facts{Hostname: "store1", Filesystems: []protocol.Filesystem{
		{Mount: "/", Device: "/dev/sda2", Type: "ext4", SizeBytes: 100},
		{Mount: "/tank", Device: "tank", Type: "zfs", SizeBytes: 100},
		{Mount: "/tank/data", Device: "tank/data", Type: "zfs", SizeBytes: 100},
	}, Mounts: &protocol.MountFacts{Other: []string{}}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, node, facts)

	// What the node reports: the level of each file system (through the
	// stand-in VictoriaMetrics) and the pools (through the stand-in agent).
	var mu sync.Mutex
	level := map[string]float64{"/": 40, "/tank": 30, "/tank/data": 30}
	const detail = "top: data/vm-101-disk-0 500 GiB, backup 96.5 GiB; snapshots: 300 GiB (data/vm-101-disk-0 300 GiB 3× 83d)"
	agent := map[string]string{
		"cf.pool.discovery":        `[{"{#POOLTYPE}":"zfs","{#POOL}":"tank"},{"{#POOLTYPE}":"lvmthin","{#POOL}":"pve/data"}]`,
		"cf.pool[tank,pused]":      "40",
		"cf.pool[tank,size]":       "1000",
		"cf.pool[tank,free]":       "600",
		"cf.pool[tank,health]":     "ONLINE",
		"cf.pool[tank,snapshots]":  "100",
		"cf.pool[tank,detail]":     detail,
		"cf.pool[pve/data,pused]":  "50",
		"cf.pool[pve/data,size]":   "1000",
		"cf.pool[pve/data,free]":   "500",
		"cf.pool[pve/data,meta]":   "12",
		"cf.pool[pve/data,detail]": "top: vm-201-disk-0 300 GiB",
	}
	asked := map[string]int{}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		v := "1"
		if strings.Contains(q, "100 * (") {
			for mount, l := range level {
				if strings.Contains(q, `mountpoint="`+mount+`"`) {
					v = fmt.Sprintf("%.4f", l)
				}
			}
		}
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			asked[q.Key]++
			if v, ok := agent[q.Key]; ok && v != "" {
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: v})
			} else {
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
			}
		}
		return res, nil
	})
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	host := hosts[0].ID
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge Linux-node" {
			if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &host}); err != nil {
				t.Fatal(err)
			}
		}
	}

	now := time.Now()
	s.eng.started = now.Add(-2 * time.Hour)
	mine := regexp.MustCompile(`schijf|Opslagpool`)
	step := func(minutes int, each func()) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if each != nil {
				mu.Lock()
				each()
				mu.Unlock()
			}
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			if mine.MatchString(p.Name) {
				out[p.Name] = p
			}
		}
		return out
	}
	names := func(m map[string]Problem) []string {
		var out []string
		for n, p := range m {
			if p.Suppressed != "" {
				n += " (stil)"
			}
			out = append(out, n)
		}
		sort.Strings(out)
		return out
	}
	set := func(key string, v float64) { agent[key] = strconv.FormatFloat(v, 'f', 2, 64) }
	if got := step(8, nil); len(got) != 0 {
		t.Fatalf("quiet node: %v", names(got))
	}

	// What the discovery made of the two pools.
	list := func(table string) string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT name FROM `+table+` WHERE host_id = $1 AND discovered_by IS NOT NULL ORDER BY name`, host)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(n, "Opslagpool") || strings.Contains(n, "/tank") && strings.Contains(n, "schijf") {
				out = append(out, n)
			}
		}
		return "\n" + strings.Join(out, "\n") + "\n"
	}
	wantItems := `
Opslagpool pve/data: bezetting
Opslagpool pve/data: grootste volumes en snapshots
Opslagpool pve/data: grootte
Opslagpool pve/data: metadata in gebruik
Opslagpool pve/data: vrij
Opslagpool tank: bezetting
Opslagpool tank: datafouten
Opslagpool tank: fouten na de laatste scrub
Opslagpool tank: fouten op de schijven
Opslagpool tank: grootste volumes en snapshots
Opslagpool tank: grootte
Opslagpool tank: ruimte die alleen snapshots vasthouden
Opslagpool tank: tijd sinds de laatste scrub
Opslagpool tank: toestand
Opslagpool tank: vrij
`
	if got := list("mon_items"); !strings.HasSuffix(got, wantItems) {
		t.Errorf("items of the pools:%s", got)
	}
	wantTriggers := `
/tank/data: schijf bijna vol
/tank/data: schijf raakt vol
/tank: schijf bijna vol
/tank: schijf raakt vol
Opslagpool pve/data bijna vol
Opslagpool pve/data is vol
Opslagpool pve/data loopt snel vol
Opslagpool pve/data loopt vol
Opslagpool pve/data: metadata bijna vol
Opslagpool pve/data: metadata is vol
Opslagpool tank bijna vol
Opslagpool tank is gedegradeerd
Opslagpool tank is uitgevallen
Opslagpool tank is vol
Opslagpool tank loopt snel vol
Opslagpool tank loopt vol
Opslagpool tank: de laatste scrub liet fouten achter
Opslagpool tank: een schijf telt fouten
Opslagpool tank: gegevens beschadigd
Opslagpool tank: snapshots houden veel ruimte vast
Opslagpool tank: te lang niet gescrubd
`
	if got := list("mon_triggers"); got != wantTriggers {
		t.Errorf("triggers of the pools and their datasets:%s", got)
	}
	// A key that a kind of pool does not have is never asked.
	mu.Lock()
	for _, key := range []string{"cf.pool[tank,meta]", "cf.pool[pve/data,health]", "cf.pool[pve/data,snapshots]",
		"cf.pool.zfs[pve/data,errors]", "cf.pool.zfs[pve/data,scrub.errors]", "cf.pool.zfs[pve/data,device.errors]", "cf.pool.zfs[pve/data,scrub.age]"} {
		if asked[key] != 0 {
			t.Errorf("%s was asked %d times", key, asked[key])
		}
	}
	if asked["cf.pool[tank,pused]"] < 5 || asked["cf.pool[pve/data,meta]"] == 0 {
		t.Errorf("the agent was asked: %v", asked)
	}
	mu.Unlock()
	// The agent of this node is from before the errors and the scrub of a
	// ZFS pool: it does not know their key. The items ask for a newer
	// agent and are no error.
	zfsValues := []string{"errors", "scrub.errors", "device.errors", "scrub.age"}
	for _, what := range zfsValues {
		var na, itemErr string
		key := "cf.pool.zfs[tank," + what + "]"
		if err := pool.QueryRow(ctx, `SELECT not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host, key).Scan(&na, &itemErr); err != nil ||
			!strings.Contains(na, "nieuwere agent") || itemErr != "" {
			t.Errorf("%s on an older agent: does not apply %q, error %q (%v)", key, na, itemErr, err)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// The pool fills up at 0.5 % a minute, and the datasets on it see
	// their space shrink with it. After half an hour there is one alert:
	// the pool, with the time left, the level and what takes the space.
	p := 40.0
	fill := func() {
		p = min(p+0.5, 99.5)
		set("cf.pool[tank,pused]", p)
		level["/tank"], level["/tank/data"] = p-1, p-1
	}
	if got := step(20, fill); len(got) != 0 {
		t.Fatalf("20 minutes of filling: %v", names(got))
	}
	got := step(12, fill)
	fast, ok := got["Opslagpool tank loopt snel vol"]
	if !ok || fast.Severity != 5 || fast.Suppressed != "" || len(got) != 1 {
		t.Fatalf("half an hour of filling: %v", names(got))
	}
	if !regexp.MustCompile(`^1h \d+m; 5\d(\.\d+)? %; ` + regexp.QuoteMeta(detail) + `$`).MatchString(fast.LastValue) {
		t.Errorf("the alert shows %q, want the time left, the level and the largest volumes", fast.LastValue)
	}
	// It goes on until the pool is full. The pool says so; the datasets
	// on it are at the same level and say nothing.
	got = step(100, fill)
	if want := []string{"Opslagpool tank bijna vol (stil)", "Opslagpool tank is vol", "Opslagpool tank loopt snel vol"}; strings.Join(names(got), "|") != strings.Join(want, "|") {
		t.Fatalf("full pool: %v, want %v", names(got), want)
	}
	if v := got["Opslagpool tank is vol"]; v.Severity != 5 || v.LastValue != "99.5 %; "+detail {
		t.Errorf("full pool: %+v", v)
	}
	// By now snapshots hold 60 % of the pool: that is said in the alert
	// of the full pool, not in one of its own.
	step(12, func() { agent["cf.pool[tank,snapshots]"] = "600" })
	got = step(1, nil)
	if v, ok := got["Opslagpool tank: snapshots houden veel ruimte vast"]; !ok || v.Suppressed == "" || v.Severity != 2 {
		t.Errorf("snapshots while the pool is full: %v", names(got))
	}
	// Snapshots are removed by the administrator: the pool has room again
	// and every problem closes.
	p = 40
	step(1, func() {
		set("cf.pool[tank,pused]", p)
		agent["cf.pool[tank,snapshots]"] = "100"
		level["/tank"], level["/tank/data"] = 39, 39
	})
	if got = step(12, nil); len(got) != 0 {
		t.Fatalf("after making room: %v", names(got))
	}

	// A dataset with a quota is almost at its limit while the pool has
	// room: that is its own problem.
	got = step(8, func() { level["/tank/data"] = 96 })
	if v, ok := got["/tank/data: schijf bijna vol"]; !ok || v.Suppressed != "" || v.Severity != 4 || len(got) != 2 {
		t.Fatalf("a dataset at its quota: %v", names(got))
	}
	if v, ok := got["/tank/data: schijf raakt vol"]; !ok || v.Suppressed == "" {
		t.Errorf("the lower level should stay behind the high one: %v", names(got))
	}
	if got = step(8, func() { level["/tank/data"] = 39 }); len(got) != 0 {
		t.Fatalf("the dataset has room again: %v", names(got))
	}

	// Snapshots alone hold more than 30 % of the pool.
	step(11, func() { agent["cf.pool[tank,snapshots]"] = "350" })
	got = step(1, nil)
	if v, ok := got["Opslagpool tank: snapshots houden veel ruimte vast"]; !ok || v.Suppressed != "" || v.Severity != 2 || len(got) != 1 ||
		v.LastValue != "350 B; "+detail {
		t.Fatalf("snapshots hold a third: %v %+v", names(got), v)
	}
	step(11, func() { agent["cf.pool[tank,snapshots]"] = "100" })
	if got = step(1, nil); len(got) != 0 {
		t.Fatalf("snapshots removed: %v", names(got))
	}

	// The metadata of the thin pool runs full while there is room for
	// data: high first, then a disaster.
	step(6, func() { agent["cf.pool[pve/data,meta]"] = "85" })
	got = step(6, nil)
	if v, ok := got["Opslagpool pve/data: metadata bijna vol"]; !ok || v.Suppressed != "" || v.Severity != 4 || v.LastValue != "85 %" || len(got) != 1 {
		t.Fatalf("metadata at 85 %%: %v %+v", names(got), v)
	}
	step(6, func() { agent["cf.pool[pve/data,meta]"] = "96.5" })
	got = step(6, nil)
	if v, ok := got["Opslagpool pve/data: metadata is vol"]; !ok || v.Suppressed != "" || v.Severity != 5 || v.LastValue != "96.5 %" || len(got) != 2 {
		t.Fatalf("metadata at 96.5 %%: %v %+v", names(got), v)
	}
	step(6, func() { agent["cf.pool[pve/data,meta]"] = "12" })
	if got = step(6, nil); len(got) != 0 {
		t.Fatalf("metadata enlarged: %v", names(got))
	}

	// A disk of the ZFS pool fails, and then a second one.
	step(6, func() { agent["cf.pool[tank,health]"] = "DEGRADED" })
	got = step(1, nil)
	if v, ok := got["Opslagpool tank is gedegradeerd"]; !ok || v.Suppressed != "" || v.Severity != 4 || v.LastValue != "DEGRADED" || len(got) != 1 {
		t.Fatalf("degraded pool: %v %+v", names(got), v)
	}
	step(6, func() { agent["cf.pool[tank,health]"] = "SUSPENDED" })
	got = step(1, nil)
	if v, ok := got["Opslagpool tank is uitgevallen"]; !ok || v.Suppressed != "" || v.Severity != 5 || v.LastValue != "SUSPENDED" || len(got) != 1 {
		t.Fatalf("suspended pool: %v %+v", names(got), v)
	}

	// The pool is back, and the agent of the node is updated: it gives
	// what the pool says about its own data. A pool without errors that
	// was scrubbed ten days ago raises nothing.
	const day = 24 * 3600
	zfs := func(what string, v int) { agent["cf.pool.zfs[tank,"+what+"]"] = strconv.Itoa(v) }
	step(31, func() {
		agent["cf.pool[tank,health]"] = "ONLINE"
		zfs("errors", 0)
		zfs("scrub.errors", 0)
		zfs("device.errors", 0)
		zfs("scrub.age", 10*day)
	})
	if got = step(1, nil); len(got) != 0 {
		t.Fatalf("a pool without errors: %v", names(got))
	}
	for _, what := range zfsValues {
		var value, na, itemErr string
		key := "cf.pool.zfs[tank," + what + "]"
		if err := pool.QueryRow(ctx, `SELECT value, not_applicable, error FROM mon_item_values WHERE host_id = $1 AND key = $2`, host, key).Scan(&value, &na, &itemErr); err != nil ||
			value == "" || na != "" || itemErr != "" {
			t.Errorf("%s on an updated agent: %q, does not apply %q, error %q (%v)", key, value, na, itemErr, err)
		}
	}
	const (
		damaged, scrubFound   = "Opslagpool tank: gegevens beschadigd", "Opslagpool tank: de laatste scrub liet fouten achter"
		diskErrors, scrubLate = "Opslagpool tank: een schijf telt fouten", "Opslagpool tank: te lang niet gescrubd"
	)
	// A disk starts to count errors while the pool still works: an
	// average problem with the count.
	step(6, func() { zfs("device.errors", 4) })
	got = step(1, nil)
	if v, ok := got[diskErrors]; !ok || v.Suppressed != "" || v.Severity != 3 || v.LastValue != "4" || len(got) != 1 {
		t.Fatalf("a disk that counts errors: %v %+v", names(got), v)
	}
	// A scrub finds blocks it cannot repair. The damaged data alerts; the
	// scrub that found it is in the list and waits behind it.
	step(11, func() { zfs("errors", 2); zfs("scrub.errors", 2) })
	got = step(1, nil)
	if v, ok := got[damaged]; !ok || v.Suppressed != "" || v.Severity != 4 || v.LastValue != "2" || len(got) != 3 {
		t.Fatalf("damaged data: %v %+v", names(got), v)
	}
	if v, ok := got[scrubFound]; !ok || v.Suppressed == "" || v.Severity != 4 {
		t.Errorf("the scrub that found the damage should wait behind it: %v", names(got))
	}
	// The files are restored and the pool no longer lists them, but no
	// scrub has confirmed it yet: now the scrub rule speaks.
	step(6, func() { zfs("errors", 0) })
	got = step(1, nil)
	if v, ok := got[scrubFound]; !ok || v.Suppressed != "" || v.LastValue != "2" || len(got) != 2 {
		t.Fatalf("after the restore, before a new scrub: %v %+v", names(got), v)
	}
	// A new scrub finds nothing; the counts of the disk are still there
	// until someone clears them.
	step(11, func() { zfs("scrub.errors", 0); zfs("scrub.age", 0) })
	got = step(1, nil)
	if _, ok := got[diskErrors]; !ok || len(got) != 1 {
		t.Fatalf("after a clean scrub: %v", names(got))
	}
	step(6, func() { zfs("device.errors", 0) })
	if got = step(1, nil); len(got) != 0 {
		t.Fatalf("after zpool clear: %v", names(got))
	}
	// Nobody scrubs the pool for 41 days: a warning with the time. A
	// scrub that starts closes it.
	step(31, func() { zfs("scrub.age", 41*day) })
	got = step(1, nil)
	if v, ok := got[scrubLate]; !ok || v.Suppressed != "" || v.Severity != 2 || v.LastValue != "41d" || len(got) != 1 {
		t.Fatalf("41 days without a scrub: %v %+v", names(got), v)
	}
	step(31, func() { zfs("scrub.age", 0) })
	if got = step(1, nil); len(got) != 0 {
		t.Fatalf("a scrub runs: %v", names(got))
	}
	// A pool that failed says it once: its errors wait behind that.
	step(11, func() {
		agent["cf.pool[tank,health]"] = "SUSPENDED"
		zfs("errors", 7)
		zfs("scrub.errors", 7)
		zfs("device.errors", 90)
		zfs("scrub.age", 41*day)
	})
	step(31, nil)
	got = step(1, nil)
	if v, ok := got["Opslagpool tank is uitgevallen"]; !ok || v.Suppressed != "" || len(got) != 5 {
		t.Fatalf("a pool that failed with errors: %v", names(got))
	}
	for _, name := range []string{damaged, scrubFound, diskErrors, scrubLate} {
		if v, ok := got[name]; !ok || v.Suppressed == "" {
			t.Errorf("%s should wait behind the pool that failed: %v", name, names(got))
		}
	}
	// The pool is back with its errors: now the damaged data alerts, and
	// the pool that was not scrubbed. The scrub and the disk still wait
	// behind the damaged data.
	step(6, func() { agent["cf.pool[tank,health]"] = "ONLINE" })
	got = step(1, nil)
	if want := []string{scrubFound + " (stil)", diskErrors + " (stil)", damaged, scrubLate}; strings.Join(names(got), "|") != strings.Join(want, "|") {
		t.Fatalf("the pool is back with its errors: %v, want %v", names(got), want)
	}
	step(31, func() {
		zfs("errors", 0)
		zfs("scrub.errors", 0)
		zfs("device.errors", 0)
		zfs("scrub.age", 0)
	})
	if got = step(1, nil); len(got) != 0 {
		t.Fatalf("at the end: %v", names(got))
	}
}
