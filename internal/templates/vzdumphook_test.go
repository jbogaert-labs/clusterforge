package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestVzdumpHookMediaPlatform: de vzdump-hook op de Proxmox-host zet de mount
// alleen los voor een draaiende CT met platform-ctl.sh, in de modi die de CT
// bevriezen, en laat al de rest met rust (fixlijst 26-11, punt 3).
func TestVzdumpHookMediaPlatform(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh-script")
	}
	_, self, _, _ := runtime.Caller(0)
	hook := filepath.Join(filepath.Dir(self), "../../deploy/proxmox/vzdump-media-platform.sh")
	if _, err := os.Stat(hook); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", hook).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	// pct: status geeft "running" als het bestand running-<vmid> bestaat;
	// exec test -x slaagt met ctl-<vmid>; de rest komt in de log.
	pct := `#!/bin/sh
d=$CF_TEST_DIR
case "$1" in
status) [ -f "$d/running-$2" ] && echo "status: running" || echo "status: stopped"; exit 0;;
exec) vmid=$2; shift 3
  if [ "$1" = test ]; then [ -f "$d/ctl-$vmid" ]; exit $?; fi
  echo "pct exec $vmid $*" >> "$d/log"
  [ -f "$d/fails-$vmid" ] && exit 1; exit 0;;
esac
exit 0
`
	must(t, os.WriteFile(filepath.Join(bin, "pct"), []byte(pct), 0o755))
	for _, f := range []string{"running-101", "ctl-101", "running-102"} {
		must(t, os.WriteFile(filepath.Join(dir, f), nil, 0o644))
	}
	run := func(vmtype string, args ...string) (string, string, int) {
		t.Helper()
		_ = os.Remove(filepath.Join(dir, "log"))
		cmd := exec.Command("/bin/sh", append([]string{hook}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CF_TEST_DIR="+dir, "VMTYPE="+vmtype)
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		l, _ := os.ReadFile(filepath.Join(dir, "log"))
		return string(out), string(l), code
	}
	const ctl = "/usr/local/lib/clusterforge/platform-ctl.sh"
	for _, tc := range []struct {
		name, vmtype string
		args         []string
		log          string
		code         int
	}{
		{"snapshot: los", "lxc", []string{"backup-start", "snapshot", "101"}, "pct exec 101 " + ctl + " backup-pauze 7200\n", 0},
		{"suspend: los", "lxc", []string{"backup-start", "suspend", "101"}, "pct exec 101 " + ctl + " backup-pauze 7200\n", 0},
		{"einde: terug", "lxc", []string{"backup-end", "snapshot", "101"}, "pct exec 101 " + ctl + " backup-hervat\n", 0},
		{"afgebroken: terug", "lxc", []string{"backup-abort", "snapshot", "101"}, "pct exec 101 " + ctl + " backup-hervat\n", 0},
		{"stop-modus: niets", "lxc", []string{"backup-start", "stop", "101"}, "", 0},
		{"VM: niets", "qemu", []string{"backup-start", "snapshot", "101"}, "", 0},
		{"CT zonder platform: niets", "lxc", []string{"backup-start", "snapshot", "102"}, "", 0},
		{"CT staat uit: niets", "lxc", []string{"backup-start", "snapshot", "103"}, "", 0},
		{"andere fase: niets", "lxc", []string{"job-start", "snapshot", "101"}, "", 0},
		{"rare vmid: niets", "lxc", []string{"backup-start", "snapshot", "10;1"}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, log, code := run(tc.vmtype, tc.args...)
			if log != tc.log || code != tc.code {
				t.Errorf("log %q code %d, wil %q %d\n%s", log, code, tc.log, tc.code, out)
			}
		})
	}
	// Loszetten mislukt: de back-up van die CT faalt (niet vastlopen).
	must(t, os.WriteFile(filepath.Join(dir, "fails-101"), nil, 0o644))
	if _, _, code := run("lxc", "backup-start", "snapshot", "101"); code == 0 {
		t.Error("backup-start slaagde terwijl de pauze mislukte")
	}
	// Terugzetten mislukt: de back-up zelf faalt niet, maar het zegt wat te doen.
	if out, _, code := run("lxc", "backup-end", "snapshot", "101"); code != 0 || !strings.Contains(out, "backup-hervat") {
		t.Errorf("backup-end met een fout: %d %s", code, out)
	}
}
