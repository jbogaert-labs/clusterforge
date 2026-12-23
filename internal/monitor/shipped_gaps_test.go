package monitor

import (
	"strings"
	"testing"
	"time"
)

// shippedTrigger finds a trigger (or trigger prototype) of a shipped
// template by template and trigger name.
func shippedTrigger(t *testing.T, template, name string) TriggerInput {
	t.Helper()
	for _, st := range shippedTemplates() {
		if st.input.Name != template {
			continue
		}
		all := append([]TriggerInput{}, st.triggers...)
		for _, r := range st.rules {
			all = append(all, r.TriggerPrototypes...)
		}
		for _, tr := range all {
			if tr.Name == name {
				return tr
			}
		}
	}
	t.Fatalf("%s: trigger %q not found", template, name)
	return TriggerInput{}
}

func shippedRule(t *testing.T, template, key string) DiscoveryRuleInput {
	t.Helper()
	for _, st := range shippedTemplates() {
		if st.input.Name != template {
			continue
		}
		for _, r := range st.rules {
			if r.Key == key {
				return r
			}
		}
	}
	t.Fatalf("%s: rule %s not found", template, key)
	return DiscoveryRuleInput{}
}

func shippedMacro(template, name string) string {
	for _, st := range shippedTemplates() {
		if st.input.Name != template {
			continue
		}
		for _, m := range st.input.Macros {
			if m.Macro == name {
				return m.Value
			}
		}
	}
	return ""
}

// series builds a history, newest first, one value per step back from now.
func series(now time.Time, step time.Duration, values ...string) []Sample {
	out := make([]Sample, len(values))
	for i, v := range values {
		out[i] = Sample{At: now.Add(-time.Duration(i) * step), Value: v}
	}
	return out
}

// evalTrigger evaluates a trigger expression with the given history per item
// key and, for a cluster trigger, the
// history per host. Macros come from the template.
func evalTrigger(t *testing.T, template string, tr TriggerInput, now time.Time, hist map[string][]Sample, each map[string][][]Sample) (bool, bool) {
	t.Helper()
	e, err := ParseExpression(strings.ReplaceAll(tr.Expression, "{#UNIT.NAME}", "clamav-freshclam.service"))
	if err != nil {
		t.Fatalf("%s: %v", tr.Name, err)
	}
	h := func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }
	var ea Each
	if each != nil {
		ea = func(ref string) [][]Sample { return each[ref] }
	}
	macros := func(name, _ string) (string, bool) {
		v := shippedMacro(template, name)
		return v, v != ""
	}
	res, _, ok := e.EvalEach(now, now.Add(-24*time.Hour), h, ea, nil, macros)
	return res, ok
}

// A Patroni replica that stays on an older timeline than the leader raises
// a cluster problem; right after a failover, while the replicas catch up,
// it does not.
func TestShippedPatroniTimeline(t *testing.T) {
	const db = "ClusterForge database"
	tr := shippedTrigger(t, db, "Replica op een andere timeline dan de leider")
	if tr.Scope != "cluster" || tr.Severity == nil || *tr.Severity != 4 {
		t.Fatalf("scope/severity: %+v", tr)
	}
	now := time.Now()
	step := time.Minute
	tl := func(v ...string) []Sample { return series(now, step, v...) }
	cases := []struct {
		name  string
		hosts [][]Sample
		want  bool
	}{
		{"all on one timeline", [][]Sample{tl("5", "5", "5", "5", "5", "5"), tl("5", "5", "5", "5", "5", "5"), tl("5", "5", "5", "5", "5", "5")}, false},
		{"failover 2 minutes ago, replicas follow", [][]Sample{tl("6", "6", "5", "5", "5", "5"), tl("6", "5", "5", "5", "5", "5"), tl("5", "5", "5", "5", "5", "5")}, false},
		{"replica stuck on the old timeline", [][]Sample{tl("6", "6", "6", "6", "6", "6"), tl("6", "6", "6", "6", "6", "6"), tl("5", "5", "5", "5", "5", "5")}, true},
		{"stuck replica after a failover 3 minutes ago", [][]Sample{tl("6", "6", "6", "5", "5", "5"), tl("5", "5", "5", "5", "5", "5")}, false},
	}
	for _, c := range cases {
		got, ok := evalTrigger(t, db, tr, now, nil, map[string][][]Sample{"cf.db.timeline": c.hosts})
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
}

// An enabled service that does not run raises a problem after two
// measurements; one that runs, restarts or starts does not.
func TestShippedUnitNotRunning(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	tr := shippedTrigger(t, ln, "{#UNIT.NAME} draait niet")
	now := time.Now()
	key := "systemd.unit.info[clamav-freshclam.service,ActiveState]"
	result := "systemd.unit.info[clamav-freshclam.service,Result]"
	for _, c := range []struct {
		values []string
		result string
		want   bool
	}{
		{[]string{"active", "active"}, "success", false},
		{[]string{"inactive", "active"}, "success", false}, // one measurement: wait for the next
		{[]string{"inactive", "inactive"}, "success", true},
		{[]string{"failed", "inactive"}, "exit-code", true},
		{[]string{"activating", "failed"}, "exit-code", false}, // restarting
		// ExecCondition= said no, as on a standby node.
		{[]string{"inactive", "inactive"}, "exec-condition", false},
	} {
		got, ok := evalTrigger(t, ln, tr, now, map[string][]Sample{
			key:    series(now, 5*time.Minute, c.values...),
			result: series(now, 5*time.Minute, c.result),
		}, nil)
		if !ok || got != c.want {
			t.Errorf("%v %s: got %v (known %v), want %v", c.values, c.result, got, ok, c.want)
		}
	}

	// The discovery only keeps enabled services that should keep running.
	rule := shippedRule(t, ln, "systemd.unit.discovery[service]")
	if rule.Type != "agent" {
		t.Fatalf("rule type %q", rule.Type)
	}
	ignore := shippedMacro(ln, "{$CF.UNIT.IGNORE}")
	expand := func(s string) string { return strings.ReplaceAll(s, "{$CF.UNIT.IGNORE}", ignore) }
	row := func(name, state, typ, trig, cond string) map[string]string {
		return map[string]string{"{#UNIT.NAME}": name, "{#UNIT.UNITFILESTATE}": state, "{#UNIT.SERVICETYPE}": typ, "{#UNIT.TRIGGEREDBY}": trig, "{#UNIT.CONDITION}": cond}
	}
	for _, c := range []struct {
		row  map[string]string
		want bool
	}{
		{row("clamav-freshclam.service", "enabled", "forking", "", "yes"), true},
		{row("nginx.service", "disabled", "forking", "", "yes"), false},
		{row("e2scrub_reap.service", "enabled", "oneshot", "", "yes"), false},
		{row("apt-daily.service", "static", "oneshot", "apt-daily.timer", "yes"), false},
		{row("fstrim.service", "enabled", "simple", "fstrim.timer", "yes"), false},
		{row("systemd-timesyncd.service", "enabled", "notify", "", "yes"), false},
		{row("getty@tty1.service", "enabled", "idle", "", "yes"), false},
		{row("rsync.service", "enabled", "simple", "", "no"), false},
		// An agent before protocol 74 sends no unit file state: nothing found.
		{map[string]string{"{#UNIT.NAME}": "nginx.service"}, false},
	} {
		got, err := rule.Filter.matches(c.row, expand)
		if err != nil || got != c.want {
			t.Errorf("%v: got %v (%v), want %v", c.row, got, err, c.want)
		}
	}
}

// A new agent version gives one information problem until the next
// measurement with the same version.
func TestShippedAgentVersionChanged(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	tr := shippedTrigger(t, ln, "Agentversie gewijzigd")
	if tr.Severity == nil || *tr.Severity != 1 {
		t.Fatalf("severity: %v", tr.Severity)
	}
	now := time.Now()
	for _, c := range []struct {
		values []string
		want   bool
	}{
		{[]string{"0.21.0", "0.20.0"}, true},
		{[]string{"0.21.0", "0.21.0", "0.20.0"}, false},
		{[]string{"1.0", "1.0"}, false},
	} {
		got, ok := evalTrigger(t, ln, tr, now, map[string][]Sample{"agent.version": series(now, time.Hour, c.values...)}, nil)
		if !ok || got != c.want {
			t.Errorf("%v: got %v (known %v), want %v", c.values, got, ok, c.want)
		}
	}
}

// Load is watched once, on the Proxmox host; a container is checked against
// its own CPU limit, and no longer carries the old load macro of 1000.
func TestShippedLoadAndGuestCPU(t *testing.T) {
	const ct, pv = "ClusterForge LXC-container", "ClusterForge Proxmox VE"
	if v := shippedMacro(ct, "{$LOAD_AVG_PER_CPU.MAX.WARN}"); v != "" {
		t.Errorf("container still sets the load macro: %s", v)
	}
	now := time.Now()
	cpu := shippedTrigger(t, ct, "Container zit aan zijn CPU-limiet")
	busy := series(now, time.Minute, "97", "95", "99", "93", "96", "98", "95", "97", "96", "94", "99", "95", "97", "96", "98", "95")
	if got, ok := evalTrigger(t, ct, cpu, now, map[string][]Sample{"pve.guest.cpu": busy}, nil); !ok || !got {
		t.Errorf("busy container: %v %v", got, ok)
	}
	busy[3].Value = "40"
	if got, _ := evalTrigger(t, ct, cpu, now, map[string][]Sample{"pve.guest.cpu": busy}, nil); got {
		t.Error("container with a quiet minute still at its limit")
	}

	// One rule for the load, in the template every Linux node has: hardware,
	// a VM and a Proxmox host get it there, and a container has no value
	// for the item (TestLoadAndClockOfAContainer).
	const ln = "ClusterForge Linux-node"
	for _, tpl := range []string{pv, "ClusterForge VM"} {
		if v := shippedMacro(tpl, "{$LOAD_AVG_PER_CPU.MAX.WARN}"); v != "" {
			t.Errorf("%s sets its own load macro: %s", tpl, v)
		}
		for _, st := range shippedTemplates() {
			if st.input.Name != tpl {
				continue
			}
			for _, tr := range st.triggers {
				if strings.Contains(tr.Expression, "system.cpu.load") {
					t.Errorf("%s has its own load rule: %s", tpl, tr.Name)
				}
			}
		}
	}
	load := shippedTrigger(t, ln, "Load hoog")
	high := series(now, time.Minute, "2.1", "1.9", "2.4", "1.8", "2.0", "2.2")
	if got, ok := evalTrigger(t, ln, load, now, map[string][]Sample{"system.cpu.load[percpu,avg1]": high}, nil); !ok || !got {
		t.Errorf("busy machine: %v %v", got, ok)
	}
	high[2].Value = "1.2"
	if got, _ := evalTrigger(t, ln, load, now, map[string][]Sample{"system.cpu.load[percpu,avg1]": high}, nil); got {
		t.Error("a machine with a quiet minute raised the load trigger")
	}
	low := series(now, time.Minute, "0.4", "0.5", "0.3", "0.6", "0.5", "0.4")
	if got, _ := evalTrigger(t, ln, load, now, map[string][]Sample{"system.cpu.load[percpu,avg1]": low}, nil); got {
		t.Error("quiet machine raised the load trigger")
	}
}
