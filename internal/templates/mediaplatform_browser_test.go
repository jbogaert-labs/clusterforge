package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMediaPlatformBrowser (8/12): de browser-container op één node, vast op
// de versie van het platform, opnieuw aangemaakt bij een wijziging; een
// handmatige /opt/cf-browser wordt overgenomen met behoud van het profiel.
func TestMediaPlatformBrowser(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/browser.env"]; !strings.Contains(env, "\nBROWSER=uit\n") {
		t.Fatalf("standaard uit:\n%s", env)
	}
	if _, err := tpl.Normalize("browser_nas", "smb://morgan:geheim@192.168.10.203/media"); err == nil {
		t.Fatal("NAS-adres met wachtwoord aanvaard")
	}
	if _, err := tpl.Normalize("browser_nas", "smb://192.168.10.203/media sftp://nas.lan/data"); err != nil {
		t.Fatalf("twee NAS-adressen: %v", err)
	}
	if _, err := tpl.Normalize("browser_origin", "http://browser.jbogaert.be"); err == nil {
		t.Fatal("eigen adres zonder https aanvaard")
	}

	tpl, c = mpContext(t, map[string]any{"browser": true, "browser_origin": "https://browser.jbogaert.be", "browser_nas": "smb://192.168.10.203/media"})
	files, _ = npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/browser.env"]
	for _, w := range []string{"\nBROWSER=aan\n", "\nBROWSER_NODE=media-03\n", "\nBROWSER_HIER=nee\n", "\nBROWSER_URL=http://192.168.10.148:3000\n",
		"\nBROWSER_ORIGIN=https://browser.jbogaert.be\n", "\nBROWSER_PASSWORD=" + sha256hex("browser mediasleutel1") + "\n",
		"\nBROWSER_NAS=smb://192.168.10.203/media\n", "\nBROWSER_DESKTOP=true\n", "\nBROWSER_DATA=./config\n"} {
		if !strings.Contains(env, w) {
			t.Errorf("browser.env mist %q:\n%s", w, env)
		}
	}
	// Een gekozen node.
	tpl2, c2 := mpContext(t, map[string]any{"browser": true, "browser_node": "media-02"})
	f2, _ := npmFiles(t, tpl2, c2)
	if e := f2["/etc/clusterforge/browser.env"]; !strings.Contains(e, "\nBROWSER_HIER=ja\n") || !strings.Contains(e, "\nBROWSER_URL=http://192.168.10.147:3000\n") {
		t.Fatalf("browser_node media-02:\n%s", e)
	}
	pc := files["/usr/local/lib/clusterforge/platform-ctl.sh"]
	if !strings.Contains(pc, "browser-koppel) shift; browser_koppel \"$@\" ;;") || !strings.Contains(pc, "'{chromium}'") {
		t.Fatal("platform-ctl.sh zonder browser-koppel")
	}
	script := files["/usr/local/lib/clusterforge/browser-ctl.sh"]
	for name, src := range map[string]string{"browser-ctl.sh": script, "platform-ctl.sh": pc} {
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(src)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sh -n %s: %v %s", name, err, out)
		}
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "browser-ctl.sh")
		must(t, os.WriteFile(p, []byte(script), 0o755))
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck browser-ctl.sh:\n%s", out)
		}
	}

	// Uitvoeren met nep-docker, -curl en -chown op de browser-node.
	dir := t.TempDir()
	r := strings.NewReplacer("/opt/cf-platform/src", dir+"/src", "/opt/cf-browser", dir+"/cfb", "/etc/clusterforge/browser.env", dir+"/browser.env")
	ctl := filepath.Join(dir, "browser-ctl.sh")
	must(t, os.WriteFile(ctl, []byte(r.Replace(script)), 0o755))
	hier := strings.Replace(env, "BROWSER_HIER=nee", "BROWSER_HIER=ja", 1)
	must(t, os.WriteFile(filepath.Join(dir, "browser.env"), []byte(hier), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "cfb/config/Downloads"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "cfb/.env"), []byte("BROWSER_PASSWORD=handmatig\nBROWSER_ORIGIN=https://browser.jbogaert.be\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "cfb/compose.yaml"), []byte("# handmatig\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "bin/docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \"$D/log\"\ncase \"$*\" in ps*) [ -f \"$D/up\" ] && echo c1;; *\" up \"*) : > \"$D/up\";; *\" down\"*) rm -f \"$D/up\";; esac\nexit 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/curl"), []byte("#!/bin/sh\n[ -f \"$D/up\" ]\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/chown"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	run := func(args ...string) (string, error) {
		cmd := exec.Command(ctl, args...)
		cmd.Env = append(os.Environ(), "D="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(dir, p)); return err == nil }
	ups := func() int {
		b, _ := os.ReadFile(filepath.Join(dir, "log"))
		return strings.Count(string(b), "up -d --force-recreate")
	}

	// Een versie zonder infra/browser: niets, de handmatige blijft.
	if out, err := run("klaar"); err != nil || !strings.Contains(out, "geen infra/browser") || exists("cfb/.clusterforge") {
		t.Fatalf("klaar zonder code: %v %s", err, out)
	}
	must(t, os.MkdirAll(filepath.Join(dir, "src/infra/browser/init"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/browser/compose.yaml"), []byte("services: {browser: {}}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/browser/init/50-bestanden.sh"), []byte("#!/bin/bash\necho v1\n"), 0o644))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check met een handmatige browser")
	}
	out, err := run("klaar")
	if err != nil || !strings.Contains(out, "overgenomen") || !strings.Contains(out, "opnieuw aangemaakt") || ups() != 1 {
		t.Fatalf("klaar: %v %s", err, out)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "cfb/.env.handmatig-*")); len(m) != 1 {
		t.Fatal("de handmatige .env is niet bewaard")
	}
	if !exists("cfb/config/Downloads") {
		t.Fatal("het profiel is weg")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cfb/compose.yaml")); string(b) != "services: {browser: {}}\n" {
		t.Fatalf("compose niet van de versie: %s", b)
	}
	if fi, err := os.Stat(filepath.Join(dir, "cfb/init/50-bestanden.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("init-script: %v %v", fi, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "cfb/.env")); fi.Mode().Perm() != 0o600 {
		t.Fatalf(".env: %v", fi.Mode())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cfb/.env")); !strings.Contains(string(b), "BROWSER_PASSWORD="+sha256hex("browser mediasleutel1")) {
		t.Fatal(".env zonder het wachtwoord van ClusterForge")
	}
	if out, err := run("klaar", "--check"); err != nil {
		t.Fatalf("klaar --check na de start: %s", out)
	}
	// Nog eens: niets opnieuw aanmaken.
	if _, err := run("klaar"); err != nil || ups() != 1 {
		t.Fatalf("tweede klaar maakte opnieuw aan (%d)", ups())
	}
	// Een nieuwe versie van het init-script: check ziet het, klaar maakt opnieuw aan.
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/browser/init/50-bestanden.sh"), []byte("#!/bin/bash\necho v2\n"), 0o644))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check na een nieuwe versie")
	}
	if _, err := run("klaar"); err != nil || ups() != 2 {
		t.Fatalf("nieuwe versie niet opnieuw aangemaakt (%d)", ups())
	}
	// Een andere node wordt de browser-node: hier stoppen, profiel blijft.
	must(t, os.WriteFile(filepath.Join(dir, "browser.env"), []byte(env), 0o600))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check op een node die hem niet meer mag")
	}
	if out, err := run("klaar"); err != nil || !strings.Contains(out, "gestopt") || exists("up") || !exists("cfb/config/Downloads") {
		t.Fatalf("klaar elders: %v %s", err, out)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check elders")
	}
	// Zonder eigen adres: duidelijke fout.
	must(t, os.WriteFile(filepath.Join(dir, "browser.env"), []byte(strings.Replace(hier, "BROWSER_ORIGIN=https://browser.jbogaert.be", "BROWSER_ORIGIN=", 1)), 0o600))
	if out, err := run("klaar"); err == nil || !strings.Contains(out, "Eigen adres van de browser") {
		t.Fatalf("zonder eigen adres: %v %s", err, out)
	}
}

// Een handmatige browser met het profiel elders: niet overnemen (geen leeg profiel).
func TestMediaPlatformBrowserDataElders(t *testing.T) {
	tpl, c := mpContext(t, map[string]any{"browser": true, "browser_origin": "https://browser.jbogaert.be", "browser_node": "media-02"})
	files, _ := npmFiles(t, tpl, c)
	dir := t.TempDir()
	r := strings.NewReplacer("/opt/cf-platform/src", dir+"/src", "/opt/cf-browser", dir+"/cfb", "/etc/clusterforge/browser.env", dir+"/browser.env")
	ctl := filepath.Join(dir, "browser-ctl.sh")
	must(t, os.WriteFile(ctl, []byte(r.Replace(files["/usr/local/lib/clusterforge/browser-ctl.sh"])), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "browser.env"), []byte(files["/etc/clusterforge/browser.env"]), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "cfb"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "src/infra/browser"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/browser/compose.yaml"), []byte("services: {}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "cfb/.env"), []byte("BROWSER_DATA=/srv/browser\n"), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \"$D/log\"\n"), 0o755))
	cmd := exec.Command(ctl, "klaar")
	cmd.Env = append(os.Environ(), "D="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "/srv/browser") {
		t.Fatalf("profiel elders: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "log")); strings.Contains(string(b), " up ") {
		t.Fatal("toch gestart")
	}
}
