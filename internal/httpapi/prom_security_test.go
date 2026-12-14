package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Backlog 138: logins van 24 uur per uitkomst.
func TestPromLogins(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	// De login van adminClient telt mee: 1 gelukt, 1 eerste adres.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload) VALUES
		(now(), 'system', 'user', 'x', 'auth.login', '{}'), (now(), 'system', 'user', 'x', 'auth.login', '{}'),
		(now() - interval '2 days', 'system', 'user', 'x', 'auth.login', '{}'),
		(now(), 'system', 'user', 'x', 'auth.login_failed', '{}'),
		(now(), 'system', 'user', 'x', 'auth.login_new_ip', '{"first": true}'),
		(now(), 'system', 'user', 'x', 'auth.login_new_ip', '{"first": false}')`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promLogins(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"# TYPE clusterforge_logins_24h gauge",
		`clusterforge_logins_24h{outcome="success"} 3`,
		`clusterforge_logins_24h{outcome="failed"} 1`,
		`clusterforge_logins_24h{outcome="new_ip"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 296: accounts zonder 2FA en aan Authentik gekoppeld.
func TestPromAccounts(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, oidc_issuer, oidc_subject) VALUES
		('kijker-sso', 'x', 'viewer', 'https://ak', 's-1'), ('beheer-zonder', 'x', 'admin', NULL, NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, disabled_at) VALUES ('weg', 'x', 'admin', now())`); err != nil {
		t.Fatal(err)
	}
	var total, no2fa, admins int
	if err := e.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE totp_enabled_at IS NULL), count(*) FILTER (WHERE totp_enabled_at IS NULL AND role = 'admin') FROM users WHERE disabled_at IS NULL`).Scan(&total, &no2fa, &admins); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promAccounts(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"# TYPE clusterforge_accounts gauge",
		fmt.Sprintf(`clusterforge_accounts{kind="total"} %d`, total),
		fmt.Sprintf(`clusterforge_accounts{kind="without_2fa"} %d`, no2fa),
		fmt.Sprintf(`clusterforge_accounts{kind="admin_without_2fa"} %d`, admins),
		`clusterforge_accounts{kind="authentik_linked"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if admins < 1 {
		t.Errorf("beheer-zonder telt niet als beheerder zonder 2FA")
	}
}
