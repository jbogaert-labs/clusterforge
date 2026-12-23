package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Incident 9/12: na een herstart van Proxmox-host I9 faalde ufw.service in
// CT 118 (clusterforge-01) met "iptables-restore: line 2 failed: No
// chain/target/match by that name": de host had xt_comment nog niet
// geladen, en een LXC kan geen modules laden. De chains van ufw bestonden,
// maar INPUT stond op DROP zonder sprongen: de node ontving niets meer, ook
// geen ARP. keepalived hoorde zijn peers niet en nam het VIP.
//
// Twee bewakers:
//   - op een Proxmox-host zet de agent de modules in
//     /etc/modules-load.d/clusterforge.conf en laadt hij wat ontbreekt;
//   - op elke node met ufw herstelt de agent een gefaalde ufw met
//     ufw-init flush-all + start ("ufw reload" en "systemctl restart ufw"
//     helpen niet: ufw-init ziet de chains en zegt "already started").

const (
	ufwInit            = "/usr/lib/ufw/ufw-init"
	ufwInitLegacy      = "/lib/ufw/ufw-init"
	modulesLoadConf    = "/etc/modules-load.d/clusterforge.conf"
	ufwGuardState      = "/var/lib/clusterforge/ufw-guard.json"
	ufwGuardEvery      = 20 * time.Second
	hostModulesEvery   = 10 * time.Minute
	ufwRetryAfterFail  = 5 * time.Minute
	ufwReportFor       = 24 * time.Hour
	ufwRepairMaxPerDay = 24
)

const modulesLoadContent = "# Beheerd door ClusterForge (cf-agent). Kernelmodules die ufw in de\n" +
	"# containers (LXC) nodig heeft: een LXC kan ze niet zelf laden. Zonder\n" +
	"# deze modules faalt ufw in de CT na een herstart van de host en staat\n" +
	"# INPUT op DROP zonder regels (incident 9/12).\n"

// ufwGuard houdt de toestand van het zelfherstel bij.
type ufwGuard struct {
	mu sync.Mutex
	// suspect is wanneer de agent ufw voor het eerst kapot zag; pas bij
	// een tweede vaststelling herstelt hij (niet midden in een ufw-start).
	suspect time.Time
	last    *protocol.UFWRepair
	loaded  bool
	tries   []time.Time
}

func (a *Agent) ufwGuardLoop(ctx context.Context) {
	a.hostModules(ctx)
	g := time.NewTicker(or(a.UFWGuardInterval, ufwGuardEvery))
	defer g.Stop()
	h := time.NewTicker(hostModulesEvery)
	defer h.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.C:
			if a.ufwGuardTick(ctx, time.Now()) {
				a.signal(a.factsNow)
			}
		case <-h.C:
			a.hostModules(ctx)
		}
	}
}

// isPVEHost: pveversion en /etc/pve bestaan.
func (a *Agent) isPVEHost() bool {
	if _, err := os.Stat(a.rootPath("/usr/bin/pveversion")); err != nil {
		return false
	}
	_, err := os.Stat(a.rootPath("/etc/pve"))
	return err == nil
}

// loadedModules leest /proc/modules (in een LXC die van de host).
func (a *Agent) loadedModules() map[string]bool {
	data, err := os.ReadFile(a.rootPath("/proc/modules"))
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			out[f[0]] = true
		}
	}
	return out
}

// missingModules zijn de modules van ufw die niet geladen zijn; nil als
// /proc/modules niet te lezen is. Ingebouwde modules (=y) staan niet in
// /proc/modules maar wel in /sys/module.
func (a *Agent) missingModules() []string {
	loaded := a.loadedModules()
	if loaded == nil {
		return nil
	}
	var out []string
	for _, m := range protocol.UFWKernelModules {
		if loaded[m] {
			continue
		}
		if _, err := os.Stat(a.rootPath(filepath.Join("/sys/module", m))); err == nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

// hostModules zet op een Proxmox-host de modules van ufw in
// modules-load.d (voor de volgende boot) en laadt wat nu ontbreekt.
func (a *Agent) hostModules(ctx context.Context) {
	if !a.isPVEHost() {
		return
	}
	want := modulesLoadContent + strings.Join(protocol.UFWKernelModules, "\n") + "\n"
	p := a.rootPath(modulesLoadConf)
	if cur, err := os.ReadFile(p); err != nil || string(cur) != want {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			if err := os.WriteFile(p, []byte(want), 0o644); err != nil {
				a.Log.Warn("modules-load.d voor ufw schrijven mislukt", "err", err)
			} else {
				a.Log.Info("kernelmodules voor ufw in de containers staan in " + modulesLoadConf)
			}
		}
	}
	for _, m := range a.missingModules() {
		// Eén per keer: een module die deze kernel niet kent (zoals
		// nf_log_syslog op een oude kernel), houdt de rest niet tegen.
		if out, err := a.exec(ctx, "modprobe", m); err != nil {
			a.Log.Debug("module laden mislukt", "module", m, "err", err, "output", strings.TrimSpace(string(out)))
		} else {
			a.Log.Info("kernelmodule voor ufw geladen", "module", m)
		}
	}
}

// ufwEnabled: ufw is geïnstalleerd en staat aan (ENABLED=yes).
func (a *Agent) ufwEnabled() bool {
	if !a.ufwInstalled() {
		return false
	}
	return strings.EqualFold(shellVar(a.readFile(ufwConf), "ENABLED"), "yes")
}

func (a *Agent) ufwInitPath() string {
	if _, err := os.Stat(a.rootPath(ufwInit)); err == nil {
		return ufwInit
	}
	return ufwInitLegacy
}

// ufwBroken zegt of ufw kapot is: ufw.service gefaald, of INPUT op DROP
// (of REJECT) zonder de sprong naar ufw-before-input. Leeg = in orde of
// onbekend.
func (a *Agent) ufwBroken(ctx context.Context) string {
	out, _ := a.exec(ctx, "systemctl", "is-active", "ufw")
	switch strings.TrimSpace(string(out)) {
	case "failed":
		return "ufw.service is gefaald"
	case "activating", "deactivating", "reloading":
		return ""
	}
	rules, err := a.exec(ctx, "iptables", "-S", "INPUT")
	if err != nil {
		return ""
	}
	return inputWithoutUFW(string(rules))
}

// inputWithoutUFW leest "iptables -S INPUT".
func inputWithoutUFW(rules string) string {
	policy := ""
	jumps := false
	for line := range strings.SplitSeq(rules, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "-P" && f[1] == "INPUT" {
			policy = f[2]
		}
		if len(f) >= 2 && f[0] == "-A" && strings.Contains(line, "-j ufw-before-input") {
			jumps = true
		}
	}
	if (policy == "DROP" || policy == "REJECT") && !jumps {
		return "INPUT staat op " + policy + " zonder de regels van ufw"
	}
	return ""
}

// ufwGuardTick kijkt één keer; true als er iets te melden is.
func (a *Agent) ufwGuardTick(ctx context.Context, now time.Time) bool {
	g := &a.ufw
	g.mu.Lock()
	defer g.mu.Unlock()
	a.ufwLoad()
	if !a.ufwEnabled() {
		g.suspect = time.Time{}
		return false
	}
	// Een toepassing van de firewall loopt: niet tussenkomen.
	if !a.fwMu.TryLock() {
		return false
	}
	defer a.fwMu.Unlock()
	reason := a.ufwBroken(ctx)
	if reason == "" {
		g.suspect = time.Time{}
		// Nog open na een mislukt herstel, maar ufw draait weer (iemand
		// herstelde het met de hand): dat melden.
		if g.last != nil && !g.last.OK && a.ufwActive(ctx) {
			g.last = &protocol.UFWRepair{ID: strconv.FormatInt(now.UnixNano(), 10), At: now, Reason: "ufw draait weer", OK: true}
			a.ufwSave()
			return true
		}
		return false
	}
	if g.suspect.IsZero() {
		g.suspect = now
		return false
	}
	if g.last != nil && !g.last.OK && now.Sub(g.last.At) < ufwRetryAfterFail {
		return false
	}
	g.tries = slices.DeleteFunc(g.tries, func(t time.Time) bool { return now.Sub(t) > 24*time.Hour })
	if len(g.tries) >= ufwRepairMaxPerDay {
		return false
	}
	g.tries = append(g.tries, now)
	rep := a.ufwRepair(ctx, reason)
	rep.ID, rep.At = strconv.FormatInt(now.UnixNano(), 10), now
	// Een tweede mislukking na elkaar meldt niets nieuws.
	same := g.last != nil && !g.last.OK && !rep.OK && g.last.Open == rep.Open && slices.Equal(g.last.Missing, rep.Missing)
	if same {
		rep.ID = g.last.ID
	}
	g.last = &rep
	g.suspect = time.Time{}
	a.ufwSave()
	return !same
}

func (a *Agent) ufwActive(ctx context.Context) bool {
	out, _ := a.exec(ctx, "systemctl", "is-active", "ufw")
	if strings.TrimSpace(string(out)) != "active" {
		return false
	}
	rules, err := a.exec(ctx, "iptables", "-S", "INPUT")
	return err == nil && strings.Contains(string(rules), "-j ufw-before-input")
}

// ufwRepair: ufw-init flush-all, dan ufw opnieuw starten. Lukt dat niet,
// dan opnieuw flush-all: de firewall staat dan open (ACCEPT), maar de node
// is bereikbaar en de server meldt het.
func (a *Agent) ufwRepair(ctx context.Context, reason string) protocol.UFWRepair {
	rep := protocol.UFWRepair{Reason: reason, Missing: a.missingModules()}
	a.Log.Warn("ufw is kapot; zelfherstel met ufw-init flush-all + start", "reason", reason, "ontbrekende modules", rep.Missing)
	dockerBefore := a.dockerChains(ctx)
	init := a.ufwInitPath()
	if out, err := a.exec(ctx, init, "flush-all"); err != nil {
		a.Log.Warn("ufw-init flush-all mislukt", "err", err, "output", strings.TrimSpace(string(out)))
	}
	_, _ = a.exec(ctx, "systemctl", "reset-failed", "ufw")
	out, err := a.exec(ctx, "systemctl", "restart", "ufw")
	if err == nil && a.ufwActive(ctx) {
		rep.OK = true
		a.Log.Info("ufw hersteld")
	} else {
		msg := strings.TrimSpace(string(out))
		if j, _ := a.exec(ctx, "journalctl", "-u", "ufw", "-n", "5", "--no-pager", "-o", "cat"); len(j) > 0 {
			msg = strings.TrimSpace(msg + "\n" + string(j))
		}
		if msg == "" && err != nil {
			msg = err.Error()
		}
		rep.Error = limitStr(msg, 600)
		// Liever bereikbaar zonder firewall dan een dode node die het VIP
		// pakt: alles weer open, zoals na ufw disable.
		_, _ = a.exec(ctx, init, "flush-all")
		rep.Open = true
		a.Log.Error("ufw herstellen mislukt; firewall staat open tot ufw weer start", "err", rep.Error)
	}
	// flush-all wist ook de chains van Docker; alleen Docker zet ze terug.
	if dockerBefore && !a.dockerChains(ctx) && a.dockerActive(ctx) {
		if _, err := a.execTimeout(ctx, 3*time.Minute, "systemctl", "restart", "docker"); err == nil {
			rep.DockerRestarted = true
		} else {
			a.Log.Error("Docker herstarten na ufw-herstel mislukt", "err", err)
		}
	}
	return rep
}

func (a *Agent) dockerActive(ctx context.Context) bool {
	out, _ := a.exec(ctx, "systemctl", "is-active", "docker")
	return strings.TrimSpace(string(out)) == "active"
}

// dockerChains: de NAT-chain van Docker bestaat.
func (a *Agent) dockerChains(ctx context.Context) bool {
	_, err := a.exec(ctx, "iptables", "-t", "nat", "-S", "DOCKER")
	return err == nil
}

func limitStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (a *Agent) ufwLoad() {
	g := &a.ufw
	if g.loaded {
		return
	}
	g.loaded = true
	var r protocol.UFWRepair
	if readJSON(a.rootPath(ufwGuardState), &r) && r.ID != "" {
		g.last = &r
	}
}

func (a *Agent) ufwSave() {
	if a.ufw.last == nil {
		return
	}
	if err := writeJSON(a.rootPath(ufwGuardState), a.ufw.last); err != nil {
		a.Log.Warn("toestand van ufw-zelfherstel bewaren mislukt", "err", err)
	}
}

// ufwReport is het laatste herstel voor de heartbeat, hoogstens een dag oud.
func (a *Agent) ufwReport(now time.Time) *protocol.UFWRepair {
	g := &a.ufw
	g.mu.Lock()
	defer g.mu.Unlock()
	a.ufwLoad()
	if g.last == nil || now.Sub(g.last.At) > ufwReportFor {
		return nil
	}
	r := *g.last
	return &r
}
