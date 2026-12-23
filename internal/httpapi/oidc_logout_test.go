package httpapi

import (
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/oidc/oidctest"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 10: uitloggen na een login via Authentik geeft het adres om ook
// daar uit te loggen; na een login met wachtwoord niet.
func TestOIDCLogout(t *testing.T) {
	e := newTestEnv(t)
	f := oidctest.New(t, "clusterforge", "geheim")
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleAdmin)
	admin := e.client()
	admin.login("morgan", "een-lang-wachtwoord", "")
	settings := map[string]any{
		"enabled": true, "issuer": f.Issuer, "client_id": "clusterforge", "client_secret": "geheim",
		"redirect_url": "", "button_label": "", "admin_group": "", "viewer_group": "",
		"auto_create": true, "link_by_username": true, "trust_mfa": false, "password": "een-lang-wachtwoord",
	}
	var got struct {
		LogoutAtProvider bool `json:"logout_at_provider"`
	}
	if s := admin.do("PUT", "/api/v1/security/oidc", settings, &got); s != 200 || !got.LogoutAtProvider {
		t.Fatalf("instellen: %d %+v (standaard aan)", s, got)
	}

	type out struct {
		EndSessionURL string `json:"end_session_url"`
	}
	oidcLinkLocal(t, e, f, "morgan", "een-lang-wachtwoord", map[string]any{"sub": "s-morgan", "preferred_username": "morgan"})
	login := func() *client {
		b := e.browser()
		oidcLogin(t, b, f, "/api/v1/auth/oidc/start", map[string]any{"sub": "s-morgan", "preferred_username": "morgan"})
		var m oidcMe
		if s := b.do("GET", "/api/v1/auth/me", nil, &m); s != 200 || m.AuthMethod != "oidc" {
			t.Fatalf("me: %d %+v", s, m)
		}
		b.csrf = m.CsrfToken
		return b
	}
	b := login()
	var o out
	if s := b.do("POST", "/api/v1/auth/logout", nil, &o); s != 200 || !strings.HasPrefix(o.EndSessionURL, f.Srv.URL+"/application/o/clusterforge/end-session/") || !strings.Contains(o.EndSessionURL, "client_id=clusterforge") {
		t.Fatalf("uitloggen via Authentik: %d %+v", s, o)
	}
	if s := b.do("GET", "/api/v1/auth/me", nil, nil); s != 401 {
		t.Fatalf("sessie moet weg zijn: %d", s)
	}

	// Met wachtwoord: geen adres.
	o = out{}
	if s := admin.do("POST", "/api/v1/auth/logout", nil, &o); s != 200 || o.EndSessionURL != "" {
		t.Fatalf("uitloggen met wachtwoord: %d %+v", s, o)
	}

	// Uitgezet: geen adres, de rest van de instellingen blijft.
	admin = e.client()
	admin.login("morgan", "een-lang-wachtwoord", "")
	settings["logout_at_provider"] = false
	delete(settings, "client_secret")
	if s := admin.do("PUT", "/api/v1/security/oidc", settings, &got); s != 200 || got.LogoutAtProvider {
		t.Fatalf("uitzetten: %d %+v", s, got)
	}
	// Zonder het veld blijft het uit.
	delete(settings, "logout_at_provider")
	if s := admin.do("PUT", "/api/v1/security/oidc", settings, &got); s != 200 || got.LogoutAtProvider {
		t.Fatalf("ongewijzigd laten: %d %+v", s, got)
	}
	b = login()
	o = out{}
	if s := b.do("POST", "/api/v1/auth/logout", nil, &o); s != 200 || o.EndSessionURL != "" {
		t.Fatalf("uitgezet: %d %+v", s, o)
	}
}
