package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Backlog 128: de eerste login vanaf een adres geeft één regel; nog eens
// vanaf hetzelfde adres niet meer, een ander adres wel.
func TestLoginNewIP(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	count := func(first string) (n int) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'auth.login_new_ip' AND payload->>'first' = $1`, first).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("true"); n != 1 {
		t.Fatalf("eerste login: %d", n)
	}
	e.client().login("admin", "een-lang-wachtwoord", "")
	if n := count("true") + count("false"); n != 1 {
		t.Fatalf("zelfde adres: %d", n)
	}
	var id string
	if err := e.pool.QueryRow(ctx, `UPDATE users SET known_ips = '{198.51.100.7}' RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.client().login("admin", "een-lang-wachtwoord", "")
	if n := count("false"); n != 1 {
		t.Fatalf("ander adres: %d", n)
	}
	var known []string
	if err := e.pool.QueryRow(ctx, `SELECT known_ips FROM users WHERE id = $1`, id).Scan(&known); err != nil || len(known) != 2 {
		t.Fatalf("gekend: %v %v", known, err)
	}
}

// Backlog 137: de eigen gekende adressen zien en wissen.
func TestClearMyKnownIPs(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var out struct {
		KnownIPs []string `json:"known_ips"`
	}
	if s := c.do("GET", "/api/v1/auth/sessions", nil, &out); s != 200 || len(out.KnownIPs) != 1 {
		t.Fatalf("lijst: %d %v", s, out.KnownIPs)
	}
	var del struct {
		Cleared int `json:"cleared"`
	}
	if s := c.do("DELETE", "/api/v1/auth/known-ips", nil, &del); s != 200 || del.Cleared != 1 {
		t.Fatalf("wissen: %d %+v", s, del)
	}
	if s := c.do("GET", "/api/v1/auth/sessions", nil, &out); s != 200 || len(out.KnownIPs) != 0 {
		t.Fatalf("na wissen: %d %v", s, out.KnownIPs)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'auth.known_ips_cleared'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("event: %d %v", n, err)
	}
	// Nog eens: niets te wissen, geen tweede regel.
	if s := c.do("DELETE", "/api/v1/auth/known-ips", nil, &del); s != 200 || del.Cleared != 0 {
		t.Fatalf("leeg: %d %+v", s, del)
	}
}

// Backlog 144: logins per gebruiker in het weekrapport.
func TestWeekReportLogins(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'admin'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'user', $1, 'auth.login_failed', '{"ip": "203.0.113.9"}'),
		('system', 'user', $1, 'auth.login_new_ip', '{"ip": "198.51.100.7", "first": false}'),
		('system', 'user', $1, 'auth.login', '{}'),
		('system', 'user', 'onbekend', 'auth.login_failed', '{}')`, id); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	now := time.Now()
	if err := e.api.weekReportLogins(ctx, now.Add(-time.Hour), now.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Logins) != 1 {
		t.Fatalf("%+v", out.Logins)
	}
	l := out.Logins[0]
	if l.Username != "admin" || l.Logins != 2 || l.Failed != 1 || l.NewIPs != 1 || len(l.IPs) != 1 || l.IPs[0] != "198.51.100.7" {
		t.Fatalf("%+v", l)
	}
}

// Backlog 146: een sessie van een adres dat de laatste week nieuw was,
// krijgt een label.
func TestSessionNewIPLabel(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	type sess struct {
		IP    string `json:"ip"`
		NewIP bool   `json:"new_ip"`
	}
	var out struct {
		Items []sess `json:"items"`
	}
	if s := c.do("GET", "/api/v1/auth/sessions", nil, &out); s != 200 || len(out.Items) != 1 || out.Items[0].NewIP {
		t.Fatalf("eerste login is geen nieuw adres: %d %+v", s, out.Items)
	}
	ip := out.Items[0].IP
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'user', (SELECT id::text FROM users WHERE username = 'admin'), 'auth.login_new_ip', jsonb_build_object('ip', $1::text, 'first', false))`, ip); err != nil {
		t.Fatal(err)
	}
	if s := c.do("GET", "/api/v1/auth/sessions", nil, &out); s != 200 || !out.Items[0].NewIP {
		t.Fatalf("nieuw adres: %d %+v", s, out.Items)
	}
}

// Backlog 179: loginblokkades in het weekrapport.
func TestWeekReportLoginBlocks(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'auth', 'login', 'auth.login_blocked', '{"kind": "user", "key": "morgan"}'),
		('system', 'auth', 'login', 'auth.login_blocked', '{"kind": "user", "key": "morgan"}'),
		('system', 'auth', 'login', 'auth.login_blocked', '{"kind": "ip", "key": "203.0.113.9"}')`); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	now := time.Now()
	if err := e.api.weekReportLoginBlocks(ctx, now.Add(-time.Hour), now.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	b := out.LoginBlocks
	if b.Total != 3 || b.ByUser != 2 || b.ByIP != 1 || len(b.Top) != 2 || b.Top[0].Key != "morgan" || b.Top[0].Count != 2 {
		t.Fatalf("%+v", b)
	}
	csv := string(weekReportCSV(out, time.Local))
	if !strings.Contains(csv, "loginblokkades") {
		t.Fatalf("csv: %s", csv)
	}
}
