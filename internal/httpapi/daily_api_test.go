package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Backlog 120: geremde sleutels en routes met veel 5xx in het dagoverzicht.
func TestDailyAPI(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	now := time.Now()
	e.api.routes = newRouteStats()
	if got := e.api.dailyAPI(ctx, now); len(got) != 0 {
		t.Fatalf("leeg: %v", got)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload, ts) VALUES
		('system', 'api_token', 'a', 'api_token.rate_limited', '{"name": "homepage", "kind": "api"}', now() - interval '1 hour'),
		('system', 'api_token', 'a', 'api_token.rate_limited', '{"name": "homepage", "kind": "api"}', now() - interval '3 hours'),
		('system', 'import_token', 'b', 'api_token.rate_limited', '{"name": "pentest", "kind": "import"}', now() - interval '2 hours'),
		('system', 'api_token', 'c', 'api_token.rate_limited', '{"name": "oud", "kind": "api"}', now() - interval '30 hours')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload, ts) VALUES
		('system', 'user', 'u', 'auth.login_new_ip', '{"username": "morgan", "ip": "203.0.113.5", "first": false}', now() - interval '1 hour'),
		('system', 'user', 'u', 'auth.login_new_ip', '{"username": "morgan", "ip": "10.0.0.5", "first": true}', now() - interval '2 hours'),
		('system', 'api_token', 'a', 'api_token.new_ip', '{"name": "homepage", "ip": "10.0.0.9", "first": false}', now() - interval '3 hours'),
		('system', 'user', 'onbekend', 'auth.login_failed', '{}', now() - interval '1 hour'),
		('system', 'user', 'onbekend', 'auth.login_failed', '{}', now() - interval '2 hours'),
		('system', 'user', (SELECT id::text FROM users WHERE username = 'admin'), 'auth.login_failed', '{}', now() - interval '1 hour'),
		('system', 'user', 'onbekend', 'auth.login_failed', '{}', now() - interval '30 hours')`); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		e.api.routes.note("GET /clusters", i%2 == 0, now)
	}
	got := strings.Join(e.api.dailyAPI(ctx, now), "\n")
	for _, want := range []string{"geremd: homepage (2 uur), importsleutel pentest (1 uur)", "veel 5xx in het laatste uur: GET /clusters (20 van 40)",
		"nieuwe adressen: login morgan (1), token homepage (1)", "mislukte logins: 3 (onbekende naam 2, admin 1)"} {
		if !strings.Contains(got, want) {
			t.Errorf("mist %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "oud") {
		t.Errorf("ouder dan 24 uur:\n%s", got)
	}
}
