package zfsops

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// zpoolImportOut is zpool import (no arguments) with two pools: one a
// TrueNAS system exported, one it did not.
const zpoolImportOut = `   pool: oldnas
     id: 1234567890123456789
  state: ONLINE
 action: The pool can be imported using its name or numeric identifier.
 config:

	oldnas      ONLINE
	  raidz2-0  ONLINE
	    sdc     ONLINE

   pool: busy
     id: 42
  state: ONLINE
 status: The pool was last accessed by another system.
 action: The pool can be imported using its name or numeric identifier and
	the '-f' flag.
 config:

	busy        ONLINE
	  sdd       ONLINE
`

// fakeBin puts shell stand-ins for host commands first on PATH.
func fakeBin(t *testing.T, cmds map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	dir := t.TempDir()
	for name, body := range cmds {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runSh(t *testing.T, bin, script string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestImportableFromStateScript(t *testing.T) {
	tmp := t.TempDir()
	imp := filepath.Join(tmp, "imp.txt")
	if err := os.WriteFile(imp, []byte(zpoolImportOut), 0o644); err != nil {
		t.Fatal(err)
	}
	// Only the importable part of the script: everything from zpool import on.
	i := strings.Index(StateScript, "timeout 60 zpool import")
	bin := fakeBin(t, map[string]string{"zpool": "cat " + imp + "\n", "timeout": "shift; exec \"$@\"\n"})
	out, err := runSh(t, bin, StateScript[i:])
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	st := ParseState(strings.Split(out, "\n"))
	want := []Importable{{Name: "oldnas", ID: "1234567890123456789", State: "ONLINE"}, {Name: "busy", ID: "42", State: "ONLINE", OtherSystem: true}}
	if !slices.Equal(st.Importable, want) {
		t.Fatalf("importable: %+v", st.Importable)
	}
}

func moveState() State {
	st := ParseState(append(sample(),
		"CFZO imp\toldnas\t1234567890123456789\tONLINE\t0",
		"CFZO imp\tbusy\t42\tONLINE\t1",
		"CFZO imp\ttwin\t1\tONLINE\t0",
		"CFZO imp\ttwin\t2\tDEGRADED\t0",
		"CFZO imp\ttank\t3\tONLINE\t0",
		"CFZO imp\tbroken\t4\tUNAVAIL\t0",
		"CFZO ds\trpool/data/subvol-101-disk-0\tfilesystem\t1\t1\t1\t/rpool/data/subvol-101-disk-0\tlz4\t131072\toff\tstandard\t0\t0\t1.00x",
		"CFZO ds\ttank/vol\tvolume\t1\t1\t1\t-\tlz4\t-\toff\tstandard\t0\t0\t1.00x",
		"CFZO ds\ttank/legacy\tfilesystem\t1\t1\t1\tlegacy\tlz4\t131072\toff\tstandard\t0\t0\t1.00x",
	))
	return st
}

func TestImportAndBind(t *testing.T) {
	st := moveState()
	cases := []struct {
		action string
		p      Params
		cmd    string
		warn   []string
	}{
		{PoolImport, Params{Pool: "oldnas"}, "zpool import 1234567890123456789", []string{"import_mountpoints", "import_no_upgrade"}},
		{PoolImport, Params{Pool: "twin", ID: "2", NewName: "twin2"}, "zpool import 2 twin2", []string{"import_mountpoints", "import_no_upgrade", "pool_degraded"}},
		{PoolImport, Params{Pool: "tank", NewName: "oldtank"}, "zpool import 3 oldtank", []string{"import_mountpoints", "import_no_upgrade"}},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/mnt/oldnas", ReadOnly: true}, "pct set 101 -mpN /tank/media,mp=/mnt/oldnas,ro=1",
			[]string{"bind_uid_map", "bind_restart"}},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/opt/platform/data/import/x"}, "pct set 101 -mpN /tank/media,mp=/opt/platform/data/import/x",
			[]string{"bind_writable", "bind_uid_map", "bind_restart"}},
	}
	for _, c := range cases {
		plan, err := Make(&st, c.action, c.p)
		if err != nil {
			t.Errorf("%s %+v: %v", c.action, c.p, err)
			continue
		}
		if plan.Command != c.cmd || !slices.Equal(plan.Warnings, c.warn) || !plan.Undoable {
			t.Errorf("%s: %q %v", c.action, plan.Command, plan.Warnings)
		}
	}
	refuse := []struct {
		action string
		p      Params
		code   string
	}{
		{PoolImport, Params{Pool: "nope"}, "pool"},
		{PoolImport, Params{Pool: "busy"}, "pool_not_exported"},
		{PoolImport, Params{Pool: "twin"}, "pool_id"},
		{PoolImport, Params{Pool: "twin", ID: "9"}, "pool"},
		{PoolImport, Params{Pool: "twin", ID: "1 -f"}, "pool"},
		{PoolImport, Params{Pool: "tank"}, "pool_exists"},
		{PoolImport, Params{Pool: "oldnas", NewName: "tank"}, "pool_exists"},
		{PoolImport, Params{Pool: "oldnas", NewName: "-f"}, "new_name"},
		{PoolImport, Params{Pool: "broken"}, "pool_state"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 99, CTPath: "/mnt/x"}, "vmid"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/etc/x"}, "ct_path"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/"}, "ct_path"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/mnt/../etc"}, "ct_path"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "mnt/x"}, "ct_path"},
		{CTBindMount, Params{Dataset: "tank/media", VMID: 101, CTPath: "/mnt/a b"}, "ct_path"},
		{CTBindMount, Params{Dataset: "rpool/data/subvol-101-disk-0", VMID: 102, CTPath: "/mnt/x"}, "bind_source"},
		{CTBindMount, Params{Dataset: "tank/vol", VMID: 101, CTPath: "/mnt/x"}, "bind_source"},
		{CTBindMount, Params{Dataset: "tank/legacy", VMID: 101, CTPath: "/mnt/x"}, "bind_source"},
		{CTBindMount, Params{Dataset: "tank/nope", VMID: 101, CTPath: "/mnt/x"}, "dataset"},
	}
	for _, c := range refuse {
		_, err := Make(&st, c.action, c.p)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Code != c.code {
			t.Errorf("%s %+v: got %v, want code %s", c.action, c.p, err, c.code)
		}
	}
}

// TestBindScript runs the script of ct_bind_mount against a fake pct.
func TestBindScript(t *testing.T) {
	tmp := t.TempDir()
	conf := `arch: amd64
hostname: media
mp0: /tank/a,mp=/mnt/a
mp1: /tank/b,mp=/mnt/b,ro=1
rootfs: local-zfs:subvol-101-disk-0,size=500G
`
	cfgFile := filepath.Join(tmp, "conf")
	setLog := filepath.Join(tmp, "set")
	if err := os.WriteFile(cfgFile, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := fakeBin(t, map[string]string{
		"pct":        "if [ \"$1\" = config ]; then cat " + cfgFile + "; else echo \"$@\" > " + setLog + "; fi\n",
		"mountpoint": "exit 0\n",
	})
	run := func(host, ct string) (string, error) {
		s := bindScript("101", host, ct, host+",mp="+ct+",ro=1")
		// The container config lives in /etc/pve on a real host.
		s = strings.Replace(s, "[ -f /etc/pve/lxc/101.conf ]", "[ -f "+cfgFile+" ]", 1)
		return runSh(t, bin, s)
	}
	out, err := run("/tank/media", "/mnt/oldnas")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, _ := os.ReadFile(setLog)
	if strings.TrimSpace(string(got)) != "set 101 -mp2 /tank/media,mp=/mnt/oldnas,ro=1" {
		t.Fatalf("pct set: %q (%s)", got, out)
	}
	for _, c := range [][2]string{{"/tank/a", "/mnt/x"}, {"/tank/x", "/mnt/b"}} {
		os.Remove(setLog)
		out, err := run(c[0], c[1])
		if err == nil || !strings.Contains(out, "already") {
			t.Errorf("%v: %v %s", c, err, out)
		}
		if _, err := os.Stat(setLog); err == nil {
			t.Errorf("%v: pct set ran", c)
		}
	}
}
