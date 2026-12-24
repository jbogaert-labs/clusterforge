package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Jonasz1996/clusterforge/internal/oidc/oidctest"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Setting up a second factor asks who you are first: from then on its code
// confirms every sensitive change.
func TestTOTPSetupConfirms(t *testing.T) {
	const pw, setup, enable = "een-lang-wachtwoord", "/api/v1/auth/totp/setup", "/api/v1/auth/totp/enable"
	e, c := adminClient(t)
	other := e.client()
	if s, _, _ := other.login("admin", pw, ""); s != http.StatusOK {
		t.Fatalf("second session: %d", s)
	}
	var er apiErr
	for _, body := range []any{nil, map[string]any{}, map[string]any{"password": "fout-fout-fout"}} {
		if s := c.do("POST", setup, body, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
			t.Fatalf("setup with %v: %d %+v", body, s, er)
		}
	}
	var pending bool
	if err := e.pool.QueryRow(context.Background(), `SELECT totp_secret IS NOT NULL FROM users WHERE username = 'admin'`).Scan(&pending); err != nil || pending {
		t.Fatalf("a refused setup left a secret behind: %v %v", pending, err)
	}
	if s := c.do("POST", enable, map[string]any{"code": "123456"}, &er); s != http.StatusConflict || er.Code != "totp_not_pending" {
		t.Fatalf("enable without setup: %d %+v", s, er)
	}
	enableTOTP(t, c)
	// The other session signed in without the second factor.
	if s := c.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusOK {
		t.Fatalf("own session after turning it on: %d", s)
	}
	if s := other.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("other session after turning it on: %d", s)
	}
}

// A session through Authentik that is no longer fresh confirms there again,
// or with the local password.
func TestTOTPSetupThroughOIDC(t *testing.T) {
	const pw, setup = "een-lang-wachtwoord", "/api/v1/auth/totp/setup"
	e := newTestEnv(t)
	ctx := context.Background()
	f := oidctest.New(t, "clusterforge", "geheim")
	e.api.loginLimiter, e.api.ssoLimiter = newIPLimiter(time.Millisecond, 1000), newIPLimiter(time.Millisecond, 1000)
	e.createUser("morgan", pw, store.UserRoleAdmin)
	admin := e.client()
	admin.login("morgan", pw, "")
	if s := admin.do("PUT", "/api/v1/security/oidc", map[string]any{
		"enabled": true, "issuer": f.Issuer, "client_id": "clusterforge", "client_secret": "geheim", "redirect_url": "", "button_label": "",
		"admin_group": "cf-admins", "viewer_group": "cf-viewers", "auto_create": true, "link_by_username": true, "trust_mfa": false, "password": pw,
	}, nil); s != http.StatusOK {
		t.Fatalf("OIDC settings: %d", s)
	}
	claims := map[string]any{"sub": "s-morgan", "preferred_username": "morgan", "groups": []string{"cf-admins"}, "amr": []string{"pwd"}}
	oidcLinkLocal(t, e, f, "morgan", pw, claims)
	b := e.browser()
	if loc := oidcLogin(t, b, f, "/api/v1/auth/oidc/start", claims); loc != "/" {
		t.Fatalf("sign-in: %q", loc)
	}
	var m oidcMe
	b.do("GET", "/api/v1/auth/me", nil, &m)
	b.csrf = m.CsrfToken
	// Also when an administrator reset the local password: this session has
	// the whole interface open.
	for _, reset := range []bool{false, true} {
		if _, err := e.pool.Exec(ctx, `UPDATE users SET must_setup_totp = $1 WHERE username = 'morgan'`, reset); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '10 minutes', reauth_at = NULL WHERE auth_method = 'oidc'`); err != nil {
			t.Fatal(err)
		}
		var er apiErr
		if s := b.do("POST", setup, nil, &er); s != http.StatusForbidden || er.Code != "oidc_reauth_required" {
			t.Fatalf("stale session (reset %v): %d %+v", reset, s, er)
		}
		if s := b.do("POST", setup, map[string]any{"password": pw}, nil); s != http.StatusOK {
			t.Fatalf("with the local password (reset %v): %d", reset, s)
		}
		if loc := oidcLogin(t, b, f, "/api/v1/auth/oidc/start?mode=reauth", claims); loc != "/login/bevestigd?ok=1" {
			t.Fatalf("confirm again: %q", loc)
		}
		if s := b.do("POST", setup, nil, nil); s != http.StatusOK {
			t.Fatalf("after confirming (reset %v): %d", reset, s)
		}
	}
	// A code of the new secret turns it on.
	var got struct {
		Secret string `json:"secret"`
	}
	b.do("POST", setup, nil, &got)
	code, _ := totp.GenerateCode(got.Secret, time.Now())
	if s := b.do("POST", "/api/v1/auth/totp/enable", map[string]any{"code": code}, nil); s != http.StatusNoContent {
		t.Fatalf("enable: %d", s)
	}
}
