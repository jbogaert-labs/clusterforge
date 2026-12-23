package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// De parameter Taal komt als de omgevingsvariabele van elke app in zijn
// base.env; leeg staat er niets (de app of de overgenomen installatie
// beslist).
func TestTaalInBaseEnv(t *testing.T) {
	type ctxFunc func(*testing.T, map[string]any) (*Template, Context)
	cf := func(t *testing.T, in map[string]any) (*Template, Context) { return cfContext(t, in, 1) }
	for _, c := range []struct {
		name string
		ctx  ctxFunc
		file string
		line string
	}{
		{"vaultx", vxContext, vxBase, "VAULTX_DEFAULT_LOCALE=nl\n"},
		{"cssthema", ctContext, "/etc/cf-cssthema/base.env", "DEFAULT_LANGUAGE=nl\n"},
		{"homepage", hpContext, "/etc/cf-homepage/base.env", "HOMEPAGE_TAAL=nl\n"},
		{"media-platform", mpContext, "/etc/clusterforge/platform.env", "DEFAULT_LOCALE=nl\n"},
		{"clusterforge", cf, "/etc/cf-clusterforge/base.env", "CF_DEFAULT_LANGUAGE=nl\n"},
	} {
		tpl, ctx := c.ctx(t, map[string]any{"taal": "nl"})
		files, _ := npmFiles(t, tpl, ctx)
		if !strings.Contains(files[c.file], c.line) {
			t.Errorf("%s: %s mist %q:\n%s", c.name, c.file, c.line, files[c.file])
		}
		tpl, ctx = c.ctx(t, nil)
		files, _ = npmFiles(t, tpl, ctx)
		key := strings.SplitN(c.line, "=", 2)[0]
		if c.name == "media-platform" {
			// platform.env zet de variabele altijd, leeg = die van het platform.
			if !strings.Contains(files[c.file], "\nDEFAULT_LOCALE=\n") {
				t.Errorf("%s zonder taal:\n%s", c.name, files[c.file])
			}
			continue
		}
		if strings.Contains(files[c.file], key+"=") {
			t.Errorf("%s zonder taal zet toch %s:\n%s", c.name, key, files[c.file])
		}
	}
	tpl, ctx := mpContext(t, map[string]any{"taal": "en"})
	files, _ := npmFiles(t, tpl, ctx)
	if !strings.Contains(files["/etc/clusterforge/platform-cluster.yaml"], "PLATFORM_DEFAULT_LOCALE: ${DEFAULT_LOCALE:-}") {
		t.Error("platform-cluster.yaml geeft de taal niet door")
	}
}

// shellFunc haalt één functie (naam() { ... }) uit een gerenderd script.
func shellFunc(t *testing.T, script, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(name) + `\(\) \{\n.*?^\}\n`).FindString(script)
	if m == "" {
		t.Fatalf("geen functie %s", name)
	}
	return m
}

// Na een overname wint een gekozen taal van die van de oude installatie;
// zonder keuze blijft die van de oude installatie.
func TestTaalWintVanOvername(t *testing.T) {
	for _, c := range []struct {
		name, ctl, oud, key string
		ctx                 func(*testing.T, map[string]any) (*Template, Context)
		base                string
		extra               string
	}{
		{"vaultx", vxCtl, "vaultx.env", "VAULTX_DEFAULT_LOCALE", vxContext, vxBase, "dburl() { echo db; }\n"},
		{"cssthema", "/usr/local/lib/clusterforge/cssthema-ctl.sh", "cssthema.env", "DEFAULT_LANGUAGE", ctContext, "/etc/cf-cssthema/base.env", ""},
		{"homepage", "/usr/local/lib/clusterforge/homepage-ctl.sh", "homepage.env", "HOMEPAGE_TAAL", hpContext, "/etc/cf-homepage/base.env", ""},
	} {
		for _, taal := range []string{"nl", ""} {
			in := map[string]any{}
			if taal != "" {
				in["taal"] = taal
			}
			tpl, ctx := c.ctx(t, in)
			files, _ := npmFiles(t, tpl, ctx)
			ctl := files[c.ctl]
			var prelude strings.Builder
			for _, v := range []string{"NOT_TAKEN", "NTFY_KEYS", "AUTH_KEYS", "TAAL_KEY", "REAL_KEY"} {
				if m := regexp.MustCompile(`(?m)^` + v + `=.*$`).FindString(ctl); m != "" {
					prelude.WriteString(m + "\n")
				}
			}
			for _, f := range []string{"envval", "b", "urlenc", "ntfy_out", "taal_out", "real_out"} {
				if strings.Contains(ctl, "\n"+f+"() {") {
					if m := regexp.MustCompile(`(?m)^` + f + `\(\) \{.*\}$`).FindString(ctl); m != "" {
						prelude.WriteString(m + "\n")
					} else {
						prelude.WriteString(shellFunc(t, ctl, f))
					}
				}
			}
			dir := t.TempDir()
			write(t, map[string]string{
				filepath.Join(dir, "etc", "base.env"): files[c.base],
				filepath.Join(dir, "cf", c.oud):       c.key + "=en\nVAULTX_X=1\nX_Y=1\nHOMEPAGE_X=1\n",
			})
			script := "set -u\nETC=" + dir + "/etc\nCF=" + dir + "/cf\nVIP=192.0.2.1\nBACKUPS=/b\n" + c.extra + prelude.String() + shellFunc(t, ctl, "settings") + "settings\n"
			sh := filepath.Join(dir, "t.sh")
			if err := os.WriteFile(sh, []byte(script), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("bash", sh).CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %v\n%s", c.name, err, out)
			}
			want := "en"
			if taal != "" {
				want = taal
			}
			got := regexp.MustCompile(`(?m)^`+c.key+`=(.*)$`).FindAllStringSubmatch(string(out), -1)
			if len(got) != 1 || got[0][1] != want {
				t.Errorf("%s met taal %q: %s %v, wil één keer %s:\n%s", c.name, taal, c.key, got, want, out)
			}
		}
	}
}

// bouwen zet origin op de repo bij jbogaert-labs, en vindt een commit die
// alleen in de oude repo staat (een bestaand cluster of een overname) nog
// daar; de tags van de oude repo overschrijven die van de nieuwe niet.
func TestOudeVersie(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("geen git")
	}
	tpl, ctx := vxContext(t, nil)
	files, _ := npmFiles(t, tpl, ctx)
	fn := shellFunc(t, files[vxCtl], "oude_versie")
	dir := t.TempDir()
	git := func(d string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	mk := func(name, msg string) (string, string) {
		d := filepath.Join(dir, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		git(d, "init", "-q", "-b", "main")
		git(d, "commit", "-q", "--allow-empty", "-m", msg)
		git(d, "tag", "v0.9.0")
		return d, git(d, "rev-parse", "HEAD")
	}
	nieuw, nieuwCommit := mk("nieuw", "nieuw")
	oud, oudCommit := mk("oud", "oud")
	code := filepath.Join(dir, "code")
	git(dir, "clone", "-q", nieuw, code)
	run := func(version string) (string, error) {
		script := "CODE=" + code + "\nOUD_REPO=" + oud + "\nVERSION=" + version + "\n" + fn + "oude_versie\n"
		out, err := exec.Command("sh", "-c", script).Output()
		return strings.TrimSpace(string(out)), err
	}
	if got, err := run(oudCommit[:7]); err != nil || got != oudCommit {
		t.Fatalf("oude commit: %q %v", got, err)
	}
	if got, err := run("bestaatniet"); err == nil {
		t.Fatalf("onbekende versie gevonden: %q", got)
	}
	if got := git(code, "rev-parse", "v0.9.0^{commit}"); got != nieuwCommit {
		t.Errorf("tag v0.9.0 is nu %s, niet die van de nieuwe repo (%s)", got, nieuwCommit)
	}
}
