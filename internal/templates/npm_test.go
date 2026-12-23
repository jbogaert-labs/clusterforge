package templates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// npmContext is een cluster van twee NPM-nodes.
func npmContext(t *testing.T, input map[string]any) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest("nginx-proxy-manager")
	if !ok {
		t.Fatal("geen template nginx-proxy-manager")
	}
	in := map[string]any{"vip": "192.0.2.50", "vrid": 52, "auth_pass": "geheim12"}
	for k, v := range input {
		in[k] = v
	}
	params, err := tpl.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "Proxy", Slug: "proxy", Environment: "prod"}}
	for i := 1; i <= 2; i++ {
		c.Nodes = append(c.Nodes, NodeInfo{Hostname: fmt.Sprintf("npm-%02d", i), Role: "node", Index: i,
			Address: fmt.Sprintf("192.0.2.%d", 50+i), Prefix: 24, Interface: "eth0"})
	}
	c.Node = &c.Nodes[0]
	return tpl, c
}

func npmFiles(t *testing.T, tpl *Template, c Context) (map[string]string, []string) {
	t.Helper()
	steps, err := tpl.Steps("node", c)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	var services []string
	for _, s := range steps {
		if s.File != nil {
			files[s.File.Path] = s.File.Content
		}
		if s.Service != nil {
			services = append(services, s.Service.Name)
		}
	}
	return files, services
}

func TestRenderNPM(t *testing.T) {
	tpl, c := npmContext(t, nil)
	if c.Params["sync_minutes"] != 1 || c.Params["npm_image"] != "jc21/nginx-proxy-manager:latest" || c.Params["nodes"] != 2 {
		t.Fatalf("standaarden: %+v", c.Params)
	}
	files, services := npmFiles(t, tpl, c)
	// cf-npm krijgt nooit een service-stap: alleen keepalived start het.
	for _, s := range services {
		if s == "cf-npm" {
			t.Fatalf("services: %v", services)
		}
	}
	for path, want := range map[string][]string{
		"/opt/cf-npm/compose.yaml": {"image: jc21/nginx-proxy-manager:latest", `restart: "no"`, `"81:81"`, "/opt/cf-npm/data:/data",
			"/opt/cf-npm/letsencrypt:/etc/letsencrypt", `TZ: "Europe/Brussels"`},
		"/etc/keepalived/keepalived.conf": {"virtual_router_id 52", "192.0.2.50/24 dev eth0", "nopreempt", "unicast_peer {\n        192.0.2.52\n    }",
			`notify_master "/usr/local/lib/clusterforge/npm-ctl.sh master"`, `script "/usr/local/lib/clusterforge/npm-ctl.sh check"`},
		"/etc/systemd/system/cf-npm.service":     {"ExecStart=/usr/local/lib/clusterforge/npm-ctl.sh up", "Restart=on-failure"},
		"/usr/local/lib/clusterforge/npm-ctl.sh": {"VIP='192.0.2.50'", "\".backup '", "{{.State.Running}}"},
	} {
		got, ok := files[path]
		if !ok {
			t.Errorf("%s ontbreekt", path)
			continue
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s mist %q:\n%s", path, w, got)
			}
		}
	}
	if strings.Contains(files["/etc/systemd/system/cf-npm.service"], "WantedBy") {
		t.Error("cf-npm mag niet enabled worden")
	}

	syncs, err := tpl.RenderSyncs(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(syncs) != 1 {
		t.Fatalf("syncs: %+v", syncs)
	}
	s := syncs[0]
	if s.Name != "NPM-configuratie" || s.Schedule != "* * * * *" || s.Source != "/var/lib/cf-npm/outgoing/" ||
		s.Target != "/var/lib/cf-npm/incoming/" || s.Before != "/usr/local/lib/clusterforge/npm-ctl.sh snapshot" || !s.Delete || !s.Alert {
		t.Errorf("sync: %+v", s)
	}
	_, c = npmContext(t, map[string]any{"sync_minutes": 60})
	if syncs, _ := tpl.RenderSyncs(c); syncs[0].Schedule != "0 * * * *" {
		t.Errorf("elk uur: %q", syncs[0].Schedule)
	}
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.50", "sync_minutes": 7}); err == nil {
		t.Error("sync_minutes 7 aanvaard")
	}

	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "npm-ctl.sh")
		if err := os.WriteFile(p, []byte(files["/usr/local/lib/clusterforge/npm-ctl.sh"]), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
}

// npmNode is een nagespeelde NPM-node: npm-ctl.sh met eigen mappen en
// nep-commando's voor ip, systemctl, docker en hostname.
type npmNode struct {
	t                 *testing.T
	script, bin, base string
	state             string
	vip, active       bool
}

func newNPMNode(t *testing.T, script, name string) *npmNode {
	t.Helper()
	dir := t.TempDir()
	n := &npmNode{t: t, script: filepath.Join(dir, "npm-ctl.sh"), bin: filepath.Join(dir, "bin"), base: filepath.Join(dir, "opt"), state: filepath.Join(dir, "state")}
	for _, d := range []string{n.bin, n.base + "/data", n.base + "/letsencrypt", n.state + "/incoming"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stubs := map[string]string{
		"ip": `[ "$1" = neigh ] && { cat "$CF_TEST_DIR/neigh" 2>/dev/null; exit 0; }
[ -f "$CF_TEST_DIR/vip" ] && echo "2: eth0    inet 192.0.2.50/24 scope global secondary eth0"; exit 0`,
		"arping": `cat "$CF_TEST_DIR/arping" 2>/dev/null; exit 0`,
		"ping":   `exit 0`,
		"curl":   `[ -f "$CF_TEST_DIR/api" ]`,
		"logger": `echo "logger $*" >> "$CF_TEST_DIR/log"`,
		"systemctl": `case "$1 $2" in "is-active --quiet") [ "$3" = cf-npm ] && { [ -f "$CF_TEST_DIR/active" ]; exit $?; }; exit 0;;
"is-failed --quiet") [ "$3" = cf-npm ] && [ -f "$CF_TEST_DIR/failed" ]; exit $?;;
"reset-failed cf-npm") rm -f "$CF_TEST_DIR/failed";; esac; echo "systemctl $*" >> "$CF_TEST_DIR/log"; exit 0`,
		"docker": `echo "docker $*" >> "$CF_TEST_DIR/log"
case "$1" in
ps) [ -f "$CF_TEST_DIR/foreign" ] && cat "$CF_TEST_DIR/foreign";;
inspect) case "$3" in *Mounts*) cat "$CF_TEST_DIR/mounts";; *Running*) cat "$CF_TEST_DIR/running" 2>/dev/null;; esac;;
stop) rm -f "$CF_TEST_DIR/foreign";;
esac
exit 0`,
		"hostname": `echo ` + name,
		"ss":       `cat "$CF_TEST_DIR/ss" 2>/dev/null; exit 0`,
	}
	for cmd, body := range stubs {
		if err := os.WriteFile(filepath.Join(n.bin, cmd), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(n.script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *npmNode) run(args ...string) (string, error) {
	n.t.Helper()
	dir := filepath.Dir(n.script)
	for f, on := range map[string]bool{"vip": n.vip, "active": n.active} {
		p := filepath.Join(dir, f)
		if on {
			_ = os.WriteFile(p, nil, 0o644)
		} else {
			_ = os.Remove(p)
		}
	}
	cmd := exec.Command("/bin/sh", append([]string{n.script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+n.bin+":"+os.Getenv("PATH"), "CF_TEST_DIR="+dir,
		"CF_NPM_BASE="+n.base, "CF_NPM_STATE="+n.state, "CF_NPM_HASH="+filepath.Join(dir, "hash"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (n *npmNode) sql(q string) string {
	n.t.Helper()
	out, err := exec.Command("sqlite3", n.base+"/data/database.sqlite", q).CombinedOutput()
	if err != nil {
		n.t.Fatalf("sqlite3 %s: %v %s", q, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, files map[string]string) {
	t.Helper()
	for p, data := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestNPMSnapshotFailover speelt de kopie en een failover na met echte
// sqlite3 en rsync: de VIP-node maakt een kopie, de sync brengt ze naar de
// andere node, en die zet ze vóór de start op haar plaats; een halve of
// oudere kopie komt er niet in.
func TestNPMSnapshotFailover(t *testing.T) {
	for _, tool := range []string{"sqlite3", "rsync", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " staat niet op deze machine")
		}
	}
	tpl, c := npmContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	script := files["/usr/local/lib/clusterforge/npm-ctl.sh"]

	a, b := newNPMNode(t, script, "npm-01"), newNPMNode(t, script, "npm-02")
	a.sql("PRAGMA journal_mode=WAL; CREATE TABLE proxy_host (id INTEGER PRIMARY KEY, domain TEXT); INSERT INTO proxy_host (domain) VALUES ('cloud.example.org');")
	write(t, map[string]string{
		a.base + "/data/keys.json":                      `{"key":"geheim"}`,
		a.base + "/data/nginx/proxy_host/1.conf":        "server { server_name cloud.example.org; }",
		a.base + "/data/logs/proxy-host-1_access.log":   "veel regels",
		a.base + "/letsencrypt/archive/npm-1/cert1.pem": "CERT",
	})
	if err := os.MkdirAll(a.base+"/letsencrypt/live/npm-1", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../archive/npm-1/cert1.pem", a.base+"/letsencrypt/live/npm-1/cert.pem"); err != nil {
		t.Fatal(err)
	}

	// Zonder VIP of zonder draaiende NPM: geen kopie.
	if out, err := a.run("snapshot"); err == nil || !strings.Contains(out, "VIP") {
		t.Fatalf("zonder VIP: %v %s", err, out)
	}
	a.vip = true
	if out, err := a.run("snapshot"); err == nil || !strings.Contains(out, "draait hier niet") {
		t.Fatalf("zonder NPM: %v %s", err, out)
	}
	a.active = true
	out, err := a.run("snapshot")
	if err != nil {
		t.Fatalf("snapshot: %v %s", err, out)
	}
	outDir := a.state + "/outgoing"
	for _, p := range []string{"MANIFEST", "SHA256SUMS", "data/database.sqlite", "data/keys.json", "data/nginx/proxy_host/1.conf", "letsencrypt/live/npm-1/cert.pem"} {
		if _, err := os.Stat(filepath.Join(outDir, p)); err != nil {
			t.Errorf("kopie mist %s", p)
		}
	}
	for _, p := range []string{"data/logs", "data/database.sqlite-wal", "data/database.sqlite-shm"} {
		if _, err := os.Stat(filepath.Join(outDir, p)); err == nil {
			t.Errorf("kopie heeft %s", p)
		}
	}
	if fi, err := os.Stat(outDir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("rechten van outgoing: %v %v", fi.Mode(), err)
	}

	// De sync (rsync --delete naar incoming, zoals cf-agent sync-receive;
	// --checksum omdat de kopieën in de test binnen dezelfde seconde vallen).
	syncTo := func() {
		t.Helper()
		if out, err := exec.Command("rsync", "-a", "--checksum", "--delete", outDir+"/", b.state+"/incoming/").CombinedOutput(); err != nil {
			t.Fatalf("rsync: %v %s", err, out)
		}
	}
	syncTo()

	// Node b had een oude database met een -wal van een vorige keer.
	b.sql("CREATE TABLE proxy_host (id INTEGER PRIMARY KEY, domain TEXT); INSERT INTO proxy_host (domain) VALUES ('oud.example.org');")
	write(t, map[string]string{b.base + "/data/database.sqlite-wal": "rommel", b.base + "/data/logs/eigen.log": "blijft"})

	// Failover: b krijgt het VIP en start NPM.
	b.vip = true
	out, err = b.run("up")
	if err != nil || !strings.Contains(out, "Kopie van npm-01") {
		t.Fatalf("up: %v %s", err, out)
	}
	if got := b.sql("SELECT group_concat(domain) FROM proxy_host;"); got != "cloud.example.org" {
		t.Errorf("database na failover: %q", got)
	}
	if _, err := os.Stat(b.base + "/data/database.sqlite-wal"); err == nil {
		t.Error("de oude -wal bleef staan")
	}
	if l, err := os.Readlink(b.base + "/letsencrypt/live/npm-1/cert.pem"); err != nil || l != "../../archive/npm-1/cert1.pem" {
		t.Errorf("certificaat: %q %v", l, err)
	}
	if d, _ := os.ReadFile(b.base + "/data/logs/eigen.log"); string(d) != "blijft" {
		t.Error("de eigen logs van b zijn weg")
	}
	log, _ := os.ReadFile(filepath.Join(filepath.Dir(b.script), "log"))
	if !strings.Contains(string(log), "rm -sf") || !strings.Contains(string(log), "up --no-build") {
		t.Errorf("docker: %s", log)
	}

	// Dezelfde kopie nog eens: niets te doen.
	b.sql("INSERT INTO proxy_host (domain) VALUES ('nieuw-op-b.example.org');")
	if out, err := b.run("up"); err != nil || !strings.Contains(out, "niets overgezet") {
		t.Fatalf("tweede up: %v %s", err, out)
	}
	if got := b.sql("SELECT count(*) FROM proxy_host;"); got != "2" {
		t.Errorf("tweede up overschreef de database van b: %s", got)
	}

	// Een halve kopie (een ander bestand dan in SHA256SUMS) komt er niet in.
	a.sql("INSERT INTO proxy_host (domain) VALUES ('later.example.org');")
	if out, err := a.run("snapshot"); err != nil {
		t.Fatalf("tweede snapshot: %v %s", err, out)
	}
	syncTo()
	// De test loopt binnen één seconde; b doet alsof zijn data ouder is.
	write(t, map[string]string{b.state + "/stamp": "0", b.state + "/incoming/data/keys.json": "half"})
	if out, err := b.run("up"); err != nil || !strings.Contains(out, "onvolledig") {
		t.Fatalf("halve kopie: %v %s", err, out)
	}
	if got := b.sql("SELECT count(*) FROM proxy_host;"); got != "2" {
		t.Errorf("halve kopie toch gebruikt: %s", got)
	}
	syncTo()
	if out, err := b.run("up"); err != nil || !strings.Contains(out, "Kopie van npm-01") {
		t.Fatalf("hele kopie: %v %s", err, out)
	}
	if got := b.sql("SELECT group_concat(domain) FROM proxy_host;"); got != "cloud.example.org,later.example.org" {
		t.Errorf("na de hele kopie: %q", got)
	}

	// status vertelt wat er staat.
	if out, err := b.run("status"); err != nil || !strings.Contains(out, "ontvangen: kopie van npm-01") {
		t.Errorf("status: %v %s", err, out)
	}

	// Een node met een NPM die nog niet overgenomen is: cf-npm start niet
	// (de oude bedient het VIP), en overnemen haalt zijn mappen uit de mounts.
	o := newNPMNode(t, script, "npm-oud")
	dir := filepath.Dir(o.script)
	old := t.TempDir()
	write(t, map[string]string{
		dir + "/foreign":                "abc123 jc21/nginx-proxy-manager:latest npm\n",
		dir + "/mounts":                 "/data " + old + "/data\n/etc/letsencrypt " + old + "/le\n",
		old + "/le/archive/x/cert1.pem": "OUD",
		old + "/data/keys.json":         "{}",
	})
	if out, err := exec.Command("sqlite3", old+"/data/database.sqlite", "CREATE TABLE proxy_host (id INTEGER PRIMARY KEY, domain TEXT); INSERT INTO proxy_host (domain) VALUES ('oud-thuis.example.org');").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	o.vip = true
	if out, err := o.run("master"); err != nil {
		t.Fatalf("master: %v %s", err, out)
	}
	if out, err := o.run("check"); err != nil {
		t.Fatalf("check: %v %s", err, out)
	}
	if log, _ := os.ReadFile(dir + "/log"); strings.Contains(string(log), "systemctl start") {
		t.Errorf("cf-npm gestart naast de oude NPM: %s", log)
	}
	if out, err := o.run("up"); err == nil || !strings.Contains(out, "andere NPM") {
		t.Errorf("up naast de oude NPM: %v %s", err, out)
	}
	out, err = o.run("overnemen")
	if err != nil {
		t.Fatalf("overnemen: %v %s", err, out)
	}
	if got := o.sql("SELECT domain FROM proxy_host;"); got != "oud-thuis.example.org" {
		t.Errorf("overgenomen database: %q", got)
	}
	if d, _ := os.ReadFile(o.base + "/letsencrypt/archive/x/cert1.pem"); string(d) != "OUD" {
		t.Error("certificaten niet overgenomen")
	}
	if log, _ := os.ReadFile(dir + "/log"); !strings.Contains(string(log), "docker update --restart=no abc123") || !strings.Contains(string(log), "systemctl start cf-npm") {
		t.Errorf("overnemen: %s", log)
	}

	// Een tweede node zonder configuratie start NPM niet leeg.
	c.Node = &c.Nodes[1]
	files2, _ := npmFiles(t, tpl, c)
	e := newNPMNode(t, files2["/usr/local/lib/clusterforge/npm-ctl.sh"], "npm-02")
	e.vip = true
	if out, err := e.run("up"); err == nil || !strings.Contains(out, "niet leeg") {
		t.Errorf("lege tweede node: %v %s", err, out)
	}
	write(t, map[string]string{e.state + "/allow-empty": ""})
	if out, err := e.run("up"); err != nil {
		t.Errorf("met allow-empty: %v %s", err, out)
	}

	// Split-brain: node 1 (192.0.2.51) heeft het VIP ook. Node 2 geeft het af
	// tot node 1 het niet meer heeft; een ander antwoord telt niet.
	edir := filepath.Dir(e.script)
	write(t, map[string]string{
		edir + "/neigh":  "192.0.2.51 dev eth0 lladdr BC:24:11:00:00:01 REACHABLE\n",
		edir + "/arping": "Unicast reply from 192.0.2.50 [BC:24:11:00:00:01]  0.6ms\n",
	})
	if out, err := e.run("check"); err == nil {
		t.Errorf("check bij split-brain: %s", out)
	}
	if _, err := os.Stat(e.state + "/yielded"); err != nil {
		t.Error("geen yielded na split-brain")
	}
	e.vip = false
	if _, err := e.run("check"); err == nil {
		t.Error("check zonder VIP terwijl node 1 het nog heeft")
	}
	write(t, map[string]string{edir + "/arping": "Unicast reply from 192.0.2.50 [BC:24:11:00:00:99]  0.6ms\n"})
	if out, err := e.run("check"); err != nil {
		t.Errorf("check na split-brain: %v %s", err, out)
	}
	if _, err := os.Stat(e.state + "/yielded"); err == nil {
		t.Error("yielded blijft staan")
	}
	// Node 1 geeft nooit af: hij heeft geen node met een hogere prioriteit.
	write(t, map[string]string{dir + "/arping": "Unicast reply from 192.0.2.50 [BC:24:11:00:00:02]  0.6ms\n"})
	if out, err := o.run("check"); err != nil {
		t.Errorf("check node 1: %v %s", err, out)
	}
}

// TestNPMHealth: de VIP-node geeft het VIP af als NPM stopt of niet meer
// antwoordt (na de opstarttijd, 3 checks op rij), start NPM opnieuw als het
// niet draait, en een node zonder VIP of met een oude NPM-container houdt
// het niet.
func TestNPMHealth(t *testing.T) {
	tpl, c := npmContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newNPMNode(t, files["/usr/local/lib/clusterforge/npm-ctl.sh"], "npm-01")
	dir := filepath.Dir(n.script)
	write(t, map[string]string{
		n.base + "/data/database.sqlite": "",
		n.state + "/started":             "1",
		dir + "/running":                 "true",
		dir + "/api":                     "",
	})
	n.vip, n.active = true, true
	check := func(want bool, what string) {
		t.Helper()
		out, err := n.run("check")
		if (err == nil) != want {
			t.Errorf("%s: check %v, wil ok=%v: %s", what, err, want, out)
		}
	}
	logged := func(s string) bool {
		b, _ := os.ReadFile(dir + "/log")
		_ = os.Remove(dir + "/log")
		return strings.Contains(string(b), s)
	}
	check(true, "gezond")

	// nginx op de host houdt poort 80 vast: deze node neemt het VIP niet,
	// ook al zegt NPM gezond (docker-proxy van NPM zelf telt niet).
	write(t, map[string]string{dir + "/ss": "LISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:((\"nginx\",pid=812,fd=6))\n"})
	check(false, "poort 80 bezet door nginx")
	if !logged("poort 80/443 is bezet door \"nginx\"") {
		t.Error("geen melding over de bezette poort")
	}
	write(t, map[string]string{dir + "/ss": "LISTEN 0 4096 0.0.0.0:80 0.0.0.0:* users:((\"docker-proxy\",pid=900,fd=4))\n"})
	check(true, "poort 80 van docker-proxy (NPM zelf)")
	_ = os.Remove(dir + "/ss")

	// De container stopt (of de API antwoordt niet) terwijl cf-npm actief is.
	_ = os.Remove(dir + "/running")
	check(true, "1e mislukte check")
	check(true, "2e mislukte check")
	check(false, "3e mislukte check")
	if !logged("geeft het VIP af") {
		t.Error("geen melding bij het afgeven")
	}
	if out, err := n.run("status"); err != nil || strings.Contains(out, "API antwoordt\n") {
		t.Errorf("status: %v %s", err, out)
	}
	// keepalived: backup; daarna begint de telling opnieuw.
	if _, err := n.run("backup"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(n.state + "/unhealthy"); err == nil {
		t.Error("unhealthy blijft na backup")
	}
	write(t, map[string]string{dir + "/running": "true"})
	_ = os.Remove(dir + "/api")
	check(true, "API 1")
	check(true, "API 2")
	check(false, "API antwoordt 3 checks niet")

	// Binnen de opstarttijd telt het niet.
	write(t, map[string]string{n.state + "/started": fmt.Sprint(time.Now().Unix()), n.state + "/unhealthy": "5"})
	check(true, "net gestart")
	write(t, map[string]string{n.state + "/started": "1", dir + "/api": ""})
	check(true, "weer gezond")
	if _, err := os.Stat(n.state + "/unhealthy"); err == nil {
		t.Error("unhealthy blijft na een gezonde check")
	}

	// cf-npm stopte (container weg, compose klaar): de VIP-node start het opnieuw.
	_ = os.Remove(dir + "/log")
	n.active = false
	check(true, "gestopt")
	if !logged("systemctl start --no-block cf-npm") {
		t.Error("NPM niet opnieuw gestart op de VIP-node")
	}

	// Zonder VIP draait NPM hier niet.
	n.vip, n.active = false, true
	check(true, "zonder VIP")
	if !logged("systemctl stop --no-block cf-npm") {
		t.Error("NPM blijft draaien zonder VIP")
	}

	// Een container die buiten systemd draait (docker start) op een node
	// zonder VIP: ook stoppen.
	n.vip, n.active = false, false
	check(true, "container buiten systemd")
	if !logged("compose.yaml stop") {
		t.Error("container buiten systemd blijft draaien zonder VIP")
	}

	// Een oude NPM-container naast een node met configuratie: VIP afgeven.
	n.vip, n.active = true, true
	write(t, map[string]string{dir + "/foreign": "abc123 jc21/nginx-proxy-manager:latest npm\n"})
	check(false, "oude NPM naast de configuratie")
	if out, _ := n.run("status"); !strings.Contains(out, "andere NPM draait hier: abc123") {
		t.Errorf("status zonder oude NPM: %s", out)
	}
}

// TestNPMCheckFailedStandby: een gefaalde cf-npm (bv. na een herstart) houdt
// een standby niet in FAULT; hij wist de fout en blijft BACKUP. Alleen de
// node met het VIP geeft het VIP af.
func TestNPMCheckFailedStandby(t *testing.T) {
	tpl, c := npmContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newNPMNode(t, files["/usr/local/lib/clusterforge/npm-ctl.sh"], "npm-02")
	dir := filepath.Dir(n.script)
	failed := filepath.Join(dir, "failed")

	if err := os.WriteFile(failed, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := n.run("check"); err != nil {
		t.Fatalf("standby met gefaalde cf-npm: check faalt (FAULT): %v %s", err, out)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	if !strings.Contains(string(log), "systemctl reset-failed cf-npm") {
		t.Errorf("standby wist de fout niet:\n%s", log)
	}
	if _, err := os.Stat(failed); err == nil {
		t.Error("cf-npm staat nog op failed")
	}

	n.vip = true
	if err := os.WriteFile(failed, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := n.run("check"); err == nil {
		t.Error("VIP-node met gefaalde cf-npm: check slaagt, het VIP blijft")
	}
	if _, err := os.Stat(failed); err != nil {
		t.Error("de VIP-node wist de fout zelf (moet eerst het VIP afgeven)")
	}
}

// TestNPMAdminFirewall: de beheer-UI (81, zonder TLS) alleen vanaf de
// toegelaten netwerken, in DOCKER-USER want Docker omzeilt ufw (pentest
// 13/12). Een nagespeelde iptables onthoudt de regels.
func TestNPMAdminFirewall(t *testing.T) {
	// Zonder admin_allow alleen de nodes zelf en het VIP (geen eigen
	// netwerk als standaard in het template).
	tpl, c := npmContext(t, nil)
	if c.Params["admin_allow"] != nil {
		t.Fatalf("standaard: %v", c.Params["admin_allow"])
	}
	empty, _ := npmFiles(t, tpl, c)
	if s := empty["/usr/local/lib/clusterforge/npm-adminfw.sh"]; !strings.Contains(s, "ALLOW='127.0.0.0/8 192.0.2.51 192.0.2.50 192.0.2.52 '") {
		t.Fatalf("allowlist zonder admin_allow:\n%s", s)
	}
	tpl, c = npmContext(t, map[string]any{"admin_allow": "192.168.90.0/24 192.168.113.0/24 192.168.115.0/24"})
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.50", "admin_allow": "10.0.0.0/8; rm -rf /"}); err == nil {
		t.Fatal("shell in admin_allow aanvaard")
	}
	files, _ := npmFiles(t, tpl, c)
	script := files["/usr/local/lib/clusterforge/npm-adminfw.sh"]
	if !strings.Contains(script, "ALLOW='127.0.0.0/8 192.0.2.51 192.0.2.50 192.0.2.52 192.168.90.0/24 192.168.113.0/24 192.168.115.0/24'") {
		t.Fatalf("allowlist:\n%s", script)
	}
	if !strings.Contains(files["/etc/systemd/system/cf-npm.service"], "ExecStartPre=-/usr/local/lib/clusterforge/npm-adminfw.sh apply") {
		t.Error("cf-npm zet de regels niet bij de start")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	state := filepath.Join(dir, "rules")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Een iptables met ketens in bestanden: -N, -F, -A, -I, -C en -S.
	fake := fakeIptables(state)
	if err := os.WriteFile(filepath.Join(bin, "iptables"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "npm-adminfw.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(arg string) (string, error) {
		cmd := exec.Command("sh", p, arg)
		cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// Zonder DOCKER-USER: niets te doen, en ok.
	if out, err := run("apply"); err != nil || !strings.Contains(out, "DOCKER-USER nog niet") {
		t.Fatalf("zonder Docker: %v %s", err, out)
	}
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "DOCKER-USER"), []byte("-A DOCKER-USER -j RETURN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run("ok"); err == nil {
		t.Fatal("ok zonder regels")
	}
	if out, err := run("apply"); err != nil {
		t.Fatalf("apply: %v %s", err, out)
	}
	if out, err := run("ok"); err != nil {
		t.Fatalf("ok na apply: %v %s", err, out)
	}
	du, _ := os.ReadFile(filepath.Join(state, "DOCKER-USER"))
	if !strings.HasPrefix(string(du), "-A DOCKER-USER -p tcp -m conntrack --ctorigdstport 81 --ctdir ORIGINAL -j CF-NPM-ADMIN\n") {
		t.Fatalf("DOCKER-USER:\n%s", du)
	}
	chain, _ := os.ReadFile(filepath.Join(state, "CF-NPM-ADMIN"))
	lines := strings.Split(strings.TrimSpace(string(chain)), "\n")
	if len(lines) != 8 || lines[0] != "-A CF-NPM-ADMIN -s 127.0.0.0/8 -j RETURN" || lines[7] != "-A CF-NPM-ADMIN -j DROP" {
		t.Fatalf("keten:\n%s", chain)
	}
	// Nog eens: geen dubbele haak in DOCKER-USER.
	if _, err := run("apply"); err != nil {
		t.Fatal(err)
	}
	du, _ = os.ReadFile(filepath.Join(state, "DOCKER-USER"))
	if strings.Count(string(du), "CF-NPM-ADMIN") != 1 {
		t.Fatalf("dubbel:\n%s", du)
	}
}

// fakeIptables is een iptables met ketens in bestanden onder state: -N, -F,
// -A, -I, -C en -S (een host-adres krijgt /32, zoals iptables -S toont).
func fakeIptables(state string) string {
	return `#!/bin/sh
S=` + state + `
mkdir -p "$S"
op=$1; chain=$2; shift 2
[ "$op" = -I ] && shift
f="$S/$chain"
rule=$(echo "$*" | sed 's#-s \([0-9.]*\) #-s \1/32 #')
case $op in
  -N) [ -e "$f" ] && exit 1; : > "$f" ;;
  -F) [ -e "$f" ] || exit 1; : > "$f" ;;
  -A) echo "-A $chain $rule" >> "$f" ;;
  -I) echo "-A $chain $rule" > "$f.new"; cat "$f" >> "$f.new" 2>/dev/null; mv "$f.new" "$f" ;;
  -C) grep -qxF -- "-A $chain $rule" "$f" 2>/dev/null ;;
  -S) [ -e "$f" ] || exit 1; echo "-N $chain"; cat "$f" ;;
esac
`
}

// Beveiligingsheaders en ciphers (webcheck 14/12): het blok in
// custom/http.conf, zonder de rest van dat bestand aan te raken.
func TestNPMSecurity(t *testing.T) {
	tpl, c := npmContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	ciphers := files["/opt/cf-npm/ssl-ciphers.conf"]
	for _, w := range []string{"ssl_prefer_server_ciphers on;", "ssl_protocols TLSv1.2 TLSv1.3;", "ECDHE-ECDSA-AES256-GCM-SHA384"} {
		if !strings.Contains(ciphers, w) {
			t.Errorf("ssl-ciphers.conf mist %q:\n%s", w, ciphers)
		}
	}
	if strings.Contains(ciphers, "DHE-RSA") && !strings.Contains(ciphers, "ECDHE-RSA") || strings.Contains(ciphers, ":DHE-") {
		t.Errorf("geen DHE zonder EC: %s", ciphers)
	}
	if !strings.Contains(files["/opt/cf-npm/compose.yaml"], "/opt/cf-npm/ssl-ciphers.conf:/etc/nginx/conf.d/include/ssl-ciphers.conf:ro") {
		t.Errorf("compose.yaml zet ssl-ciphers.conf niet:\n%s", files["/opt/cf-npm/compose.yaml"])
	}
	script := files["/usr/local/lib/clusterforge/npm-security.sh"]
	for _, w := range []string{
		`map $scheme $hsts_header_plain { default ""; }`, `map $scheme $hsts_header_subdomains { default ""; }`,
		`https "max-age=31536000; includeSubDomains"`, `more_set_headers "Strict-Transport-Security: $cf_hsts";`,
		`"~*^(media|rustdesk|remote|gaming|moonlight|homeassistant|ha)\." "";`, `default "camera=(), microphone=(), geolocation=()";`,
		`more_set_headers "Permissions-Policy: $cf_pp";`, `"" "default-src 'self' https:`, `more_set_headers "Content-Security-Policy-Report-Only: $cf_csp_ro";`,
	} {
		if !strings.Contains(script, w) {
			t.Errorf("npm-security.sh mist %q", w)
		}
	}
	for _, bad := range []map[string]any{
		{"permissions_policy": `camera=(self "https://x")`}, {"csp_report_only": `default-src "self"`},
		{"hsts": "max-age=1; foo"}, {"permissions_allow": `a"b`}, {"csp_report_only": "a\nb"},
	} {
		in := map[string]any{"vip": "192.0.2.50"}
		for k, v := range bad {
			in[k] = v
		}
		if _, err := tpl.Validate(in); err == nil {
			t.Errorf("aanvaard: %v", bad)
		}
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	base := filepath.Join(dir, "opt")
	custom := filepath.Join(base, "data", "nginx", "custom")
	for _, d := range []string{bin, custom} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// NPM draait niet (docker ps leeg): alleen schrijven.
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"docker $*\" >> \""+dir+"/log\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(script string, args ...string) (string, error) {
		p := filepath.Join(dir, "npm-security.sh")
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", append([]string{p}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CF_NPM_BASE="+base)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	conf := filepath.Join(custom, "http.conf")
	own := "# eigen regel van Morgan\nmap $host $x { default 1; }\n"
	if err := os.WriteFile(conf, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(script, "ok"); err == nil {
		t.Fatal("ok zonder blok")
	}
	if out, err := run(script, "apply"); err != nil || !strings.Contains(out, "NPM draait hier niet") {
		t.Fatalf("apply: %v %s", err, out)
	}
	got, _ := os.ReadFile(conf)
	if !strings.HasPrefix(string(got), own) || strings.Count(string(got), "# >>> ClusterForge beveiligingsheaders") != 1 {
		t.Fatalf("http.conf:\n%s", got)
	}
	if out, err := run(script, "ok"); err != nil {
		t.Fatalf("ok na apply: %v %s", err, out)
	}
	if out, _ := run(script, "apply"); !strings.Contains(out, "ongewijzigd") {
		t.Errorf("tweede apply: %s", out)
	}
	// Uit: het blok weg, de eigen regels blijven.
	tpl, c = npmContext(t, map[string]any{"security_headers": false})
	files, _ = npmFiles(t, tpl, c)
	if _, err := run(files["/usr/local/lib/clusterforge/npm-security.sh"], "apply"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(conf); string(got) != own {
		t.Fatalf("na uit:\n%s", got)
	}
	// Zonder eigen regels: geen leeg bestand achterlaten.
	_ = os.Remove(conf)
	if out, err := run(files["/usr/local/lib/clusterforge/npm-security.sh"], "ok"); err != nil {
		t.Errorf("ok zonder bestand en uit: %v %s", err, out)
	}
	if log, _ := os.ReadFile(filepath.Join(dir, "log")); strings.Contains(string(log), "exec") {
		t.Errorf("docker exec terwijl NPM niet draait: %s", log)
	}
	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "npm-security.sh")
		_ = os.WriteFile(p, []byte(script), 0o755)
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
	if d := os.Getenv("CF_NPM_DUMP"); d != "" {
		for p, s := range map[string]string{"npm-security.sh": script, "ssl-ciphers.conf": ciphers} {
			_ = os.WriteFile(filepath.Join(d, p), []byte(s), 0o755)
		}
	}
}
