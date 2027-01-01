package zabbixagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func testConfig() Config {
	return Config{Hostname: "docker-trippel1", Server: "192.168.199.14", ServerActive: "192.168.199.14", Version: "8.0",
		HostMetadata: "Linux", PSKIdentity: Identity("docker-trippel1"), PSKHash: "abc"}
}

func TestScript(t *testing.T) {
	c := testConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	psk := strings.Repeat("ab", 32)
	s := Script(c, psk)
	for _, want := range []string{
		"Server=192.168.199.14\n", "Hostname=docker-trippel1\n", "TLSPSKIdentity=cf-docker-trippel1\n", "ZBX_VERSION=8.0\n",
		"\n" + psk + "\nCFPSK\n", "zabbix-release_latest_${ZBX_VERSION}+${ID}${VERSION_ID}_all.deb", "Plugins.Docker.Endpoint",
		"trap 'rm -f \"$0\"' EXIT",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script mist %q", want)
		}
	}
	if strings.Count(s, psk) != 1 {
		t.Error("de sleutel hoort precies één keer in het script te staan (en nooit in een echo)")
	}
	if _, err := exec.LookPath("bash"); err == nil {
		f := filepath.Join(t.TempDir(), "s.sh")
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("bash", "-n", f).CombinedOutput(); err != nil {
			t.Fatalf("bash -n: %v\n%s", err, out)
		}
	}
	// Een andere sleutel of Server geeft een andere hash.
	h := c.Hash()
	c2 := c
	c2.PSKHash = "def"
	c3 := c
	c3.Server = "192.168.199.11,192.168.199.12"
	if c2.Hash() == h || c3.Hash() == h {
		t.Error("hash verandert niet")
	}
}

func TestValidate(t *testing.T) {
	for _, mod := range []func(*Config){
		func(c *Config) { c.Server = "1.2.3.4\nUser=root" },
		func(c *Config) { c.ServerActive = "a b" },
		func(c *Config) { c.Version = "8" },
		func(c *Config) { c.HostMetadata = "Linux$(id)" },
		func(c *Config) { c.Hostname = "x\ny" },
	} {
		c := testConfig()
		mod(&c)
		if c.Validate() == nil {
			t.Errorf("geen fout voor %+v", c)
		}
	}
	if got := Identity("nc 1/a"); got != "cf-nc-1-a" {
		t.Errorf("Identity: %s", got)
	}
}

// fakeZabbix speelt de JSON-RPC-API van Zabbix na.
type fakeZabbix struct {
	mu      sync.Mutex
	hosts   map[string]string
	psk     map[string]string
	created []map[string]any
	calls   []string
}

func (z *fakeZabbix) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	z.mu.Lock()
	defer z.mu.Unlock()
	var req struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	z.calls = append(z.calls, req.Method)
	auth := r.Header.Get("Authorization")
	if req.Method == "apiinfo.version" {
		if auth != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": -32602, "message": "Invalid params."}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "8.0.0"})
		return
	}
	if auth != "Bearer geheim-token" {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": -32602, "message": "Not authorized."}})
		return
	}
	var result any
	switch req.Method {
	case "host.get":
		out := []map[string]string{}
		if f, ok := req.Params["filter"].(map[string]any); ok {
			for _, n := range f["host"].([]any) {
				if id, ok := z.hosts[n.(string)]; ok {
					out = append(out, map[string]string{"hostid": id})
				}
			}
		} else {
			out = append(out, map[string]string{"hostid": "1"})
		}
		result = out
	case "host.update":
		z.psk[req.Params["hostid"].(string)] = req.Params["tls_psk_identity"].(string) + "=" + req.Params["tls_psk"].(string)
		result = map[string]any{"hostids": []string{req.Params["hostid"].(string)}}
	case "hostgroup.get":
		result = []map[string]string{}
	case "hostgroup.create":
		result = map[string]any{"groupids": []string{"50"}}
	case "template.get":
		result = []map[string]string{{"templateid": "10001", "host": "Linux by Zabbix agent", "name": "Linux by Zabbix agent"},
			{"templateid": "10002", "host": "Docker by Zabbix agent 2", "name": "Docker by Zabbix agent 2"}}
	case "proxy.get":
		result = []map[string]string{{"proxyid": "7"}}
	case "host.create":
		z.created = append(z.created, req.Params)
		id := "900"
		z.hosts[req.Params["host"].(string)] = id
		z.psk[id] = req.Params["tls_psk_identity"].(string) + "=" + req.Params["tls_psk"].(string)
		result = map[string]any{"hostids": []string{id}}
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": -32601, "message": "Method not found."}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "result": result, "id": 1})
}

type fakeBus struct {
	mu      sync.Mutex
	scripts map[uuid.UUID]string
	// fail laat het script op die nodes mislukken, zoals op Kali vóór
	// ID_LIKE (test 19/12).
	fail map[uuid.UUID]bool
}

func (b *fakeBus) Run(_ context.Context, id uuid.UUID, req protocol.RunRequest) (protocol.RunResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.Op == protocol.RunStart {
		b.scripts[id] = req.Spec.Script
	}
	now := time.Now()
	exit := 0
	if b.fail[id] {
		exit = 1
		return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunFailed, StartedAt: now, EndedAt: &now, Exit: &exit},
			Output: "zabbix-agent2 via ClusterForge kan alleen op Debian of Ubuntu (dit is kali)\n", Offset: 10}, nil
	}
	return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunOK, StartedAt: now, EndedAt: &now, Exit: &exit}, Output: "klaar\n", Offset: 6}, nil
}

func seed(t *testing.T, pool *pgxpool.Pool, host, ip string, cluster *uuid.UUID, docker bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, primary_ip) VALUES ($1, $2, $3) RETURNING id`, host, cluster, ip).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, $3)`,
		id, "U"+strings.ToUpper(host), protocol.RunSince); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, addresses) VALUES ($1, now(), '{}')`, id); err != nil {
		t.Fatal(err)
	}
	f := protocol.Facts{Hostname: host}
	if docker {
		f.Docker = &protocol.Docker{}
	}
	b, _ := json.Marshal(f)
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, b); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServiceFlow(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	bus := &fakeBus{scripts: map[uuid.UUID]string{}}
	zbx := &fakeZabbix{hosts: map[string]string{"docker-trippel1": "101"}, psk: map[string]string{}}
	srv := httptest.NewServer(zbx)
	defer srv.Close()
	s := NewService(pool, ev, runner, bus, log)
	s.Run.Poll = 10 * time.Millisecond
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	var prod uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name) VALUES ('db', 'DB', 'generic', 'prod', 'mariadb-galera') RETURNING id`).Scan(&prod); err != nil {
		t.Fatal(err)
	}
	a := seed(t, pool, "docker-trippel1", "192.168.105.11", nil, true)
	b := seed(t, pool, "nieuw1", "192.168.105.12", nil, true)
	p := seed(t, pool, "db1", "192.168.10.191", &prod, false)

	// Zonder instellingen gebeurt er niets.
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Node(ctx, a); n.Enabled {
		t.Fatal("aangezet zonder instellingen")
	}
	tok := "geheim-token"
	set, err := s.UpdateSettings(ctx, events.System(), nil, SettingsInput{Settings: Settings{
		AutoApply: true, Server: " 192.168.199.14 ", Version: "8.0", HostMetadata: "Linux", APIURL: srv.URL + "/zabbix",
		HostGroup: "ClusterForge", Templates: []string{"Linux by Zabbix agent"}, DockerTemplate: "Docker by Zabbix agent 2", Proxy: "zabbix-proxy-01",
	}, Token: &tok})
	if err != nil {
		t.Fatal(err)
	}
	if set.ServerActive != "192.168.199.14" || !set.TokenSet || set.APIURL != srv.URL+"/zabbix/api_jsonrpc.php" || !set.Ready() {
		t.Fatalf("instellingen: %+v", set)
	}
	s.API = func(_, t string) *Client { return &Client{URL: srv.URL, Token: t} }
	if v, err := s.Test(ctx); err != nil || v != "8.0.0" {
		t.Fatalf("test: %s %v", v, err)
	}

	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	wait := func(id uuid.UUID) Node {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			n, err := s.Node(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if n.AppliedAt != nil && !n.Pending && !n.ApplyRunning {
				return n
			}
			if n.ApplyError != "" {
				t.Fatalf("%s: %s", n.Hostname, n.ApplyError)
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s niet toegepast: %+v", n.Hostname, n)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	na, nb := wait(a), wait(b)
	if na.ZabbixHostID != "101" || nb.ZabbixHostID != "900" {
		t.Errorf("hostids %q %q", na.ZabbixHostID, nb.ZabbixHostID)
	}
	if np, _ := s.Node(ctx, p); np.Enabled {
		t.Error("prod kreeg de agent zonder Ook productie")
	}
	zbx.mu.Lock()
	pskA := zbx.psk["101"]
	pskB := zbx.psk["900"]
	created := zbx.created
	zbx.mu.Unlock()
	if !strings.HasPrefix(pskA, "cf-docker-trippel1=") || !strings.HasPrefix(pskB, "cf-nieuw1=") || pskA[len("cf-docker-trippel1="):] == pskB[len("cf-nieuw1="):] {
		t.Errorf("PSK's in Zabbix: %q %q", pskA, pskB)
	}
	if !strings.Contains(bus.scripts[a], "\n"+pskA[len("cf-docker-trippel1="):]+"\n") {
		t.Error("de sleutel op de node is niet die in Zabbix")
	}
	if len(created) != 1 || created[0]["proxyid"] != "7" || len(created[0]["templates"].([]any)) != 2 {
		t.Errorf("aangemaakt: %+v", created)
	}

	// Een nieuwe sleutel: de volgende ronde past opnieuw toe.
	if _, err := s.Rotate(ctx, events.System(), a); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Node(ctx, a); !n.Pending {
		t.Fatal("na een nieuwe sleutel niet nog toe te passen")
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		zbx.mu.Lock()
		cur := zbx.psk["101"]
		zbx.mu.Unlock()
		n, _ := s.Node(ctx, a)
		if cur != pskA && !n.Pending && !n.ApplyRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nieuwe sleutel niet in Zabbix")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Niet meer beheren: geen automatische toepassing meer.
	if err := s.Disable(ctx, events.System(), []uuid.UUID{b}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE zabbix_agent_settings SET host_metadata = 'Linux docker'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Node(ctx, b); n.ApplyRunning || !n.Pending {
		t.Errorf("niet beheerde node: %+v", n)
	}

	// Remove: the removal script runs, the templates per application are
	// forgotten and automatic apply leaves the node alone from then on.
	if _, err := pool.Exec(ctx, `INSERT INTO zabbix_packs (key) VALUES ('media')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO zabbix_pack_nodes (pack_key, node_id, agent) VALUES ('media', $1, true)`, a); err != nil {
		t.Fatal(err)
	}
	wait(a) // the new host metadata is still being applied there
	if _, err := s.Remove(ctx, events.System(), a); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	var na2 Node
	for {
		na2, _ = s.Node(ctx, a)
		if na2.RemovedAt != nil && !na2.RemoveRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("niet verwijderd: %+v", na2)
		}
		time.Sleep(50 * time.Millisecond)
	}
	bus.mu.Lock()
	removeScript := bus.scripts[a]
	bus.mu.Unlock()
	if removeScript != RemoveScript() {
		t.Error("the removal ran another script")
	}
	if na2.Managed || na2.AppliedAt != nil || na2.Pending || !na2.RemoveRequested || na2.RemoveError != "" {
		t.Errorf("after removal: %+v", na2)
	}
	var packRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM zabbix_pack_nodes WHERE node_id = $1`, a).Scan(&packRows); err != nil || packRows != 0 {
		t.Errorf("template rows left: %d %v", packRows, err)
	}
	// Automatic apply, also with everything changed, never puts it back.
	if _, err := s.Rotate(ctx, events.System(), a); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Node(ctx, a); n.ApplyRunning || n.Pending {
		t.Errorf("automatic apply after removal: %+v", n)
	}
	if _, err := s.Apply(ctx, events.System(), a); err == nil {
		t.Error("a system apply undid the removal")
	}
	// Applying by hand puts the agent back.
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('jonas', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, events.User(user), a); err != nil {
		t.Fatal(err)
	}
	if n := wait(a); n.RemoveRequested || !n.Managed {
		t.Errorf("after applying by hand: %+v", n)
	}
}

// TestRemoveScript runs the removal script against a fake root with stub
// commands: on a plain node everything of Zabbix goes, on a node with a
// Zabbix server only the agent.
func TestRemoveScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	stubs := map[string]string{
		"systemctl": `echo "systemctl $*" >> "$ROOT/log"; [ "$1" != is-active ]`,
		"apt-get": `echo "apt-get $*" >> "$ROOT/log"
if [ "$1" = purge ]; then
  for p in "$@"; do grep -v "^$p " "$ROOT/dpkg" > "$ROOT/dpkg.new" || true; mv "$ROOT/dpkg.new" "$ROOT/dpkg"; done
fi`,
		"dpkg-query": `fmt=""; pats=()
for a in "$@"; do case "$a" in -W) ;; -f=*) fmt="$a" ;; *) pats+=("$a") ;; esac; done
while read -r pkg st; do
  for p in "${pats[@]}"; do
    if [[ $pkg == $p ]]; then
      if [[ $fmt == *Package* ]]; then echo "$pkg $st"; else echo "$st"; fi
    fi
  done
done < "$ROOT/dpkg"`,
		"id":       `[ -e "$ROOT/user" ] || exit 1; if [ "$1" = -nG ]; then cat "$ROOT/user"; fi`,
		"gpasswd":  `echo "gpasswd $*" >> "$ROOT/log"; echo zabbix > "$ROOT/user"`,
		"userdel":  `echo "userdel $*" >> "$ROOT/log"; rm -f "$ROOT/user"`,
		"groupdel": `echo "groupdel $*" >> "$ROOT/log"`,
		"pgrep":    `exit 1`,
		"getent":   `exit 1`,
	}
	for name, tc := range map[string]struct {
		dpkg       string
		keepServer bool
	}{
		"plain node":    {dpkg: "zabbix-agent2 ii\nzabbix-agent2-plugin-postgresql ii\nzabbix-release ii\nnginx ii\n"},
		"zabbix server": {dpkg: "zabbix-agent2 ii\nzabbix-server-pgsql ii\nzabbix-release ii\n", keepServer: true},
	} {
		root := t.TempDir()
		bin := filepath.Join(root, "bin")
		for _, d := range []string{"bin", "etc/systemd/system", "etc/zabbix/zabbix_agent2.d", "etc/zabbix/scripts/media", "etc/zabbix/cf-zbx",
			"var/lib/clusterforge-zbx/stage", "etc/apt/sources.list.d", "etc/apt/trusted.gpg.d"} {
			if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for f, c := range map[string]string{
			"etc/systemd/system/cf-zbx-media.timer": "", "etc/systemd/system/cf-zbx-media.service": "",
			"etc/systemd/system/clusterforge-zbx.timer": "", "etc/systemd/system/nginx.service": "",
			"etc/systemd/system/aiverslag-zbx.timer.voor-clusterforge": "", "etc/systemd/system/nginx.service.voor-clusterforge": "",
			"etc/systemd/system/cf-zbx-media.service.cf-nieuw": "",
			"etc/zabbix/zabbix_agent2.conf":                    "", "etc/zabbix/zabbix_agent2.psk": "", "etc/zabbix/zabbix_server.conf": "",
			"etc/apt/sources.list.d/zabbix.list": "", "etc/apt/sources.list.d/debian.sources": "",
			"etc/apt/trusted.gpg.d/zabbix-official-repo.gpg": "", "user": "zabbix docker",
		} {
			if err := os.WriteFile(filepath.Join(root, f), []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "dpkg"), []byte(strings.ReplaceAll(tc.dpkg, `\n`, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
		for n, body := range stubs {
			if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/bash\n"+body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		script := RemoveScript()
		for _, dir := range []string{"/etc/", "/var/", "/usr/share/", "/run/"} {
			script = strings.ReplaceAll(script, " "+dir, " "+root+dir)
			script = strings.ReplaceAll(script, "\""+dir, "\""+root+dir)
			script = strings.ReplaceAll(script, "("+dir, "("+root+dir)
		}
		f := filepath.Join(root, "remove.sh")
		if err := os.WriteFile(f, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", f)
		cmd.Env = append(os.Environ(), "ROOT="+root, "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		exists := func(p string) bool { _, err := os.Stat(filepath.Join(root, p)); return err == nil }
		logb, _ := os.ReadFile(filepath.Join(root, "log"))
		log := string(logb)
		for _, gone := range []string{"etc/systemd/system/cf-zbx-media.timer", "etc/systemd/system/cf-zbx-media.service",
			"etc/systemd/system/aiverslag-zbx.timer.voor-clusterforge", "etc/systemd/system/cf-zbx-media.service.cf-nieuw",
			"etc/systemd/system/clusterforge-zbx.timer", "etc/zabbix/scripts", "etc/zabbix/cf-zbx", "var/lib/clusterforge-zbx",
			"etc/zabbix/zabbix_agent2.conf", "etc/zabbix/zabbix_agent2.psk"} {
			if exists(gone) {
				t.Errorf("%s: %s still there", name, gone)
			}
		}
		if !exists("etc/systemd/system/nginx.service") || !exists("etc/systemd/system/nginx.service.voor-clusterforge") || !exists("etc/apt/sources.list.d/debian.sources") {
			t.Errorf("%s: removed something that is not Zabbix", name)
		}
		if !strings.Contains(log, "systemctl disable --now cf-zbx-media.timer") || !strings.Contains(log, "systemctl disable --now zabbix-agent2") ||
			!strings.Contains(log, "gpasswd -d zabbix docker") {
			t.Errorf("%s: log\n%s", name, log)
		}
		if tc.keepServer {
			if !exists("etc/zabbix/zabbix_server.conf") || !exists("etc/apt/sources.list.d/zabbix.list") || strings.Contains(log, "userdel") ||
				strings.Contains(log, "zabbix-release") || !strings.Contains(log, "apt-get purge -y -o DPkg::Lock::Timeout=600 zabbix-agent2\n") {
				t.Errorf("%s: server parts touched\n%s\n%s", name, log, out)
			}
			continue
		}
		if exists("etc/zabbix") || exists("etc/apt/sources.list.d/zabbix.list") || exists("etc/apt/trusted.gpg.d/zabbix-official-repo.gpg") || exists("user") {
			t.Errorf("%s: Zabbix left behind\n%s", name, out)
		}
		if !strings.Contains(log, "apt-get purge -y -o DPkg::Lock::Timeout=600 zabbix-agent2 zabbix-agent2-plugin-postgresql zabbix-release") ||
			strings.Contains(log, "nginx") {
			t.Errorf("%s: purge\n%s", name, log)
		}
	}
}

// Het script leest /etc/os-release, dat zelf VERSION zet ("13 (trixie)"):
// de versie van Zabbix mag daar niet door overschreven worden.
func TestScriptKeepsZabbixVersion(t *testing.T) {
	if _, err := os.Stat("/etc/os-release"); err != nil {
		t.Skip("geen /etc/os-release")
	}
	s := Script(testConfig(), strings.Repeat("ab", 32))
	head := s[:strings.Index(s, "case \"$ID\" in")]
	head = strings.Replace(head, "trap 'rm -f \"$0\"' EXIT\n", "", 1)
	f := filepath.Join(t.TempDir(), "s.sh")
	if err := os.WriteFile(f, []byte(head+"echo \"$ZBX_VERSION|$ID|$VERSION_ID\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", f).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.HasPrefix(string(out), "8.0|") {
		t.Errorf("uitvoer %q", out)
	}
}

// Webcheck 14/12: geen zabbix-agent2 op TrueNAS, OPNsense of FreeBSD, en
// geen elk uur opnieuw proberen na "alleen op Linux".
func TestNotManageable(t *testing.T) {
	if NotManageable(protocol.Facts{OS: protocol.OSInfo{ID: "debian"}}) != "" || NotManageable(protocol.Facts{OS: protocol.OSInfo{ID: "kali"}}) != "" {
		t.Error("Linux geweigerd")
	}
	for _, f := range []protocol.Facts{{OS: protocol.OSInfo{ID: "opnsense"}}, {OS: protocol.OSInfo{ID: "freebsd"}}, {TrueNAS: &protocol.TrueNASFacts{}}} {
		if NotManageable(f) == "" {
			t.Errorf("%+v toegelaten", f.OS)
		}
	}
	if !permanentError("beheerde cronjobs draaien alleen op Linux") || permanentError("timeout") {
		t.Error("permanentError")
	}
}

// TestScriptDerivatives: Kali (ID_LIKE=debian, kali-rolling) en PikaOS
// (ID_LIKE=ubuntu) krijgen de repository van hun basis (test 19/12); iets
// zonder Debian of Ubuntu stopt met een duidelijke reden.
func TestScriptDerivatives(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	s := Script(testConfig(), strings.Repeat("ab", 32))
	head := s[:strings.Index(s, "if ! grep -rqs")]
	head = strings.Replace(head, "trap 'rm -f \"$0\"' EXIT\n", "", 1)
	for name, tc := range map[string]struct{ osRelease, debianVersion, want string }{
		"debian":            {"ID=debian\nVERSION_ID=\"13\"\n", "13.1\n", "debian|13"},
		"ubuntu":            {"ID=ubuntu\nVERSION_ID=\"24.04\"\nUBUNTU_CODENAME=noble\n", "", "ubuntu|24.04"},
		"kali":              {"ID=kali\nID_LIKE=debian\nVERSION_ID=\"2025.4\"\n", "kali-rolling\n", "debian|13"},
		"bookworm-derivaat": {"ID=mx\nID_LIKE=\"debian\"\nVERSION_ID=\"23\"\n", "12.9\n", "debian|12"},
		"pikaos":            {"ID=pika\nID_LIKE=\"ubuntu debian\"\nVERSION_ID=\"4\"\nUBUNTU_CODENAME=plucky\n", "trixie/sid\n", "ubuntu|24.04"},
		"mint-22":           {"ID=linuxmint\nID_LIKE=\"ubuntu debian\"\nVERSION_ID=\"22\"\nUBUNTU_CODENAME=noble\n", "", "ubuntu|24.04"},
		"jammy":             {"ID=pop\nID_LIKE=\"ubuntu debian\"\nVERSION_ID=\"22.04\"\nUBUNTU_CODENAME=jammy\n", "", "ubuntu|22.04"},
		"fedora":            {"ID=fedora\nID_LIKE=\"rhel\"\nVERSION_ID=41\n", "", "exit"},
	} {
		dir := t.TempDir()
		osr, dv := filepath.Join(dir, "os-release"), filepath.Join(dir, "debian_version")
		if err := os.WriteFile(osr, []byte(tc.osRelease), 0o644); err != nil {
			t.Fatal(err)
		}
		if tc.debianVersion != "" {
			if err := os.WriteFile(dv, []byte(tc.debianVersion), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		script := strings.ReplaceAll(strings.ReplaceAll(head, "/etc/os-release", osr), "/etc/debian_version", dv)
		f := filepath.Join(dir, "s.sh")
		if err := os.WriteFile(f, []byte(script+"echo \"RESULT $ID|$VERSION_ID\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", f).CombinedOutput()
		got := ""
		for _, l := range strings.Split(string(out), "\n") {
			if r, ok := strings.CutPrefix(l, "RESULT "); ok {
				got = r
			}
		}
		if tc.want == "exit" {
			if err == nil || !strings.Contains(string(out), "ID_LIKE rhel") {
				t.Errorf("%s: %v %s", name, err, out)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: kreeg %q, wil %q (%v)\n%s", name, got, tc.want, err, out)
		}
	}
}

// TestAutoApplyBacksOffAndStaysCanceled (storing 22/12): na een fout wacht
// automatisch toepassen telkens langer, en een geannuleerde taak komt niet
// terug, ook niet als ze nog in de wachtrij stond.
func TestAutoApplyBacksOffAndStaysCanceled(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	zbx := &fakeZabbix{hosts: map[string]string{}, psk: map[string]string{}}
	srv := httptest.NewServer(zbx)
	defer srv.Close()
	k := seed(t, pool, "kali", "192.168.105.20", nil, false)
	bus := &fakeBus{scripts: map[uuid.UUID]string{}, fail: map[uuid.UUID]bool{k: true}}
	s := NewService(pool, ev, runner, bus, log)
	s.Run.Poll = 10 * time.Millisecond
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	s.API = func(_, t string) *Client { return &Client{URL: srv.URL, Token: t} }
	clock := time.Now()
	s.Now = func() time.Time { return clock }
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)
	tok := "geheim-token"
	if _, err := s.UpdateSettings(ctx, events.System(), nil, SettingsInput{Settings: Settings{
		AutoApply: true, Server: "192.168.199.14", Version: "8.0", HostMetadata: "Linux", APIURL: srv.URL + "/zabbix",
		HostGroup: "ClusterForge", Templates: []string{"Linux by Zabbix agent"},
	}, Token: &tok}); err != nil {
		t.Fatal(err)
	}
	round := func() Node {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, k, clock); err != nil {
			t.Fatal(err)
		}
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			n, err := s.Node(ctx, k)
			if err != nil {
				t.Fatal(err)
			}
			if !n.ApplyRunning {
				return n
			}
			if time.Now().After(deadline) {
				t.Fatal("taak loopt te lang")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	jobsFor := func() int {
		var n int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND node_id = $2`, Kind, k).Scan(&n)
		return n
	}
	n := round()
	if n.ApplyFailures != 1 || n.AutoPaused || jobsFor() != 1 {
		t.Fatalf("eerste poging: %+v (%d taken)", n, jobsFor())
	}
	// apply_failed_at komt van de database; zet hem op de klok van de test.
	failedNow := func() {
		if _, err := pool.Exec(ctx, `UPDATE zabbix_agent_nodes SET apply_failed_at = $1`, clock); err != nil {
			t.Fatal(err)
		}
	}
	tries := 1
	for _, wait := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour} {
		failedNow()
		clock = clock.Add(wait - time.Minute)
		if round(); jobsFor() != tries {
			t.Fatalf("te vroeg opnieuw na poging %d", tries)
		}
		clock = clock.Add(2 * time.Minute)
		tries++
		if n = round(); jobsFor() != tries || n.ApplyFailures != tries {
			t.Fatalf("na %s: %+v (%d taken)", wait, n, jobsFor())
		}
	}
	if d := RetryAfter(100); d != 24*time.Hour {
		t.Fatalf("langste tussentijd %s", d)
	}

	// De wachtrij staat stil en iemand annuleert de wachtende taak.
	cancel()
	time.Sleep(200 * time.Millisecond)
	clock = clock.Add(48 * time.Hour)
	beat := func() {
		if _, err := pool.Exec(ctx, `UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, k, clock); err != nil {
			t.Fatal(err)
		}
	}
	beat()
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	n, err = s.Node(ctx, k)
	if err != nil || !n.ApplyRunning {
		t.Fatalf("geen wachtende taak: %v %+v", err, n)
	}
	tries++
	if _, err := runner.Cancel(ctx, *n.ApplyJobID, events.System()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		clock = clock.Add(48 * time.Hour)
		beat()
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n, err = s.Node(ctx, k); err != nil || !n.AutoPaused || jobsFor() != tries {
		t.Fatalf("geannuleerde taak kwam terug: %v %+v (%d taken, verwacht %d)", err, n, jobsFor(), tries)
	}
	rctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	go runner.Run(rctx2)
	// Andere instellingen: weer proberen.
	if _, err := pool.Exec(ctx, `UPDATE zabbix_agent_settings SET host_metadata = 'Linux kali'`); err != nil {
		t.Fatal(err)
	}
	if n = round(); jobsFor() != tries+1 || n.ApplyFailures != 1 || n.AutoPaused {
		t.Fatalf("na andere instellingen: %+v (%d taken)", n, jobsFor())
	}
}

// TestAutoApplyKeepsQueueFree (storing 22/12): nieuwe nodes zetten samen
// hoogstens MaxAutoJobs taken in de wachtrij.
func TestAutoApplyKeepsQueueFree(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	for i := range 6 {
		seed(t, pool, fmt.Sprintf("nieuw-%d", i), fmt.Sprintf("192.0.2.%d", 10+i), nil, false)
	}
	s := NewService(pool, ev, runner, &fakeBus{scripts: map[uuid.UUID]string{}, fail: map[uuid.UUID]bool{}}, log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	s.lastProxy = time.Now()
	tok := "geheim-token"
	if _, err := s.UpdateSettings(ctx, events.System(), nil, SettingsInput{Settings: Settings{
		AutoApply: true, Server: "192.0.2.1", Version: "8.0", HostMetadata: "Linux", APIURL: "http://192.0.2.1/zabbix",
		HostGroup: "ClusterForge", Templates: []string{"Linux by Zabbix agent"},
	}, Token: &tok}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1`, Kind).Scan(&n); err != nil || n != MaxAutoJobs {
		t.Fatalf("%d taken in de wachtrij, verwacht %d (%v)", n, MaxAutoJobs, err)
	}
}

// TestAutoApplyOffLeavesNewNodesAlone: met automatisch toepassen uit krijgt
// een nieuwe node de Zabbix-agent niet, ook al is de rest ingesteld.
func TestAutoApplyOffLeavesNewNodesAlone(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	seed(t, pool, "nieuw", "192.0.2.10", nil, false)
	s := NewService(pool, ev, jobs.NewRunner(pool, ev, log), &fakeBus{scripts: map[uuid.UUID]string{}, fail: map[uuid.UUID]bool{}}, log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.Box = box
	s.lastProxy = time.Now()
	tok := "geheim-token"
	set := Settings{
		Server: "192.0.2.1", Version: "8.0", HostMetadata: "Linux", APIURL: "http://192.0.2.1/zabbix",
		HostGroup: "ClusterForge", Templates: []string{"Linux by Zabbix agent"},
	}
	for _, step := range []struct {
		auto bool
		want int
	}{{false, 0}, {true, 1}} {
		set.AutoApply = step.auto
		if _, err := s.UpdateSettings(ctx, events.System(), nil, SettingsInput{Settings: set, Token: &tok}); err != nil {
			t.Fatal(err)
		}
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1`, Kind).Scan(&n); err != nil || n != step.want {
			t.Fatalf("automatisch=%v: %d taken, verwacht %d (%v)", step.auto, n, step.want, err)
		}
	}
}
