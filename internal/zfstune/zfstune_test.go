package zfstune

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusScriptWithoutZFS(t *testing.T) {
	if _, err := os.Stat("/sys/module/zfs"); err == nil {
		t.Skip("deze machine heeft ZFS")
	}
	out, err := exec.Command("sh", "-c", StatusScript).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	m, ok := Parse(strings.Split(string(out), "\n"))
	if !ok || m.ZFS {
		t.Fatalf("%+v %v %s", m, ok, out)
	}
}

func TestParse(t *testing.T) {
	m, ok := Parse([]string{"iets", `CFZFS {"zfs":true,"current":10,"configured":null,"arc_size":100,"dnode_size":20,"dnode_limit":10,"prune_cpu":81.5,"prune_count":7}`})
	if !ok || !m.ZFS || m.Current != 10 || m.Configured != nil || m.PruneCPU != 81.5 || m.DnodeSize != 20 {
		t.Fatalf("%+v %v", m, ok)
	}
}

// TestDecide: bugs 7/12 punt 2. arc_prune hoog in twee metingen na elkaar
// is een alarm; een dnode-cache boven zijn limiet meteen; een beheerde host
// met een andere waarde (live of in modprobe.d) wijkt af.
func TestDecide(t *testing.T) {
	thirty := 30
	m := Measure{ZFS: true, Current: 30, Configured: &thirty, PruneCPU: 80}
	p, high, alarm := Decide(m, 30, 0)
	if p || high != 1 || alarm != "" {
		t.Fatalf("eerste meting: %v %d %q", p, high, alarm)
	}
	_, high, alarm = Decide(m, 30, high)
	if high != 2 || !strings.Contains(alarm, "arc_prune gebruikt 80% CPU") {
		t.Fatalf("tweede meting: %d %q", high, alarm)
	}
	m.PruneCPU = 30
	if _, high, alarm = Decide(m, 30, high); alarm == "" {
		t.Fatalf("tussen clear en alarm blijft het alarm: %d", high)
	}
	m.PruneCPU = 5
	if _, high, alarm = Decide(m, 30, high); alarm != "" || high != 0 {
		t.Fatalf("voorbij: %d %q", high, alarm)
	}
	m.DnodeSize, m.DnodeLimit = 3<<30, 2<<30
	if _, _, alarm = Decide(m, 0, 0); !strings.Contains(alarm, "boven zijn limiet") {
		t.Fatalf("dnode: %q", alarm)
	}
	ten := 10
	for _, c := range []Measure{{ZFS: true, Current: 10, Configured: &thirty}, {ZFS: true, Current: 30}, {ZFS: true, Current: 30, Configured: &ten}} {
		if p, _, _ := Decide(c, 30, 0); !p {
			t.Errorf("hoort af te wijken: %+v", c)
		}
	}
	if p, _, _ := Decide(Measure{ZFS: true, Current: 10}, 0, 0); p {
		t.Error("niet beheerd wijkt nooit af")
	}
}

// TestApplyScript zet de waarde in zfs.conf: een bestaande regel (zoals de
// handmatige 30 op elitedeskmini, met zfs_arc_max ernaast) of een nieuwe.
func TestApplyScript(t *testing.T) {
	for name, tc := range map[string]struct{ before, want string }{
		"bestaand": {"options zfs zfs_arc_max=8589934592 zfs_arc_dnode_limit_percent=30\n", "options zfs zfs_arc_max=8589934592 zfs_arc_dnode_limit_percent=40\n"},
		"nieuw":    {"options zfs zfs_arc_max=8589934592\n", "options zfs zfs_arc_max=8589934592\n# Beheerd door ClusterForge (Proxmox -> Opslag -> ZFS)\noptions zfs zfs_arc_dnode_limit_percent=40\n"},
	} {
		dir := t.TempDir()
		param := filepath.Join(dir, "param")
		conf := filepath.Join(dir, "modprobe.d")
		_ = os.MkdirAll(conf, 0o755)
		_ = os.WriteFile(param, []byte("10\n"), 0o644)
		_ = os.WriteFile(filepath.Join(conf, "zfs.conf"), []byte(tc.before), 0o644)
		script := strings.NewReplacer("/sys/module/zfs/parameters/zfs_arc_dnode_limit_percent", param, "/etc/modprobe.d", conf, "findmnt", "false").Replace(ApplyScript(40))
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		if b, _ := os.ReadFile(param); strings.TrimSpace(string(b)) != "40" {
			t.Errorf("%s: live %q", name, b)
		}
		if b, _ := os.ReadFile(filepath.Join(conf, "zfs.conf")); string(b) != tc.want {
			t.Errorf("%s: zfs.conf\n%s\nwil\n%s", name, b, tc.want)
		}
	}
}

// TestChoiceWant: scan 7/12 punt 4. Zonder keuze krijgt elke host met ZFS
// minstens Recommended (Z2mini en I9 op 10%), maar nooit lager dan wat er
// staat; manual is de gekozen waarde; off en geen ZFS niets.
func TestChoiceWant(t *testing.T) {
	for _, tc := range []struct {
		c    choice
		m    Measure
		want int
	}{
		{choice{mode: ModeAuto}, Measure{ZFS: true, Current: 10}, Recommended},
		{choice{mode: ModeAuto}, Measure{ZFS: true, Current: 40}, 40},
		{choice{mode: ModeManual, percent: 20}, Measure{ZFS: true, Current: 30}, 20},
		{choice{mode: ModeOff}, Measure{ZFS: true, Current: 10}, 0},
		{choice{mode: ModeAuto}, Measure{}, 0},
	} {
		if got := tc.c.want(tc.m); got != tc.want {
			t.Errorf("%+v %+v: %d, wil %d", tc.c, tc.m, got, tc.want)
		}
	}
}
