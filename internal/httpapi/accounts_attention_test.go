package httpapi

import (
	"context"
	"strings"
	"testing"
)

// Backlog 301: actieve beheerders zonder 2FA; kijkers en uitgeschakelde
// accounts tellen niet.
func TestAdminNo2FAAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE users SET totp_enabled_at = now()`); err != nil {
		t.Fatal(err)
	}
	if items := e.api.adminNo2FAAttention(ctx); len(items) != 0 {
		t.Fatalf("iedereen met 2FA: %+v", items)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('zonder', 'x', 'admin'), ('kijker', 'x', 'viewer')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, disabled_at) VALUES ('weg', 'x', 'admin', now())`); err != nil {
		t.Fatal(err)
	}
	items := e.api.adminNo2FAAttention(ctx)
	if len(items) != 1 || items[0].Id != "admins-no-2fa" || items[0].Count != 1 || items[0].Detail != "zonder" || !strings.Contains(items[0].Title, "1 beheerder heeft") {
		t.Fatalf("%+v", items)
	}
}

// Backlog 328: break-glass bewaken.
func TestBreakGlassAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	ids := func() string {
		var s []string
		for _, it := range e.api.breakGlassAttention(ctx) {
			s = append(s, it.Id)
		}
		return strings.Join(s, ",")
	}
	if got := ids(); got != "" {
		t.Fatalf("zonder Authentik: %q", got)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO oidc_settings (enabled) VALUES (true) ON CONFLICT (id) DO UPDATE SET enabled = true`); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "break-glass-missing" {
		t.Fatalf("geen account: %q", got)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, break_glass, created_at) VALUES ('nood', 'x', 'admin', true, now() - interval '100 days')`); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "break-glass-no-2fa,break-glass-untested" {
		t.Fatalf("zonder 2FA en oud: %q", got)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE users SET totp_enabled_at = now() WHERE username = 'nood'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload)
		SELECT 'system', 'user', id::text, 'auth.break_glass_login', '{}' FROM users WHERE username = 'nood'`); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "" {
		t.Fatalf("getest met 2FA: %q", got)
	}
	m := &promWriter{}
	e.api.promAccounts(ctx, m)
	if out := m.b.String(); !strings.Contains(out, `clusterforge_accounts{kind="break_glass"} 1`) || !strings.Contains(out, `clusterforge_accounts{kind="break_glass_untested"} 0`) {
		t.Fatalf("metriek:\n%s", out)
	}
}

// Backlog 315: accounts die 90 dagen niet aanmeldden.
func TestStaleAccountsAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if items := e.api.staleAccountsAttention(ctx); len(items) != 0 {
		t.Fatalf("nieuwe accounts: %+v", items)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, created_at) VALUES
		('oud', 'x', 'viewer', now() - interval '200 days'),
		('recent', 'x', 'viewer', now() - interval '200 days'),
		('nood', 'x', 'admin', now() - interval '200 days')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE users SET break_glass = true WHERE username = 'nood'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, created_at, disabled_at) VALUES ('weg', 'x', 'viewer', now() - interval '200 days', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload)
		SELECT 'system', 'user', id::text, 'auth.login', '{}' FROM users WHERE username = 'recent'`); err != nil {
		t.Fatal(err)
	}
	items := e.api.staleAccountsAttention(ctx)
	if len(items) != 1 || items[0].Id != "accounts-stale" || items[0].Count != 1 || items[0].Detail != "oud" {
		t.Fatalf("%+v", items)
	}
	// Backlog 319: hetzelfde cijfer in /metrics.
	m := &promWriter{}
	e.api.promAccounts(ctx, m)
	if out := m.b.String(); !strings.Contains(out, `clusterforge_accounts{kind="stale"} 1`) {
		t.Fatalf("metriek:\n%s", out)
	}
}

// Backlog 336: tijdelijk wachtwoord verlopen zonder login.
func TestTempExpiredAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role, must_change_password, temp_password_expires_at, temp_password_used_at) VALUES
		('verlopen', 'x', 'viewer', true, now() - interval '1 hour', NULL),
		('geldig', 'x', 'viewer', true, now() + interval '1 hour', NULL),
		('gebruikt', 'x', 'viewer', true, now() - interval '1 hour', now() - interval '2 hours')`); err != nil {
		t.Fatal(err)
	}
	items := e.api.tempExpiredAttention(ctx)
	if len(items) != 1 || items[0].Id != "accounts-temp-expired" || items[0].Detail != "verlopen" {
		t.Fatalf("%+v", items)
	}
}
