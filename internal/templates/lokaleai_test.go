package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Lokale AI (Jonas 13/12): één host, geen VIP, install.sh van een vaste
// release met --managed-by clusterforge, geheimen nooit op een
// opdrachtregel of in een logboek, Ollama en Docker nooit herstarten.

const laiCtl = "/usr/local/lib/clusterforge/lokale-ai-ctl.sh"

func laiContext(t *testing.T, name string, input map[string]any) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest(name)
	if !ok {
		t.Fatalf("geen template %s", name)
	}
	params, err := tpl.Validate(input)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "Lokale AI", Slug: "lokale-ai", Environment: "prod"},
		Nodes: []NodeInfo{{Hostname: "ai", Role: tpl.Roles[0].Name, Index: 1, Address: "192.0.2.151", Prefix: 24, Interface: "eth0"}}}
	c.Node = &c.Nodes[0]
	return tpl, c
}

func TestRenderLokaleAI(t *testing.T) {
	tpl, c := laiContext(t, "lokale-ai", map[string]any{"lai_public_url": "https://lokaleai.example", "lai_oidc_issuer": "https://auth.example/application/o/lokale-ai/",
		"lai_oidc_client_id": "lokale-ai", "lai_secure_cookies": true})
	if len(tpl.Roles) != 1 || tpl.Roles[0].Count != "1" {
		t.Fatalf("één host: %+v", tpl.Roles)
	}
	for _, p := range tpl.Params {
		if p.Name == "vip" || strings.Contains(p.Name, "secret") {
			t.Fatalf("geen VIP en geen geheim als parameter: %s", p.Name)
		}
	}
	steps, err := tpl.Steps("lokale-ai", c)
	if err != nil {
		t.Fatal(err)
	}
	got := titles(steps)
	if !strings.Contains(got, "bestaande Lokale AI overnemen") || !strings.Contains(got, "Lokale AI 0.2.3 installeren of bijwerken") ||
		strings.Index(got, "overnemen") > strings.Index(got, "installeren of bijwerken") {
		t.Fatalf("stappen: %s", got)
	}
	env := stepFile(t, steps, "/etc/cf-lokale-ai/instellingen.env")
	for _, want := range []string{"LAI_PORT=8095\n", "LAI_MANAGED_BY=clusterforge\n", "LAI_SECURE_COOKIES=1\n", "LAI_PROXY_ENABLED=0\n",
		"LAI_PUBLIC_URL=https://lokaleai.example\n", "LAI_OIDC_ISSUER=https://auth.example/application/o/lokale-ai/\n", "LAI_OIDC_CLIENT_ID=lokale-ai\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("instellingen.env mist %q:\n%s", want, env)
		}
	}
	// Lege parameter = niet gezet (de waarde op de host blijft).
	if strings.Contains(env, "LAI_OLLAMA_URL") || strings.Contains(env, "SECRET") || strings.Contains(env, "LAI_OIDC_LABEL") {
		t.Errorf("instellingen.env:\n%s", env)
	}
	ctl := stepFile(t, steps, laiCtl)
	for _, want := range []string{"ON='ja'", "VERSION='0.2.3'", "GIT_REF=''", "REPO='jbogaert-labs/lokale-ai'", "FIREWALL=''", "--managed-by clusterforge", "--no-firewall"} {
		if !strings.Contains(ctl, want) {
			t.Errorf("lokale-ai-ctl.sh mist %q", want)
		}
	}
	// Wat de rol nooit mag.
	for _, bad := range []string{"restart ollama", "restart docker", "stop ollama", "stop docker", "ollama pull", "ollama rm", "ollama stop",
		"/api/pull", "/api/delete", "/api/generate", "keep_alive", "cat /root/lokale-ai-admin.txt", "set -x", "latest"} {
		if strings.Contains(ctl, bad) {
			t.Errorf("lokale-ai-ctl.sh bevat %q", bad)
		}
	}
	checks, err := tpl.RenderChecks(c)
	if err != nil || len(checks) != 1 || checks[0].HTTP == nil || checks[0].HTTP.URL != "http://192.0.2.151:8095/healthz" {
		t.Fatalf("controle: %+v %v", checks, err)
	}
	n, err := tpl.NetworkOf("lokale-ai").Render(c.Params)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.IngressLAN) != 1 || string(n.IngressLAN[0].Port) != "8095" {
		t.Fatalf("netwerk (meetproxy uit): %+v", n.IngressLAN)
	}
	for _, s := range tpl.Services {
		if s.Name == "ollama" || s.Name == "docker" || s.Unit == "ollama" || s.Unit == "docker" {
			t.Fatalf("diensten: Ollama en Docker niet (ClusterForge mag ze niet herstarten): %+v", s)
		}
	}

	p := filepath.Join(t.TempDir(), "lokale-ai-ctl.sh")
	if err := os.WriteFile(p, []byte(ctl), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", p).CombinedOutput(); err != nil {
		t.Fatalf("bash -n:\n%s", out)
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		if out, err := exec.Command("shellcheck", "-s", "bash", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
}

// TestModLabWithLokaleAI: modlab 1.1.0 zet Lokale AI op dezelfde host met
// hetzelfde script en dezelfde paden; standaard uit.
func TestModLabWithLokaleAI(t *testing.T) {
	for _, f := range []string{"lokale-ai-ctl.sh.tmpl", "instellingen.env.tmpl"} {
		x, _ := os.ReadFile("builtin/lokale-ai/1.0.0/files/" + f)
		y, _ := os.ReadFile("builtin/modlab/1.1.0/files/" + f)
		if len(x) == 0 || string(x) != string(y) {
			t.Errorf("%s moet gelijk zijn in lokale-ai en modlab 1.1.0", f)
		}
	}
	tpl, c := laiContext(t, "modlab", map[string]any{"modlab_ref": "a7e0fc6"})
	if tpl.Version != "1.1.0" {
		t.Fatalf("modlab: %s", tpl.Version)
	}
	steps, err := tpl.Steps("modlab", c)
	if err != nil {
		t.Fatal(err)
	}
	if ctl := stepFile(t, steps, laiCtl); !strings.Contains(ctl, "ON=''") {
		t.Fatal("modlab: Lokale AI standaard uit")
	}
	if !strings.Contains(titles(steps), "Lokale AI uit") {
		t.Fatalf("stappen: %s", titles(steps))
	}
	_, c = laiContext(t, "modlab", map[string]any{"modlab_ref": "a7e0fc6", "lokale_ai": true, "lai_proxy": true})
	steps, err = tpl.Steps("modlab", c)
	if err != nil {
		t.Fatal(err)
	}
	if ctl := stepFile(t, steps, laiCtl); !strings.Contains(ctl, "ON='ja'") {
		t.Fatal("modlab met lokale_ai: aan")
	}
	got := titles(steps)
	if !strings.Contains(got, "Lokale AI 0.2.3 installeren of bijwerken") || strings.Index(got, "ModLab (her)starten") > strings.Index(got, "Lokale AI 0.2.3") {
		t.Fatalf("stappen: %s", got)
	}
	n, err := tpl.NetworkOf("modlab").Render(c.Params)
	if err != nil {
		t.Fatal(err)
	}
	var web, proxy bool
	for _, r := range n.IngressLAN {
		web = web || string(r.Port) == "8095"
		proxy = proxy || string(r.Port) == "11435"
	}
	if !web || !proxy {
		t.Fatalf("netwerk: %+v", n.IngressLAN)
	}
}

// laiNode speelt een host na: systemctl, curl naar 127.0.0.1 en install.sh
// zijn nep; python3, tar, sha256sum en curl voor file:// zijn echt.
type laiNode struct {
	t                                   *testing.T
	dir, bin, script, conf, state, data string
	envf, base, prefix                  string
}

func newLAINode(t *testing.T) *laiNode {
	t.Helper()
	for _, b := range []string{"bash", "python3", "curl", "tar", "sha256sum"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skip(b + " ontbreekt")
		}
	}
	realCurl, _ := exec.LookPath("curl")
	dir := t.TempDir()
	n := &laiNode{t: t, dir: dir, bin: dir + "/bin", conf: dir + "/conf", state: dir + "/state", data: dir + "/data",
		envf: dir + "/etc/lokale-ai.env", base: dir + "/gh", prefix: dir + "/opt/lokale-ai"}
	stubs := map[string]string{
		"logger": `exit 0`,
		"sleep":  `exit 0`,
		"chown":  `exit 0`,
		"systemctl": `echo "systemctl $*" >> "$CF_TEST_DIR/log"
case "$1 $2" in
  "is-active --quiet") [ -f "$CF_TEST_DIR/up" ];;
  "is-active "*) [ -f "$CF_TEST_DIR/up" ] && echo active || echo inactive;;
  "restart lokale-ai.service") touch "$CF_TEST_DIR/up";;
  "stop lokale-ai.service") rm -f "$CF_TEST_DIR/up";;
esac
exit 0`,
		"curl": `case "$*" in
  *127.0.0.1*/healthz*) [ -f "$CF_TEST_DIR/up" ] && [ -f "$CF_TEST_DIR/running" ] || exit 7
    printf '{"ok": true, "version": "%s"}' "$(cat "$CF_TEST_DIR/running")";;
  */api/version*) echo '{"version":"0.13.0"}';;
  *) exec ` + realCurl + ` "$@";;
esac`,
	}
	for cmd, body := range stubs {
		write(t, map[string]string{filepath.Join(n.bin, cmd): "#!/bin/sh\n" + body + "\n"})
		_ = os.Chmod(filepath.Join(n.bin, cmd), 0o755)
	}
	return n
}

// release maakt een bundel zoals build-bundle.sh, met een nep-install.sh
// dat doet wat het echte doet voor de rol: lokale-ai.env (eerste keer met
// een beheerderswachtwoord in admin.txt), --set, een kapotte versie migreert
// de database en draait dan terug.
func (n *laiNode) release(version string, broken bool) {
	n.t.Helper()
	root := filepath.Join(n.dir, "build", "lokale-ai-"+version)
	kapot := ""
	if broken {
		kapot = "ja"
	}
	install := `#!/bin/bash
set -eu
echo "install.sh $*" >> "$CF_TEST_DIR/install-args"
ENVF="$CF_LAI_ENVF"; DATA="$CF_LAI_DATA"; PREFIX="$CF_LAI_PREFIX"
PORT=""; MANAGED=""; SETS=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift;; --managed-by) MANAGED="$2"; shift;; --set) SETS+=("$2"); shift;;
    --no-firewall) ;; --terug)
      cp "$CF_TEST_DIR/prev-version" "$CF_TEST_DIR/running"; python3 -c "import sqlite3;c=sqlite3.connect('$DATA/lokaleai.db');c.execute(\"UPDATE t SET v='terug'\");c.commit()"; echo "Rolled back."; exit 0;;
    *) echo "Unknown option: $1" >&2; exit 2;;
  esac; shift
done
FIRST=0
if [[ ! -f $ENVF ]]; then FIRST=1; mkdir -p "$(dirname "$ENVF")"; printf 'LAI_PORT=8095\nLAI_MANAGED_BY=\nLAI_OIDC_CLIENT_SECRET=\n' > "$ENVF"; fi
[[ -n $PORT ]] && sed -i "s|^LAI_PORT=.*|LAI_PORT=$PORT|" "$ENVF"
[[ -n $MANAGED ]] && sed -i "s|^LAI_MANAGED_BY=.*|LAI_MANAGED_BY=$MANAGED|" "$ENVF"
for kv in "${SETS[@]}"; do key="${kv%%=*}"; grep -q "^$key=" "$ENVF" && sed -i "s|^$key=.*|$kv|" "$ENVF" || echo "$kv" >> "$ENVF"; done
mkdir -p "$PREFIX" "$DATA"; [[ -f $CF_TEST_DIR/running ]] && cp "$CF_TEST_DIR/running" "$CF_TEST_DIR/prev-version"
mkdir -p "$PREFIX/deploy"; [[ "$0" -ef "$PREFIX/deploy/install.sh" ]] || cp "$0" "$PREFIX/deploy/install.sh"
ln -sfn "$PREFIX" "$PREFIX/current"; ln -sfn "$PREFIX" "$PREFIX/previous"
echo "LAI_ADMIN_PASSWORD=lekt-niet-123 (test van het masker)"
if [[ "` + kapot + `" == ja ]]; then
  python3 -c "import sqlite3;c=sqlite3.connect('$DATA/lokaleai.db');c.execute(\"UPDATE t SET v='gemigreerd'\");c.commit()"
  echo "New version did not come up. Rolling back."; echo "Install failed." >&2; exit 1
fi
echo "` + version + `" > "$CF_TEST_DIR/running"; touch "$CF_TEST_DIR/up"
if [[ $FIRST == 1 ]]; then echo "user: admin password: eerste-wachtwoord-xyz" > "$CF_TEST_DIR/admin.txt"; echo "First admin: user 'admin', password in /root/lokale-ai-admin.txt"; fi
echo "Lokale AI ` + version + ` is running"
`
	write(n.t, map[string]string{
		root + "/lokaleai/__init__.py": `__version__ = "` + version + `"` + "\n",
		root + "/deploy/install.sh":    install,
	})
	_ = os.Chmod(root+"/deploy/install.sh", 0o755)
	rel := filepath.Join(n.base, "jbogaert-labs", "lokale-ai", "releases", "download", "v"+version)
	if err := os.MkdirAll(rel, 0o755); err != nil {
		n.t.Fatal(err)
	}
	name := "lokale-ai-bundle-" + version + ".tar.gz"
	if out, err := exec.Command("tar", "-czf", filepath.Join(rel, name), "-C", filepath.Dir(root), filepath.Base(root)).CombinedOutput(); err != nil {
		n.t.Fatalf("tar: %s", out)
	}
	b, _ := os.ReadFile(filepath.Join(rel, name))
	sum := sha256.Sum256(b)
	write(n.t, map[string]string{filepath.Join(rel, name+".sha256"): hex.EncodeToString(sum[:]) + "  " + name + "\n"})
}

func (n *laiNode) render(name string, input map[string]any) {
	n.t.Helper()
	tpl, c := laiContext(n.t, name, input)
	steps, err := tpl.Steps(tpl.Roles[0].Name, c)
	if err != nil {
		n.t.Fatal(err)
	}
	n.script = n.dir + "/ctl"
	write(n.t, map[string]string{n.script: stepFile(n.t, steps, laiCtl), n.conf + "/instellingen.env": stepFile(n.t, steps, "/etc/cf-lokale-ai/instellingen.env")})
	_ = os.Chmod(n.script, 0o755)
}

func (n *laiNode) run(args ...string) (string, error) {
	n.t.Helper()
	cmd := exec.Command("bash", append([]string{n.script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+n.bin+":"+os.Getenv("PATH"), "CF_TEST_DIR="+n.dir,
		"CF_LAI_CONF="+n.conf, "CF_LAI_STATE="+n.state, "CF_LAI_COPIES="+n.dir+"/kopie", "CF_LAI_WORK="+n.dir+"/work",
		"CF_LAI_ENVF="+n.envf, "CF_LAI_PREFIX="+n.prefix, "CF_LAI_DATA="+n.data, "CF_LAI_SERVICES="+n.dir+"/services",
		"CF_LAI_BASE_URL=file://"+n.base)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (n *laiNode) must(args ...string) string {
	n.t.Helper()
	out, err := n.run(args...)
	if err != nil {
		b, _ := os.ReadFile(n.dir + "/log")
		n.t.Fatalf("%v: %v\n%s\nlog:\n%s", args, err, out, b)
	}
	return out
}

func (n *laiNode) db(sql string) string {
	n.t.Helper()
	out, err := exec.Command("python3", "-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]); r=c.execute(sys.argv[2]).fetchall(); c.commit()
print(r[0][0] if r else "")`, n.data+"/lokaleai.db", sql).CombinedOutput()
	if err != nil {
		n.t.Fatalf("sqlite: %s", out)
	}
	return strings.TrimSpace(string(out))
}

func (n *laiNode) file(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

// TestLokaleAITakeoverUpdateRollback speelt CT 151 na: een Lokale AI 0.2.1
// van de hand, overgenomen (kopie, niets gewist), bijgewerkt naar 0.2.3 met
// het OIDC-geheim (nooit op de opdrachtregel of in de uitvoer), een
// mislukte update naar 0.2.4 (vanzelf terug, database van vóór de update) en
// Terugdraaien.
func TestLokaleAITakeoverUpdateRollback(t *testing.T) {
	n := newLAINode(t)
	n.release("0.2.3", false)
	n.release("0.2.4", true)
	n.release("0.2.5", false)
	n.release("0.2.2", false)
	write(t, map[string]string{
		n.envf:                                 "LAI_PORT=8095\nLAI_OIDC_ISSUER=https://oud.example\nLAI_MANAGED_BY=\n",
		n.prefix + "/releases/0.2.1/x":         "",
		n.dir + "/running":                     "0.2.1\n",
		n.dir + "/up":                          "",
		n.dir + "/services/lai-openwebui/.env": "KEY=dienst-sleutel\n",
	})
	if err := os.MkdirAll(n.data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(n.prefix+"/releases/0.2.1", n.prefix+"/current"); err != nil {
		t.Fatal(err)
	}
	n.db("CREATE TABLE t(v)")
	n.db("INSERT INTO t VALUES ('voor')")
	n.render("lokale-ai", map[string]any{"lai_copies_keep": 3})
	write(t, map[string]string{n.conf + "/secrets.env": "# Beheerd door ClusterForge\nLAI_OIDC_CLIENT_SECRET=oidc-geheim-WXYZ\n"})

	if _, err := n.run("overgenomen"); err == nil {
		t.Fatal("nog niet overgenomen")
	}
	n.must("overnemen")
	n.must("overgenomen")
	kop, _ := filepath.Glob(n.dir + "/kopie/*-overname")
	if len(kop) != 1 || !strings.Contains(n.file(kop[0]+"/lokale-ai.env"), "oud.example") {
		t.Fatalf("kopie bij overname: %v", kop)
	}
	if list, _ := exec.Command("tar", "-tzf", kop[0]+"/diensten.tar.gz").CombinedOutput(); !strings.Contains(string(list), "lai-openwebui/.env") {
		t.Fatalf("diensten in de kopie: %s", list)
	}
	if out, _ := exec.Command("python3", "-c", "import sqlite3,sys;print(sqlite3.connect(sys.argv[1]).execute('SELECT v FROM t').fetchone()[0])", kop[0]+"/lokaleai.db").CombinedOutput(); strings.TrimSpace(string(out)) != "voor" {
		t.Fatalf("db in de kopie: %s", out)
	}
	if _, err := os.Stat(n.envf); err != nil {
		t.Fatal("overnemen wist niets")
	}

	// 0.2.1 → 0.2.3.
	if _, err := n.run("unchanged"); err == nil {
		t.Fatal("0.2.1 draait, 0.2.3 gevraagd: een wijziging")
	}
	out := n.must("apply")
	args := n.file(n.dir + "/install-args")
	for _, want := range []string{"--managed-by clusterforge", "--port 8095", "--no-firewall", "--set LAI_SECURE_COOKIES=0", "--set LAI_PROXY_ENABLED=0"} {
		if !strings.Contains(args, want) {
			t.Errorf("install.sh mist %q: %s", want, args)
		}
	}
	if strings.Contains(args, "oidc-geheim") || strings.Contains(out, "oidc-geheim") || strings.Contains(out, "lekt-niet") {
		t.Fatalf("geheim op de opdrachtregel of in de uitvoer:\n%s\n%s", args, out)
	}
	env := n.file(n.envf)
	for _, want := range []string{"LAI_OIDC_CLIENT_SECRET=oidc-geheim-WXYZ\n", "LAI_MANAGED_BY=clusterforge\n", "LAI_OIDC_ISSUER=https://oud.example\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("lokale-ai.env mist %q:\n%s", want, env)
		}
	}
	if k, _ := filepath.Glob(n.dir + "/kopie/*-voor-0.2.3"); len(k) != 1 {
		t.Fatalf("kopie vóór de update: %v", k)
	}
	n.must("unchanged")
	if strings.Contains(n.file(n.dir+"/log"), "ollama") || strings.Contains(n.file(n.dir+"/log"), "docker") {
		t.Fatalf("Ollama of Docker aangeraakt:\n%s", n.file(n.dir+"/log"))
	}

	// Geheim wijzigen: alleen lokale-ai herstart.
	write(t, map[string]string{n.conf + "/secrets.env": "LAI_OIDC_CLIENT_SECRET=nieuw-geheim-ABCD\nLAI_EXTRA=extra-1234\n"})
	if _, err := n.run("geheimen-gelijk"); err == nil {
		t.Fatal("geheimen veranderd")
	}
	if strings.Contains(n.file(n.envf), "nieuw-geheim") {
		t.Fatal("geheimen-gelijk schrijft niets")
	}
	if out := n.must("geheimen"); strings.Contains(out, "nieuw-geheim") {
		t.Fatal(out)
	}
	n.must("geheimen-gelijk")
	if !strings.Contains(n.file(n.envf), "LAI_OIDC_CLIENT_SECRET=nieuw-geheim-ABCD\n") || !strings.Contains(n.file(n.dir+"/log"), "systemctl restart lokale-ai.service") {
		t.Fatalf("geheimen: %s", n.file(n.envf))
	}
	// Weggehaald in ClusterForge: leeg in lokale-ai.env.
	write(t, map[string]string{n.conf + "/secrets.env": "LAI_OIDC_CLIENT_SECRET=nieuw-geheim-ABCD\n"})
	n.must("geheimen")
	if !strings.Contains(n.file(n.envf), "LAI_EXTRA=\n") {
		t.Fatalf("weggehaald geheim blijft staan:\n%s", n.file(n.envf))
	}
	n.must("unchanged")

	// 0.2.3 → 0.2.4 (kapot): install.sh draait de release terug, de rol
	// zet de database van vóór de update terug en zet 0.2.3 vast.
	n.db("UPDATE t SET v = 'na-0.2.3'")
	n.render("lokale-ai", map[string]any{"lai_copies_keep": 3, "lai_version": "0.2.4"})
	if _, err := n.run("unchanged"); err == nil {
		t.Fatal("andere versie")
	}
	out, err := n.run("apply")
	if err == nil || !strings.Contains(out, "teruggedraaid naar 0.2.3") {
		t.Fatalf("mislukte update: %v\n%s", err, out)
	}
	if got := n.db("SELECT v FROM t"); got != "na-0.2.3" {
		t.Fatalf("database niet teruggezet: %q", got)
	}
	if m, _ := filepath.Glob(n.data + "/lokaleai.db.mislukte-update-*"); len(m) != 1 {
		t.Fatal("de gemigreerde database blijft ernaast staan")
	}
	if p := strings.TrimSpace(n.file(n.state + "/vastgezet")); p != "release:0.2.4 0.2.3" {
		t.Fatalf("vastgezet: %q", p)
	}
	n.must("unchanged")
	if st := n.must("status"); !strings.Contains(st, "vastgezet") || !strings.Contains(st, "LAI_OIDC_CLIENT_SECRET") || strings.Contains(st, "nieuw-geheim") || !strings.Contains(st, "Ollama:           bereikbaar") {
		t.Fatalf("status:\n%s", st)
	}

	// Te oud of ouder dan wat draait: weigeren.
	n.render("lokale-ai", map[string]any{"lai_version": "0.2.2"})
	if out, err := n.run("apply"); err == nil || !strings.Contains(out, "te oud") {
		t.Fatalf("0.2.2: %v\n%s", err, out)
	}

	// 0.2.5, daarna Terugdraaien met de hand.
	n.render("lokale-ai", map[string]any{"lai_copies_keep": 3, "lai_version": "0.2.5"})
	n.must("apply")
	if v := strings.TrimSpace(n.file(n.dir + "/running")); v != "0.2.5" {
		t.Fatalf("draait %s", v)
	}
	if k, _ := filepath.Glob(n.dir + "/kopie/*"); len(k) != 3 {
		t.Fatalf("hoogstens 3 kopieën: %v", k)
	}
	if w, _ := filepath.Glob(n.dir + "/work/*"); len(w) != 1 || filepath.Base(w[0]) != "0.2.5" {
		t.Fatalf("oude downloads weg: %v", w)
	}
	n.must("terug")
	if p := strings.TrimSpace(n.file(n.state + "/vastgezet")); p != "release:0.2.5 0.2.3" {
		t.Fatalf("na terug vastgezet: %q", p)
	}
	n.must("unchanged")
}

// TestLokaleAIFreshInstall: een nieuwe host. Het eerste wachtwoord komt
// nooit in de uitvoer; de geheimen gaan na install.sh in lokale-ai.env.
func TestLokaleAIFreshInstall(t *testing.T) {
	n := newLAINode(t)
	n.release("0.2.3", false)
	n.render("lokale-ai", map[string]any{"lai_port": 8096, "lai_firewall": true})
	write(t, map[string]string{n.conf + "/secrets.env": "LAI_OIDC_CLIENT_SECRET=oidc-geheim-WXYZ\n"})
	n.must("overnemen")
	if k, _ := filepath.Glob(n.dir + "/kopie/*"); len(k) != 0 {
		t.Fatalf("niets over te nemen, geen kopie: %v", k)
	}
	out := n.must("apply")
	if strings.Contains(out, "eerste-wachtwoord") || strings.Contains(out, "oidc-geheim") {
		t.Fatalf("uitvoer:\n%s", out)
	}
	if !strings.Contains(out, "/root/lokale-ai-admin.txt") {
		t.Fatalf("waar het wachtwoord staat:\n%s", out)
	}
	if args := n.file(n.dir + "/install-args"); strings.Contains(args, "--no-firewall") || !strings.Contains(args, "--port 8096") {
		t.Fatalf("install.sh: %s", args)
	}
	if !strings.Contains(n.file(n.envf), "LAI_OIDC_CLIENT_SECRET=oidc-geheim-WXYZ\n") {
		t.Fatalf("lokale-ai.env:\n%s", n.file(n.envf))
	}
	n.must("unchanged")
}

// TestLokaleAIOffInModLab: modlab zonder Lokale AI doet niets.
func TestLokaleAIOffInModLab(t *testing.T) {
	n := newLAINode(t)
	n.render("modlab", map[string]any{"modlab_ref": "a7e0fc6"})
	n.must("overgenomen")
	n.must("unchanged")
	if out := n.must("apply"); !strings.Contains(out, "staat uit") {
		t.Fatal(out)
	}
	if _, err := os.Stat(n.dir + "/install-args"); err == nil {
		t.Fatal("niets installeren als het uit staat")
	}
}
