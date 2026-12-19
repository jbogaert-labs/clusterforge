package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 19/12, homepage-update in productie: de homepage gaf al twee dagen 503
// (worker hing), de update migreerde de gedeelde database, de nieuwe build
// "was ongezond" en de vorige code ging terug, die de migratie niet kende:
// crashloop. Nu: vooraf kijken, 503 als 503 aanvaarden als het vooraf al
// zo was, en na een migratie de vorige code niet terugzetten.
func TestHomepageUpdateGezondheid(t *testing.T) {
	tpl, ctx := hpContext(t, nil)
	files, _ := npmFiles(t, tpl, ctx)
	script := files[hpCtl]
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// curl antwoordt met de code uit $CODE_FILE; -f faalt bij >= 400.
	curl := `#!/bin/sh
code=$(cat "$CODE_FILE")
case " $* " in *" -w "*) printf %s "$code"; exit 0 ;; esac
[ "$code" -lt 400 ]
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o755); err != nil {
		t.Fatal(err)
	}
	etc, cf, state := filepath.Join(dir, "etc"), filepath.Join(dir, "cf"), filepath.Join(dir, "state")
	for _, d := range []string{etc, cf, state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(cf, "secret.key"), []byte("k"), 0o600)
	_ = os.WriteFile(filepath.Join(state, "gebouwd"), []byte("main abc123\n"), 0o644)
	_ = os.WriteFile(filepath.Join(etc, "versie"), []byte("commit=abc123\n"), 0o644)
	codeFile := filepath.Join(dir, "code")

	prelude := "API=cf-homepage-api\nETC=" + etc + "\nCF=" + cf + "\nSTATE=" + state + "\nCF_HP_WACHT=2\nCF_HP_SLAAP=0\n" +
		"sysctl_() { return 0; }\n" +
		shellFunc(t, script, "api_up") + shellFunc(t, script, "gezondheid") + shellFunc(t, script, "draait_versie") +
		"healthy() { curl -fsS -m 4 -o /dev/null http://127.0.0.1/api/healthz; }\n"
	run := func(code, cmd string) (string, error) {
		if err := os.WriteFile(codeFile, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		c := exec.Command("sh", "-c", prelude+cmd)
		c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CODE_FILE="+codeFile)
		out, err := c.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	for code, want := range map[string]string{"200": "gezond", "503": "antwoordt", "502": "", "000": ""} {
		if got, _ := run(code, "gezondheid"); got != want {
			t.Errorf("gezondheid bij %s = %q, verwacht %q", code, got, want)
		}
	}
	if _, err := run("200", "draait_versie gezond"); err != nil {
		t.Error("200 en gezond vereist: zou moeten lukken")
	}
	if _, err := run("503", "draait_versie gezond"); err == nil {
		t.Error("503 terwijl de homepage vooraf gezond was: zou moeten falen")
	}
	if out, err := run("503", "draait_versie antwoordt"); err != nil || !strings.Contains(out, "zoals vóór de update") {
		t.Errorf("503 terwijl het vooraf al 503 was: %v %s", err, out)
	}
	if _, err := run("502", "draait_versie antwoordt"); err == nil {
		t.Error("502 (api draait niet): zou moeten falen")
	}

	// bouwen: eerst de gezondheid, dan pas de back-up en de checkout; na
	// een mislukte start eerst kijken of de database gemigreerd is.
	bouwen := shellFunc(t, script, "bouwen")
	order := []string{`eis=$(gezondheid)`, `de homepage antwoordt hier niet vóór de update`, `mig_voor=$(migratie)`, "    voor_update\n",
		`git -C "$CODE" checkout -q -f --detach "$commit"`, `draait_versie "$eis"`, `mig_na=$(migratie)`, `de nieuwe code blijft staan`,
		`vorige build ($prev) terugzetten`}
	at := 0
	for _, w := range order {
		i := strings.Index(bouwen[at:], w)
		if i < 0 {
			t.Fatalf("bouwen: %q ontbreekt of staat niet na het vorige", w)
		}
		at += i + len(w)
	}
}
