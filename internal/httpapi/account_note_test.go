package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 346: een notitie per account (wie, waarvoor, waar het wachtwoord ligt).
func TestSetAccountNote(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var pietID string
	_ = e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'piet'`).Scan(&pietID)
	url := "/api/v1/auth/accounts/" + pietID + "/note"
	var er apiErr
	if s := piet.do("PUT", url, map[string]any{"note": "ik"}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker schrijft notitie: %d", s)
	}
	if s := c.do("PUT", url, map[string]any{"note": strings.Repeat("é", 501)}, &er); s != http.StatusBadRequest {
		t.Fatalf("te lang: %d %+v", s, er)
	}
	if s := c.do("PUT", url, map[string]any{"note": "  Test-kijker van Morgan  "}, &er); s != http.StatusNoContent {
		t.Fatalf("notitie: %d %+v", s, er)
	}
	if s := c.do("PUT", url, map[string]any{"note": "Test-kijker van Morgan"}, &er); s != http.StatusNoContent {
		t.Fatalf("zelfde notitie: %d %+v", s, er)
	}
	var list struct {
		Items []struct {
			Username string `json:"username"`
			Note     string `json:"note"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/auth/oidc/accounts", nil, &list); s != http.StatusOK {
		t.Fatalf("lijst: %d", s)
	}
	found := false
	for _, a := range list.Items {
		if a.Username == "piet" {
			found = a.Note == "Test-kijker van Morgan"
		}
	}
	if !found {
		t.Fatalf("notitie niet in de lijst: %+v", list)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'user.note_changed'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}
