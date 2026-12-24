package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// accountNames are the names and addresses in the test data that only an
// administrator reads.
var accountNames = []string{
	"anna-hoofd", "reserve-hoofd", "slapend-account", "vergeten-account", "vast-account",
	"sleutel-dashboard", "sleutel-scanner", "203.0.113.2", "198.51.100.7",
}

// accountData fills the database with accounts, sign-ins, blocks and keys
// for every line and report about them.
func (e *testEnv) accountData(t *testing.T) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO users (username, password_hash, role) VALUES ('anna-hoofd', 'x', 'admin')`,
		`INSERT INTO users (username, password_hash, role, break_glass, created_at) VALUES ('reserve-hoofd', 'x', 'admin', true, now() - interval '200 days')`,
		`INSERT INTO users (username, password_hash, role, created_at) VALUES ('slapend-account', 'x', 'viewer', now() - interval '200 days')`,
		`INSERT INTO users (username, password_hash, role, must_change_password, temp_password_expires_at) VALUES ('vergeten-account', 'x', 'viewer', true, now() - interval '1 hour')`,
		`INSERT INTO login_guard (key, blocked_until) VALUES ('u:vast-account', now() + interval '10 minutes'), ('i:203.0.113.2', now() + interval '10 minutes')`,
		`INSERT INTO api_tokens (name, token_hash, prefix, scopes, created_at, last_used_at, expires_at)
			VALUES ('sleutel-dashboard', 'a', 'cfa_', '{read}', now() - interval '200 days', now() - interval '100 days', now() + interval '3 days')`,
		`INSERT INTO security_import_tokens (name, token_hash, created_at, last_used_at, expires_at)
			VALUES ('sleutel-scanner', 'b', now() - interval '200 days', now() - interval '100 days', now() + interval '3 days')`,
		`INSERT INTO api_token_usage (token_id, day, requests) SELECT id, current_date, 12 FROM api_tokens WHERE name = 'sleutel-dashboard'`,
		`INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			SELECT now() - make_interval(secs => 60 + g), 'system', 'api_token', t.id::text, a.action, jsonb_build_object('name', t.name, 'ip', '203.0.113.2' || g)
			FROM api_tokens t, generate_series(1, 6) g, (VALUES ('api_token.new_ip'), ('api_token.rate_limited')) a(action) WHERE t.name = 'sleutel-dashboard'`,
		`INSERT INTO events (ts, actor_type, actor_id, subject_type, subject_id, action, payload)
			SELECT now() - interval '1 minute', 'user', u.id::text, 'user', u.id::text, a.action, a.payload::jsonb FROM users u, (VALUES
				('auth.login', '{"username": "anna-hoofd", "ip": "198.51.100.7"}'),
				('auth.login_new_ip', '{"username": "anna-hoofd", "ip": "198.51.100.7"}'),
				('auth.login_failed', '{"username": "anna-hoofd", "ip": "192.0.2.50"}'),
				('user.role_changed', '{"username": "anna-hoofd", "name": "anna-hoofd", "from": "viewer", "to": "admin"}')) a(action, payload)
			WHERE u.username = 'anna-hoofd'`,
		`INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			SELECT now() - interval '1 minute', 'system', 'user', id::text, 'auth.break_glass_login', '{"username": "reserve-hoofd", "ip": "198.51.100.7"}'
			FROM users WHERE username = 'reserve-hoofd'`,
		`INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload) VALUES
			(now() - interval '1 minute', 'system', 'auth', 'login', 'auth.login_blocked', '{"kind": "user", "key": "vast-account", "minutes": 15}'),
			(now() - interval '1 minute', 'system', 'auth', 'login', 'auth.login_blocked', '{"kind": "ip", "key": "203.0.113.2", "minutes": 60}')`,
		`INSERT INTO notify_problems (key, id, title, body, event, priority, opened_at, last_at, sent_at, resolved_at) VALUES
			('k1', 'p1', 'Login vanaf een nieuw adres: anna-hoofd', 'anna-hoofd logde in vanaf 198.51.100.7', 'auth.login_new_ip', 3, now(), now(), now(), NULL),
			('k2', 'p2', 'Aangemeld met het break-glass-account', 'reserve-hoofd vanaf 198.51.100.7', 'auth.break_glass_login', 5, now(), now(), now(), now()),
			('k3', 'p3', 'Taak mislukt', 'back-up van web', 'job.failed', 3, now(), now(), now(), NULL)`,
		`INSERT INTO notify_log (ts, event, level, title, key, outcome) VALUES
			(now(), 'auth.login_new_ip', 'warning', 'Login vanaf een nieuw adres: anna-hoofd', 'k', 'sent'),
			(now(), 'job.failed', 'warning', 'Taak mislukt', 'j', 'sent')`,
	} {
		if _, err := e.pool.Exec(t.Context(), q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
}

func namesIn(body string) []string {
	var out []string
	for _, n := range accountNames {
		if strings.Contains(body, n) {
			out = append(out, n)
		}
	}
	return out
}

// Pages for everyone say how many accounts, sign-ins and keys need
// attention. Which ones, and from which address, is for administrators.
func TestViewerAccountNames(t *testing.T) {
	e, c, _ := aiSetup(t)
	e.api.meldcentrum = meldcentrum.NewService(e.pool, nil, nil)
	if s := c.do("PUT", "/api/v1/plugins/centrale-meldingen", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin: %d", s)
	}
	for _, title := range []string{"auth.login_new_ip|Login vanaf een nieuw adres: anna-hoofd", "job.failed|Taak mislukt"} {
		if s := c.do("POST", "/api/v1/notify/mute", map[string]any{"event": title, "mute": true}, nil); s != http.StatusNoContent {
			t.Fatalf("mute %s: %d", title, s)
		}
	}
	key, _ := aiMint(t, c, "ai-lezen", []string{"ai.read"})
	e.accountData(t)
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	get := func(c *client, path string) string {
		t.Helper()
		s, _, body := c.get("/api/v1" + path)
		if s != http.StatusOK {
			t.Fatalf("%s: %d %s", path, s, body)
		}
		return body
	}
	today := time.Now().Format("2006-01-02")
	for _, x := range []struct {
		path string
		// admin are names an administrator does read there.
		admin []string
	}{
		{"/attention", accountNames[:8]},
		{"/week", []string{"anna-hoofd", "slapend-account", "sleutel-dashboard"}},
		{"/week-report?week=" + today, []string{"anna-hoofd", "reserve-hoofd", "vast-account", "sleutel-dashboard", "198.51.100.7"}},
		{"/week-report?format=csv&week=" + today, []string{"anna-hoofd", "reserve-hoofd", "vast-account", "sleutel-dashboard", "198.51.100.7"}},
		{"/soc", []string{"anna-hoofd"}},
		{"/notify-central", []string{"anna-hoofd", "reserve-hoofd", "198.51.100.7"}},
		{"/notify/noise", []string{"anna-hoofd"}},
		{"/notify", []string{"anna-hoofd"}},
	} {
		full := get(c, x.path)
		for _, n := range x.admin {
			if !strings.Contains(full, n) {
				t.Errorf("%s for an administrator is without %s", x.path, n)
			}
		}
		if got := namesIn(get(v, x.path)); len(got) > 0 {
			t.Errorf("%s for a read-only user names %v", x.path, got)
		}
	}
	// The AI reads as a read-only user.
	for _, path := range []string{"/read/attention", "/read/week", "/read/week-report?week=" + today, "/read/soc", "/read/notify-central", "/read/notify/noise", "/state"} {
		var body string
		s, _ := aiCall(t, c, "GET", "/api/ai/v1"+path, key, nil, &body)
		if s != http.StatusOK && s != http.StatusForbidden {
			t.Errorf("%s: %d %s", path, s, body)
		}
		if got := namesIn(body); len(got) > 0 {
			t.Errorf("%s with an AI key names %v", path, got)
		}
	}
	var body string
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht", key, map[string]any{}, &body); s != http.StatusOK || !strings.Contains(body, "admins-no-2fa") {
		t.Errorf("tool aandacht: %d %s", s, body)
	} else if got := namesIn(body); len(got) > 0 {
		t.Errorf("tool aandacht with an AI key names %v", got)
	}
}

// zabbixStub answers calls to the API of Zabbix with fixed results.
type zabbixStub map[string]string

func (z zabbixStub) Call(_ context.Context, method string, _, out any) error {
	res, ok := z[method]
	if !ok {
		res = "[]"
	}
	return json.Unmarshal([]byte(res), out)
}

// The changes next to a Zabbix problem are lines of the log: a read-only
// user sees what changed, not the security of the node nor from which
// address an administrator worked.
func TestViewerZabbixChanges(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	if _, err := e.pool.Exec(ctx, `INSERT INTO nodes (hostname) VALUES ('web1')`); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"node.updated", "configfile.written"} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, actor_id, subject_type, subject_id, action, payload)
			SELECT now() - interval '70 minutes', 'user', u.id::text, 'node', n.id::text, $1,
				'{"path": "/etc/haproxy/haproxy.cfg", "origin": {"ip": "198.51.100.7", "session": "0123abcd"}}'
			FROM users u, nodes n WHERE u.username = 'admin'`, action); err != nil {
			t.Fatal(err)
		}
	}
	z := zabbixmon.NewService(e.pool, nil, nil, nil)
	z.Client = func(context.Context) (zabbixmon.API, string, error) {
		return zabbixStub{
			"apiinfo.version": `"7.0.0"`,
			"host.get":        `[{"hostid": "10", "host": "web1", "name": "web1", "status": "0"}]`,
			"event.get": fmt.Sprintf(`[{"eventid": "500", "objectid": "77", "clock": "%d", "name": "Disk full", "severity": "4",
				"hosts": [{"hostid": "10", "name": "web1"}]}]`, time.Now().Add(-time.Hour).Unix()),
		}, "http://zabbix.example", nil
	}
	if err := z.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	e.api.zabbixMon = z
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	const path = "/api/v1/zabbix-problem?eventid=500"
	s, _, body := c.get(path)
	if s != http.StatusOK || !strings.Contains(body, "node.updated") || !strings.Contains(body, "configfile.written") || !strings.Contains(body, "198.51.100.7") {
		t.Fatalf("administrator: %d %s", s, body)
	}
	s, _, body = v.get(path)
	if s != http.StatusOK || !strings.Contains(body, "node.updated") {
		t.Fatalf("read-only user: %d %s", s, body)
	}
	for _, not := range []string{"configfile.written", "198.51.100.7", "0123abcd"} {
		if strings.Contains(body, not) {
			t.Errorf("a read-only user sees %s", not)
		}
	}
}

// A kubeconfig is a key to a cluster in the name of an account. The list of
// kubeconfigs shows a read-only user only their own, and so the timelines
// name nobody.
func TestViewerTimelineAccountNames(t *testing.T) {
	e, c, _ := aiSetup(t)
	key, _ := aiMint(t, c, "ai-lezen", []string{"ai.read"})
	ctx := t.Context()
	var cluster, incident string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (name, slug, type, environment) VALUES ('k3s-werk', 'k3s-werk', 'k3s', 'lab') RETURNING id::text`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `WITH i AS (INSERT INTO incidents (title, severity, status, started_at, detected_at)
			VALUES ('k3s-werk is down', 'high', 'open', now() - interval '1 minute', now()) RETURNING id),
		s AS (INSERT INTO incident_subjects (incident_id, subject_type, subject_id, name, cluster_id, first_status, worst_status, last_status, since)
			SELECT id, 'cluster', $1::uuid, 'k3s-werk', $1::uuid, 'down', 'down', 'down', now() - interval '1 minute' FROM i)
		SELECT id::text FROM i`, cluster).Scan(&incident); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		SELECT now() - interval '2 minutes', 'system', 'cluster', $1::text, $1::uuid, a.action, a.payload::jsonb FROM (VALUES
			('kube.access_issued', '{"name": "laptop-werkkamer", "user": "anna-hoofd", "role": "admin", "account": "cf-anna", "expires_at": "2027-01-01T00:00:00Z"}'),
			('kube.access_revoked', '{"name": "laptop-werkkamer", "user": "anna-hoofd", "role": "admin", "account": "cf-anna", "reason": "account uitgeschakeld"}'),
			('kube.scaled', '{"kind": "Deployment", "namespace": "demo", "name": "web", "from": 1, "to": 2}')) a(action, payload)`, cluster); err != nil {
		t.Fatal(err)
	}
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	for _, path := range []string{"/clusters/" + cluster + "/timeline", "/incidents/" + incident} {
		s, _, body := c.get("/api/v1" + path)
		if s != http.StatusOK || !strings.Contains(body, "laptop-werkkamer") || !strings.Contains(body, "anna-hoofd") {
			t.Errorf("%s for an administrator: %d %s", path, s, body)
		}
		s, _, body = v.get("/api/v1" + path)
		var ai string
		as, _ := aiCall(t, c, "GET", "/api/ai/v1/read"+path, key, nil, &ai)
		for who, got := range map[string]struct {
			status int
			body   string
		}{"a read-only user": {s, body}, "an AI key": {as, ai}} {
			if got.status != http.StatusOK || !strings.Contains(got.body, "kube.scaled") {
				t.Errorf("%s for %s: %d %s", path, who, got.status, got.body)
			}
			if strings.Contains(got.body, "laptop-werkkamer") || strings.Contains(got.body, "anna-hoofd") {
				t.Errorf("%s for %s names the kubeconfig of someone else: %s", path, who, got.body)
			}
		}
	}
}
