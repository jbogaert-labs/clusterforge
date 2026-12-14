package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 326: de rol van een ander account wijzigen.
func TestSetAccountRole(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var pietID, adminID string
	_ = e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'piet'`).Scan(&pietID)
	_ = e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'admin'`).Scan(&adminID)
	url := "/api/v1/auth/accounts/" + pietID + "/role"
	var er apiErr
	if s := piet.do("PUT", url, map[string]any{"role": "admin", "password": "een-lang-wachtwoord"}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker maakt zich beheerder: %d", s)
	}
	if s := c.do("PUT", url, map[string]any{"role": "admin", "password": "fout"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("fout wachtwoord: %d %+v", s, er)
	}
	if s := c.do("PUT", url, map[string]any{"role": "admin", "password": "een-lang-wachtwoord"}, &er); s != http.StatusNoContent {
		t.Fatalf("beheerder maken: %d %+v", s, er)
	}
	// De lopende sessie van piet heeft meteen de nieuwe rol.
	if s := piet.do("PUT", "/api/v1/auth/accounts/"+adminID+"/role", map[string]any{"role": "viewer", "password": "een-lang-wachtwoord"}, &er); s != http.StatusNoContent {
		t.Fatalf("piet zet admin terug naar kijker: %d %+v", s, er)
	}
	// Nu is piet de enige beheerder: niemand kan hem nog terugzetten, ook
	// hijzelf niet.
	if s := piet.do("PUT", url, map[string]any{"role": "viewer", "password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "own_account" {
		t.Fatalf("eigen rol: %d %+v", s, er)
	}
	if s := piet.do("PUT", "/api/v1/auth/accounts/"+adminID+"/role", map[string]any{"role": "viewer", "password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "unchanged" {
		t.Fatalf("twee keer: %d %+v", s, er)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'user.role_changed' AND payload->>'via' = 'gui'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}
