package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 313: een account uitschakelen en weer inschakelen.
func TestSetAccountDisabled(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var pietID, adminID string
	if err := e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'piet'`).Scan(&pietID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'admin'`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	var er apiErr
	url := "/api/v1/auth/accounts/" + pietID + "/disabled"
	if s := piet.do("PUT", url, map[string]any{"disabled": true, "password": "een-lang-wachtwoord"}, nil); s != http.StatusForbidden {
		t.Fatalf("als kijker: %d", s)
	}
	if s := c.do("PUT", url, map[string]any{"disabled": true, "password": "fout"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("fout wachtwoord: %d %+v", s, er)
	}
	if s := c.do("PUT", url, map[string]any{"disabled": true, "password": "een-lang-wachtwoord"}, nil); s != http.StatusNoContent {
		t.Fatalf("uitschakelen: %d", s)
	}
	if s := piet.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("sessie van piet na uitschakelen: %d", s)
	}
	if s, _, _ := e.client().login("piet", "een-lang-wachtwoord", ""); s == http.StatusOK {
		t.Fatal("piet meldt nog aan")
	}
	if s := c.do("PUT", url, map[string]any{"disabled": true, "password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "unchanged" {
		t.Fatalf("twee keer: %d %+v", s, er)
	}
	if s := c.do("PUT", url, map[string]any{"disabled": false, "password": "een-lang-wachtwoord"}, nil); s != http.StatusNoContent {
		t.Fatalf("inschakelen: %d", s)
	}
	if s, _, _ := e.client().login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet na inschakelen: %d", s)
	}
	// Je eigen account en de laatste beheerder blijven aan.
	if s := c.do("PUT", "/api/v1/auth/accounts/"+adminID+"/disabled", map[string]any{"disabled": true, "password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "own_account" {
		t.Fatalf("eigen account: %d %+v", s, er)
	}
	// Een andere beheerder uitschakelen mag zolang er een actieve overblijft.
	e.createUser("tweede", "een-lang-wachtwoord", store.UserRoleAdmin)
	var tweedeID string
	if err := e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'tweede'`).Scan(&tweedeID); err != nil {
		t.Fatal(err)
	}
	if s := c.do("PUT", "/api/v1/auth/accounts/"+tweedeID+"/disabled", map[string]any{"disabled": true, "password": "een-lang-wachtwoord"}, &er); s != http.StatusNoContent {
		t.Fatalf("tweede uit: %d %+v", s, er)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('user.disabled', 'user.enabled')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}
