package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestAIDEScripts: bugs 7/12 punt 1. Elke AIDE-actie is geldig sh, draait
// met nice/ionice/timeout en schrijft de uitsluitingen; de uitsluitingen
// halen gasten (ZFS-subvols), NFS/FUSE/overlay uit /proc/mounts erbij.
func TestAIDEScripts(t *testing.T) {
	def := toolDefs[protocol.ToolAIDE]
	for action, body := range map[string]string{"install": def.install, "run": def.run, "baseline": def.baseline, "remove": def.remove} {
		if out, err := exec.Command("sh", "-n", "-c", toolScript(protocol.ToolAIDE, action, body)).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", action, err, out)
		}
		if action != "remove" && (!strings.Contains(body, "nice -n 19 ionice -c3 -t") || !strings.Contains(body, "timeout -k 10m "+aideTimeout) ||
			!strings.Contains(body, aideConfFile)) {
			t.Errorf("%s zonder nice/ionice/timeout of uitsluitingen: %s", action, body)
		}
	}

	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	if err := os.WriteFile(mounts, []byte(`rpool/ROOT/pve-1 / zfs rw 0 0
rpool /rpool zfs rw 0 0
rpool/data /rpool/data zfs rw 0 0
rpool/data/subvol-101-disk-0 /rpool/data/subvol-101-disk-0 zfs rw 0 0
tank/backup /tank/backup zfs rw 0 0
nas:/export /mnt/pve/nas.1 nfs4 rw 0 0
lxcfs /var/lib/lxcfs fuse.lxcfs rw 0 0
/dev/fuse /etc/pve fuse rw 0 0
overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0
//srv/share /mnt/my\040share cifs rw 0 0
`), 0o644); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "aide.conf.d")
	if err := os.MkdirAll(conf, 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("/etc/aide/aide.conf.d", conf, "/proc/mounts", mounts, "systemctl", "true", "/etc/default/aide", filepath.Join(dir, "default")).Replace(aideSetup)
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(conf, filepath.Base(aideConfFile)))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"!/rpool(/|$)", "!/srv(/|$)", "!/var/lib/postgresql(/|$)", "!/var/lib/mysql(/|$)", "!/var/log(/|$)",
		"!/var/backups(/|$)", "!/tmp(/|$)", "!/var/cache/weed-mount(/|$)", `!/root/\.cache(/|$)`, "!/rpool/data/subvol-101-disk-0(/|$)", `!/mnt/pve/nas\.1(/|$)`, "!/var/lib/lxcfs(/|$)",
		"!/etc/pve(/|$)", "!/var/lib/docker(/|$)", "!/var/lib/docker/overlay2/abc/merged(/|$)", "!/proc(/|$)", "!/run(/|$)", "!/var/lib/vz(/|$)",
		"!/[^/]+/subvol-[0-9]+-disk-[0-9]+(/|$)"} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("%q ontbreekt in\n%s", want, got)
		}
	}
	for _, not := range []string{"!/(/|$)", "!/tank/backup(/|$)", "share", "!/var/spool", "!/etc(", "!/usr", "!/bin"} {
		if strings.Contains(got, not) {
			t.Errorf("%q hoort er niet in:\n%s", not, got)
		}
	}
}

// TestToolScriptsScan: scan 7/12. Alle tools zijn geldig sh; ClamAV zet de
// once-timer van freshclam uit; chkrootkit en rkhunter testen eerst de
// netwerkmounts en draaien met een timeout.
func TestToolScriptsScan(t *testing.T) {
	for tool, def := range toolDefs {
		for action, body := range map[string]string{"install": def.install, "run": def.run, "baseline": def.baseline, "remove": def.remove} {
			if body == "" {
				continue
			}
			if out, err := exec.Command("sh", "-n", "-c", toolScript(tool, action, body)).CombinedOutput(); err != nil {
				t.Errorf("%s %s: %v %s", tool, action, err, out)
			}
		}
	}
	if c := toolDefs[protocol.ToolClamAV]; !strings.Contains(c.run, "mask clamav-freshclam-once.timer") || !strings.Contains(c.install, "mask clamav-freshclam-once.timer") {
		t.Error("ClamAV zet de once-timer niet uit")
	}
	for _, tool := range []string{protocol.ToolChkrootkit, protocol.ToolRkhunter} {
		if r := toolDefs[tool].run; !strings.HasPrefix(r, netfsCheck) || !strings.Contains(r, "timeout -k 5m "+rootkitTimeout) {
			t.Errorf("%s: %s", tool, r)
		}
	}
	// Zonder dode mounts gaat netfsCheck gewoon door.
	if out, err := exec.Command("sh", "-c", netfsCheck+"\necho verder").CombinedOutput(); err != nil || !strings.Contains(string(out), "verder") {
		t.Errorf("netfsCheck: %v %s", err, out)
	}
	if items := parseToolItems(protocol.ToolChkrootkit, "ClusterForge: netwerkmount reageert niet: /mnt/x\n"); len(items) != 0 {
		t.Errorf("de melding van ClusterForge is geen vondst: %v", items)
	}
}

// TestAIDEWatchStopsLongRun: 7/12 10:10. Een AIDE-run die langer dan
// aideTimeout loopt, stopt de agent en hij telt als afgebroken (124).
func TestAIDEWatchStopsLongRun(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"/etc/aide", "/proc", toolsDir + "/aide"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(root, "/proc/uptime"), []byte("100000.0 1.0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, toolsDir, "aide", "run.started"), []byte("2026-12-07T04:00:00Z\n"), 0o600)
	var calls []string
	ctx, cancel := context.WithCancel(context.Background())
	a := &Agent{Root: root, Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "systemctl" && len(args) > 0 && args[0] == "show" {
			// gestart op 10 000 s, nu 100 000 s: 25 u.
			return []byte("ActiveState=active\nActiveEnterTimestampMonotonic=10000000000\n"), nil
		}
		if name == "systemctl" && len(args) > 0 && args[0] == "stop" {
			cancel()
		}
		return nil, nil
	}}
	a.aideWatch(ctx)
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "systemctl stop cf-tool-aide.service") || !strings.Contains(joined, "set-property --runtime cf-tool-aide.service") ||
		!strings.Contains(joined, "MemoryMax=") || !strings.Contains(joined, "sh -c") {
		t.Fatalf("%s", joined)
	}
	if b, _ := os.ReadFile(filepath.Join(root, toolsDir, "aide", "run.exit")); strings.TrimSpace(string(b)) != "124" {
		t.Fatalf("exit %q", b)
	}
}
