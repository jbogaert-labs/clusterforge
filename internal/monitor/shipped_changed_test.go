package monitor

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// changedRules are the informative rules that say something on a node
// changed, with the item each reads and where its value comes from.
//
// The host name comes from the agent: the built-in items for it give the
// name of the node in ClusterForge, which does not change with the
// machine. Its key is not the one the template already had for that name,
// or the first value of the agent would be compared with it.
var changedRules = []struct {
	template, rule, key, kind string
}{
	{linuxBase, "Hostnaam gewijzigd", "agent.hostname", "agent"},
	{linuxBase, "Besturingssysteem gewijzigd", "system.sw.os", "builtin"},
	{linuxBase, "Aantal geïnstalleerde pakketten gewijzigd", "cf.packages.installed", "agent"},
	{linuxBase, "/etc/passwd gewijzigd", "vfs.file.cksum[/etc/passwd,sha256]", "agent"},
	{"ClusterForge Linux-node", "Versie van Docker gewijzigd", "cf.docker.version", "builtin"},
	{"ClusterForge zelfbewaking", "Versie van ClusterForge gewijzigd", "cf.mon.version", "builtin"},
	{TemplateHomepage, "Homepage: andere versie actief", "vfs.file.contents[/var/lib/cf-homepage/gebouwd]", "agent"},
	{TemplateVaultX, "Vault-X: andere versie actief", "vfs.file.contents[/var/lib/cf-vaultx/gebouwd]", "agent"},
	{TemplateCssthema, "cssthema: andere versie actief", "vfs.file.contents[/var/lib/cssthema/geinstalleerde-commit]", "agent"},
	{TemplateMedia, "Media: andere versie actief", "cf.app.version[media-platform]", "builtin"},
	{TemplateAIVerslag, "AI-verslag: andere versie actief", "cf.aiverslag.version", "builtin"},
}

// shippedItem finds an item of a shipped template by its key.
func shippedItem(t *testing.T, template, key string) ItemInput {
	t.Helper()
	for _, st := range shippedTemplates() {
		if st.input.Name != template {
			continue
		}
		for _, it := range st.items {
			if it.Key == key {
				return it
			}
		}
	}
	t.Fatalf("%s: item %s not found", template, key)
	return ItemInput{}
}

// A value that differs from the one before raises an informative problem
// that can be closed by hand; the same value again does not, and one value
// says nothing yet.
func TestShippedChangedRules(t *testing.T) {
	now := time.Now()
	for _, c := range changedRules {
		tr := shippedTrigger(t, c.template, c.rule)
		if tr.Severity == nil || *tr.Severity != 1 || !tr.ManualClose || tr.RecoveryExpression != "" {
			t.Errorf("%s: %+v", c.rule, tr)
		}
		for _, h := range []struct {
			name      string
			values    []string
			want, was bool
		}{
			{"changed", []string{"b2c4", "a1f3"}, true, true},
			{"the same", []string{"a1f3", "a1f3"}, false, true},
			// Versions that read as numbers differ as numbers.
			{"a number", []string{"28.0", "27.5"}, true, true},
			{"a count", []string{"412", "415"}, true, true},
			{"the same number", []string{"412", "412"}, false, true},
			{"one value", []string{"a1f3"}, false, false},
		} {
			hist := map[string][]Sample{c.key: series(now, 12*time.Hour, h.values...)}
			if c.key == "cf.mon.version" {
				// On the host that speaks for ClusterForge itself; the
				// others are in TestShippedVersionOnReporter.
				hist["cf.mon.reporter"] = series(now, time.Minute, "1")
			}
			got, ok := evalTrigger(t, c.template, tr, now, hist, nil)
			if ok != h.was || got != h.want {
				t.Errorf("%s, %s: got %v (known %v), want %v (known %v)", c.rule, h.name, got, ok, h.want, h.was)
			}
		}
		// The item keeps no empty value, and an unchanged one twice a day.
		it := shippedItem(t, c.template, c.key)
		if it.Type != c.kind {
			t.Errorf("%s: item %s is of type %q, want %q", c.rule, c.key, it.Type, c.kind)
		}
		n := len(it.Preprocessing)
		if n < 2 || it.Preprocessing[n-2].Type != "MATCHES_REGEX" || it.Preprocessing[n-2].ErrorHandler != "DISCARD_VALUE" ||
			it.Preprocessing[n-1].Type != "DISCARD_UNCHANGED_HEARTBEAT" || !slices.Equal(it.Preprocessing[n-1].Parameters, []string{changeHeld}) {
			t.Errorf("%s: item %s is not tracked: %+v", c.rule, c.key, it.Preprocessing)
		}
	}
}

// What a tracked item keeps: the first value, a value that differs, and
// the same value once per half day. An empty value is never kept, so a
// service that says nothing for a moment is not a change.
func TestTrackedItemKeeps(t *testing.T) {
	s := NewService(nil, events.NewWriter(nil, nil), nil)
	steps := tracked(bi("cf.docker.version", "Versie van Docker", "char", "", "1h")).Preprocessing
	host, start := uuid.New(), time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	plain := func(v string) string { return v }
	for i, c := range []struct {
		after time.Duration
		value string
		kept  bool
	}{
		{0, "27.5.1", true},
		{time.Hour, "27.5.1", false},
		{2 * time.Hour, "", false},
		{3 * time.Hour, "27.5.1", false}, // empty in between was not a change
		{4 * time.Hour, "28.0.0", true},
		{5 * time.Hour, "28.0.0", false},
		{15 * time.Hour, "28.0.0", false},
		{16 * time.Hour, "28.0.0", true}, // half a day after it was kept
		{17 * time.Hour, " ", false},
	} {
		res := s.preprocess(host, "cf.docker.version", steps, c.value, "", start.Add(c.after), plain)
		if res.err != "" || res.discard == c.kept || (c.kept && res.value != c.value) {
			t.Errorf("step %d (%q after %s): %+v, want kept %v", i, c.value, c.after, res, c.kept)
		}
	}
}

// A check that failed, or that said the item does not apply, ends with the
// value that follows, also when that is the value the item had: it is
// kept, where it would otherwise be dropped as unchanged and leave the
// item in error until its heartbeat. The rule sees no change in it.
func TestTrackedItemAfterFailure(t *testing.T) {
	const ln, key = "ClusterForge Linux-node", "cf.docker.version"
	s := NewService(nil, events.NewWriter(nil, nil), nil)
	h := &engHost{id: uuid.New(), name: "node-1"}
	cfg := &engConfig{hosts: []*engHost{h}, items: []engItem{{key: key, hostID: &h.id, valueType: "char",
		pre: shippedItem(t, ln, key).Preprocessing}}}
	// The values stay in the batch: there is no database here.
	ctx, _ := s.batchValues(context.Background())
	batch := ctx.Value(valueBatchKey{}).(*valueBatch)
	stored := func() itemValue {
		at := batch.last[itemRef{h.id, key}]
		return batch.layers[at[0]][at[1]]
	}
	start := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	tr := shippedTrigger(t, ln, "Versie van Docker gewijzigd")
	for i, c := range []struct {
		after      time.Duration
		value, err string
		na         bool
		kept       int  // values in the history afterwards
		problem    bool // what the rule says afterwards
	}{
		{0, "27.5.1", "", false, 1, false},
		{time.Hour, "27.5.1", "", false, 1, false},
		{2 * time.Hour, "", "de agent antwoordt niet", false, 1, false},
		{2*time.Hour + time.Minute, "27.5.1", "", false, 2, false}, // ends the error
		{3 * time.Hour, "27.5.1", "", false, 2, false},
		{4 * time.Hour, "", "geen Docker op deze node, of Docker antwoordt niet", true, 2, false},
		{4*time.Hour + time.Minute, "27.5.1", "", false, 3, false}, // applies again
		{5 * time.Hour, "28.0.0", "", false, 4, true},
		{6 * time.Hour, "", "de agent antwoordt niet", false, 4, true},
		{6*time.Hour + time.Minute, "28.0.0", "", false, 5, false},
	} {
		at := start.Add(c.after)
		if c.na {
			s.ingestNA(ctx, cfg, h, key, c.err, at, 0)
		} else {
			s.ingestValue(ctx, cfg, h, key, c.value, c.err, at)
		}
		hist, _ := s.historyOf(h.id)(key)
		if len(hist) != c.kept {
			t.Errorf("step %d: %d values kept, want %d", i, len(hist), c.kept)
		}
		// What is stored for the item is its last value without an error,
		// the error, or why it does not apply.
		got := stored()
		switch {
		case c.na:
			if got.na != c.err || got.err != "" {
				t.Errorf("step %d: stored %+v", i, got)
			}
		case got.err != c.err || got.na != "" || (c.err == "" && got.value != hist[0].Value):
			t.Errorf("step %d: stored %+v", i, got)
		}
		open, known := evalTrigger(t, ln, tr, at, map[string][]Sample{key: hist}, nil)
		if open != c.problem || known != (len(hist) > 1) {
			t.Errorf("step %d: problem %v (known %v), want %v", i, open, known, c.problem)
		}
	}
}

// The limits of the kernel: close to the limit for processes, and limits
// that are set low.
func TestShippedKernelLimits(t *testing.T) {
	now := time.Now()
	one := func(v string) []Sample { return series(now, time.Minute, v) }
	for _, c := range []struct {
		name, rule string
		hist       map[string][]Sample
		want       bool
	}{
		{"few processes", "Bijna aan de grens voor processen", map[string][]Sample{"proc.num": one("412"), "kernel.maxproc": one("4194304")}, false},
		{"at 80 percent", "Bijna aan de grens voor processen", map[string][]Sample{"proc.num": one("26214"), "kernel.maxproc": one("32768")}, false},
		{"above 80 percent", "Bijna aan de grens voor processen", map[string][]Sample{"proc.num": one("27000"), "kernel.maxproc": one("32768")}, true},
		{"limit for processes fine", "Grens voor processen is laag", map[string][]Sample{"kernel.maxproc": one("32768")}, false},
		{"limit for processes low", "Grens voor processen is laag", map[string][]Sample{"kernel.maxproc": one("512")}, true},
		{"limit for files fine", "Grens voor open bestanden is laag", map[string][]Sample{"kernel.maxfiles": one("9223372036854775807")}, false},
		{"limit for files low", "Grens voor open bestanden is laag", map[string][]Sample{"kernel.maxfiles": one("128")}, true},
	} {
		got, ok := evalTrigger(t, linuxBase, shippedTrigger(t, linuxBase, c.rule), now, c.hist, nil)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	// A low limit that is nearly reached is one problem.
	if tr := shippedTrigger(t, linuxBase, "Grens voor processen is laag"); !slices.Contains(tr.DependsOn, "Bijna aan de grens voor processen") {
		t.Errorf("depends on %v", tr.DependsOn)
	}
}

// A network card whose traffic stays close to the speed of its link, in
// either direction. The problem closes a little under the mark, and only
// a card with a speed of its own has the rule.
func TestShippedLinkBusy(t *testing.T) {
	const (
		in, out, speed = "net.if.in[{#IFNAME}]", "net.if.out[{#IFNAME}]", "cf.net.link[{#IFNAME},speed]"
		rule           = "{#IFNAME}: link bijna vol"
	)
	now := time.Now()
	quarter := func(v string) []Sample {
		vs := make([]string, 15)
		for i := range vs {
			vs[i] = v
		}
		return series(now, time.Minute, vs...)
	}
	gbit := series(now, 5*time.Minute, "1000000000", "1000000000", "1000000000")
	tr := shippedTrigger(t, linuxBase, rule)
	if tr.Severity == nil || *tr.Severity != 2 || !slices.Contains(tr.DependsOn, "{#IFNAME}: geen link meer") {
		t.Errorf("%+v", tr)
	}
	closes := tr
	closes.Expression = tr.RecoveryExpression
	for _, c := range []struct {
		name            string
		in, out         string
		opens, recovers bool
	}{
		{"quiet", "20000000", "5000000", false, true},
		{"in above 90 percent", "950000000", "5000000", true, false},
		{"out above 90 percent", "5000000", "930000000", true, false},
		{"just under the mark", "890000000", "5000000", false, false},
		{"3 points under the mark", "860000000", "860000000", false, true},
	} {
		hist := map[string][]Sample{in: quarter(c.in), out: quarter(c.out), speed: gbit}
		if got, ok := evalTrigger(t, linuxBase, tr, now, hist, nil); !ok || got != c.opens {
			t.Errorf("%s: opens %v (known %v), want %v", c.name, got, ok, c.opens)
		}
		if got, ok := evalTrigger(t, linuxBase, closes, now, hist, nil); !ok || got != c.recovers {
			t.Errorf("%s: recovers %v (known %v), want %v", c.name, got, ok, c.recovers)
		}
	}
	// Without a speed there is no rule: a bridge, a VLAN and the interface
	// of a container have none, and a bond has that of its cards.
	left := 0
	for _, o := range shippedRule(t, linuxBase, "net.if.discovery").Overrides {
		for _, op := range o.Operations {
			if op.Object == "trigger_prototype" && op.Value == rule && op.Discover != nil && !*op.Discover {
				left++
			}
		}
	}
	if left != 2 {
		t.Errorf("the rule is left out in %d overrides, want 2", left)
	}
}

// Docker that does not answer is a problem of its own, and the Compose
// projects of the node wait behind it.
func TestShippedDockerSilent(t *testing.T) {
	const ln, key, rule = "ClusterForge Linux-node", "cf.docker.answers", "Docker antwoordt niet"
	now := time.Now()
	tr := shippedTrigger(t, ln, rule)
	if tr.Severity == nil || *tr.Severity != 3 {
		t.Errorf("severity: %+v", tr)
	}
	for _, c := range []struct {
		name   string
		values []string
		want   bool
	}{
		{"answers", []string{"1", "1", "1", "1"}, false},
		{"silent once", []string{"0", "1", "1", "1"}, false},
		{"silent for less than three minutes", []string{"0", "0", "0", "1"}, false},
		{"silent for three minutes", []string{"0", "0", "0", "0", "1"}, true},
		{"back", []string{"1", "0", "0", "0"}, false},
		{"one value", []string{"0"}, false},
	} {
		got, ok := evalTrigger(t, ln, tr, now, map[string][]Sample{key: series(now, time.Minute, c.values...)}, nil)
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	if it := shippedItem(t, ln, key); it.Type != "agent" {
		t.Errorf("item: %+v", it)
	}
	if p := shippedTrigger(t, ln, "Compose-project {#PROJECT} draait niet helemaal"); !slices.Contains(p.DependsOn, rule) {
		t.Errorf("the Compose projects depend on %v", p.DependsOn)
	}
}

// An application that belongs on the node with the main VIP only and runs
// on two nodes for longer than a failover takes.
func TestShippedAppOnTwoNodes(t *testing.T) {
	const active = "cf.service.active[cf-platform]"
	now := time.Now()
	tr := shippedTrigger(t, TemplateMedia, "Media draait op meer dan één node")
	if tr.Scope != "cluster" || tr.Severity == nil || *tr.Severity != 4 {
		t.Fatalf("scope/severity: %+v", tr)
	}
	run := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	on, off := run("1", "1", "1", "1", "1", "1"), run("0", "0", "0", "0", "0", "0")
	for _, c := range []struct {
		name  string
		hosts [][]Sample
		want  bool
	}{
		{"one node", [][]Sample{on, off, off}, false},
		{"none", [][]Sample{off, off, off}, false},
		{"failover two minutes ago", [][]Sample{run("0", "0", "1", "1", "1", "1"), run("1", "1", "0", "0", "0", "0"), off}, false},
		{"two nodes", [][]Sample{on, on, off}, true},
	} {
		got, ok := evalTrigger(t, TemplateMedia, tr, now, nil, map[string][][]Sample{active: c.hosts})
		if !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	// An application that runs on every node has no such rule.
	for _, st := range shippedTemplates() {
		if st.input.Name != TemplateHomepage {
			continue
		}
		for _, x := range st.triggers {
			if x.Name == "Homepage draait op meer dan één node" {
				t.Errorf("%s has %q", st.input.Name, x.Name)
			}
		}
	}
}

// The items the rules above read from what the agent sent: the operating
// system of the node, the version of Docker and of AI-verslag.
func TestBuiltinNodeFacts(t *testing.T) {
	now := time.Now()
	full, bare := uuid.New(), uuid.New()
	r := &builtinRun{s: &Service{}, now: now, errs: map[string]error{},
		factsCache: map[uuid.UUID]*protocol.Facts{
			full: {OS: protocol.OSInfo{ID: "debian", VersionID: "12", PrettyName: "Debian GNU/Linux 12 (bookworm)"},
				Docker: &protocol.Docker{Version: "27.5.1"}, AIVerslag: &protocol.AIVFacts{Version: "2.4.0"}},
			bare: {OS: protocol.OSInfo{ID: "alpine", VersionID: "3.21"}},
		},
	}
	for _, c := range []struct {
		name string
		node uuid.UUID
		key  string
		want string
	}{
		{"operating system", full, "system.sw.os", "Debian GNU/Linux 12 (bookworm)"},
		{"operating system without a full name", bare, "system.sw.os", "alpine 3.21"},
		{"docker", full, "cf.docker.version", "27.5.1"},
		{"ai-verslag", full, "cf.aiverslag.version", "2.4.0"},
	} {
		if v, err := r.value(&engHost{id: uuid.New(), nodeID: &c.node}, c.key); err != nil || v != c.want {
			t.Errorf("%s: %s = %q (%v), want %q", c.name, c.key, v, err, c.want)
		}
	}
	// What is not on the node does not apply, which is no failed check.
	for _, key := range []string{"cf.docker.version", "cf.aiverslag.version"} {
		var na notApplicable
		if v, err := r.value(&engHost{id: uuid.New(), nodeID: &bare}, key); !errors.As(err, &na) {
			t.Errorf("%s on a node without it: %q %v", key, v, err)
		}
	}
}

// cf.mon.version is the version of the server that runs the monitoring,
// the same on every host. cf.mon.reporter names the host that speaks for
// ClusterForge itself: in a cluster the node with the main VIP.
func TestServerVersion(t *testing.T) {
	s := NewService(nil, events.NewWriter(nil, nil), nil)
	ctx, now := context.Background(), time.Now()
	node := uuid.New()
	alone := &engHost{id: uuid.New(), name: "cf1", nodeID: &node}
	const version, reporter = "cf.mon.version", "cf.mon.reporter"
	var na notApplicable
	if v, err := s.newBuiltinRun(ctx, now).value(alone, version); !errors.As(err, &na) {
		t.Fatalf("a server without a version: %q %v", v, err)
	}
	s.SetVersion("0.24.0")
	cluster, standby := uuid.New(), uuid.New()
	on := func(addrs ...string) *protocol.Facts {
		return &protocol.Facts{Keepalived: &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.154/24"}},
			Interfaces: []protocol.Interface{{Name: "eth0", Up: true, Addresses: append([]string{"192.0.2.10/24"}, addrs...)}}}
	}
	r := s.newBuiltinRun(ctx, now)
	r.vipCache = map[uuid.UUID]*clusterVIPs{cluster: {main: "192.0.2.154", nodes: []uuid.UUID{node, standby}}}
	r.factsCache = map[uuid.UUID]*protocol.Facts{node: on("192.0.2.154/32"), standby: on()}
	for _, c := range []struct {
		name   string
		host   *engHost
		speaks string
	}{
		{"a single server", alone, "1"},
		{"a host without an agent", &engHost{id: uuid.New(), name: "elsewhere"}, "1"},
		{"the node with the main VIP", &engHost{id: uuid.New(), name: "cf1", nodeID: &node, clusterID: &cluster}, "1"},
		{"a standby node", &engHost{id: uuid.New(), name: "cf2", nodeID: &standby, clusterID: &cluster}, "0"},
	} {
		if v, err := r.value(c.host, version); err != nil || v != "0.24.0" {
			t.Errorf("%s: version %q %v", c.name, v, err)
		}
		if v, err := r.value(c.host, reporter); err != nil || v != c.speaks {
			t.Errorf("%s: reporter %q %v, want %s", c.name, v, err, c.speaks)
		}
	}
}

// Every node of a ClusterForge cluster sees the version change, and only
// the one that speaks for ClusterForge raises the problem. A node that
// takes the VIP over later has the same version as before: no problem.
func TestShippedVersionOnReporter(t *testing.T) {
	const sm, version, reporter = "ClusterForge zelfbewaking", "cf.mon.version", "cf.mon.reporter"
	now := time.Now()
	tr := shippedTrigger(t, sm, "Versie van ClusterForge gewijzigd")
	updated, same := series(now, 12*time.Hour, "0.24.0", "0.23.1"), series(now, 12*time.Hour, "0.24.0", "0.24.0")
	for _, c := range []struct {
		name     string
		versions []Sample
		speaks   []string
		want     bool
	}{
		{"updated, on the node that reports", updated, []string{"1", "1"}, true},
		{"updated, on a standby node", updated, []string{"0", "0"}, false},
		{"took the VIP over, same version", same, []string{"1", "0"}, false},
		{"took the VIP over right after the update", updated, []string{"1", "0"}, true},
		{"lost the VIP after the update", updated, []string{"0", "1"}, false},
	} {
		hist := map[string][]Sample{version: c.versions, reporter: series(now, time.Minute, c.speaks...)}
		if got, ok := evalTrigger(t, sm, tr, now, hist, nil); !ok || got != c.want {
			t.Errorf("%s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}
	if it := shippedItem(t, sm, reporter); it.Type != "builtin" || len(it.Preprocessing) != 0 {
		t.Errorf("item: %+v", it)
	}
}
