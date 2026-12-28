package dockernet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/dockerhost"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/planner"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// oldBridgeNet is an unused Docker bridge inside the LAN range.
const oldBridgeNet = "192.168.48.0/20"

func TestMerge(t *testing.T) {
	// Geen daemon.json: alleen de pool.
	out, pools, changed, err := Merge(nil)
	if err != nil || !changed || len(pools) != 1 || !strings.Contains(string(out), `"base": "10.200.0.0/15"`) {
		t.Fatalf("leeg: %s %v %v %v", out, pools, changed, err)
	}
	// Andere instellingen blijven, een pool in 192.168 verdwijnt.
	cur := []byte(`{"log-driver":"json-file","log-opts":{"max-size":"50M"},"live-restore":true,"insecure-registries":["reg:5000"],
		"default-address-pools":[{"base":"192.168.0.0/16","size":20},{"base":"172.80.0.0/16","size":24}]}`)
	out, _, changed, err = Merge(cur)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["log-driver"] != "json-file" || doc["live-restore"] != true || doc["log-opts"].(map[string]any)["max-size"] != "50M" ||
		doc["insecure-registries"].([]any)[0] != "reg:5000" {
		t.Fatalf("andere instellingen weg: %s", out)
	}
	ps := doc["default-address-pools"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["base"] != "172.80.0.0/16" {
		t.Fatalf("pool buiten 192.168 blijft, die erin verdwijnt: %s", out)
	}
	// Al goed: niets te doen, en dezelfde bytes.
	again, _, changed, err := Merge(out)
	if err != nil || changed || string(again) != string(out) {
		t.Fatalf("tweede keer: %v %v", changed, err)
	}
	// De daemon.json van de templates docker en generic is al goed.
	tpl := []byte("{\n  \"log-driver\": \"json-file\",\n  \"default-address-pools\": [\n    { \"base\": \"10.200.0.0/15\", \"size\": 24 }\n  ]\n}\n")
	if _, _, changed, err := Merge(tpl); changed || err != nil {
		t.Fatalf("template: %v %v", changed, err)
	}
	// Geen JSON: niet aanraken.
	if _, _, _, err := Merge([]byte("{kapot")); err == nil {
		t.Fatal("kapotte daemon.json moet een fout geven")
	}
}

func TestConflictAndFreeSubnet(t *testing.T) {
	for s, want := range map[string]bool{"192.168.16.0/20": true, "192.0.0.0/8": true, "172.18.0.0/16": false, "10.200.0.0/24": false} {
		if got := (Network{Subnets: []string{s}}).Conflict(); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
	p, err := FreeSubnet([]string{"10.201.255.0/24", "10.201.254.0/23", "fd00::/64"})
	if err != nil || p.String() != "10.201.253.0/24" {
		t.Fatalf("%v %v", p, err)
	}
	if !Pool.Contains(p.Addr()) || p.Overlaps(Reserved) || p.Overlaps(LAN) {
		t.Fatalf("%v buiten de pool", p)
	}
	if _, err := FreeSubnet([]string{"10.200.0.0/15"}); err == nil {
		t.Fatal("volle pool")
	}
}

func TestSafeRestart(t *testing.T) {
	if ok, _ := SafeRestart(Measure{Running: 3}, false); ok {
		t.Fatal("containers draaien, geen live-restore, buiten venster: wachten")
	}
	for _, c := range []struct {
		m  Measure
		in bool
	}{{Measure{Running: 0}, false}, {Measure{Running: 3, LiveRestore: true}, false}, {Measure{Running: 3}, true}} {
		if ok, why := SafeRestart(c.m, c.in); !ok || why == "" {
			t.Fatalf("%+v %v", c.m, c.in)
		}
	}
}

func TestParse(t *testing.T) {
	js := base64.StdEncoding.EncodeToString([]byte(`{"a":1}`))
	m, ok := Parse([]string{"ruis", "CFDN docker=1 active=1 live_restore=false running=2 started=100 modified=200 gpufix=1", "CFDNJSON " + js,
		"CFDNNET cf-ondertitelaar_default|abc|192.168.16.0/20 |1|cf-ondertitelaar|1", "CFDNNET oud|def||0||0"})
	if !ok || !m.Docker || !m.Active || m.LiveRestore || m.Running != 2 || m.Started != 100 || m.Modified != 200 || !m.GPUFix ||
		string(m.DaemonJSON) != `{"a":1}` || len(m.Networks) != 2 {
		t.Fatalf("%+v %v", m, ok)
	}
	n := m.Networks[0]
	if n.Name != "cf-ondertitelaar_default" || n.Running != 1 || n.All != 1 || n.Project != "cf-ondertitelaar" || !n.Conflict() {
		t.Fatalf("%+v", n)
	}
	if !restartNeeded(m) {
		t.Fatal("daemon.json na de start gewijzigd")
	}
	if m, ok := Parse([]string{"CFDN docker=0"}); !ok || m.Docker {
		t.Fatalf("%+v", m)
	}
}

func TestScriptsAreValidShell(t *testing.T) {
	in := inspNet{Name: "it's_default", Labels: map[string]string{"com.docker.compose.project": "x y", "a": "b'c"}, Options: map[string]string{"o": "1"}}
	in.IPAM.Config = append(in.IPAM.Config, struct {
		Subnet  string `json:"Subnet"`
		Gateway string `json:"Gateway"`
	}{Subnet: "192.168.16.0/20"})
	for name, s := range map[string]string{
		"status": StatusScript, "write": WriteScript([]byte("{}\n")), "restart": RestartScript,
		"remove":  RemoveScript(Network{Name: "n", ID: "abc", Subnets: []string{"192.168.1.0/24"}}),
		"inspect": InspectScript(Network{ID: "abc"}),
		"mirror":  templates.DockerMirrorScript,
		"replace": ReplaceScript(in, []ctrNet{{ID: "0123456789abcdef", Aliases: []string{"web", "it's"}}}, netip.MustParsePrefix("10.201.255.0/24")),
	} {
		if out, err := exec.Command("dash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s\n%s", name, err, out, s)
		}
	}
}

// fakeRun speelt een node na: het antwoordt op elk script op basis van de
// titel.
type fakeRun struct {
	mu      sync.Mutex
	titles  []string
	scripts map[string]string
	status  func(n int) []string
	nStatus int
}

func (f *fakeRun) DoWith(_ context.Context, log noderun.Log, _ noderun.StepState, _ uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.titles = append(f.titles, spec.Title)
	if f.scripts == nil {
		f.scripts = map[string]string{}
	}
	f.scripts[spec.Title] = spec.Script
	switch {
	case spec.Title == "docker-subnetten":
		f.nStatus++
		for _, l := range f.status(f.nStatus) {
			log.Logf("%s", l)
		}
	case strings.HasSuffix(spec.Title, " lezen"):
		netJSON := `[{"Name":"app_default","Driver":"bridge","Labels":{"com.docker.compose.project":"app","com.docker.compose.network":"default"},"Options":{},"IPAM":{"Driver":"default","Config":[{"Subnet":"192.168.32.0/20"}]}}]`
		log.Logf("CFDNINSP %s", base64.StdEncoding.EncodeToString([]byte(netJSON)))
		ctr := `{"app_default":{"Aliases":["app-web-1","web"]}}`
		log.Logf("CFDNCTR 0123456789abcdef0123 %s", base64.StdEncoding.EncodeToString([]byte(ctr)))
	}
	return protocol.RunStatus{State: protocol.RunOK}, nil
}

type fakeHosts []dockerhost.Host

func (f fakeHosts) Hosts(context.Context) ([]dockerhost.Host, error) { return f, nil }

func TestCheckRepairs(t *testing.T) {
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC) // dinsdag, buiten het venster
	node := uuid.New()
	run := &fakeRun{status: func(n int) []string {
		if n > 1 {
			return []string{"CFDN docker=1 active=1 live_restore=false running=3 started=100 modified=" + fmt.Sprint(now.Unix()) + " gpufix=1",
				"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(`{"default-address-pools":[{"base":"10.200.0.0/15","size":24}]}`)),
				"CFDNNET app_default|n2|10.201.255.0/24 |1|app|1"}
		}
		return []string{"CFDN docker=1 active=1 live_restore=false running=3 started=100 modified=50 gpufix=1",
			"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(`{"log-driver":"json-file"}`)),
			"CFDNNET bridge|n0|172.17.0.0/16 |3||3",
			"CFDNNET oud_default|n1|" + oldBridgeNet + " |0|oud|0",
			"CFDNNET app_default|n2|192.168.32.0/20 |1|app|1",
			"CFDNNET cf-ondertitelaar_default|n3|192.168.16.0/20 |1|cf-ondertitelaar|1",
			"CFDNNET gestopt_default|n4|192.168.64.0/20 |0|gestopt|1",
		}
	}}
	s := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run, fakeHosts{{NodeID: node, Hostname: "jbogaertmedia", Online: true}},
		func(context.Context, dockerhost.Host) planner.Window { return planner.DefaultWindow.In(time.UTC) })
	s.Now = func() time.Time { return now }
	s.check(context.Background(), dockerhost.Host{NodeID: node, Hostname: "jbogaertmedia", Online: true}, false, true, true)

	got := strings.Join(run.titles, "\n")
	for _, want := range []string{"daemon.json: default-address-pools", "ongebruikt netwerk oud_default opruimen", "netwerk app_default lezen",
		"netwerk app_default opnieuw maken in 10.201.255.0/24", "GPU-helper cf-ondertitelaar met vast subnet", "netwerk gestopt_default lezen"} {
		if !strings.Contains(got, want) {
			t.Errorf("ontbreekt: %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "Docker herstarten") {
		t.Fatalf("containers draaien en het is buiten het venster: niet herstarten\n%s", got)
	}
	if strings.Contains(got, "ongebruikt netwerk gestopt_default") {
		t.Fatal("een netwerk met een gestopte container is niet ongebruikt")
	}
	w := run.scripts["daemon.json: default-address-pools"]
	b64 := strings.Trim(strings.Fields(w[strings.Index(w, "echo '"):])[1], "'")
	written, _ := base64.StdEncoding.DecodeString(b64)
	if !strings.Contains(string(written), `"log-driver": "json-file"`) || !strings.Contains(string(written), "10.200.0.0/15") {
		t.Fatalf("samengevoegd: %s", written)
	}
	r := run.scripts["netwerk app_default opnieuw maken in 10.201.255.0/24"]
	for _, want := range []string{"--label 'com.docker.compose.project=app'", "--alias 'web'", "--alias 'app-web-1'", "--subnet '10.201.255.0/24'", "--subnet '192.168.32.0/20'"} {
		if !strings.Contains(r, want) {
			t.Errorf("vervangscript mist %s:\n%s", want, r)
		}
	}

	v, err := s.View(context.Background())
	if err != nil || len(v.Nodes) != 1 {
		t.Fatal(err)
	}
	n := v.Nodes[0]
	if !n.PoolsOK || !n.RestartNeeded || n.RestartAt == nil || len(n.Conflicts) != 0 || n.Alarm != "" {
		t.Fatalf("%+v", n)
	}
	if ns := s.Notices(context.Background()); len(ns) != 1 || ns[0].Level != "warn" || !strings.Contains(ns[0].Text, "herstarten") {
		t.Fatalf("%+v", ns)
	}

	// In het venster (zondag 03:30) herstart ClusterForge wel.
	run.titles = nil
	s.Now = func() time.Time { return time.Date(2026, 12, 13, 3, 30, 0, 0, time.UTC) }
	s.check(context.Background(), dockerhost.Host{NodeID: node, Hostname: "jbogaertmedia", Online: true}, false, true, true)
	if !strings.Contains(strings.Join(run.titles, "\n"), "Docker herstarten") {
		t.Fatalf("in het venster herstarten:\n%s", strings.Join(run.titles, "\n"))
	}
}

func TestStuckNetworkAlarm(t *testing.T) {
	node := uuid.New()
	run := &fakeRun{status: func(int) []string {
		return []string{"CFDN docker=1 active=1 live_restore=true running=1 started=100 modified=50 gpufix=0",
			"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(`{"default-address-pools":[{"base":"10.200.0.0/15","size":24}]}`)),
			"CFDNNET app_default|n2|192.168.32.0/20 |1|app|1"}
	}}
	s := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run, nil, nil)
	h := dockerhost.Host{NodeID: node, Hostname: "n1", Online: true}
	for range 4 {
		s.check(context.Background(), h, false, true, true)
	}
	n := 0
	for _, tl := range run.titles {
		if strings.HasPrefix(tl, "netwerk app_default opnieuw maken") {
			n++
		}
	}
	if n != MaxReplace {
		t.Fatalf("%d keer opnieuw gemaakt, verwacht %d", n, MaxReplace)
	}
	if st := s.state[node]; !strings.Contains(st.alarm, "telkens terug") {
		t.Fatalf("alarm: %q", st.alarm)
	}
}

// TestCheckMirror (8/12): een node zonder registry-mirror krijgt het
// samenvoegscript van de templates (reload, geen herstart); een node die hem
// al heeft niet, en een node met alleen een mirror erbij herstart nooit.
func TestCheckMirror(t *testing.T) {
	node := uuid.New()
	h := dockerhost.Host{NodeID: node, Hostname: "camera", Online: true}
	for _, tc := range []struct {
		json string
		want bool
	}{
		{`{"default-address-pools":[{"base":"10.200.0.0/15","size":24}]}`, true},
		{`{"default-address-pools":[{"base":"10.200.0.0/15","size":24}],"registry-mirrors":["https://mirror.gcr.io"]}`, false},
	} {
		run := &fakeRun{status: func(int) []string {
			return []string{"CFDN docker=1 active=1 live_restore=true running=1 started=100 modified=50 gpufix=0",
				"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(tc.json))}
		}}
		s := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run, nil, nil)
		s.check(context.Background(), h, false, true, true)
		got := strings.Join(run.titles, "\n")
		if strings.Contains(got, templates.DockerMirrorTitle) != tc.want {
			t.Fatalf("%s: mirror %v?\n%s", tc.json, tc.want, got)
		}
		if strings.Contains(got, "Docker herstarten") || strings.Contains(got, "default-address-pools") {
			t.Fatalf("niets anders te doen:\n%s", got)
		}
		if tc.want && run.scripts[templates.DockerMirrorTitle] != templates.DockerMirrorScript {
			t.Fatal("ander script dan de templates")
		}
	}
	if !HasMirror([]byte(`{"registry-mirrors":["https://x","https://mirror.gcr.io"]}`)) || HasMirror([]byte(`{"registry-mirrors":["https://x"]}`)) {
		t.Fatal("HasMirror")
	}
}

// TestTrueNASSkipped (8/12): op TrueNAS draait de plugin geen script (de
// agent staat daar niet in /usr/local/bin en TrueNAS beheert Docker zelf);
// de pagina toont "niet van toepassing" en Aandacht nodig niets.
func TestTrueNASSkipped(t *testing.T) {
	node := uuid.New()
	run := &fakeRun{status: func(int) []string { t.Fatal("meting op TrueNAS"); return nil }}
	h := dockerhost.Host{NodeID: node, Hostname: "truenas", Online: true, TrueNAS: true}
	s := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run, fakeHosts{h}, nil)
	if err := s.Refresh(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(run.titles) != 0 {
		t.Fatalf("scripts op TrueNAS: %v", run.titles)
	}
	v, err := s.View(context.Background())
	if err != nil || len(v.Nodes) != 1 || v.Nodes[0].Skipped != SkipTrueNAS || v.Nodes[0].Error != "" {
		t.Fatalf("%+v %v", v.Nodes, err)
	}
	if ns := s.Notices(context.Background()); len(ns) != 0 {
		t.Fatalf("aandacht: %+v", ns)
	}
}

// TestCheckProposalOnly: in proposal mode (the default for a new
// installation) ClusterForge only measures and lists what it would change.
func TestCheckProposalOnly(t *testing.T) {
	node := uuid.New()
	run := &fakeRun{status: func(int) []string {
		return []string{"CFDN docker=1 active=1 live_restore=false running=0 started=100 modified=50 gpufix=0",
			"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(`{"log-driver":"json-file"}`)),
			"CFDNNET oud_default|n1|" + oldBridgeNet + " |0|oud|0",
		}
	}}
	h := dockerhost.Host{NodeID: node, Hostname: "node-a", Online: true}
	s := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run, fakeHosts{h},
		func(context.Context, dockerhost.Host) planner.Window { return planner.DefaultWindow.In(time.UTC) })
	if m := s.Mode(context.Background()); m != ModeSuggest {
		t.Fatalf("mode without database: %s", m)
	}
	if err := s.Refresh(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	for _, title := range run.titles {
		if title != "docker-subnetten" {
			t.Fatalf("proposal mode changed something: %v", run.titles)
		}
	}
	v, err := s.View(context.Background())
	if err != nil || len(v.Nodes) != 1 || v.Mode != ModeSuggest {
		t.Fatalf("%+v %v", v, err)
	}
	got := strings.Join(v.Nodes[0].Proposals, "\n")
	for _, want := range []string{"default-address-pools", "registry-mirrors", "Docker herstarten", "ongebruikt netwerk oud_default"} {
		if !strings.Contains(got, want) {
			t.Errorf("proposal missing %q:\n%s", want, got)
		}
	}
}

// TestCheckHeldByFreeze: during a change freeze the automatic round only
// measures and says what it would change; the button still applies, and the
// round does after the freeze.
func TestCheckHeldByFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	run := &fakeRun{status: func(int) []string {
		return []string{"CFDN docker=1 active=1 live_restore=false running=0 started=100 modified=50 gpufix=0",
			"CFDNJSON " + base64.StdEncoding.EncodeToString([]byte(`{"log-driver":"json-file"}`)),
			"CFDNNET oud_default|n1|" + oldBridgeNet + " |0|oud|0",
		}
	}}
	changed := func() bool {
		run.mu.Lock()
		defer run.mu.Unlock()
		return slices.ContainsFunc(run.titles, func(title string) bool { return title != "docker-subnetten" })
	}
	h := dockerhost.Host{NodeID: uuid.New(), Hostname: "node-a", Online: true}
	ev := events.NewWriter(store.New(pool), log)
	s := NewService(ev, log, run, fakeHosts{h},
		func(context.Context, dockerhost.Host) planner.Window { return planner.DefaultWindow.In(time.UTC) })
	s.Pool = pool
	if err := s.SetMode(ctx, events.System(), ModeAuto); err != nil {
		t.Fatal(err)
	}
	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.DockerNet)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Refresh(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if changed() {
		t.Fatalf("the round changed something during a freeze: %v", run.titles)
	}
	v, err := s.View(ctx)
	if err != nil || len(v.Nodes) != 1 || v.Mode != ModeAuto || v.Held != f.Text() {
		t.Fatalf("view during a freeze: %+v %v", v, err)
	}
	if got := strings.Join(v.Nodes[0].Proposals, "\n"); !strings.Contains(got, "default-address-pools") || v.Nodes[0].RestartAt != nil {
		t.Fatalf("proposals during a freeze: %q, restart at %v", got, v.Nodes[0].RestartAt)
	}
	if got, err := frz.Get(ctx, f.ID); err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.DockerNet || got.Held[0].Target != "node-a" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}

	// The button is the admin's own decision.
	s.check(ctx, h, false, true, false)
	if !changed() {
		t.Fatal("the button changed nothing during a freeze")
	}

	// After the freeze the round applies again.
	run.mu.Lock()
	run.titles = nil
	run.mu.Unlock()
	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Refresh(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(ctx); err != nil || v.Held != "" || !changed() {
		t.Fatalf("after the freeze: held %q, titles %v (%v)", v.Held, run.titles, err)
	}
}
