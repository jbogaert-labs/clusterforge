package templates

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// ctSecret is de sleutel van de oude cssthema in de tests; hij mag nooit in
// de uitvoer van een opdracht staan.
const ctSecret = "OudeSleutel-van-cssthema-0123456789abcdefghijklmnop"

// ctContext is een cluster van drie cssthema-nodes.
func ctContext(t *testing.T, input map[string]any) (*Template, Context) {
	t.Helper()
	tpl, ok := Latest("cssthema")
	if !ok {
		t.Fatal("geen template cssthema")
	}
	in := map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "vrid": 64, "auth_pass": "geheim12",
		"db_password": "Wachtwoord-123", "secret_key": "sleutel-van-de-template-1234567890-abcdefghijk"}
	for k, v := range input {
		in[k] = v
	}
	params, err := tpl.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "cssthema", Slug: "cssthema", Environment: "prod"}}
	for i, a := range []int{154, 155, 156} {
		c.Nodes = append(c.Nodes, NodeInfo{Hostname: fmt.Sprintf("ct-%02d", i+1), Role: "node", Index: i + 1,
			Address: fmt.Sprintf("192.0.2.%d", a), Prefix: 24, Interface: "eth0"})
	}
	c.Node = &c.Nodes[0]
	return tpl, c
}

const (
	ctCtl  = "/usr/local/lib/clusterforge/cssthema-ctl.sh"
	ctBase = "/etc/cf-cssthema/base.env"
)

// Aanmelden als parameter; behouden schrijft niets.
func TestRenderCssthemaAanmelden(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	if strings.Contains(files[ctBase], "AUTH_MODE") {
		t.Errorf("behouden schrijft AUTH_MODE:\n%s", files[ctBase])
	}
	tpl, c = ctContext(t, map[string]any{"auth_mode": "oidc", "oidc_issuer": "https://auth.example.be/application/o/cssthema/",
		"oidc_client_id": "abc", "oidc_client_secret": "geheim-van-authentik", "oidc_admin_groups": "cf-admins,beheer"})
	files, _ = npmFiles(t, tpl, c)
	for _, w := range []string{"AUTH_MODE=oidc", "OIDC_ISSUER=https://auth.example.be/application/o/cssthema/", "OIDC_CLIENT_ID=abc",
		"OIDC_CLIENT_SECRET=geheim-van-authentik", "OIDC_ADMIN_GROUPS=cf-admins,beheer"} {
		if !strings.Contains(files[ctBase], w) {
			t.Errorf("base.env mist %q:\n%s", w, files[ctBase])
		}
	}
	if strings.Contains(files[ctBase], "OIDC_VIEWER_GROUPS") {
		t.Errorf("lege groepen geschreven:\n%s", files[ctBase])
	}
	if strings.Contains(files[ctBase], "NTFY_") {
		t.Errorf("ntfy uit schrijft NTFY_*:\n%s", files[ctBase])
	}
	tpl, c = ctContext(t, map[string]any{"ntfy": true, "ntfy_token": "tk_echt"})
	files, _ = npmFiles(t, tpl, c)
	for _, w := range []string{"NTFY_URL=http://ntfy.home.arpa\n", "NTFY_TOPIC=cssthema\n", "NTFY_TOKEN=tk_echt\n"} {
		if !strings.Contains(files[ctBase], w) {
			t.Errorf("base.env mist %q:\n%s", w, files[ctBase])
		}
	}
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "auth_mode": "ldap"}); err == nil {
		t.Error("auth_mode ldap aanvaard")
	}
}

func TestRenderCssthema(t *testing.T) {
	tpl, c := ctContext(t, nil)
	if c.Params["nodes"] != 3 || c.Params["version"] != "v0.10.1" || c.Params["nieuw"] != false || tpl.Failback {
		t.Fatalf("standaarden: %+v failback %v", c.Params, tpl.Failback)
	}
	files, services := npmFiles(t, tpl, c)
	for path, want := range map[string][]string{
		ctBase: {"POSTGRES_HOST=192.0.2.161", "POSTGRES_PORT=5432", "POSTGRES_USER=cssthema", "POSTGRES_PASSWORD=Wachtwoord-123",
			"POSTGRES_DB=cssthema", "REDIS_URL=redis://localhost:6379/0"},
		"/etc/keepalived/keepalived.conf": {"virtual_router_id 64", "192.0.2.160/24 dev eth0", "nopreempt", "priority 150", "chk_cssthema",
			"unicast_peer {\n        192.0.2.155\n        192.0.2.156\n    }", "include /etc/keepalived/conf.d/*.conf",
			`notify_master "/usr/local/lib/clusterforge/cssthema-ctl.sh master"`, `notify_fault "/usr/local/lib/clusterforge/cssthema-ctl.sh vip-weg"`},
		"/etc/systemd/system/cf-cssthema-api.service": {"ExecStartPre=+/usr/local/lib/clusterforge/cssthema-ctl.sh voorstart",
			"alembic upgrade head", "EnvironmentFile=-/etc/cf-cssthema/cssthema.env", "Restart=always", "User=cssthema",
			"uvicorn cssthema.main:app --host 127.0.0.1 --port 8000",
			"ExecStartPost=+/usr/local/lib/clusterforge/cssthema-ctl.sh worker-start"},
		// Testronde 14/12: demodata ook op een cluster.
		"/usr/local/sbin/cssthema-demo": {`exec "$VENV/bin/cssthema-demo" "$@"`, "/etc/cf-cssthema/cssthema.env"},
		"/etc/systemd/system/cf-cssthema-worker.service": {"ExecCondition=+/usr/local/lib/clusterforge/cssthema-ctl.sh worker-mag",
			"arq cssthema.worker.WorkerSettings", "PartOf=cf-cssthema-api.service", "Restart=always"},
		"/etc/systemd/system/cf-cssthema-backup.timer":   {"OnCalendar=*-*-* 03:25"},
		"/etc/systemd/system/cf-cssthema-backup.service": {"cssthema-ctl.sh backup"},
		ctCtl: {"VIP='192.0.2.160'", "DB_VIP='192.0.2.161'", "INDEX='1'", "VERSION='v0.10.1'", "REPO=https://github.com/jbogaert-labs/cssthema.git", "NIEUW='false'", "PEERS='192.0.2.155 192.0.2.156 '"},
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
	// De worker is nooit enabled: keepalived start hem op de VIP-node.
	if strings.Contains(files["/etc/systemd/system/cf-cssthema-worker.service"], "[Install]") {
		t.Error("cf-cssthema-worker heeft een [Install]")
	}
	// Bij een overname staat geen sleutel van de template in base.env, en
	// nooit een geheim in een script of de keepalived-config.
	if strings.Contains(files[ctBase], "SECRET_KEY") {
		t.Errorf("base.env bij een overname bevat een sleutel:\n%s", files[ctBase])
	}
	for p, body := range files {
		if p != ctBase && (strings.Contains(body, "sleutel-van-de-template") || strings.Contains(body, "Wachtwoord-123")) {
			t.Errorf("%s bevat een geheim", p)
		}
	}
	for _, s := range services {
		if strings.HasPrefix(s, "cf-cssthema") {
			t.Errorf("%s hoort geen service-stap te hebben: %v", s, services)
		}
	}

	// Een nieuw cluster: sleutel en hostnamen in base.env.
	tplN, cN := ctContext(t, map[string]any{"nieuw": true, "dashboard_host": "cssthema.example.be",
		"public_base_url": "https://css.example.be", "trusted_proxies": "192.0.2.10", "http_toegang": "192.0.2.0/24,198.51.100.7",
		"real_ip_proxies": "192.0.2.21,192.0.2.22"})
	filesN, _ := npmFiles(t, tplN, cN)
	for _, w := range []string{"SECRET_KEY=sleutel-van-de-template", "DASHBOARD_HOST=cssthema.example.be",
		"PUBLIC_BASE_URL=https://css.example.be", "TRUSTED_PROXIES=192.0.2.10", "HTTP_ALLOW_FROM=192.0.2.0/24,198.51.100.7",
		"REAL_IP_PROXIES=192.0.2.21,192.0.2.22",
		// Bug 14/12: behouden betekent niets in een nieuw cluster.
		"AUTH_MODE=lokaal"} {
		if !strings.Contains(filesN[ctBase], w) {
			t.Errorf("nieuw cluster: base.env mist %q:\n%s", w, filesN[ctBase])
		}
	}

	if _, c := ctContext(t, nil); strings.Contains(func() map[string]string { f, _ := npmFiles(t, tpl, c); return f }()[ctBase], "AUTH_MODE") {
		t.Error("overname met behouden: AUTH_MODE in base.env")
	}
	// Zonder real_ip_proxies geen REAL_IP_PROXIES in base.env: de overgenomen
	// waarde of de losse adressen uit TRUSTED_PROXIES blijven gelden.
	if strings.Contains(files[ctBase], "REAL_IP_PROXIES") {
		t.Errorf("base.env zonder parameter bevat REAL_IP_PROXIES:\n%s", files[ctBase])
	}
	// Alleen losse adressen: een netwerk kan de header vervalsen.
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "real_ip_proxies": "192.0.2.0/24"}); err == nil {
		t.Error("real_ip_proxies met een netwerk aanvaard")
	}
	// Bug 14/12: een nieuw cluster zonder trusted_proxies weigert elk verzoek.
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "nieuw": true}); err == nil ||
		!strings.Contains(err.Error(), "verplicht als Nieuw cluster") {
		t.Errorf("nieuw zonder trusted_proxies: %v", err)
	}
	// Test 19/12: zonder dashboard_host of public_base_url bleef node 1 van
	// een nieuw cluster hangen; de wizard weigert het nu meteen.
	full := map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "nieuw": true, "trusted_proxies": "192.0.2.10",
		"dashboard_host": "cssthema.example.be", "public_base_url": "https://css.example.be"}
	if _, err := tpl.Validate(full); err != nil {
		t.Errorf("nieuw met alles: %v", err)
	}
	for _, leeg := range []string{"dashboard_host", "public_base_url"} {
		in := maps.Clone(full)
		delete(in, leeg)
		if _, err := tpl.Validate(in); err == nil || !strings.Contains(err.Error(), "verplicht als Nieuw cluster") {
			t.Errorf("nieuw zonder %s: %v", leeg, err)
		}
	}
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161"}); err != nil {
		t.Errorf("overname zonder hostnamen: %v", err)
	}

	for _, bad := range []map[string]any{{"nodes": 2}, {"version": "main; rm -rf /"}, {"public_base_url": "javascript:alert(1)"},
		{"trusted_proxies": "1.2.3.4; rm"}, {"dashboard_host": "Host met spatie"}} {
		in := map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161"}
		for k, v := range bad {
			in[k] = v
		}
		if _, err := tpl.Validate(in); err == nil {
			t.Errorf("aanvaard: %v", bad)
		}
	}

	if tpl.Database == nil || tpl.Database.Engine != "postgresql" || tpl.Database.Role != "node" {
		t.Fatalf("database: %+v", tpl.Database)
	}
	steps, err := tpl.RenderDBSteps(c)
	if err != nil || len(steps) != 1 || steps[0].User != "cssthema" || steps[0].GrantOn != "cssthema" || steps[0].Password != "Wachtwoord-123" {
		t.Errorf("database-instructies: %+v %v", steps, err)
	}
	syncs, err := tpl.RenderSyncs(c)
	if err != nil || len(syncs) != 2 {
		t.Fatalf("syncs: %+v %v", syncs, err)
	}
	if s := syncs[0]; s.Source != "/opt/cf-cssthema/files/" || s.Delete {
		t.Errorf("sync instellingen: %+v", s)
	}
	if s := syncs[1]; s.Source != "/var/lib/cssthema/" || s.Delete || len(s.Exclude) != 1 || s.Exclude[0] != "/geinstalleerde-commit" {
		t.Errorf("sync bestanden: %+v", s)
	}

	c.Node = &c.Nodes[2]
	files3, _ := npmFiles(t, tpl, c)
	if !strings.Contains(files3["/etc/keepalived/keepalived.conf"], "priority 130") || !strings.Contains(files3[ctCtl], "INDEX='3'") {
		t.Error("node 3")
	}

	if _, err := exec.LookPath("shellcheck"); err == nil {
		p := filepath.Join(t.TempDir(), "cssthema-ctl.sh")
		if err := os.WriteFile(p, []byte(files[ctCtl]), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("shellcheck", "-s", "sh", "-S", "warning", p).CombinedOutput(); err != nil {
			t.Errorf("shellcheck:\n%s", out)
		}
	}
}

var ctPrefix = fmt.Sprintf("cf_ct%d_", os.Getpid())

func ctn(s string) string { return strings.ReplaceAll(s, "cf_ct_", ctPrefix) }

// ctNode is node 1 met de oude cssthema erop, nagespeeld: cssthema-ctl.sh
// met eigen mappen, gestubde systemctl/curl en de echte
// psql/pg_dump/pg_restore tegen een testdatabase.
type ctNode struct {
	t   *testing.T
	dir string
	env []string
}

func newCTNode(t *testing.T, ctl, baseEnv, oudEnv, commit, oudDB string, oudPort uint16) *ctNode {
	t.Helper()
	dir := t.TempDir()
	n := &ctNode{t: t, dir: dir}
	bin := filepath.Join(dir, "bin")
	stubs := map[string]string{
		"ip":       `exit 0`,
		"hostname": `echo jbogaertcssthema`,
		// Met -w (de keepalived-check) een body en de statuscode zoals nginx
		// ze geeft; anders alleen gezond of niet (curl -f).
		"curl": `case "$*" in
*http_code*)
  if [ -f "$CF_TEST_DIR/gezond" ]; then printf '{"status":"ok"}\n200'
  elif [ -f "$CF_TEST_DIR/readyz" ]; then cat "$CF_TEST_DIR/readyz"
  else exit 7; fi ;;
*) [ -f "$CF_TEST_DIR/gezond" ] ;;
esac`,
		"nginx":     `exit 0`,
		"redis-cli": `echo "redis-cli $*" >> "$CF_TEST_DIR/log"`,
		// Na voorbereiden: alleen het hernoemde cluster van de oude cssthema.
		"pg_lsclusters": `echo "17 cssthemaoud 5433 online postgres /var/lib/postgresql/17/cssthemaoud /var/log/postgresql/x.log"`,
		"pg_ctlcluster": `echo "pg_ctlcluster $*" >> "$CF_TEST_DIR/log"`,
		// De oude cssthema is "actief" zolang $CF_TEST_DIR/oud-actief bestaat.
		"systemctl": `echo "systemctl $*" >> "$CF_TEST_DIR/log"
case "$*" in
"is-active --quiet cssthema-api cssthema-worker"|"is-enabled --quiet cssthema-api") [ -f "$CF_TEST_DIR/oud-actief" ] ;;
"disable --now cssthema-api cssthema-worker") rm -f "$CF_TEST_DIR/oud-actief" ;;
"is-active --quiet cf-cssthema-worker") [ ! -f "$CF_TEST_DIR/worker-uit" ] ;;
"enable --now cssthema-api cssthema-worker") touch "$CF_TEST_DIR/oud-actief" ;;
*) exit 0 ;;
esac`,
	}
	for cmd, body := range stubs {
		write(t, map[string]string{filepath.Join(bin, cmd): "#!/bin/sh\n" + body + "\n"})
		if err := os.Chmod(filepath.Join(bin, cmd), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	code := filepath.Join(dir, "code")
	write(t, map[string]string{
		filepath.Join(dir, "cssthema-ctl.sh"):                                  ctl,
		filepath.Join(dir, "etc", "base.env"):                                  baseEnv,
		filepath.Join(dir, "oud", "cssthema.env"):                              oudEnv,
		filepath.Join(dir, "oud", "cssthema-api.service"):                      "[Service]\n",
		filepath.Join(dir, "user_clusters"):                                    "# cf-cssthema: standaard Patroni op 5432, niet cssthemaoud\n* * 17 /var/run/postgresql:5432 *\n",
		filepath.Join(dir, "state", "gebouwd"):                                 "main " + commit + "\n",
		filepath.Join(dir, "data", "geinstalleerde-commit"):                    commit + "\n",
		filepath.Join(code, "backend/migrations/versions/0007_host_checks.py"): "revision: str = \"0007\"\n",
		filepath.Join(dir, "runtime", "venv/bin/uvicorn"):                      "",
		filepath.Join(dir, "oud-actief"):                                       "",
	})
	if err := os.Chmod(filepath.Join(dir, "runtime", "venv/bin/uvicorn"), 0o755); err != nil {
		t.Fatal(err)
	}
	n.env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "CF_TEST_DIR=" + dir, "CF_CT_TEST=1",
		"CF_CT_BASE=" + filepath.Join(dir, "opt"), "CF_CT_STATE=" + filepath.Join(dir, "state"), "CF_CT_ETC=" + filepath.Join(dir, "etc"),
		"CF_CT_DATA=" + filepath.Join(dir, "data"), "CF_CT_CODE=" + code, "CF_CT_RUNTIME=" + filepath.Join(dir, "runtime"),
		"CF_CT_BACKUPS=" + filepath.Join(dir, "backups"), "CF_CT_OUD_BACKUPS=" + filepath.Join(dir, "oud", "backups"),
		"CF_CT_RUN=" + filepath.Join(dir, "run"), "CF_CT_NGINX=" + filepath.Join(dir, "nginx"),
		"CF_CT_OUD_ENV=" + filepath.Join(dir, "oud", "cssthema.env"), "CF_CT_OUD_UNIT=" + filepath.Join(dir, "oud", "cssthema-api.service"),
		"CF_CT_OUD_DB=" + oudDB, "CF_CT_OUD_PORT_NEW=" + fmt.Sprint(oudPort), "CF_CT_USER_CLUSTERS=" + filepath.Join(dir, "user_clusters"),
		"CF_CT_SLEEP=0", "CF_CT_WAIT=2", "CF_CT_MD5_MAX=100000"}
	return n
}

func (n *ctNode) run(args ...string) (string, error) {
	n.t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{filepath.Join(n.dir, "cssthema-ctl.sh")}, args...)...)
	cmd.Env = append(os.Environ(), n.env...)
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), ctSecret) {
		n.t.Errorf("de sleutel staat in de uitvoer van %v", args)
	}
	return string(out), err
}

// TestCssthemaWorkerBijsturen: miste master of de api-start de worker
// (database even weg), dan zet de keepalived-check hem op de VIP-node terug,
// hoogstens eens per pauze.
func TestCssthemaWorkerBijsturen(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newCTNode(t, files[ctCtl], files[ctBase], "SECRET_KEY="+ctSecret+"\n", "abc123", "cssthema", 5433)
	if err := os.Remove(filepath.Join(n.dir, "oud-actief")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(n.dir, "bin")
	write(t, map[string]string{
		filepath.Join(n.dir, "etc", "cssthema.env"): "SECRET_KEY=x\n",
		filepath.Join(bin, "psql"):                  "#!/bin/sh\n[ -f \"$CF_TEST_DIR/db-weg\" ] && exit 2\necho 'cf-cssthema key=k ready=1'\n",
		filepath.Join(bin, "systemctl"): `#!/bin/sh
echo "systemctl $*" >> "$CF_TEST_DIR/log"
case "$*" in
"is-active --quiet cf-cssthema-worker") [ -f "$CF_TEST_DIR/worker-actief" ] ;;
"start --no-block cf-cssthema-worker") touch "$CF_TEST_DIR/worker-actief" ;;
"is-enabled --quiet cssthema-api") exit 1 ;;
*) exit 0 ;;
esac
`,
	})
	for _, f := range []string{"psql", "systemctl"} {
		if err := os.Chmod(filepath.Join(bin, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := func() string {
		b, _ := os.ReadFile(filepath.Join(n.dir, "log"))
		_ = os.Remove(filepath.Join(n.dir, "log"))
		return string(b)
	}
	actief := func() bool { return n.exists("worker-actief") }

	write(t, map[string]string{filepath.Join(n.dir, "db-weg"): ""})
	if _, err := n.run("master"); err != nil || actief() {
		t.Fatalf("master zonder database startte de worker toch:\n%s", log())
	}
	if _, err := n.run("worker-bijsturen"); err != nil || actief() {
		t.Fatalf("bijsturen zonder database:\n%s", log())
	}
	_ = os.Remove(filepath.Join(n.dir, "db-weg"))
	if _, err := n.run("worker-bijsturen"); err != nil || actief() {
		t.Fatalf("bijsturen binnen de pauze probeerde opnieuw:\n%s", log())
	}
	n.env = append(n.env, "CF_CT_WORKER_PAUZE=0")
	if out, err := n.run("worker-bijsturen"); err != nil || !actief() {
		t.Fatalf("bijsturen na de pauze: %v %s\n%s", err, out, log())
	}
	log()
	if _, err := n.run("worker-bijsturen"); err != nil || strings.Contains(log(), "start") {
		t.Fatal("bijsturen startte een draaiende worker opnieuw")
	}
	// check blijft gezond antwoorden en stuurt op de achtergrond bij.
	_ = os.Remove(filepath.Join(n.dir, "worker-actief"))
	write(t, map[string]string{filepath.Join(n.dir, "gezond"): ""})
	if out, err := n.run("check"); err != nil {
		t.Fatalf("check: %v %s", err, out)
	}
	for i := 0; i < 50 && !actief(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !actief() {
		t.Fatalf("check zette de worker niet terug:\n%s", log())
	}
}

// TestCssthemaCheckDatabaseHapert (pentest 13/12): hapert alleen de gedeelde
// database (Patroni-wissel), dan blijft de check gezond, zodat het VIP niet
// op elke node tegelijk verdwijnt. Een api die niet antwoordt of een lokale
// Redis die weg is, geeft het VIP wel af.
func TestCssthemaCheckDatabaseHapert(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newCTNode(t, files[ctCtl], files[ctBase], "SECRET_KEY="+ctSecret+"\n", "abc123", "cssthema", 5433)
	n.env = append(n.env, "CF_CT_WORKER_PAUZE=100000")
	readyz := filepath.Join(n.dir, "readyz")
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"gezond", `{"status":"ok","checks":{"database":"ok","redis":"ok"}}` + "\n200", true},
		{"database hapert", `{"status":"unavailable","checks":{"database":"error","redis":"ok"},"version":"1.0.0"}` + "\n503", true},
		{"redis weg", `{"status":"unavailable","checks":{"database":"ok","redis":"error"}}` + "\n503", false},
		{"alles weg", `{"status":"unavailable","checks":{"database":"error","redis":"error"}}` + "\n503", false},
		{"api weg", "<html>502 Bad Gateway</html>\n502", false},
		{"encoding", `{"status":"unavailable","checks":{"database":"ok","database_encoding":"error","redis":"ok"}}` + "\n503", false},
	} {
		write(t, map[string]string{readyz: tc.body})
		_, err := n.run("check")
		if (err == nil) != tc.ok {
			t.Errorf("%s: check gaf %v, verwacht gezond=%v", tc.name, err, tc.ok)
		}
	}
	_ = os.Remove(readyz)
	if _, err := n.run("check"); err == nil {
		t.Error("geen antwoord van nginx: check bleef gezond")
	}
}

// TestCssthemaOudOpruimen (CF-hardening 13/12): cssthemaoud gaat pas weg na
// de overname en een gecontroleerde back-up; mislukt de back-up, dan blijft
// alles staan.
func TestCssthemaOudOpruimen(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newCTNode(t, files[ctCtl], files[ctBase], "SECRET_KEY="+ctSecret+"\n", "abc123", "cssthema", 5433)
	bin := filepath.Join(n.dir, "bin")
	stub := func(name, body string) {
		write(t, map[string]string{filepath.Join(bin, name): "#!/bin/sh\n" + body + "\n"})
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub("psql", `[ -f "$CF_TEST_DIR/niet-overgenomen" ] && { echo ''; exit 0; }; echo 'cf-cssthema key=k ready=1'`)
	stub("pg_dump", `[ -f "$CF_TEST_DIR/dump-faalt" ] && exit 1; echo "pg_dump $*" >> "$CF_TEST_DIR/log"; echo DUMP`)
	stub("pg_restore", `exit 0`)
	stub("pg_dropcluster", `echo "pg_dropcluster $*" >> "$CF_TEST_DIR/log"`)
	log := func() string {
		b, _ := os.ReadFile(filepath.Join(n.dir, "log"))
		_ = os.Remove(filepath.Join(n.dir, "log"))
		return string(b)
	}

	// De oude cssthema draait nog: niets doen.
	if out, err := n.run("oud-opruimen"); err == nil || strings.Contains(log(), "pg_dropcluster") {
		t.Fatalf("opgeruimd terwijl de oude cssthema nog draait: %s", out)
	}
	_ = os.Remove(filepath.Join(n.dir, "oud-actief"))
	write(t, map[string]string{filepath.Join(n.dir, "niet-overgenomen"): ""})
	if out, err := n.run("oud-opruimen"); err == nil || !strings.Contains(out, "nog niet overgenomen") || strings.Contains(log(), "pg_dropcluster") {
		t.Fatalf("opgeruimd zonder overname: %v %s", err, out)
	}
	_ = os.Remove(filepath.Join(n.dir, "niet-overgenomen"))
	write(t, map[string]string{filepath.Join(n.dir, "dump-faalt"): ""})
	if out, err := n.run("oud-opruimen"); err == nil || strings.Contains(log(), "pg_dropcluster") {
		t.Fatalf("opgeruimd zonder back-up: %s", out)
	}
	_ = os.Remove(filepath.Join(n.dir, "dump-faalt"))
	out, err := n.run("oud-opruimen")
	if err != nil {
		t.Fatalf("oud-opruimen: %v %s", err, out)
	}
	l := log()
	if !strings.Contains(l, "pg_dump -p 5433 -Fc cssthema") || !strings.Contains(l, "pg_dropcluster 17 cssthemaoud") ||
		strings.Index(l, "pg_dump") > strings.Index(l, "pg_dropcluster") {
		t.Fatalf("volgorde back-up en opruimen:\n%s", l)
	}
	dumps, _ := filepath.Glob(filepath.Join(n.dir, "oud", "backups", "cssthemaoud-opruimen-*.dump"))
	if len(dumps) != 1 {
		t.Fatalf("back-up: %v\n%s", dumps, out)
	}
}

func (n *ctNode) exists(p string) bool { _, err := os.Stat(filepath.Join(n.dir, p)); return err == nil }

// TestCssthemaOvernemen neemt een cssthema over in een echte PostgreSQL:
// eerst een overname die faalt (cssthema van het cluster wordt niet gezond)
// en dus terugdraait, dan een die lukt, dan de terugweg.
func TestCssthemaOvernemen(t *testing.T) {
	url := os.Getenv("CF_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CF_TEST_DATABASE_URL ontbreekt")
	}
	for _, tool := range []string{"psql", "pg_dump", "pg_restore", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " staat niet op deze machine")
		}
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	cfg := admin.Config()
	exe := func(conn *pgx.Conn, q string) {
		t.Helper()
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	drop := []string{ctn("DROP DATABASE IF EXISTS cf_ct_oud WITH (FORCE)"), ctn("DROP DATABASE IF EXISTS cf_ct_doel WITH (FORCE)"), ctn("DROP ROLE IF EXISTS cf_ct_eigenaar")}
	for _, q := range drop {
		exe(admin, q)
	}
	exe(admin, ctn("CREATE ROLE cf_ct_eigenaar LOGIN PASSWORD 'Wachtwoord-123'"))
	exe(admin, ctn("CREATE DATABASE cf_ct_oud"))
	exe(admin, ctn("CREATE DATABASE cf_ct_doel OWNER cf_ct_eigenaar"))
	t.Cleanup(func() {
		for _, q := range drop {
			_, _ = admin.Exec(context.Background(), q)
		}
	})

	// De oude database: een stukje van het schema van cssthema, met pg_trgm
	// (zoals migratie 0001), bytea, tijden, json en een grote tabel.
	oudCfg := cfg.Copy()
	oudCfg.Database = ctn("cf_ct_oud")
	oud, err := pgx.ConnectConfig(ctx, oudCfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE EXTENSION IF NOT EXISTS pg_trgm",
		"CREATE TABLE alembic_version (version_num varchar(32) PRIMARY KEY)",
		"INSERT INTO alembic_version VALUES ('0007')",
		"CREATE TABLE themes (id uuid PRIMARY KEY, slug text, css text, meta jsonb, created_at timestamptz)",
		"INSERT INTO themes SELECT gen_random_uuid(), 'thema-' || i, ':root{--c:#' || i || '}', jsonb_build_object('n', i), now() - i * interval '1 hour' FROM generate_series(1, 40) i",
		"CREATE INDEX themes_slug_trgm ON themes USING gin (slug gin_trgm_ops)",
		"CREATE TABLE assets (sha256 bytea PRIMARY KEY, storage_key text, size bigint)",
		"INSERT INTO assets SELECT decode(md5(i::text) || md5(i::text), 'hex'), 'assets/' || i, i * 1000 FROM generate_series(1, 30) i",
		"CREATE TABLE snapshots (id int PRIMARY KEY, data bytea)",
		"INSERT INTO snapshots SELECT i, (SELECT decode(string_agg(md5(random()::text || i || g), ''), 'hex') FROM generate_series(1, 200) g) FROM generate_series(1, 300) i",
		"CREATE TABLE leeg (id int)",
	} {
		exe(oud, q)
	}
	_ = oud.Close(ctx)

	host, port := cfg.Host, cfg.Port
	t.Setenv("PGHOST", host)
	t.Setenv("PGUSER", cfg.User)
	if cfg.Password != "" {
		t.Setenv("PGPASSWORD", cfg.Password)
	}
	baseEnv := fmt.Sprintf("POSTGRES_HOST=%s\nPOSTGRES_PORT=%d\nPOSTGRES_USER=%s\nPOSTGRES_PASSWORD=Wachtwoord-123\nPOSTGRES_DB=%s\nREDIS_URL=redis://localhost:6379/0\n",
		host, port, ctn("cf_ct_eigenaar"), ctn("cf_ct_doel"))
	oudEnv := fmt.Sprintf("ENVIRONMENT=production\nPUBLIC_BASE_URL=https://css.example.be\nDASHBOARD_HOST=cssthema.example.be\n"+
		"TRUSTED_PROXIES=192.0.2.10\nPOSTGRES_HOST=localhost\nPOSTGRES_PORT=%d\nPOSTGRES_USER=cssthema\nPOSTGRES_PASSWORD=oud-wachtwoord\n"+
		"POSTGRES_DB=cssthema\nREDIS_URL=redis://localhost:6379/0\nSECRET_KEY=%s\nENCRYPTION_KEY=\nBACKUP_DIR=/mnt/back-up\nAUTH_MODE=geen\n# commentaar\n", port, ctSecret)

	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	commit := "0123456789abcdef0123456789abcdef01234567"
	n := newCTNode(t, files[ctCtl], baseEnv, oudEnv, commit, ctn("cf_ct_oud"), port)
	doelCfg := cfg.Copy()
	doelCfg.Database = ctn("cf_ct_doel")
	doel, err := pgx.ConnectConfig(ctx, doelCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = doel.Close(ctx) }()

	if out, err := n.run("voorbereid"); err != nil {
		t.Fatalf("voorbereid: %v %s", err, out)
	}
	// Vóór de overname: de api van het cluster start niet (de oude draait).
	if out, err := n.run("voorstart"); err == nil || !strings.Contains(out, "oude cssthema draait nog") {
		t.Fatalf("voorstart vóór de overname: %v\n%s", err, out)
	}
	if out, err := n.run("worker-mag"); err == nil {
		t.Fatalf("worker-mag vóór de overname: %s", out)
	}

	// 1. cssthema van het cluster wordt niet gezond: alles terugdraaien.
	out, err := n.run("overnemen")
	if err == nil || !strings.Contains(out, "antwoordt niet gezond") || !strings.Contains(out, "oude cssthema draait weer") {
		t.Fatalf("overname zonder gezonde cssthema: %v\n%s", err, out)
	}
	if !n.exists("oud-actief") {
		t.Error("de oude cssthema is na het terugdraaien niet gestart")
	}
	if n.exists("opt/files/.cf/cssthema.env") {
		t.Error("overgenomen instellingen bleven staan na het terugdraaien")
	}
	var tables int
	if err := doel.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("database van het cluster na het terugdraaien: %d tabellen %v", tables, err)
	}
	if m, _ := filepath.Glob(filepath.Join(n.dir, "oud", "backups", "cf-overname-*.dump")); len(m) == 0 {
		t.Errorf("back-up van de oude database: %v", m)
	}

	// 2. Een andere commit zonder --andere-versie: weigeren vóór de stop.
	write(t, map[string]string{filepath.Join(n.dir, "state", "gebouwd"): "main 0000000000000000000000000000000000000000\n"})
	if out, err := n.run("overnemen"); err == nil || !strings.Contains(out, "Zet Versie van cssthema op "+commit) {
		t.Fatalf("andere commit: %v\n%s", err, out)
	}
	if !n.exists("oud-actief") {
		t.Fatal("de oude cssthema werd gestopt bij een geweigerde overname")
	}
	write(t, map[string]string{filepath.Join(n.dir, "state", "gebouwd"): "main " + commit + "\n"})

	// 3. Geslaagde overname.
	write(t, map[string]string{filepath.Join(n.dir, "gezond"): ""})
	out, err = n.run("overnemen")
	if err != nil || !strings.Contains(out, "Overgenomen") {
		t.Fatalf("overname: %v\n%s", err, out)
	}
	for _, w := range []string{"themes", "aantal+md5 ja", "snapshots", "aantal ja", "Oude cssthema stoppen", "192.0.2.160 poort 80"} {
		if !strings.Contains(out, w) {
			t.Errorf("uitvoer mist %q:\n%s", w, out)
		}
	}
	if n.exists("oud-actief") {
		t.Error("de oude cssthema draait nog na de overname")
	}
	for tb, want := range map[string]int{"themes": 40, "assets": 30, "snapshots": 300, "alembic_version": 1} {
		var got int
		if err := doel.QueryRow(ctx, "SELECT count(*) FROM "+tb).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %d %v", tb, got, err)
		}
	}
	var meta string
	if err := doel.QueryRow(ctx, "SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = current_database()").Scan(&meta); err != nil ||
		!strings.Contains(meta, "cf-cssthema key=") || !strings.Contains(meta, "commit="+commit) {
		t.Errorf("markering: %q %v", meta, err)
	}
	cfEnv := filepath.Join(n.dir, "opt", "files", ".cf", "cssthema.env")
	st, err := os.Stat(cfEnv)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%s: %v %v", cfEnv, st, err)
	}
	b, _ := os.ReadFile(cfEnv)
	for _, bad := range []string{"POSTGRES_", "REDIS_URL", "BACKUP_DIR", "commentaar"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("overgenomen instellingen bevatten %s:\n%s", bad, b)
		}
	}
	if !strings.Contains(string(b), "SECRET_KEY="+ctSecret) || !strings.Contains(string(b), "DASHBOARD_HOST=cssthema.example.be") {
		t.Errorf("overgenomen instellingen:\n%s", b)
	}

	// Een tweede overname weigert.
	write(t, map[string]string{filepath.Join(n.dir, "oud-actief"): ""})
	if out, err := n.run("overnemen"); err == nil || !strings.Contains(out, "al in gebruik") {
		t.Fatalf("tweede overname: %v\n%s", err, out)
	}
	_ = os.Remove(filepath.Join(n.dir, "oud-actief"))

	// voorstart: de instellingen van de oude node, met de database van het
	// cluster; de worker mag op de VIP-node.
	if out, err := n.run("voorstart"); err != nil {
		t.Fatalf("voorstart: %v\n%s", err, out)
	}
	b, _ = os.ReadFile(filepath.Join(n.dir, "etc", "cssthema.env"))
	if !strings.Contains(string(b), "SECRET_KEY="+ctSecret) || !strings.Contains(string(b), "POSTGRES_HOST="+host) ||
		strings.Contains(string(b), "oud-wachtwoord") || strings.Contains(string(b), "BACKUP_DIR") {
		t.Errorf("cssthema.env:\n%s", b)
	}
	if out, err := n.run("worker-mag"); err != nil {
		t.Errorf("worker-mag na de overname: %v %s", err, out)
	}
	// Aanmelden van het recept wint van de overgenomen waarde.
	if !strings.Contains(string(b), "AUTH_MODE=geen") {
		t.Errorf("overgenomen AUTH_MODE ontbreekt:\n%s", b)
	}
	base, _ := os.ReadFile(filepath.Join(n.dir, "etc", "base.env"))
	write(t, map[string]string{filepath.Join(n.dir, "etc", "base.env"): string(base) + "AUTH_MODE=oidc\nOIDC_ISSUER=https://auth.example.be/application/o/cssthema/\nOIDC_CLIENT_ID=abc\nOIDC_CLIENT_SECRET=s3\n"})
	if out, err := n.run("voorstart"); err != nil {
		t.Fatalf("voorstart met aanmelden: %v\n%s", err, out)
	}
	if env, _ := os.ReadFile(filepath.Join(n.dir, "etc", "cssthema.env")); !strings.Contains(string(env), "AUTH_MODE=oidc") ||
		strings.Contains(string(env), "AUTH_MODE=geen") || !strings.Contains(string(env), "OIDC_CLIENT_ID=abc") || !strings.Contains(string(env), "SECRET_KEY="+ctSecret) {
		t.Errorf("cssthema.env met aanmelden van het recept:\n%s", env)
	}
	// 8/12: ntfy van het recept wint van een overgenomen NTFY_*; zonder blijft die staan.
	cfEnv = filepath.Join(n.dir, "opt", "files", ".cf", "cssthema.env")
	taken, _ := os.ReadFile(cfEnv)
	write(t, map[string]string{cfEnv: string(taken) + "NTFY_TOPIC=oud\n"})
	write(t, map[string]string{filepath.Join(n.dir, "etc", "base.env"): string(base) + "NTFY_URL=http://192.168.109.10\nNTFY_TOPIC=cssthema\nNTFY_TOKEN=tk\n"})
	if out, err := n.run("voorstart"); err != nil {
		t.Fatalf("voorstart met ntfy: %v\n%s", err, out)
	}
	if env, _ := os.ReadFile(filepath.Join(n.dir, "etc", "cssthema.env")); !strings.Contains(string(env), "NTFY_TOPIC=cssthema") ||
		strings.Contains(string(env), "NTFY_TOPIC=oud") || !strings.Contains(string(env), "NTFY_TOKEN=tk") || !strings.Contains(string(env), "SECRET_KEY="+ctSecret) {
		t.Errorf("cssthema.env met ntfy van het recept:\n%s", env)
	}
	write(t, map[string]string{filepath.Join(n.dir, "etc", "base.env"): string(base)})
	if out, err := n.run("voorstart"); err != nil {
		t.Fatalf("voorstart zonder ntfy: %v\n%s", err, out)
	}
	if env, _ := os.ReadFile(filepath.Join(n.dir, "etc", "cssthema.env")); !strings.Contains(string(env), "NTFY_TOPIC=oud") {
		t.Errorf("overgenomen NTFY_TOPIC weg zonder ntfy in het recept:\n%s", env)
	}
	write(t, map[string]string{cfEnv: string(taken)})
	if out, err := n.run("voorstart"); err != nil {
		t.Fatalf("voorstart terug: %v\n%s", err, out)
	}
	if out, err := n.run("master"); err != nil {
		t.Errorf("master: %v %s", err, out)
	}
	// worker-start na een herstart van de api; de stub zegt dat
	// de worker draait, dus worker-ok slaagt en worker-start doet niets.
	if out, err := n.run("worker-ok"); err != nil {
		t.Errorf("worker-ok: %v %s", err, out)
	}
	if out, err := n.run("worker-start"); err != nil || strings.Contains(out, "worker starten") {
		t.Errorf("worker-start met draaiende worker: %v %s", err, out)
	}
	write(t, map[string]string{filepath.Join(n.dir, "worker-uit"): ""})
	if out, err := n.run("worker-ok"); err == nil {
		t.Errorf("worker-ok met gestopte worker: %s", out)
	}
	if out, err := n.run("worker-start"); err != nil || !strings.Contains(out, "worker starten") {
		t.Errorf("worker-start met gestopte worker: %v %s", err, out)
	}
	_ = os.Remove(filepath.Join(n.dir, "worker-uit"))
	if lg, _ := os.ReadFile(filepath.Join(n.dir, "log")); !strings.Contains(string(lg), "redis-cli -n 0 FLUSHDB") ||
		!strings.Contains(string(lg), "systemctl start --no-block cf-cssthema-worker") {
		t.Errorf("master leegde Redis niet of startte de worker niet:\n%s", lg)
	}
	// Een node met een andere sleutel start niet.
	write(t, map[string]string{cfEnv: strings.ReplaceAll(string(b), ctSecret, "een-andere-sleutel-0123456789-abcdefghij")})
	if out, err := n.run("voorstart"); err == nil || !strings.Contains(out, "niet die van het cluster") {
		t.Fatalf("andere sleutel: %v\n%s", err, out)
	}
	write(t, map[string]string{cfEnv: string(b)})

	// Nachtelijke back-up: database, bestanden en instellingen.
	write(t, map[string]string{filepath.Join(n.dir, "data", "css-files", "eigen.css"): "body{}\n",
		filepath.Join(n.dir, "data", "storage", "assets", "ab", "abcd"): "x"})
	// 8/12, centraal meldingsplan: de back-up meldt niets meer aan cssthema
	// (infra meldt ClusterForge zelf); cssthema-melding wordt niet aangeroepen.
	melding := filepath.Join(n.dir, "runtime", "venv", "bin", "cssthema-melding")
	write(t, map[string]string{melding: "#!/bin/sh\necho \"melding $*\" >> \"$CF_TEST_DIR/log\"\n"})
	if err := os.Chmod(melding, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := n.run("backup"); err != nil || !strings.Contains(out, "back-up klaar") {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	// Webcheck 13/12: het dashboard leest het tijdstip uit /var/lib/cssthema/laatste-backup.
	if b, err := os.ReadFile(filepath.Join(n.dir, "data", "laatste-backup")); err != nil || !strings.HasPrefix(string(b), "20") {
		t.Errorf("laatste-backup na de back-up: %v %q", err, b)
	}
	// Mislukt (back-upmap is een bestand): exit 1, zodat de unit faalt en ClusterForge meldt.
	backups := filepath.Join(n.dir, "backups")
	if err := os.Rename(backups, backups+".tmp"); err != nil {
		t.Fatal(err)
	}
	write(t, map[string]string{backups: "geen map\n"})
	if out, err := n.run("backup"); err == nil {
		t.Errorf("backup in een bestand slaagde:\n%s", out)
	}
	if log, _ := os.ReadFile(filepath.Join(n.dir, "log")); strings.Contains(string(log), "melding ") {
		t.Errorf("de back-up riep cssthema-melding nog aan:\n%s", log)
	}
	if err := os.Remove(backups); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backups+".tmp", backups); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"database.dump", "css-files.tar.gz", "storage.tar.gz", "cssthema.env", "commit"} {
		if m, _ := filepath.Glob(filepath.Join(n.dir, "backups", "cssthema-2*", f)); len(m) != 1 {
			t.Errorf("back-up mist %s", f)
		}
	}

	// back-up vóór een nieuwe versie, en terugzetten.
	if out, err := n.run("voor-update"); err != nil || !strings.Contains(out, "back-up klaar") {
		t.Fatalf("voor-update: %v\n%s", err, out)
	}
	if m, _ := filepath.Glob(filepath.Join(n.dir, "backups", "cssthema-2*-voor-update", "database.dump")); len(m) != 1 {
		t.Fatalf("back-up voor de update: %v", m)
	}
	if out, err := n.run("backups"); err != nil || !strings.Contains(out, "-voor-update  commit "+commit) {
		t.Errorf("backups: %v\n%s", err, out)
	}
	if _, err := doel.Exec(ctx, "DELETE FROM themes WHERE slug <> 'thema-1'"); err != nil {
		t.Fatal(err)
	}
	write(t, map[string]string{filepath.Join(n.dir, "data", "css-files", "eigen.css"): "kapot\n"})
	// Andere code dan in de back-up: weigeren, niets veranderd.
	write(t, map[string]string{filepath.Join(n.dir, "state", "gebouwd"): "v2 1111111111111111111111111111111111111111\n"})
	if out, err := n.run("terugzetten"); err == nil || !strings.Contains(out, "Zet eerst Versie van cssthema op "+commit) {
		t.Fatalf("terugzetten met andere code: %v\n%s", err, out)
	}
	write(t, map[string]string{filepath.Join(n.dir, "state", "gebouwd"): "main " + commit + "\n"})
	out, err = n.run("terugzetten")
	if err != nil || !strings.Contains(out, "Teruggezet") {
		t.Fatalf("terugzetten: %v\n%s", err, out)
	}
	var themes int
	if err := doel.QueryRow(ctx, "SELECT count(*) FROM themes").Scan(&themes); err != nil || themes != 40 {
		t.Errorf("themes na terugzetten: %d %v", themes, err)
	}
	if b, _ := os.ReadFile(filepath.Join(n.dir, "data", "css-files", "eigen.css")); string(b) != "body{}\n" {
		t.Errorf("eigen.css na terugzetten: %q", b)
	}
	if m, _ := filepath.Glob(filepath.Join(n.dir, "backups", "cssthema-2*-voor-terugzetten")); len(m) != 1 {
		t.Errorf("stand van voor het terugzetten: %v", m)
	}

	// Terugweg: dump van het cluster, markering weg, oude cssthema aan.
	out, err = n.run("terug")
	if err != nil || !strings.Contains(out, "Terug op de oude cssthema") {
		t.Fatalf("terug: %v\n%s", err, out)
	}
	if !n.exists("oud-actief") {
		t.Error("de oude cssthema draait niet na terug")
	}
	if m, _ := filepath.Glob(filepath.Join(n.dir, "state", "overname", "cluster-*.dump")); len(m) != 1 {
		t.Errorf("dump van het cluster: %v", m)
	}
	_ = os.Remove(filepath.Join(n.dir, "oud-actief"))
	if out, err := n.run("voorstart"); err == nil || !strings.Contains(out, "nog niet overgenomen") {
		t.Fatalf("voorstart na terug: %v\n%s", err, out)
	}
}

// cssthema-account op elke node, met de instellingen en de venv
// van het cluster.
func TestCssthemaAccount(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	script, ok := files["/usr/local/sbin/cssthema-account"]
	if !ok {
		t.Fatal("/usr/local/sbin/cssthema-account ontbreekt")
	}
	dir := t.TempDir()
	venv := filepath.Join(dir, "venv")
	write(t, map[string]string{
		filepath.Join(dir, "cssthema-account"):         script,
		filepath.Join(dir, "cssthema.env"):             "AUTH_MODE=lokaal\nPOSTGRES_HOST=192.0.2.161\n",
		filepath.Join(venv, "bin", "cssthema-account"): "#!/bin/sh\necho \"$AUTH_MODE $POSTGRES_HOST $*\"\n",
	})
	if err := os.Chmod(filepath.Join(venv, "bin", "cssthema-account"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(env ...string) (string, error) {
		cmd := exec.Command("/bin/sh", filepath.Join(dir, "cssthema-account"), "nieuw", "morgan@example.be", "--rol", "admin")
		cmd.Env = append(os.Environ(), append([]string{"CF_CT_TEST=1", "CF_CT_ACCOUNT_VENV=" + venv}, env...)...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("CF_CT_ACCOUNT_ENV=" + filepath.Join(dir, "cssthema.env")); err != nil || strings.TrimSpace(out) != "lokaal 192.0.2.161 nieuw morgan@example.be --rol admin" {
		t.Fatalf("account: %v %q", err, out)
	}
	if out, err := run("CF_CT_ACCOUNT_ENV=" + filepath.Join(dir, "geen.env")); err == nil || !strings.Contains(out, "start cssthema eerst") {
		t.Fatalf("zonder env: %v %q", err, out)
	}
}

// REAL_IP_PROXIES (LookForge 0.14.0+): the recipe value wins over the
// taken-over one, without it the taken-over value stays, and nginx_confd
// passes it on to the real-ip script of LookForge.
func TestCssthemaRealIPProxies(t *testing.T) {
	for _, tc := range []struct{ param, want string }{
		{"192.0.2.21,192.0.2.22", "192.0.2.21,192.0.2.22"},
		{"", "192.0.2.99"},
	} {
		in := map[string]any{}
		if tc.param != "" {
			in["real_ip_proxies"] = tc.param
		}
		tpl, c := ctContext(t, in)
		files, _ := npmFiles(t, tpl, c)
		ctl := files[ctCtl]
		var prelude strings.Builder
		for _, f := range []string{"ntfy_out", "taal_out", "real_out", "settings", "nginx_settings", "nginx_confd"} {
			prelude.WriteString(shellFunc(t, ctl, f))
		}
		dir := t.TempDir()
		// A stand-in for docker/nginx/entrypoint/40-cssthema-real-ip.sh of
		// LookForge: it writes what it gets.
		write(t, map[string]string{
			filepath.Join(dir, "etc", "base.env"):                                                        files[ctBase],
			filepath.Join(dir, "cf", "cssthema.env"):                                                     "TRUSTED_PROXIES=10.42.0.0/24\nREAL_IP_PROXIES=192.0.2.99\n",
			filepath.Join(dir, "code", "docker", "nginx", "entrypoint", "40-cssthema-real-ip.sh"):        "echo \"tp=$TRUSTED_PROXIES rp=$REAL_IP_PROXIES\" > \"$CSSTHEMA_REAL_IP_CONF\"\n",
			filepath.Join(dir, "code", "docker", "nginx", "entrypoint", "41-cssthema-dashboard-host.sh"): "true\n",
		})
		vars := ""
		for _, v := range []string{"NOT_TAKEN", "NTFY_KEYS", "AUTH_KEYS", "TAAL_KEY", "REAL_KEY"} {
			for _, l := range strings.Split(ctl, "\n") {
				if strings.HasPrefix(l, v+"=") {
					vars += l + "\n"
				}
			}
		}
		script := "set -u\nNIEUW=false\nETC=" + dir + "/etc\nCF=" + dir + "/cf\nCODE=" + dir + "/code\n" + vars + prelude.String() +
			"mkdir -p " + dir + "/out && nginx_confd " + dir + "/out\n"
		sh := filepath.Join(dir, "t.sh")
		if err := os.WriteFile(sh, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("sh", sh).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		got, err := os.ReadFile(filepath.Join(dir, "out", "cssthema-real-ip.conf"))
		if err != nil {
			t.Fatal(err)
		}
		if want := "tp=10.42.0.0/24 rp=" + tc.want + "\n"; string(got) != want {
			t.Errorf("parameter %q: %q, want %q", tc.param, got, want)
		}
	}
}
