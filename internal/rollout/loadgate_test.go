package rollout

import (
	"strings"
	"testing"
)

// Bug 7/12: relay-02 (LXC, 1 CPU) wachtte op "load 24.1", de load van de
// Proxmox-host; de homepage-update b6eec42 brak af op "jbogaerthomepage3
// heeft load 12.6 op 2 CPU's" terwijl de host 40-80 % idle was.
func TestLoadGateVerdict(t *testing.T) {
	p := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		g    gateLoad
		ok   bool
		msg  string
	}{
		{"vm onder last", gateLoad{load: 24.1, cpus: 1, virt: "kvm"}, false, "relay-02 heeft load 24.1 op 1 CPU's; wachten"},
		{"bare metal onder last", gateLoad{load: 24.1, cpus: 1, virt: "none"}, false, "load 24.1"},
		{"vm rustig", gateLoad{load: 1.5, cpus: 1, virt: "kvm"}, true, ""},
		{"ct zonder meting (oude agent)", gateLoad{load: 24.1, cpus: 1, virt: "lxc"}, true, "de load-gate slaat over"},
		{"onbekende virtualisatie, geen meting (homepage 7/12)", gateLoad{load: 12.6, cpus: 2}, true, "de load-gate slaat over"},
		{"vreemde virtualisatie, geen meting", gateLoad{load: 12.6, cpus: 2, virt: "iets-nieuws"}, true, "de load-gate slaat over"},
		{"ct rustig, host druk", gateLoad{load: 24.1, cpus: 1, virt: "lxc", pressure: p(0.4)}, true, ""},
		{"host met D-state-load maar rustige CPU (Z2mini)", gateLoad{load: 23, cpus: 6, virt: "none", pressure: p(1.2)}, true, ""},
		{"host met echte CPU-druk", gateLoad{load: 23, cpus: 6, virt: "none", pressure: p(72)}, false, "relay-02 heeft CPU-druk 72 %; wachten"},
		{"ct zelf druk", gateLoad{load: 0.1, cpus: 1, virt: "lxc", pressure: p(87)}, false, "CPU-druk 87 % in de eigen cgroup"},
		{"toch doorgaan", gateLoad{load: 0.1, cpus: 1, virt: "lxc", pressure: p(87), skipped: true}, true, "Toch doorgaan"},
		{"toch doorgaan op vm", gateLoad{load: 99, cpus: 1, virt: "kvm", skipped: true}, true, "Toch doorgaan"},
	}
	for _, c := range cases {
		ok, msg := c.g.verdict("relay-02")
		if ok != c.ok || (c.msg == "" && msg != "") || !strings.Contains(msg, c.msg) {
			t.Errorf("%s: %v %q", c.name, ok, msg)
		}
	}
	if !containerVirt["lxc"] || containerVirt["kvm"] || containerVirt[""] {
		t.Error("containerVirt")
	}
	for v := range containerVirt {
		if ownLoadVirt[v] {
			t.Errorf("%s staat in beide lijsten", v)
		}
	}
}
