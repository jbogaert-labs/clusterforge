package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ModLab (Jonas 13/12): één host, geen VIP, kopie vóór een versiewissel.

func modlabContext(t *testing.T, input map[string]any) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest("modlab")
	if !ok {
		t.Fatal("geen template modlab")
	}
	params, err := tpl.Validate(input)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "ModLab", Slug: "modlab", Environment: "prod"},
		Nodes: []NodeInfo{{Hostname: "modlab", Role: "modlab", Index: 1, Address: "192.0.2.130", Prefix: 24, Interface: "eth0"}}}
	c.Node = &c.Nodes[0]
	return tpl, c
}

func stepFile(t *testing.T, steps []Step, path string) string {
	t.Helper()
	for _, s := range steps {
		if s.File != nil && s.File.Path == path {
			return s.File.Content
		}
	}
	t.Fatalf("geen bestand %s", path)
	return ""
}

func TestRenderModLab(t *testing.T) {
	tpl, c := modlabContext(t, map[string]any{"ollama_url": "http://192.168.10.151:11434", "modlab_ref": "a7e0fc6", "data_dir": "/srv/modlab/data", "overnemen_van": "/srv/modlab",
		"game_pc": "192.0.2.10", "ai_worker_url": ""})
	if tpl.Roles[0].Count != "1" || len(tpl.Roles) != 1 {
		t.Fatalf("één host: %+v", tpl.Roles)
	}
	for _, p := range tpl.Params {
		if p.Type == "ipv4" && p.Name == "vip" {
			t.Fatal("standalone: geen VIP")
		}
	}
	steps, err := tpl.Steps("modlab", c)
	if err != nil {
		t.Fatal(err)
	}
	got := titles(steps)
	for _, want := range []string{"bestaande ModLab overnemen", "image van ModLab a7e0fc6", "ModLab (her)starten na een wijziging"} {
		if !strings.Contains(got, want) {
			t.Errorf("stap %q ontbreekt: %s", want, got)
		}
	}
	if strings.Index(got, "overnemen") > strings.Index(got, "image van ModLab") {
		t.Error("eerst overnemen (kopie), dan pas het image")
	}
	env := stepFile(t, steps, "/etc/cf-modlab/modlab.env")
	for _, want := range []string{"MODLAB_DATA=/data\n", "MODLAB_TELEMETRY_PORT=5685\n", "MODLAB_ANALYSIS_MB=2000\n", "MODLAB_OLLAMA_URL=http://192.168.10.151:11434\n", "TZ=Europe/Brussels"} {
		if !strings.Contains(env, want) {
			t.Errorf("modlab.env mist %q:\n%s", want, env)
		}
	}
	// Een lege optionele URL staat er niet: dan geldt de .env van vroeger of
	// de standaard van ModLab.
	if strings.Contains(env, "MODLAB_AI_WORKER_URL") || strings.Contains(env, "MODLAB_UPSCALE_URL") || strings.Contains(env, "SECRET") {
		t.Errorf("modlab.env:\n%s", env)
	}
	compose := stepFile(t, steps, "/opt/cf-modlab/compose.yaml")
	for _, want := range []string{`"8000:8000"`, `"5685:5685/udp"`, "${MODLAB_IMAGE:?", "${MODLAB_DATA_DIR:?", "/etc/cf-modlab/secrets.env", "container_name: cf-modlab"} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose mist %q:\n%s", want, compose)
		}
	}
	// Volgorde van de omgeving: overgenomen < parameters < geheimen.
	if strings.Index(compose, "overgenomen.env") >= strings.Index(compose, "modlab.env") || strings.Index(compose, "modlab.env") >= strings.Index(compose, "secrets.env") {
		t.Errorf("env_file-volgorde:\n%s", compose)
	}
	ctl := stepFile(t, steps, "/usr/local/lib/clusterforge/modlab-ctl.sh")
	for _, want := range []string{"OLD='/srv/modlab'", "'/srv/modlab/data'", "REF='a7e0fc6'", "'ghcr.io/jbogaert-labs/modlab':\"$REF\""} {
		if !strings.Contains(ctl, want) {
			t.Errorf("modlab-ctl.sh mist %q", want)
		}
	}
	// Telemetrie uit: geen UDP-poort.
	_, c2 := modlabContext(t, map[string]any{"telemetry_port": 0, "bouwen": true})
	steps2, err := tpl.Steps("modlab", c2)
	if err != nil {
		t.Fatal(err)
	}
	if c := stepFile(t, steps2, "/opt/cf-modlab/compose.yaml"); strings.Contains(c, "/udp") {
		t.Errorf("telemetrie uit:\n%s", c)
	}
	if ctl := stepFile(t, steps2, "/usr/local/lib/clusterforge/modlab-ctl.sh"); !strings.Contains(ctl, "BUILD='ja'") || !strings.Contains(ctl, "DATA=${CF_ML_DATA:-'/opt/cf-modlab/data'}") {
		t.Error("zelf bouwen / standaard datamap")
	}

	n, err := tpl.NetworkOf("modlab").Render(c.Params)
	if err != nil {
		t.Fatal(err)
	}
	var smb, udp bool
	for _, r := range n.EgressPorts {
		smb = smb || (string(r.Port) == "445" && r.To == "192.0.2.10")
	}
	for _, r := range n.IngressLAN {
		udp = udp || (r.Proto == "udp" && string(r.Port) == "5685")
	}
	if !smb || !udp {
		t.Errorf("netwerk: %+v", n)
	}
	checks, err := tpl.RenderChecks(c)
	if err != nil || len(checks) != 1 || checks[0].HTTP == nil || checks[0].HTTP.URL != "http://192.0.2.130:8000/api/health" {
		t.Fatalf("controle: %+v %v", checks, err)
	}

	p := filepath.Join(t.TempDir(), "modlab-ctl.sh")
	if err := os.WriteFile(p, []byte(ctl), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", "-n", p).CombinedOutput(); err != nil {
		t.Fatalf("sh -n:\n%s", out)
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
}

// mlNode speelt een host na: docker, systemctl en curl zijn nep, sqlite3
// en tar zijn echt.
type mlNode struct {
	t                                 *testing.T
	dir, bin, script, data, old, conf string
	state, copies                     string
}

func newMLNode(t *testing.T, input map[string]any) (*mlNode, *Template) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 ontbreekt")
	}
	dir := t.TempDir()
	n := &mlNode{t: t, dir: dir, bin: dir + "/bin", data: dir + "/srv/modlab/data", old: dir + "/srv/modlab",
		conf: dir + "/conf", state: dir + "/state", copies: dir + "/kopie"}
	in := map[string]any{"data_dir": n.data, "overnemen_van": n.old, "copies_keep": 2}
	for k, v := range input {
		in[k] = v
	}
	tpl, c := modlabContext(t, in)
	n.render(tpl, c)
	stubs := map[string]string{
		// gezond zolang het image in image.env niet "kapot" heet en de container draait.
		"curl":      `[ -f "$CF_TEST_DIR/up" ] && ! grep -q kapot "$CF_TEST_DIR/state/image.env"`,
		"logger":    `exit 0`,
		"chown":     `exit 0`,
		"sleep":     `exit 0`,
		"systemctl": `echo "systemctl $*" >> "$CF_TEST_DIR/log"; [ "$1" = restart ] && "$CF_TEST_DIR/opt/ctl" up >> "$CF_TEST_DIR/log" 2>&1; exit 0`,
		"docker": `echo "docker $*" >> "$CF_TEST_DIR/log"
case "$1" in
ps) case "$*" in
  *working_dir*) cat "$CF_TEST_DIR/oud" 2>/dev/null;;
  *publish*) ;;
  *cf-modlab*) [ -f "$CF_TEST_DIR/up" ] && echo abc123;;
  esac;;
image) [ "$2" = inspect ] && grep -qxF "$3" "$CF_TEST_DIR/images" 2>/dev/null; exit $?;;
pull) echo "$2" >> "$CF_TEST_DIR/images";;
stop|rm) rm -f "$CF_TEST_DIR/oud";;
compose) case "$*" in *" up "*) touch "$CF_TEST_DIR/up"
  # een kapotte versie migreert de database en start dan niet gezond.
  grep -q kapot "$CF_TEST_DIR/state/image.env" && sqlite3 "$CF_TEST_DIR/srv/modlab/data/modlab.db" "UPDATE t SET v = 'gemigreerd'";; *" down"*) rm -f "$CF_TEST_DIR/up";; esac;;
esac
exit 0`,
	}
	for cmd, body := range stubs {
		write(t, map[string]string{filepath.Join(n.bin, cmd): "#!/bin/sh\n" + body + "\n"})
		_ = os.Chmod(filepath.Join(n.bin, cmd), 0o755)
	}
	return n, tpl
}

func (n *mlNode) render(tpl *Template, c Context) {
	steps, err := tpl.Steps("modlab", c)
	if err != nil {
		n.t.Fatal(err)
	}
	write(n.t, map[string]string{
		n.dir + "/opt/compose.yaml": stepFile(n.t, steps, "/opt/cf-modlab/compose.yaml"),
		n.conf + "/modlab.env":      stepFile(n.t, steps, "/etc/cf-modlab/modlab.env"),
	})
	n.script = n.dir + "/opt/ctl"
	write(n.t, map[string]string{n.script: stepFile(n.t, steps, "/usr/local/lib/clusterforge/modlab-ctl.sh")})
	_ = os.Chmod(n.script, 0o755)
}

func (n *mlNode) run(args ...string) (string, error) {
	n.t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{n.script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+n.bin+":"+os.Getenv("PATH"), "CF_TEST_DIR="+n.dir,
		"CF_ML_APP="+n.dir+"/opt", "CF_ML_CONF="+n.conf, "CF_ML_STATE="+n.state, "CF_ML_COPIES="+n.copies)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (n *mlNode) must(args ...string) string {
	n.t.Helper()
	out, err := n.run(args...)
	if err != nil {
		b, _ := os.ReadFile(n.dir + "/log")
		n.t.Fatalf("%v: %v\n%s\nlog:\n%s", args, err, out, b)
	}
	return out
}

// TestModLabTakeoverUpdateRollback speelt de overname van CT 130 na, een
// gelukte update, een mislukte update (vanzelf terug met de kopie) en
// Terugzetten met de hand.
func TestModLabTakeoverUpdateRollback(t *testing.T) {
	n, tpl := newMLNode(t, map[string]any{"modlab_ref": "aaa1111"})
	// De bestaande installatie: compose, .env met een geheim, data met
	// modlab.db, het owncopy-register en een groot bestand.
	write(t, map[string]string{
		n.old + "/docker-compose.yaml":    "services: {}\n",
		n.old + "/.env":                   "FREESOUND_API_KEY=oud-geheim-1234\n",
		n.data + "/owncopy/registry.json": `{"v":1}`,
		n.data + "/source.json":           `{"server":"192.0.2.10","password":"smb"}`,
		n.dir + "/oud":                    "oud999\n",
	})
	sqlite(t, n.data+"/modlab.db", "CREATE TABLE t(v); INSERT INTO t VALUES ('voor');")
	big := make([]byte, 3<<20)
	write(t, map[string]string{n.data + "/banks/groot.bank": string(big)})

	if _, err := n.run("overgenomen"); err == nil {
		t.Fatal("nog niet overgenomen")
	}
	n.must("overnemen")
	if _, err := n.run("overgenomen"); err != nil {
		t.Fatal("na overnemen: overgenomen")
	}
	if b, _ := os.ReadFile(n.conf + "/overgenomen.env"); !strings.Contains(string(b), "oud-geheim-1234") {
		t.Fatalf("de oude .env geldt als terugval: %q", b)
	}
	if fi, _ := os.Stat(n.conf + "/overgenomen.env"); fi.Mode().Perm() != 0o600 {
		t.Fatalf("overgenomen.env: %v", fi.Mode())
	}
	kop, _ := filepath.Glob(n.copies + "/*-overname")
	if len(kop) != 1 {
		t.Fatalf("kopie bij overname: %v", kop)
	}
	list, _ := exec.Command("tar", "-tzf", kop[0]+"/klein.tar.gz").CombinedOutput()
	if !strings.Contains(string(list), "owncopy/registry.json") || strings.Contains(string(list), "groot.bank") || strings.Contains(string(list), "modlab.db") {
		t.Fatalf("klein.tar.gz: %s", list)
	}
	if got := sqlite(t, kop[0]+"/modlab.db", "SELECT v FROM t"); got != "voor" {
		t.Fatalf("modlab.db in de kopie: %q", got)
	}

	// Eerste start.
	n.must("pull")
	if _, err := n.run("unchanged"); err == nil {
		t.Fatal("nog niet gestart")
	}
	n.must("restart-if-changed")
	n.must("unchanged")
	// Een nieuwe kopie bij de eerste start is niet nodig (overname deed er al een).
	if k, _ := filepath.Glob(n.copies + "/*"); len(k) != 1 {
		t.Fatalf("kopieën: %v", k)
	}

	// Update naar bbb2222: kopie vooraf, gezond.
	sqlite(t, n.data+"/modlab.db", "UPDATE t SET v = 'na-1'")
	_, c := modlabContext(t, map[string]any{"data_dir": n.data, "overnemen_van": n.old, "copies_keep": 2, "modlab_ref": "bbb2222"})
	n.render(tpl, c)
	if _, err := n.run("unchanged"); err == nil {
		t.Fatal("andere versie is een wijziging")
	}
	n.must("pull")
	n.must("restart-if-changed")
	if k, _ := filepath.Glob(n.copies + "/*-voor-bbb2222"); len(k) != 1 {
		t.Fatalf("kopie voor de update: %v", k)
	}

	// Update naar kapot333: start niet gezond → kopie en bbb2222 terug.
	_, c = modlabContext(t, map[string]any{"data_dir": n.data, "overnemen_van": n.old, "copies_keep": 2, "modlab_ref": "kapot333"})
	n.render(tpl, c)
	n.must("pull")
	out, err := n.run("restart-if-changed")
	if err == nil || !strings.Contains(out, "teruggedraaid") {
		t.Fatalf("mislukte update moet falen en terugdraaien: %v\n%s", err, out)
	}
	if got := sqlite(t, n.data+"/modlab.db", "SELECT v FROM t"); got != "na-1" {
		t.Fatalf("modlab.db niet teruggezet: %q", got)
	}
	if b, _ := os.ReadFile(n.state + "/vastgezet"); strings.TrimSpace(string(b)) != "kapot333 ghcr.io/jbogaert-labs/modlab:bbb2222" {
		t.Fatalf("vastgezet: %q", b)
	}
	// De mislukte update geldt daarna als stabiel (vastgezet op bbb2222).
	n.must("unchanged")
	if k, _ := filepath.Glob(n.copies + "/*"); len(k) != 2 {
		t.Fatalf("hoogstens 2 kopieën (copies_keep): %v", k)
	}
	if st := n.must("status"); !strings.Contains(st, "vastgezet") || !strings.Contains(st, "FREESOUND_API_KEY") || strings.Contains(st, "oud-geheim") {
		t.Fatalf("status (namen, nooit waarden):\n%s", st)
	}

	// Een andere Versie in ClusterForge heft de vastzetting op.
	_, c = modlabContext(t, map[string]any{"data_dir": n.data, "overnemen_van": n.old, "copies_keep": 2, "modlab_ref": "ccc3333"})
	n.render(tpl, c)
	n.must("pull")
	n.must("restart-if-changed")
	if _, err := os.Stat(n.state + "/vastgezet"); err == nil {
		t.Fatal("vastgezet moet weg na een andere Versie")
	}

	// Terugzetten met de hand: de nieuwste kopie (van vóór ccc3333) en haar versie.
	sqlite(t, n.data+"/modlab.db", "UPDATE t SET v = 'stuk'")
	if out := n.must("terugzetten"); !strings.Contains(out, "teruggezet") {
		t.Fatal(out)
	}
	if got := sqlite(t, n.data+"/modlab.db", "SELECT v FROM t"); got != "na-1" {
		t.Fatalf("na terugzetten: %q", got)
	}
	if b, _ := os.ReadFile(n.state + "/image.env"); !strings.Contains(string(b), "modlab:bbb2222") {
		t.Fatalf("image na terugzetten: %s", b)
	}
	if m, _ := filepath.Glob(n.data + "/modlab.db.voor-terugzetten-*"); len(m) == 0 {
		t.Fatal("de db van vóór het terugzetten blijft staan")
	}
	if _, err := os.Stat(n.data + "/banks/groot.bank"); err != nil {
		t.Fatal("grote bestanden blijven altijd staan")
	}
}

// TestModLabTakeoverNeedsDataDir: bij een overname nooit met een lege
// datamap starten.
func TestModLabTakeoverNeedsDataDir(t *testing.T) {
	n, tpl := newMLNode(t, nil)
	_, c := modlabContext(t, map[string]any{"overnemen_van": n.old})
	n.render(tpl, c)
	write(t, map[string]string{n.old + "/docker-compose.yaml": "services: {}\n", n.data + "/modlab.db": ""})
	out, err := n.run("overnemen")
	if err == nil || !strings.Contains(out, "zet de parameter Datamap op "+n.old+"/data") {
		t.Fatalf("lege datamap bij overname: %v\n%s", err, out)
	}
	if _, err := os.Stat(n.dir + "/opt/data"); err == nil {
		t.Fatal("geen lege datamap aanmaken")
	}
}
