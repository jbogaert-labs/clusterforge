package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 347: de sessies van een ander account bekijken en één afmelden.
func TestAccountSessions(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	p1, p2 := e.client(), e.client()
	for _, p := range []*client{p1, p2} {
		if s, _, _ := p.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
			t.Fatalf("piet login: %d", s)
		}
	}
	var pietID string
	_ = e.pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'piet'`).Scan(&pietID)
	base := "/api/v1/auth/accounts/" + pietID + "/sessions"
	if s := p1.do("GET", base, nil, nil); s != http.StatusForbidden {
		t.Fatalf("kijker ziet sessies: %d", s)
	}
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Current bool   `json:"current"`
		} `json:"items"`
	}
	if s := c.do("GET", base, nil, &out); s != http.StatusOK || len(out.Items) != 2 || out.Items[0].Current {
		t.Fatalf("sessies: %d %+v", s, out)
	}
	end := base + "/" + out.Items[0].ID + "/end"
	var er apiErr
	if s := c.do("POST", end, map[string]any{"password": "fout"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("fout wachtwoord: %d %+v", s, er)
	}
	if s := c.do("POST", end, map[string]any{"password": "een-lang-wachtwoord"}, &er); s != http.StatusNoContent {
		t.Fatalf("afmelden: %d %+v", s, er)
	}
	if s := c.do("POST", end, map[string]any{"password": "een-lang-wachtwoord"}, &er); s != http.StatusNotFound {
		t.Fatalf("twee keer: %d %+v", s, er)
	}
	// Eén van beide sessies van piet werkt nog, het account blijft actief.
	alive := 0
	for _, p := range []*client{p1, p2} {
		if s := p.do("GET", "/api/v1/auth/sessions", nil, nil); s == http.StatusOK {
			alive++
		}
	}
	if alive != 1 {
		t.Fatalf("nog actieve sessies: %d", alive)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'auth.session_ended' AND subject_id = $1 AND payload->>'door_beheerder' = 'true'`, pietID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}
