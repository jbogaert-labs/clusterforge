package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cfContext is het eigen cluster van ClusterForge met drie nodes.
func cfContext(t *testing.T, input map[string]any, node int) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest("clusterforge")
	if !ok {
		t.Fatal("geen template clusterforge")
	}
	in := map[string]any{"vip": "192.0.2.60", "db_vip": "192.0.2.61", "vrid": 70, "auth_pass": "geheim12", "db_password": "dbWachtwoord123"}
	for k, v := range input {
		in[k] = v
	}
	params, err := tpl.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "ClusterForge", Slug: "clusterforge", Environment: "prod"}}
	for i := 1; i <= 3; i++ {
		c.Nodes = append(c.Nodes, NodeInfo{Hostname: fmt.Sprintf("cf-%02d", i), Role: "node", Index: i,
			Address: fmt.Sprintf("192.0.2.%d", 61+i), Prefix: 24, Interface: "eth0"})
	}
	c.Node = &c.Nodes[node-1]
	return tpl, c
}

func TestRenderClusterForge(t *testing.T) {
	tpl, c := cfContext(t, nil, 1)
	// The store login (security review CF-04) is derived from the cluster
	// and its secrets, the same on every node.
	h := sha256.Sum256([]byte("clusterforge store login clusterforge dbWachtwoord123 geheim12"))
	storePW := hex.EncodeToString(h[:])
	if c.Params["nodes"] != 3 || c.Params["scanner"] != true || c.Params["vm_retention"] != "90d" || c.Params["sync_minutes"] != 5 {
		t.Fatalf("standaarden: %+v", c.Params)
	}
	files, services := npmFiles(t, tpl, c)
	for _, s := range services {
		if s == "cf-clusterforge" {
			t.Fatalf("cf-clusterforge mag geen service-stap krijgen: %v", services)
		}
	}
	for path, want := range map[string][]string{
		"/etc/cf-clusterforge/base.env": {"CF_DATABASE_URL=postgres://clusterforge:dbWachtwoord123@192.0.2.61:5432,127.0.0.1:5432/clusterforge?sslmode=disable&target_session_attrs=any&connect_timeout=3",
			"CF_NATS_ADVERTISE=192.0.2.60", "CF_VICTORIAMETRICS_URL=http://cf:" + storePW + "@127.0.0.1:8428",
			"CF_VICTORIAMETRICS_MIRRORS=http://cf:" + storePW + "@192.0.2.63:8428,http://cf:" + storePW + "@192.0.2.64:8428", "CF_SELF_CLUSTER=clusterforge",
			"CF_MASTER_KEY_FILE=/etc/clusterforge/master.key", "CF_HTTP_BIND=0.0.0.0"},
		"/opt/cf-clusterforge/compose.yaml": {"network_mode: host", "env_file: /etc/cf-clusterforge/server.env", `restart: "no"`,
			"/etc/cf-clusterforge/master.key:/etc/clusterforge/master.key:ro", "image: ${CF_IMAGE}-scanner", "cf-clusterforge-server"},
		"/opt/cf-clusterforge/vm.yaml":                   {"-retentionPeriod=90d", "-httpListenAddr=:8428", "/var/lib/cf-clusterforge/vm:/victoria-metrics-data", "-httpAuth.username=cf", "-httpAuth.password=" + storePW},
		"/etc/keepalived/keepalived.conf":                {"virtual_router_id 70", "192.0.2.60/24 dev eth0", "nopreempt", "include /etc/keepalived/conf.d/*.conf", `script "/usr/local/lib/clusterforge/clusterforge-ctl.sh check"`},
		"/etc/systemd/system/cf-clusterforge.service":    {"ExecStart=/usr/local/lib/clusterforge/clusterforge-ctl.sh up", "BindsTo=keepalived.service"},
		"/etc/systemd/system/cf-clusterforge-vm.service": {"WantedBy=multi-user.target", "vm.yaml"},
		"/usr/local/lib/clusterforge/clusterforge-ctl.sh": {"VIP='192.0.2.60'", "INDEX='1'", "SCANNER='1'", "PEERS='192.0.2.63 192.0.2.64 '",
			"{{.State.Running}}", "goose_db_version"},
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
	if strings.Contains(files["/etc/systemd/system/cf-clusterforge.service"], "WantedBy") {
		t.Error("cf-clusterforge mag niet enabled worden")
	}
	_, c2 := cfContext(t, map[string]any{"scanner": false}, 2)
	files2, _ := npmFiles(t, tpl, c2)
	if strings.Contains(files2["/opt/cf-clusterforge/compose.yaml"], "\n  scanner:") {
		t.Error("scanner zonder param")
	}
	if !strings.Contains(files2["/etc/cf-clusterforge/base.env"], "CF_VICTORIAMETRICS_MIRRORS=http://cf:"+storePW+"@192.0.2.62:8428,http://cf:"+storePW+"@192.0.2.64:8428") {
		t.Errorf("spiegels op node 2:\n%s", files2["/etc/cf-clusterforge/base.env"])
	}
	// Monitoring: the proxy, VictoriaLogs and the trends use the same login.
	_, c3 := cfContext(t, map[string]any{"monitoring": true}, 1)
	files3, _ := npmFiles(t, tpl, c3)
	for _, w := range []string{"http://cf:" + storePW + "@127.0.0.1:9428", "http://cf:" + storePW + "@127.0.0.1:8428", "-httpListenAddr=:9428\", \"-storageDataPath=/victoria-logs-data\", \"-httpAuth.username=cf\""} {
		if !strings.Contains(files3["/opt/cf-clusterforge/mon.yaml"], w) {
			t.Errorf("mon.yaml mist %q:\n%s", w, files3["/opt/cf-clusterforge/mon.yaml"])
		}
	}
	if !strings.Contains(files3["/etc/cf-clusterforge/base.env"], "CF_MON_TRENDS_URL=http://cf:"+storePW+"@127.0.0.1:8429") {
		t.Errorf("trends zonder login:\n%s", files3["/etc/cf-clusterforge/base.env"])
	}
	// store_login off: as before, no login anywhere.
	_, c4 := cfContext(t, map[string]any{"monitoring": true, "store_login": false}, 1)
	files4, _ := npmFiles(t, tpl, c4)
	for _, f := range []string{"/opt/cf-clusterforge/vm.yaml", "/opt/cf-clusterforge/mon.yaml", "/etc/cf-clusterforge/base.env"} {
		if strings.Contains(files4[f], storePW) || strings.Contains(files4[f], "httpAuth") {
			t.Errorf("%s met login zonder store_login:\n%s", f, files4[f])
		}
	}
	syncs, err := tpl.RenderSyncs(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(syncs) != 1 || syncs[0].Source != "/var/lib/cf-clusterforge/outgoing/" || syncs[0].Before != "/usr/local/lib/clusterforge/clusterforge-ctl.sh snapshot" ||
		syncs[0].Schedule != "*/5 * * * *" {
		t.Errorf("syncs: %+v", syncs)
	}
	if tpl.Database == nil || tpl.Database.Engine != "postgresql" {
		t.Error("geen PostgreSQL")
	}

	script := files["/usr/local/lib/clusterforge/clusterforge-ctl.sh"]
	p := filepath.Join(t.TempDir(), "clusterforge-ctl.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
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

// cfNode is een nagespeelde node: clusterforge-ctl.sh met eigen mappen en
// nep-commando's.
type cfNode struct {
	t                  *testing.T
	script, dir        string
	etc, state, backup string
}

func newCFNode(t *testing.T, node int) *cfNode {
	t.Helper()
	tpl, c := cfContext(t, nil, node)
	files, _ := npmFiles(t, tpl, c)
	dir := t.TempDir()
	n := &cfNode{t: t, script: filepath.Join(dir, "clusterforge-ctl.sh"), dir: dir,
		etc: filepath.Join(dir, "etc"), state: filepath.Join(dir, "state"), backup: filepath.Join(dir, "backups")}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{bin, n.etc, n.state + "/incoming", filepath.Join(dir, "opt")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(n.etc, "base.env"), []byte(files["/etc/cf-clusterforge/base.env"]), 0o600); err != nil {
		t.Fatal(err)
	}
	stubs := map[string]string{
		"ip":     `[ "$1" = neigh ] && exit 0; [ -f "$CF_TEST_DIR/vip" ] && echo "2: eth0    inet 192.0.2.60/24 scope global secondary eth0"; exit 0`,
		"arping": `exit 0`,
		"ping":   `exit 0`,
		"curl": `echo "curl $*" >> "$CF_TEST_DIR/curl.log"
case "$*" in *http_code*) if [ -f "$CF_TEST_DIR/healthy" ]; then echo 200; elif [ -f "$CF_TEST_DIR/responds" ]; then echo 503; else echo 000; fi; exit 0;; esac
[ -f "$CF_TEST_DIR/healthy" ]`,
		"logger":    `echo "logger $*" >> "$CF_TEST_DIR/log"`,
		"chown":     `exit 0`,
		"systemctl": `case "$1 $2" in "is-active --quiet") [ "$3" = cf-clusterforge ] && { [ -f "$CF_TEST_DIR/active" ]; exit $?; }; exit 0;; "is-failed --quiet") exit 1;; esac; echo "systemctl $*" >> "$CF_TEST_DIR/log"; exit 0`,
		"docker":    `echo "docker $*" >> "$CF_TEST_DIR/log"; exit 0`,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Het pad in het script vervangen: de nep-commando's eerst.
	s := strings.Replace(files["/usr/local/lib/clusterforge/clusterforge-ctl.sh"], "PATH=/usr/local/sbin", "PATH="+bin+":/usr/local/sbin", 1)
	if err := os.WriteFile(n.script, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *cfNode) run(args ...string) (string, error) {
	cmd := exec.Command(n.script, args...)
	cmd.Env = append(os.Environ(), "CF_TEST_DIR="+n.dir, "CF_CF_BASE="+filepath.Join(n.dir, "opt"), "CF_CF_ETC="+n.etc,
		"CF_CF_STATE="+n.state, "CF_CF_BACKUPS="+n.backup, "CF_CF_HASH="+filepath.Join(n.dir, "hash"), "CF_CF_UPDATING="+filepath.Join(n.dir, "updating"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (n *cfNode) touch(name string) {
	if err := os.WriteFile(filepath.Join(n.dir, name), nil, 0o644); err != nil {
		n.t.Fatal(err)
	}
}

func TestClusterForgeCtl(t *testing.T) {
	n1, n2 := newCFNode(t, 1), newCFNode(t, 2)
	// Vóór de verhuizing: node 1 mag het VIP houden, node 2 niet.
	if out, err := n1.run("check"); err != nil {
		t.Fatalf("check node 1 zonder data: %v\n%s", err, out)
	}
	if _, err := n2.run("check"); err == nil {
		t.Fatal("node 2 zonder hoofdsleutel mag het VIP niet nemen")
	}
	out, _ := n1.run("rol")
	if !strings.Contains(out, "index=1") || !strings.Contains(out, "vip=0") || !strings.Contains(out, "verhuisd=0") {
		t.Fatalf("rol: %s", out)
	}
	// Na de verhuizing op node 1: hoofdsleutel, image en instellingen.
	n1.touch("vip")
	n1.touch("active")
	must(t, os.WriteFile(filepath.Join(n1.etc, "master.key"), []byte("c2xldXRlbA==\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n1.etc, "image.env"), []byte("CF_IMAGE=ghcr.io/jonasz1996/clusterforge-server:abc1234\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n1.etc, "overgenomen.env"), []byte("CF_SECURE_COOKIES=false\nCF_NATS_ADVERTISE=192.0.2.153\nCF_TEST_WINDOW=zo 03:00-05:00\n"), 0o600))
	if out, err := n1.run("snapshot"); err != nil {
		t.Fatalf("snapshot: %v\n%s", err, out)
	}
	if out, err := n1.run("restart-if-changed"); err != nil {
		t.Fatalf("restart-if-changed: %v\n%s", err, out)
	}
	env, err := os.ReadFile(filepath.Join(n1.etc, "server.env"))
	must(t, err)
	// Het VIP van het cluster wint van het oude adres; de rest gaat mee.
	if !strings.Contains(string(env), "CF_SECURE_COOKIES=false") || !strings.Contains(string(env), "CF_NATS_ADVERTISE=192.0.2.60") ||
		strings.Contains(string(env), "192.0.2.153") || !strings.Contains(string(env), "CF_TEST_WINDOW=zo 03:00-05:00") {
		t.Fatalf("server.env:\n%s", env)
	}
	// De sync brengt de kopie naar node 2; die zet ze bij de start op zijn plaats.
	cp := exec.Command("cp", "-a", filepath.Join(n1.state, "outgoing")+"/.", filepath.Join(n2.state, "incoming"))
	if out, err := cp.CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	if out, err := n2.run("check"); err != nil {
		t.Fatalf("node 2 met een kopie: %v\n%s", err, out)
	}
	n2.touch("vip")
	out, err = n2.run("up")
	if err != nil {
		t.Fatalf("up op node 2: %v\n%s", err, out)
	}
	key, _ := os.ReadFile(filepath.Join(n2.etc, "master.key"))
	img, _ := os.ReadFile(filepath.Join(n2.etc, "image.env"))
	if strings.TrimSpace(string(key)) != "c2xldXRlbA==" || !strings.Contains(string(img), ":abc1234") {
		t.Fatalf("node 2 kreeg de kopie niet: %q %q\n%s", key, img, out)
	}
	log, _ := os.ReadFile(filepath.Join(n2.dir, "log"))
	if !strings.Contains(string(log), "compose -p cf-clusterforge") || !strings.Contains(string(log), "up --no-build") {
		t.Fatalf("up startte compose niet:\n%s", log)
	}
	// Een nieuw image zetten op een node zonder server.
	n3 := newCFNode(t, 3)
	cp = exec.Command("cp", "-a", filepath.Join(n1.state, "outgoing")+"/.", filepath.Join(n3.state, "incoming"))
	must(t, cp.Run())
	if out, err := n3.run("set-image", "ghcr.io/jonasz1996/clusterforge-server:def5678"); err != nil {
		t.Fatalf("set-image: %v\n%s", err, out)
	}
	img, _ = os.ReadFile(filepath.Join(n3.etc, "image.env"))
	if !strings.Contains(string(img), ":def5678") {
		t.Fatalf("image.env: %s", img)
	}
	if _, err := n3.run("set-image", "geen image"); err == nil {
		t.Fatal("ongeldig image aanvaard")
	}
	// Een oudere kopie overschrijft het nieuwe image niet.
	if _, err := n3.run("up"); err != nil {
		t.Fatal(err)
	}
	img, _ = os.ReadFile(filepath.Join(n3.etc, "image.env"))
	if !strings.Contains(string(img), ":def5678") {
		t.Fatalf("de oudere kopie zette het image terug: %s", img)
	}
}

// TestClusterForgeCheckFast (HA 6/12, punt 3): de check van keepalived
// vraagt de health met schrijftest binnen 2 s; antwoordt een server die al
// gezond was niet meer (vastgelopen host, database die niet schrijft), dan
// faalt elke check meteen, zodat keepalived (fall 3, elke seconde) het VIP
// binnen enkele seconden weghaalt. Een net gestarte server krijgt
// opstarttijd.
func TestClusterForgeCheckFast(t *testing.T) {
	n := newCFNode(t, 1)
	n.touch("vip")
	n.touch("active")
	must(t, os.WriteFile(filepath.Join(n.etc, "master.key"), []byte("c2xldXRlbA==\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n.etc, "image.env"), []byte("CF_IMAGE=ghcr.io/jonasz1996/clusterforge-server:abc1234\n"), 0o600))
	// Net gestart en nog niet gezond: binnen de opstarttijd geen fout.
	must(t, os.WriteFile(filepath.Join(n.state, "started"), []byte(strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o644))
	if out, err := n.run("check"); err != nil {
		t.Fatalf("net gestart: %v\n%s", err, out)
	}
	// Gezond: de check vraagt de schrijftest met een korte grens, en de
	// opstarttijd is voorbij.
	n.touch("healthy")
	if out, err := n.run("check"); err != nil {
		t.Fatalf("gezond: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(filepath.Join(n.dir, "curl.log"))
	if !strings.Contains(string(calls), "-m 2") || !strings.Contains(string(calls), "/api/v1/health?write=true") {
		t.Fatalf("curl: %s", calls)
	}
	if _, err := os.Stat(filepath.Join(n.state, "started")); !os.IsNotExist(err) {
		t.Fatal("na de eerste gezonde check telt de opstarttijd nog")
	}
	// Vastgelopen: elke check faalt meteen (niet pas na 5 keer).
	must(t, os.Remove(filepath.Join(n.dir, "healthy")))
	for i := range 3 {
		if _, err := n.run("check"); err == nil {
			t.Fatalf("check %d gaf 0 terwijl de server niet antwoordt", i+1)
		}
	}
	log, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	if strings.Count(string(log), "geeft deze node het VIP af") != 1 {
		t.Errorf("logboek: %s", log)
	}
	// keepalived.conf: elke seconde, fall 3.
	tpl, c := cfContext(t, nil, 1)
	files, _ := npmFiles(t, tpl, c)
	conf := files["/etc/keepalived/keepalived.conf"]
	for _, want := range []string{"interval 1", "timeout 3", "fall 3"} {
		if !strings.Contains(conf, want) {
			t.Errorf("keepalived.conf mist %q", want)
		}
	}
}

// TestClusterForgePullGrace (test 19/12): een node die het VIP krijgt zonder
// het image, haalt het eerst. Tijdens die pull is de server nog niet actief;
// de check mag dat niet als ongezond tellen, anders stopt keepalived de
// server en breekt de pull af (lus zonder einde).
func TestClusterForgePullGrace(t *testing.T) {
	n := newCFNode(t, 1)
	n.touch("vip")
	n.touch("active")
	must(t, os.WriteFile(filepath.Join(n.etc, "master.key"), []byte("c2xldXRlbA==\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n.etc, "image.env"), []byte("CF_IMAGE=ghcr.io/jbogaert-labs/clusterforge-server:v0.14.0\n"), 0o600))
	// docker zonder het image: up moet het halen en het merkteken staat er dan al.
	must(t, os.WriteFile(filepath.Join(n.dir, "bin", "docker"), []byte(`#!/bin/sh
[ "$1 $2" = "image inspect" ] && exit 1
[ "$1" = pull ] && [ -s "$CF_CF_STATE/pulling" ] && echo "pull met merkteken" >> "$CF_TEST_DIR/log"
echo "docker $*" >> "$CF_TEST_DIR/log"
exit 0
`), 0o755))
	if out, err := n.run("up"); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	log, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	if !strings.Contains(string(log), "pull met merkteken") {
		t.Fatalf("pull zonder merkteken:\n%s", log)
	}
	if _, err := os.Stat(filepath.Join(n.state, "pulling")); !os.IsNotExist(err) {
		t.Fatal("het merkteken bleef staan na up")
	}
	must(t, os.Remove(filepath.Join(n.state, "started")))
	// Pull bezig: de server antwoordt niet, maar de check slaagt.
	now := time.Now().Unix()
	must(t, os.WriteFile(filepath.Join(n.state, "pulling"), []byte(strconv.FormatInt(now, 10)+"\n"), 0o644))
	for range 4 {
		if out, err := n.run("check"); err != nil {
			t.Fatalf("check tijdens de pull: %v\n%s", err, out)
		}
	}
	// Een oud merkteken (afgebroken up) telt niet meer.
	must(t, os.WriteFile(filepath.Join(n.state, "pulling"), []byte(strconv.FormatInt(now-1000, 10)+"\n"), 0o644))
	if _, err := n.run("check"); err == nil {
		t.Fatal("check met een oud merkteken slaagde")
	}
}

// TestClusterForgeSwitchover (test 19/12): bij een Patroni-switchover kan de
// server even niet schrijven. Antwoordt hij zelf wel, dan houdt deze node
// het VIP tot DB_GRACE; antwoordt hij niet, dan telt elke check meteen.
func TestClusterForgeSwitchover(t *testing.T) {
	n := newCFNode(t, 1)
	n.touch("vip")
	n.touch("active")
	must(t, os.WriteFile(filepath.Join(n.etc, "master.key"), []byte("c2xldXRlbA==\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n.etc, "image.env"), []byte("CF_IMAGE=ghcr.io/jbogaert-labs/clusterforge-server:v0.14.0\n"), 0o600))
	n.touch("responds")
	for i := range 5 {
		if out, err := n.run("check"); err != nil {
			t.Fatalf("check %d tijdens de switchover: %v\n%s", i+1, err, out)
		}
	}
	// Langer dan DB_GRACE: dan toch het VIP afgeven.
	old := strconv.FormatInt(time.Now().Unix()-60, 10)
	must(t, os.WriteFile(filepath.Join(n.state, "dbfail"), []byte(old+"\n"), 0o644))
	if _, err := n.run("check"); err == nil {
		t.Fatal("check na DB_GRACE slaagde")
	}
	// Weer gezond: de teller is weg.
	n.touch("healthy")
	if out, err := n.run("check"); err != nil {
		t.Fatalf("gezond: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(n.state, "dbfail")); !os.IsNotExist(err) {
		t.Fatal("dbfail bleef staan")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Incident 6/12: een standby moet klaarstaan. De check op een standby roept
// docker hoogstens eens per minuut aan; klaar wist een gefaalde
// cf-clusterforge en meldt wat een overname zou tegenhouden.
func TestClusterForgeStandbyReady(t *testing.T) {
	n := newCFNode(t, 2)
	must(t, os.WriteFile(filepath.Join(n.dir, "bin", "systemctl"), []byte(`#!/bin/sh
case "$1 $2" in
"is-active --quiet") [ "$3" = cf-clusterforge ] && { [ -f "$CF_TEST_DIR/active" ]; exit $?; }; exit 0;;
"is-failed --quiet") [ -f "$CF_TEST_DIR/failed" ]; exit $?;;
esac
[ "$1" = reset-failed ] && rm -f "$CF_TEST_DIR/failed"
echo "systemctl $*" >> "$CF_TEST_DIR/log"; exit 0
`), 0o755))
	must(t, os.WriteFile(filepath.Join(n.dir, "bin", "docker"), []byte(`#!/bin/sh
echo "docker $*" >> "$CF_TEST_DIR/log"
[ "$1 $2" = "image inspect" ] && [ -f "$CF_TEST_DIR/noimage" ] && exit 1
exit 0
`), 0o755))
	must(t, os.WriteFile(filepath.Join(n.etc, "master.key"), []byte("c2xldXRlbA==\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(n.etc, "image.env"), []byte("CF_IMAGE=ghcr.io/jonasz1996/clusterforge-server:abc1234\n"), 0o600))
	for range 3 {
		if out, err := n.run("check"); err != nil {
			t.Fatalf("standby-check: %v\n%s", err, out)
		}
	}
	log, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	if c := strings.Count(string(log), "docker inspect"); c > 1 {
		t.Fatalf("docker inspect %d keer in 3 checks:\n%s", c, log)
	}
	out, err := n.run("klaar")
	if err != nil || !strings.Contains(out, "klaar=1") || !strings.Contains(out, "vip=0") || !strings.Contains(out, "mem_mb=") {
		t.Fatalf("klaar: %v\n%s", err, out)
	}
	// Gefaald en zonder image: gewist, en niet klaar met een reden.
	n.touch("failed")
	n.touch("noimage")
	out, _ = n.run("klaar")
	if !strings.Contains(out, "klaar=0") || !strings.Contains(out, "image ghcr.io/jonasz1996/clusterforge-server:abc1234 staat hier niet") ||
		!strings.Contains(out, "hersteld=cf-clusterforge stond op failed; gewist") {
		t.Fatalf("klaar: %s", out)
	}
	if _, err := os.Stat(filepath.Join(n.dir, "failed")); !os.IsNotExist(err) {
		t.Fatal("failed niet gewist")
	}
	// Zonder hoofdsleutel: de check faalt (FAULT), en klaar zegt het.
	must(t, os.Remove(filepath.Join(n.etc, "master.key")))
	out, _ = n.run("klaar")
	if !strings.Contains(out, "geen hoofdsleutel") || !strings.Contains(out, "FAULT") {
		t.Fatalf("klaar zonder sleutel: %s", out)
	}
	// keepalived komt vanzelf terug en het journal blijft begrensd.
	tpl, c := cfContext(t, nil, 2)
	files, _ := npmFiles(t, tpl, c)
	if d := files["/etc/systemd/system/keepalived.service.d/cf-clusterforge.conf"]; !strings.Contains(d, "Restart=always") || !strings.Contains(d, "OOMScoreAdjust=-900") {
		t.Fatalf("keepalived drop-in: %q", d)
	}
	if j := files["/etc/systemd/journald.conf.d/cf-clusterforge.conf"]; !strings.Contains(j, "RuntimeMaxUse=32M") {
		t.Fatalf("journald: %q", j)
	}
}

// Plugin monitoring: with the parameter monitoring every node runs a proxy
// that connects to NATS on the VIP, and VictoriaLogs.
func TestRenderClusterForgeMonitoring(t *testing.T) {
	tpl, c := cfContext(t, map[string]any{"monitoring": true}, 2)
	files, _ := npmFiles(t, tpl, c)
	for path, want := range map[string][]string{
		"/opt/cf-clusterforge/mon.yaml": {`command: ["monproxy"]`, `CF_MON_NATS_URL: "tls://192.0.2.60:4222"`, `CF_MON_PROXY_NAME: "cf-02"`,
			"env_file: /etc/cf-clusterforge/base.env", `CF_DATABASE_URL: ""`, "victoriametrics/victoria-logs:", "-retention.maxDiskSpaceUsageBytes=15GiB"},
		"/etc/systemd/system/cf-clusterforge-mon.service": {"ExecStartPre=/usr/bin/test -s /etc/cf-clusterforge/image.env", "mon.yaml",
			`"$CF_IMAGE" monproxy-bootstrap /var/lib/cf-monproxy`,
			"iptables -t nat -A PREROUTING -p udp --dport 162 -m comment --comment cf-snmptrap -j REDIRECT --to-ports 10162", "ip6tables -t nat -D PREROUTING"},
	} {
		for _, w := range want {
			if !strings.Contains(files[path], w) {
				t.Errorf("%s mist %q:\n%s", path, w, files[path])
			}
		}
	}
	steps, err := tpl.Steps("node", c)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range steps {
		if s.Command != nil && strings.HasPrefix(s.Title, "Monitoringproxy") {
			found = true
			if !strings.Contains(s.Command.Run, "if [ -n '1' ]") {
				t.Errorf("monitoring aan, maar: %s", s.Command.Run)
			}
		}
	}
	if !found {
		t.Error("geen stap voor de monitoringproxy")
	}
	_, off := cfContext(t, nil, 1)
	if off.Params["monitoring"] != false {
		t.Errorf("monitoring staat standaard aan: %v", off.Params["monitoring"])
	}
}

// Restoring a dump only runs on the VIP node of a cluster in use, with a
// dump that is there.
func TestClusterForgeRestoreGuards(t *testing.T) {
	n := newCFNode(t, 1)
	dump := filepath.Join(n.dir, "cf.dump")
	refuse := func(want string, args ...string) {
		t.Helper()
		out, err := n.run(append([]string{"terugzetten"}, args...)...)
		if err == nil || !strings.Contains(out, want) {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	refuse("gebruik")
	refuse("gebruik", dump)
	must(t, os.WriteFile(dump, []byte("x"), 0o600))
	refuse("VIP", dump)
	n.touch("vip")
	refuse("nog geen ClusterForge", dump)
	if log, _ := os.ReadFile(filepath.Join(n.dir, "log")); strings.Contains(string(log), "stop") {
		t.Fatalf("the server was stopped:\n%s", log)
	}
}
