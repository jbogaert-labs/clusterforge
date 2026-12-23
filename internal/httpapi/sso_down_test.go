package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 330 (SSO-principe van Morgan, 1/12): Authentik is een toevoeging.
// Ligt Authentik plat, dan werkt de lokale login gewoon, ook voor een
// break-glass-account, en de loginpagina blijft laden.
func TestLocalLoginWhenAuthentikDown(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	// Een issuer die niet antwoordt: de server is al gestopt.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if _, err := e.pool.Exec(ctx, `INSERT INTO oidc_settings (enabled, issuer, client_id) VALUES (true, $1, 'cf')
		ON CONFLICT (id) DO UPDATE SET enabled = true, issuer = $1, client_id = 'cf'`, dead.URL); err != nil {
		t.Fatal(err)
	}
	e.createUser("nood", "een-lang-wachtwoord", store.UserRoleAdmin)
	if _, err := e.pool.Exec(ctx, `UPDATE users SET break_glass = true WHERE username = 'nood'`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var o struct {
		Enabled   bool  `json:"enabled"`
		Reachable *bool `json:"reachable"`
	}
	// Backlog 332: de loginpagina weet dat Authentik niet antwoordt.
	if s := e.client().do("GET", "/api/v1/auth/oidc", nil, &o); s != http.StatusOK || !o.Enabled || o.Reachable == nil || *o.Reachable {
		t.Fatalf("loginpagina: %d %+v", s, o)
	}
	for _, u := range []string{"admin", "nood"} {
		if s, _, er := e.client().login(u, "een-lang-wachtwoord", ""); s != http.StatusOK {
			t.Fatalf("lokale login %s met Authentik plat: %d %+v", u, s, er)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("lokale login wacht op Authentik: %s", d)
	}
	// Backlog 333: Wat moet ik doen zegt het ook.
	if items := e.api.authentikDownAttention(ctx); len(items) != 1 || items[0].Id != "authentik-unreachable" {
		t.Fatalf("aandacht: %+v", items)
	}
	// Naar Authentik gaan mislukt netjes: terug naar /login met een fout.
	if loc := e.browser().location("/api/v1/auth/oidc/start"); !strings.HasPrefix(loc, "/login?oidc_fout=") {
		t.Fatalf("start stuurt naar %q", loc)
	}
}

// Backlog 334: /metrics zegt of Authentik aan staat en antwoordt.
func TestPromOIDC(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	m := &promWriter{}
	e.api.promOIDC(ctx, m)
	if out := m.b.String(); !strings.Contains(out, `clusterforge_oidc{kind="enabled"} 0`) || !strings.Contains(out, `clusterforge_oidc{kind="reachable"} 0`) {
		t.Fatalf("uit:\n%s", out)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if _, err := e.pool.Exec(ctx, `INSERT INTO oidc_settings (enabled, issuer, client_id) VALUES (true, $1, 'cf')
		ON CONFLICT (id) DO UPDATE SET enabled = true, issuer = $1, client_id = 'cf'`, dead.URL); err != nil {
		t.Fatal(err)
	}
	m = &promWriter{}
	e.api.promOIDC(ctx, m)
	if out := m.b.String(); !strings.Contains(out, `clusterforge_oidc{kind="enabled"} 1`) || !strings.Contains(out, `clusterforge_oidc{kind="reachable"} 0`) {
		t.Fatalf("aan, plat:\n%s", out)
	}
}
