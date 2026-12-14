package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMediaPlatformTurn (7/12): de TURN-server van Gesprekken op elke node
// klaar, alleen actief op de node met het VIP; het geheim afgeleid van de
// sleutel van media; een handmatige /opt/cf-turn wordt overgenomen.
func TestMediaPlatformTurn(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, services := npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/turn.env"]; !strings.Contains(env, "\nTURN=uit\n") {
		t.Fatalf("standaard uit:\n%s", env)
	}
	for _, s := range services {
		if s == "cf-turn" {
			t.Fatal("cf-turn als service-stap: alleen turn-ctl.sh volg start hem")
		}
	}

	tpl, c = mpContext(t, map[string]any{"turn": true, "turn_extern_ip": "81.82.83.84", "turn_adres": "media.voorbeeld.be"})
	files, _ = npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/turn.env"]
	for _, w := range []string{"\nTURN=aan\n", "\nTURN_SECRET=" + sha256hex("turn mediasleutel1") + "\n", "\nTURN_RELAY_IP=192.168.10.150\n",
		"\nTURN_EXTERNAL_IP=81.82.83.84\n", "\nTURN_ADRES=media.voorbeeld.be\n", "\nTURN_MIN_PORT=49160\n", "\nTURN_MAX_PORT=49200\n"} {
		if !strings.Contains(env, w) {
			t.Errorf("turn.env mist %q:\n%s", w, env)
		}
	}
	unit := files["/etc/systemd/system/cf-turn.service"]
	for _, w := range []string{"\nExecCondition=/usr/local/lib/clusterforge/turn-ctl.sh mag\n", "\nBindsTo=keepalived.service\n", "\nExecStop=/usr/local/lib/clusterforge/turn-ctl.sh down\n"} {
		if !strings.Contains(unit, w) {
			t.Errorf("cf-turn.service mist %q:\n%s", w, unit)
		}
	}
	if strings.Contains(unit, "[Install]") {
		t.Fatal("cf-turn.service mag niet enabled worden")
	}
	pc := files["/usr/local/lib/clusterforge/platform-ctl.sh"]
	for _, w := range []string{"turn-koppel) shift; turn_koppel \"$@\" ;;", "'turn_secret', :'sec'::text", "\"$TURN_CTL\" volg"} {
		if !strings.Contains(pc, w) {
			t.Errorf("platform-ctl.sh mist %q", w)
		}
	}
	// Lege publieke velden mogen, een ongeldig IP niet.
	if _, err := tpl.Validate(map[string]any{"vip": "192.168.10.150", "db_vip": "192.168.10.144", "turn": true, "turn_extern_ip": "", "turn_adres": ""}); err != nil &&
		strings.Contains(err.Error(), "turn") {
		t.Fatalf("lege TURN-velden: %v", err)
	}
	if _, err := tpl.Normalize("turn_extern_ip", "81.82.83"); err == nil {
		t.Fatal("ongeldig publiek IP aanvaard")
	}

	script := files["/usr/local/lib/clusterforge/turn-ctl.sh"]
	for _, sh := range []string{"sh", "dash"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		for name, src := range map[string]string{"turn-ctl.sh": script, "platform-ctl.sh": pc} {
			cmd := exec.Command(sh, "-n")
			cmd.Stdin = strings.NewReader(src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s -n %s: %v %s", sh, name, err, out)
			}
		}
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "turn-ctl.sh")
		must(t, os.WriteFile(p, []byte(script), 0o755))
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck turn-ctl.sh:\n%s", out)
		}
	}

	// Uitvoeren met nep-docker, -systemctl en -ip.
	dir := t.TempDir()
	r := strings.NewReplacer("/opt/cf-platform/src", dir+"/src", "/etc/clusterforge/turn.env", dir+"/turn.env",
		"/opt/cf-turn", dir+"/oud", "/var/lib/cf-platform/turn", dir+"/stand")
	ctl := filepath.Join(dir, "turn-ctl.sh")
	must(t, os.WriteFile(ctl, []byte(r.Replace(script)), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "turn.env"), []byte(env), 0o600))
	must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "oud"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "oud/compose.yaml"), []byte("services: {}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "oud/.env"), []byte("TURN_SECRET=oud\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "bin/docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \"$D/log\"\nexit 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/ip"), []byte("#!/bin/sh\n[ -f \"$D/vip\" ] && echo '2: eth0    inet 192.168.10.150/24 scope global eth0'\necho '2: eth0    inet 192.168.10.147/24 scope global eth0'\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "bin/systemctl"), []byte(`#!/bin/sh
echo "systemctl $*" >> "$D/log"
[ "$1" = --quiet ] && shift
case "$1" in
is-active|is-enabled)
  for a; do :; done
  case "$a" in cf-turn-volg.timer) [ -f "$D/timer" ] ;; *) [ -f "$D/active" ] ;; esac ;;
is-failed) exit 1 ;;
enable) : > "$D/timer" ;;
disable) rm -f "$D/timer" ;;
start|restart) if "$D/turn-ctl.sh" mag; then "$D/turn-ctl.sh" up >/dev/null 2>&1; : > "$D/active"; fi ;;
stop) rm -f "$D/active" ;;
*) exit 0 ;;
esac
`), 0o755))
	run := func(args ...string) (string, error) {
		cmd := exec.Command(ctl, args...)
		cmd.Env = append(os.Environ(), "D="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(dir, p)); return err == nil }

	// Een versie zonder infra/turn: niets te doen, de handmatige blijft.
	if out, err := run("klaar"); err != nil || !strings.Contains(out, "geen infra/turn") || !exists("oud") {
		t.Fatalf("klaar zonder code: %v %s", err, out)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check zonder code")
	}
	must(t, os.MkdirAll(filepath.Join(dir, "src/infra/turn"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/turn/compose.yaml"), []byte("services: {}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "src/infra/turn/turn.py"), []byte("# turn\n"), 0o644))

	// Standby (geen VIP): handmatige overgenomen, timer aan, niet gestart.
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check met een handmatige /opt/cf-turn")
	}
	out, err := run("klaar")
	if err != nil || !strings.Contains(out, "overgenomen") || !strings.Contains(out, "pas als deze node het VIP") || exists("oud") || exists("active") || !exists("timer") {
		t.Fatalf("klaar zonder VIP: %v %s", err, out)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "oud.overgenomen-*/.env")); len(m) != 1 {
		t.Fatal("de oude .env is niet bewaard")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "log")); !strings.Contains(string(b), "docker compose -f "+dir+"/oud/compose.yaml down") {
		t.Fatalf("handmatige niet gestopt: %s", b)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check op een standby")
	}
	if _, err := run("mag"); err == nil {
		t.Fatal("mag zonder VIP")
	}

	// Het VIP komt hierheen: volg start hem.
	must(t, os.WriteFile(filepath.Join(dir, "vip"), nil, 0o644))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check met VIP maar niet actief")
	}
	if _, err := run("volg"); err != nil || !exists("active") {
		t.Fatalf("volg met VIP: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "log")); !strings.Contains(string(b), "docker compose -p cf-turn --project-directory "+dir+"/src/infra/turn --env-file "+dir+"/turn.env") {
		t.Fatalf("docker: %s", b)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check na de start")
	}
	// Andere instellingen: klaar --check ziet het, volg herstart.
	must(t, os.WriteFile(filepath.Join(dir, "turn.env"), []byte(strings.Replace(env, "81.82.83.84", "81.82.83.85", 1)), 0o600))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check na een andere instelling")
	}
	if out, err := run("volg"); err != nil || !strings.Contains(out, "opnieuw starten") {
		t.Fatalf("volg na een andere instelling: %v %s", err, out)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check na de herstart")
	}
	// Het VIP gaat weg: volg stopt hem.
	must(t, os.Remove(filepath.Join(dir, "vip")))
	if _, err := run("volg"); err != nil || exists("active") {
		t.Fatalf("volg zonder VIP: %v", err)
	}
	// TURN uit: timer uit, niets actief.
	must(t, os.WriteFile(filepath.Join(dir, "turn.env"), []byte(strings.Replace(env, "TURN=aan", "TURN=uit", 1)), 0o600))
	if _, err := run("klaar", "--check"); err == nil {
		t.Fatal("klaar --check met uit maar timer aan")
	}
	if out, err := run("klaar"); err != nil || !strings.Contains(out, "staat uit") || exists("timer") {
		t.Fatalf("klaar uit: %v %s", err, out)
	}
	if _, err := run("klaar", "--check"); err != nil {
		t.Fatal("klaar --check uit")
	}
}
