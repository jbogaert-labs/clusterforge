package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGARPMediaPlatform (incident 13/12): de keepalived.conf van het
// mediaplatform krijgt de GARP-refresh en een notify naar cf-vip-garp.sh;
// de lijst kent het VIP en de check van het platform; arping zit bij de
// pakketten.
func TestGARPMediaPlatform(t *testing.T) {
	tpl, c := mpContext(t, nil)
	steps, err := tpl.Steps("node", c)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	if i < 0 {
		t.Fatal("geen keepalived.conf")
	}
	conf := steps[i].File.Content
	for _, want := range []string{
		"global_defs {\n    # Incident 13/12: de MASTER herhaalt elke minuut zijn GARP.\n    vrrp_garp_master_refresh 60\n    vrrp_garp_master_refresh_repeat 2\n",
		`    notify "` + GARPScript + `"` + "\n}",
		`notify_master "/usr/local/lib/clusterforge/platform-ctl.sh master"`,
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("keepalived.conf mist %q:\n%s", want, conf)
		}
	}
	if strings.Count(conf, "{") != strings.Count(conf, "}") {
		t.Errorf("accolades kloppen niet:\n%s", conf)
	}
	var list, script *Step
	for j := range steps {
		if f := steps[j].File; f != nil && f.Path == GARPList {
			list = &steps[j]
		} else if f != nil && f.Path == GARPScript {
			script = &steps[j]
		}
	}
	if list == nil || script == nil || script.File.Mode != "0755" {
		t.Fatalf("script of lijst ontbreekt: %s", titles(steps))
	}
	if !strings.Contains(list.File.Content, "check VI_") || !strings.Contains(list.File.Content, "platform-ctl.sh check\n") ||
		!strings.Contains(list.File.Content, "\nvip VI_") {
		t.Errorf("lijst:\n%s", list.File.Content)
	}
	if strings.Contains(list.File.Content, "cf-vip-isolatie") {
		t.Errorf("de isolatiecheck hoort niet bij \"gezond\":\n%s", list.File.Content)
	}
	if !slices.ContainsFunc(steps[:i], func(s Step) bool {
		return s.Package != nil && slices.Contains(s.Package.Names, ArpingPackage) && slices.Contains(s.Package.Names, "keepalived")
	}) {
		t.Errorf("arping niet bij de pakketten: %s", titles(steps))
	}
	// Idempotent.
	if again := withGARP(steps); len(again) != len(steps) {
		t.Errorf("tweede keer extra stappen")
	}
}

// TestGARPAllTemplates: elke ingebouwde template met keepalived krijgt het.
func TestGARPAllTemplates(t *testing.T) {
	for _, name := range []string{"keepalived-nginx", "cron", "generic"} {
		tpl, _ := Latest(name)
		in := map[string]any{"vip": "10.0.30.100", "vrid": 61, "auth_pass": "geheim12"}
		if name == "generic" {
			in["image"], in["port"], in["container_port"], in["health_path"] = "ghcr.io/morgan/app:1.4.2", 8080, 3000, "/health"
		}
		steps, _ := render(t, tpl, in)
		i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
		conf := steps[i].File.Content
		if !strings.Contains(conf, "vrrp_garp_master_refresh 60") || strings.Count(conf, `notify "`+GARPScript) != strings.Count(conf, "vrrp_instance") {
			t.Errorf("%s:\n%s", name, conf)
		}
	}
}

func TestAddGARPWithoutGlobalDefs(t *testing.T) {
	in := "vrrp_instance VI_1 {\n    interface eth0\n    notify \"/eigen.sh\"\n    virtual_ipaddress {\n        10.0.0.5/24\n    }\n}\n"
	out := AddGARP(in)
	if !strings.HasPrefix(out, "global_defs {\n") || strings.Count(out, "notify ") != 1 {
		t.Fatalf("%s", out)
	}
	if l := garpList(out); !strings.Contains(l, "vip VI_1 eth0 10.0.0.5\n") {
		t.Fatalf("lijst:\n%s", l)
	}
}

// TestGARPScript draait het script met nep-ip, -arping en -logger: MASTER
// wacht op de check en stuurt dan de GARP; BACKUP stopt de wachtende.
func TestGARPScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "cf-vip-garp.sh")
	write(script, garpScriptContent, 0o755)
	if out, err := exec.Command("bash", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v %s", err, out)
	}
	write(filepath.Join(bin, "ip"), "#!/bin/sh\necho \"2: eth0    inet 10.0.0.5/24 scope global secondary eth0\"\n", 0o755)
	write(filepath.Join(bin, "arping"), "#!/bin/sh\necho \"$@\" >> \"$CF_TEST_DIR/arping.log\"\n", 0o755)
	write(filepath.Join(bin, "logger"), "#!/bin/sh\nexit 0\n", 0o755)
	write(filepath.Join(dir, "gezond"), "", 0o644)
	list := filepath.Join(dir, "list")
	write(list, "# test\nvip VI_1 eth0 10.0.0.5\nvip VI_1 eth0 10.0.0.9\ncheck VI_1 test -f "+filepath.Join(dir, "gezond")+"\n", 0o644)
	env := append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CF_TEST_DIR="+dir, "CF_GARP_LIST="+list,
		"CF_GARP_RUN="+filepath.Join(dir, "run"), "CF_GARP_STEP=1", "CF_GARP_WAIT=20")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(script, args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	logOf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "arping.log")); return string(b) }

	// Meteen: alleen het VIP dat hier staat (10.0.0.5), niet 10.0.0.9.
	run("nu")
	if l := logOf(); !strings.Contains(l, "-U -c 2 -I eth0 10.0.0.5") || !strings.Contains(l, "-A -c 2 -I eth0 10.0.0.5") || strings.Contains(l, "10.0.0.9") {
		t.Fatalf("nu: %q", l)
	}
	_ = os.Remove(filepath.Join(dir, "arping.log"))

	// MASTER met een ongezonde stack: nog geen GARP; daarna gezond: wel.
	_ = os.Remove(filepath.Join(dir, "gezond"))
	run("INSTANCE", "VI_1", "MASTER", "150")
	time.Sleep(2500 * time.Millisecond)
	if l := logOf(); l != "" {
		t.Fatalf("GARP voor de stack gezond is: %q", l)
	}
	write(filepath.Join(dir, "gezond"), "", 0o644)
	deadline := time.Now().Add(10 * time.Second)
	for logOf() == "" && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if l := logOf(); !strings.Contains(l, "-U -c 2 -I eth0 10.0.0.5") {
		t.Fatalf("geen GARP na gezond: %q", l)
	}
	_ = os.Remove(filepath.Join(dir, "arping.log"))

	// BACKUP stopt een wachtende MASTER-lus.
	_ = os.Remove(filepath.Join(dir, "gezond"))
	run("INSTANCE", "VI_1", "MASTER", "150")
	time.Sleep(1500 * time.Millisecond)
	run("INSTANCE", "VI_1", "BACKUP", "150")
	write(filepath.Join(dir, "gezond"), "", 0o644)
	time.Sleep(2500 * time.Millisecond)
	if l := logOf(); l != "" {
		t.Fatalf("GARP na BACKUP: %q", l)
	}
}
