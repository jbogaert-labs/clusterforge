package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMediaPlatformGaming: Moonlight Web voor Gaming staat zoals TURN op
// elke node klaar, draait alleen op de VIP-node, neemt een handmatige
// /opt/cf-moonlight over (ook op een node zonder VIP) en de gebruikers en
// koppelingen gaan via SeaweedFS mee naar de VIP-node.
func TestMediaPlatformGaming(t *testing.T) {
	for _, tool := range []string{"jq", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " staat niet op deze machine")
		}
	}
	tpl, c := mpContext(t, nil)
	files, services := npmFiles(t, tpl, c)
	if env := files["/etc/clusterforge/gaming.env"]; !strings.Contains(env, "\nGAMING=uit\n") {
		t.Fatalf("standaard uit:\n%s", env)
	}
	for _, s := range services {
		if s == "cf-moonlight" {
			t.Fatal("cf-moonlight als service-stap: alleen gaming-ctl.sh volg start het")
		}
	}
	tpl, c = mpContext(t, map[string]any{"gaming": true})
	files, _ = npmFiles(t, tpl, c)
	env := files["/etc/clusterforge/gaming.env"]
	for _, w := range []string{"\nGAMING=aan\n", "\nLAN_ADDRESS=" + c.Node.Address + "\n", "\nMOONLIGHT_WEB_VERSION=v3.0.2\n",
		"\nMOONLIGHT_WEB_PORT=8080\n", "\nMOONLIGHT_WEB_DATA=/var/lib/cf-platform/gaming\n"} {
		if !strings.Contains(env, w) {
			t.Errorf("gaming.env mist %q:\n%s", w, env)
		}
	}
	unit := files["/etc/systemd/system/cf-moonlight.service"]
	if !strings.Contains(unit, "ExecCondition=/usr/local/lib/clusterforge/gaming-ctl.sh mag") || strings.Contains(unit, "[Install]") {
		t.Fatalf("cf-moonlight.service:\n%s", unit)
	}
	if pc := files["/usr/local/lib/clusterforge/platform-ctl.sh"]; strings.Count(pc, "\"$GAMING_CTL\" volg") != 2 {
		t.Fatal("platform-ctl.sh master/backup volgen Gaming niet")
	}
	script := files["/usr/local/lib/clusterforge/gaming-ctl.sh"]
	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "gaming-ctl.sh")
		must(t, os.WriteFile(p, []byte(script), 0o755))
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck gaming-ctl.sh:\n%s", out)
		}
	}

	// Twee nodes met een gedeelde map (SeaweedFS), nep-docker, -systemctl en -ip.
	shared := filepath.Join(t.TempDir(), "gedeeld")
	node := func(name string) (string, func(...string) (string, error)) {
		dir := t.TempDir()
		must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
		must(t, os.MkdirAll(filepath.Join(dir, "src/infra/gaming"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "src/infra/gaming/compose.yaml"), []byte("services: {}\n"), 0o644))
		must(t, os.WriteFile(filepath.Join(dir, "gaming.env"), []byte(env), 0o600))
		ctl := filepath.Join(dir, "gaming-ctl.sh")
		must(t, os.WriteFile(ctl, []byte(script), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin/docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \"$D/log\"\nexit 0\n"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin/hostname"), []byte("#!/bin/sh\necho "+name+"\n"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin/ip"), []byte("#!/bin/sh\n[ -f \"$D/vip\" ] && echo '2: eth0    inet "+c.Params["vip"].(string)+"/24 scope global eth0'\nexit 0\n"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin/sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "bin/systemctl"), []byte(`#!/bin/sh
echo "systemctl $*" >> "$D/log"
[ "$1" = --quiet ] && shift
case "$1" in
is-active|is-enabled)
  for a; do :; done
  case "$a" in cf-moonlight-volg.timer) [ -f "$D/timer" ] ;; *) [ -f "$D/active" ] ;; esac ;;
is-failed) exit 1 ;;
enable) : > "$D/timer" ;;
disable) rm -f "$D/timer" ;;
start|restart) if "$D/gaming-ctl.sh" mag; then "$D/gaming-ctl.sh" up >> "$D/up.log" 2>&1; : > "$D/active"; fi ;;
stop) rm -f "$D/active" ;;
*) exit 0 ;;
esac
`), 0o755))
		return dir, func(args ...string) (string, error) {
			cmd := exec.Command(ctl, args...)
			cmd.Env = append(os.Environ(), "D="+dir, "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
				"CF_GM_SRC="+dir+"/src", "CF_GM_ENV="+dir+"/gaming.env", "CF_GM_OUD="+dir+"/oud",
				"CF_GM_LOKAAL="+dir+"/lokaal", "CF_GM_STAND="+dir+"/stand", "CF_GM_GEDEELD="+shared, "CF_GM_GEEN_SETPRIV=1")
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
	}
	media2, run2 := node("jbogaertmedia2")
	media1, run1 := node("jbogaertmedia1")
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	// De handmatige installatie op media2 (zonder VIP), met data in ./data.
	write(t, map[string]string{
		media2 + "/oud/compose.yaml":   "services: {}\n",
		media2 + "/oud/.env":           "LAN_ADDRESS=192.168.10.147\n",
		media2 + "/oud/data/data.json": `{"users":[{"name":"morgan"}],"hosts":[{"address":"192.168.10.101"}]}`,
	})
	if _, err := run2("klaar", "--check"); err == nil {
		t.Fatal("klaar --check met een handmatige /opt/cf-moonlight")
	}
	out, err := run2("klaar")
	if err != nil || !strings.Contains(out, "op SeaweedFS gezet") || !strings.Contains(out, "pas als deze node het VIP") || exists(media2+"/oud") || exists(media2+"/active") {
		t.Fatalf("klaar op media2 zonder VIP: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(media2, "log")); !strings.Contains(string(b), "docker compose -f "+media2+"/oud/compose.yaml down") {
		t.Fatalf("handmatige niet gestopt: %s", b)
	}
	if m, _ := filepath.Glob(media2 + "/oud.overgenomen-*/data/data.json"); len(m) != 1 {
		t.Fatal("de oude data is niet bewaard")
	}
	if b, _ := os.ReadFile(shared + "/data.json"); !strings.Contains(string(b), "192.168.10.101") {
		t.Fatalf("data niet op SeaweedFS: %q", b)
	}
	if _, err := run2("klaar", "--check"); err != nil {
		t.Fatal("klaar --check op media2 na de overname")
	}

	// media1 heeft het VIP: haalt de data op en start.
	must(t, os.WriteFile(filepath.Join(media1, "vip"), nil, 0o644))
	if out, err := run1("klaar"); err != nil || !strings.Contains(out, "draait op jbogaertmedia1") {
		t.Fatalf("klaar op media1 met VIP: %v %s", err, out)
	}
	if b, _ := os.ReadFile(media1 + "/lokaal/data.json"); !strings.Contains(string(b), "morgan") {
		t.Fatalf("media1 haalde de data niet op: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(media1, "log")); !strings.Contains(string(b), "docker compose -p cf-moonlight --project-directory "+media1+"/src/infra/gaming --env-file "+media1+"/gaming.env") {
		t.Fatalf("docker: %s", b)
	}
	// Standaardinstellingen van de stream: per rol in data.json bij de start;
	// wat de beheerder al anders zette, blijft.
	write(t, map[string]string{media1 + "/lokaal/data.json": `{"version":"3","users":{},"hosts":{},"roles":{"0":{"name":"Admin","ty":"Admin","default_settings":{},"permissions":{}},"1":{"name":"User","ty":"User","default_settings":{"bitrate":20000},"permissions":{}}}}`})
	if out, err := run1("up"); err != nil || !strings.Contains(out, "standaardinstellingen") {
		t.Fatalf("up met data.json v3: %v %s", err, out)
	}
	jqv := func(q string) string {
		out, err := exec.Command("jq", "-cS", q, media1+"/lokaal/data.json").CombinedOutput()
		if err != nil {
			t.Fatalf("jq %s: %v %s", q, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := jqv(`.roles["0"].default_settings`); got != `{"bitrate":80000,"fps":60,"mouseMode":"relative","videoCodec":"auto","videoSize":"native"}` {
		t.Fatalf("rol Admin: %s", got)
	}
	if got := jqv(`.roles["1"].default_settings.bitrate`); got != "20000" {
		t.Fatalf("bitrate van de beheerder overschreven: %s", got)
	}
	// Een andere waarde in ClusterForge: wat nog van ClusterForge kwam, volgt.
	envFile := filepath.Join(media1, "gaming.env")
	b, _ := os.ReadFile(envFile)
	must(t, os.WriteFile(envFile, []byte(strings.Replace(string(b), "GAMING_BITRATE=80000", "GAMING_BITRATE=100000", 1)), 0o600))
	if _, err := run1("up"); err != nil {
		t.Fatal(err)
	}
	if a, u := jqv(`.roles["0"].default_settings.bitrate`), jqv(`.roles["1"].default_settings.bitrate`); a != "100000" || u != "20000" {
		t.Fatalf("na andere bitrate: admin %s, user %s", a, u)
	}
	if got := jqv(`.roles["1"].default_settings.mouseMode`); got != `"relative"` {
		t.Fatalf("muis rol User: %s", got)
	}

	// Een nieuwe koppeling op media1: volg legt ze op SeaweedFS.
	write(t, map[string]string{media1 + "/lokaal/data.json": `{"users":[{"name":"morgan"}],"hosts":[{"address":"192.168.10.101"},{"address":"192.168.10.120"}]}`})
	if _, err := run1("volg"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(shared + "/data.json"); !strings.Contains(string(b), "192.168.10.120") {
		t.Fatalf("nieuwe koppeling niet op SeaweedFS: %q", b)
	}
	// Een halve data.json gaat er nooit op.
	write(t, map[string]string{media1 + "/lokaal/data.json": `{"users":[`})
	_, _ = run1("volg")
	if b, _ := os.ReadFile(shared + "/data.json"); !strings.Contains(string(b), "192.168.10.120") {
		t.Fatalf("halve data.json op SeaweedFS: %q", b)
	}

	// Failover naar media2: die haalt de nieuwere kopie op.
	must(t, os.Remove(filepath.Join(media1, "vip")))
	if _, err := run1("volg"); err != nil || exists(media1+"/active") {
		t.Fatalf("volg zonder VIP op media1: %v", err)
	}
	must(t, os.WriteFile(filepath.Join(media2, "vip"), nil, 0o644))
	if _, err := run2("volg"); err != nil || !exists(media2+"/active") {
		t.Fatalf("volg met VIP op media2: %v", err)
	}
	if b, _ := os.ReadFile(media2 + "/lokaal/data.json"); !strings.Contains(string(b), "192.168.10.120") {
		t.Fatalf("media2 haalde de nieuwere kopie niet op: %q", b)
	}
}
