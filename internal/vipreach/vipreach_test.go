package vipreach

import (
	"context"
	"errors"
	"io"
	"log/slog"
	stdnet "net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type fakeRun struct {
	mu      sync.Mutex
	scripts []string
	out     string
	onRun   func()
}

func (f *fakeRun) DoWith(_ context.Context, log noderun.Log, _ noderun.StepState, _ uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error) {
	f.mu.Lock()
	f.scripts = append(f.scripts, spec.Script)
	out, on := f.out, f.onRun
	f.mu.Unlock()
	if on != nil {
		on()
	}
	log.Logf("%s", out)
	return protocol.RunStatus{State: protocol.RunOK}, nil
}

type fakeNet struct {
	mu   sync.Mutex
	open map[string]bool
}

func (n *fakeNet) set(addr string, ok bool) { n.mu.Lock(); n.open[addr] = ok; n.mu.Unlock() }
func (n *fakeNet) dial(_ context.Context, addr string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.open[addr] {
		return nil
	}
	return errors.New("time-out")
}

func newTest() (*Service, *fakeNet, *fakeRun, *time.Time) {
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	nw := &fakeNet{open: map[string]bool{}}
	run := &fakeRun{}
	s := NewService(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), run)
	s.Now = func() time.Time { return now }
	s.Dial = nw.dial
	s.Sleep = func(context.Context, time.Duration) {}
	return s, nw, run, &now
}

func TestStaleARPFixedByGARP(t *testing.T) {
	s, nw, run, now := newTest()
	owner := uuid.New()
	v := VIP{ID: uuid.New(), ClusterID: uuid.New(), Cluster: "media", Address: "192.168.10.145", Owner: &owner, Hostname: "media2", Online: true}
	ctx := context.Background()

	// Nooit bereikt vanaf de server: geen actie.
	s.checkVIP(ctx, v)
	s.checkVIP(ctx, v)
	s.checkVIP(ctx, v)
	if len(run.scripts) != 0 || len(s.emitted) != 0 {
		t.Fatalf("actie op een VIP dat de server nooit bereikte: %d %v", len(run.scripts), s.emitted)
	}

	// Bereikbaar op 80 en 22: geleerd.
	nw.set("192.168.10.145:80", true)
	nw.set("192.168.10.145:22", true)
	s.checkVIP(ctx, v)
	if st := s.Statuses(); len(st) != 1 || !slices.Equal(st[0].Ports, []int{22, 80}) {
		t.Fatalf("geleerd: %+v", st)
	}

	// Stale ARP: extern alles dicht. Eén keer: nog niets.
	nw.set("192.168.10.145:80", false)
	nw.set("192.168.10.145:22", false)
	s.checkVIP(ctx, v)
	if len(run.scripts) != 0 {
		t.Fatal("al na één keer naar de houder")
	}
	// Tweede keer: de houder kijkt en stuurt een GARP, die helpt.
	run.out = "vip=present dev=eth0\ninside=ok port=80\ngarp=sent"
	run.onRun = func() { nw.set("192.168.10.145:80", true) }
	s.checkVIP(ctx, v)
	if len(run.scripts) != 1 || !strings.Contains(run.scripts[0], "GARP=1") || !strings.Contains(run.scripts[0], "PORTS='22 80'") {
		t.Fatalf("script: %v", run.scripts)
	}
	if !slices.Equal(s.emitted, []string{EventGARPFixed}) {
		t.Fatalf("events: %v", s.emitted)
	}

	// Weer stuk; GARP helpt niet: alarm. Binnen GARPGap geen tweede GARP.
	*now = now.Add(time.Minute)
	run.onRun = nil
	nw.set("192.168.10.145:80", false)
	s.checkVIP(ctx, v)
	s.checkVIP(ctx, v)
	if len(run.scripts) != 2 || !strings.Contains(run.scripts[1], "GARP=0") {
		t.Fatalf("binnen GARPGap: %v", run.scripts)
	}
	if !slices.Equal(s.emitted, []string{EventGARPFixed, EventUnreachable}) {
		t.Fatalf("events: %v", s.emitted)
	}
	s.checkVIP(ctx, v)
	if len(run.scripts) != 2 || len(s.emitted) != 2 {
		t.Fatalf("alarm herhaald: %v %v", run.scripts, s.emitted)
	}
	// Na GARPGap opnieuw een GARP; weer bereikbaar = opgelost.
	*now = now.Add(GARPGap)
	run.onRun = func() { nw.set("192.168.10.145:22", true) }
	s.checkVIP(ctx, v)
	if !slices.Equal(s.emitted, []string{EventGARPFixed, EventUnreachable, EventGARPFixed}) {
		t.Fatalf("events: %v", s.emitted)
	}
}

func TestInsideDownIsNoARPProblem(t *testing.T) {
	s, nw, run, _ := newTest()
	owner := uuid.New()
	v := VIP{ID: uuid.New(), Address: "10.0.0.5", Owner: &owner, Online: true}
	nw.set("10.0.0.5:443", true)
	s.checkVIP(context.Background(), v)
	nw.set("10.0.0.5:443", false)
	run.out = "vip=present dev=eth0\ninside=fail"
	for range 4 {
		s.checkVIP(context.Background(), v)
	}
	if len(s.emitted) != 0 {
		t.Fatalf("alarm terwijl de dienst zelf plat is: %v", s.emitted)
	}
	run.out = "vip=absent"
	s.checkVIP(context.Background(), v)
	if len(s.emitted) != 0 {
		t.Fatalf("alarm terwijl het VIP elders staat: %v", s.emitted)
	}
}

func TestParseInside(t *testing.T) {
	in, ok := ParseInside([]string{"vip=present dev=eth0", "inside=ok port=80", "garp=noarping"})
	if !ok || !in.Present || in.Dev != "eth0" || !in.Inside || in.Port != 80 || in.GARP || !in.NoArping {
		t.Fatalf("%+v %v", in, ok)
	}
	if _, ok := ParseInside([]string{"iets anders"}); ok {
		t.Fatal("zonder vip= is het geen uitvoer")
	}
}

// TestInsideScript draait het script met nep-ip, -arping en -logger.
func TestInsideScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	w := func(name, content string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w("ip", "#!/bin/sh\necho '1: lo    inet 127.0.0.1/8 scope host lo'\necho '2: eth0    inet 127.0.0.1/32 scope global eth0'\n")
	w("arping", "#!/bin/sh\necho \"$@\" >> \""+dir+"/arping.log\"\n")
	w("logger", "#!/bin/sh\nexit 0\n")
	script := filepath.Join(dir, "s.sh")
	if err := os.WriteFile(script, []byte(InsideScript("127.0.0.1", []int{1}, true)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	// Poort 1 antwoordt niet: dienst plat, geen GARP.
	if in, _ := ParseInside(strings.Split(string(out), "\n")); !in.Present || in.Dev != "lo" || in.Inside || in.GARP {
		t.Fatalf("%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "arping.log")); err == nil {
		t.Fatal("GARP terwijl de dienst plat is")
	}
	// Met een luisterende poort: intern ok en een GARP.
	l, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := l.Addr().(*stdnet.TCPAddr).Port
	_ = os.WriteFile(script, []byte(InsideScript("127.0.0.1", []int{1, port}, true)), 0o755)
	cmd = exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err = cmd.CombinedOutput()
	if in, _ := ParseInside(strings.Split(string(out), "\n")); err != nil || !in.Inside || in.Port != port || !in.GARP {
		t.Fatalf("%v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "arping.log")); !strings.Contains(string(b), "-U -c 3 -I lo 127.0.0.1") {
		t.Fatalf("arping: %q", b)
	}
	if out, err := exec.Command("bash", "-n", "-c", ArpingScript).CombinedOutput(); err != nil {
		t.Fatalf("ArpingScript: %v %s", err, out)
	}
}
