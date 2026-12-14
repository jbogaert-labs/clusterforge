package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// ufwHost speelt ufw na: "broken" is de toestand van 9/12 (ufw.service
// gefaald, INPUT DROP zonder sprongen); fixable bepaalt of start lukt.
type ufwHost struct {
	mu       sync.Mutex
	calls    []string
	broken   bool
	fixable  bool
	docker   bool
	dockerCh bool
}

func (h *ufwHost) exec(_ context.Context, name string, args ...string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	call := strings.TrimSpace(name + " " + strings.Join(args, " "))
	h.calls = append(h.calls, call)
	switch call {
	case "systemctl is-active ufw":
		if h.broken {
			return []byte("failed\n"), errExit
		}
		return []byte("active\n"), nil
	case "iptables -S INPUT":
		if h.broken {
			return []byte("-P INPUT DROP\n"), nil
		}
		return []byte("-P INPUT DROP\n-A INPUT -j ufw-before-logging-input\n-A INPUT -j ufw-before-input\n"), nil
	case "systemctl restart ufw":
		if h.fixable {
			h.broken = false
			return nil, nil
		}
		return []byte("iptables-restore: line 2 failed"), errExit
	case ufwInit + " flush-all":
		h.dockerCh = false
		return nil, nil
	case "systemctl is-active docker":
		if h.docker {
			return []byte("active\n"), nil
		}
		return []byte("inactive\n"), errExit
	case "iptables -t nat -S DOCKER":
		if h.dockerCh {
			return []byte("-N DOCKER\n"), nil
		}
		return nil, errExit
	case "systemctl restart docker":
		h.dockerCh = true
		return nil, nil
	}
	return nil, nil
}

func (h *ufwHost) did(call string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.calls, call)
}

type exitErr struct{}

func (exitErr) Error() string { return "exit status 3" }

var errExit = exitErr{}

func ufwGuardAgent(t *testing.T, h *ufwHost) *Agent {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		ufwPath: "", ufwInit: "", ufwConf: "ENABLED=yes\n",
		"/proc/modules": "xt_tcpudp 16384 1 - Live 0x0\nxt_conntrack 16384 1 - Live 0x0\n",
	})
	return &Agent{Root: root, Log: slog.New(slog.DiscardHandler), Exec: h.exec}
}

// TestUFWGuardRepairs: incident 9/12. Kapot bij twee vaststellingen na
// elkaar: flush-all + restart, Docker opnieuw voor zijn chains, en een
// herstel voor de heartbeat.
func TestUFWGuardRepairs(t *testing.T) {
	h := &ufwHost{broken: true, fixable: true, docker: true, dockerCh: true}
	a := ufwGuardAgent(t, h)
	ctx := context.Background()
	now := time.Now()
	if a.ufwGuardTick(ctx, now) || h.did(ufwInit+" flush-all") {
		t.Fatal("de eerste keer nog niets doen (misschien start ufw net)")
	}
	if !a.ufwGuardTick(ctx, now.Add(20*time.Second)) {
		t.Fatal("tweede keer: herstellen en melden")
	}
	if !h.did(ufwInit+" flush-all") || !h.did("systemctl restart ufw") || !h.did("systemctl restart docker") {
		t.Fatalf("calls: %v", h.calls)
	}
	r := a.ufwReport(now.Add(time.Minute))
	if r == nil || !r.OK || r.Open || !r.DockerRestarted || r.Reason != "ufw.service is gefaald" {
		t.Fatalf("rapport: %+v", r)
	}
	if !slices.Contains(r.Missing, "xt_comment") || slices.Contains(r.Missing, "xt_conntrack") {
		t.Fatalf("ontbrekende modules: %v", r.Missing)
	}
	// Bewaard over een herstart van de agent heen, en na een dag weg.
	b := ufwGuardAgent(t, h)
	b.Root = a.Root
	if got := b.ufwReport(now.Add(time.Hour)); got == nil || got.ID != r.ID {
		t.Fatalf("na herstart: %+v", got)
	}
	if b.ufwReport(now.Add(25*time.Hour)) != nil {
		t.Fatal("na een dag nog in de heartbeat")
	}
	// In orde: niets meer.
	if a.ufwGuardTick(ctx, now.Add(time.Minute)) {
		t.Fatal("niets te doen")
	}
}

// TestUFWGuardFailOpen: lukt ufw niet, dan open (flush-all) en melden; elke
// 5 minuten opnieuw, zonder nieuwe melding; daarna hersteld = melding.
func TestUFWGuardFailOpen(t *testing.T) {
	h := &ufwHost{broken: true}
	a := ufwGuardAgent(t, h)
	ctx := context.Background()
	now := time.Now()
	a.ufwGuardTick(ctx, now)
	if !a.ufwGuardTick(ctx, now.Add(20*time.Second)) {
		t.Fatal("mislukking melden")
	}
	r := a.ufwReport(now.Add(time.Minute))
	if r == nil || r.OK || !r.Open || !strings.Contains(r.Error, "line 2 failed") {
		t.Fatalf("rapport: %+v", r)
	}
	first := r.ID
	h.mu.Lock()
	h.calls = nil
	h.mu.Unlock()
	a.ufwGuardTick(ctx, now.Add(40*time.Second))
	a.ufwGuardTick(ctx, now.Add(60*time.Second))
	if h.did("systemctl restart ufw") {
		t.Fatal("binnen 5 minuten opnieuw geprobeerd")
	}
	a.ufwGuardTick(ctx, now.Add(6*time.Minute))
	if a.ufwGuardTick(ctx, now.Add(6*time.Minute+20*time.Second)) || a.ufwReport(now.Add(7*time.Minute)).ID != first {
		t.Fatal("tweede mislukking is geen nieuwe melding")
	}
	// De host laadde de modules: nu lukt het.
	h.mu.Lock()
	h.fixable = true
	h.mu.Unlock()
	if !a.ufwGuardTick(ctx, now.Add(12*time.Minute)) {
		t.Fatal("herstel melden")
	}
	if r := a.ufwReport(now.Add(13 * time.Minute)); r == nil || !r.OK || r.ID == first {
		t.Fatalf("na herstel: %+v", r)
	}
}

func TestUFWGuardDisabled(t *testing.T) {
	h := &ufwHost{broken: true}
	a := ufwGuardAgent(t, h)
	writeFiles(t, a.Root, map[string]string{ufwConf: "ENABLED=no\n"})
	now := time.Now()
	a.ufwGuardTick(context.Background(), now)
	a.ufwGuardTick(context.Background(), now.Add(time.Minute))
	if h.did(ufwInit + " flush-all") {
		t.Fatal("ufw staat uit: niets doen")
	}
}

func TestInputWithoutUFW(t *testing.T) {
	if inputWithoutUFW("-P INPUT ACCEPT\n") != "" {
		t.Fatal("ACCEPT is geen storing")
	}
	if inputWithoutUFW("-P INPUT DROP\n-A INPUT -j ufw-before-input\n") != "" {
		t.Fatal("met sprongen is in orde")
	}
	if inputWithoutUFW("-P INPUT DROP\n") == "" {
		t.Fatal("DROP zonder sprongen")
	}
}

// TestHostModules: op een Proxmox-host modules-load.d en modprobe van wat
// ontbreekt; elders niets.
func TestHostModules(t *testing.T) {
	h := &ufwHost{}
	a := ufwGuardAgent(t, h)
	a.hostModules(context.Background())
	if _, err := os.Stat(filepath.Join(a.Root, modulesLoadConf)); err == nil || h.did("modprobe xt_comment") {
		t.Fatal("geen Proxmox-host: niets doen")
	}
	writeFiles(t, a.Root, map[string]string{"/usr/bin/pveversion": "", "/etc/pve/.members": "{}"})
	a.hostModules(context.Background())
	data, err := os.ReadFile(filepath.Join(a.Root, modulesLoadConf))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range protocol.UFWKernelModules {
		if !strings.Contains(string(data), "\n"+m+"\n") {
			t.Errorf("%s ontbreekt in modules-load.d", m)
		}
	}
	if !h.did("modprobe xt_comment") || !h.did("modprobe nf_log_syslog") || h.did("modprobe xt_conntrack") {
		t.Fatalf("modprobe: %v", h.calls)
	}
}
