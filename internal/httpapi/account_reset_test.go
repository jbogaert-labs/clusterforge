package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 329: een ander account herstellen vanuit de GUI.
func TestResetAccount(t *testing.T) {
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
	var er apiErr
	if s := piet.do("POST", "/api/v1/auth/accounts/"+adminID+"/reset", map[string]any{"password": "een-lang-wachtwoord"}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker reset beheerder: %d", s)
	}
	if s := c.do("POST", "/api/v1/auth/accounts/"+adminID+"/reset", map[string]any{"password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "own_account" {
		t.Fatalf("eigen account: %d %+v", s, er)
	}
	if s := c.do("POST", "/api/v1/auth/accounts/"+pietID+"/reset", map[string]any{"password": "fout"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("fout wachtwoord: %d %+v", s, er)
	}
	var res struct {
		TempPassword string    `json:"temp_password"`
		ExpiresAt    time.Time `json:"expires_at"`
		Sessions     int       `json:"sessions"`
	}
	if s := c.do("POST", "/api/v1/auth/accounts/"+pietID+"/reset", map[string]any{"password": "een-lang-wachtwoord"}, &res); s != http.StatusOK {
		t.Fatalf("reset: %d", s)
	}
	if res.TempPassword == "" || res.Sessions != 1 || time.Until(res.ExpiresAt) > time.Hour+time.Minute {
		t.Fatalf("antwoord: %+v", res)
	}
	if s := piet.do("GET", "/api/v1/auth/me", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("oude sessie: %d", s)
	}
	l := e.client()
	if s, _, _ := l.login("piet", res.TempPassword, ""); s != http.StatusOK {
		t.Fatalf("tijdelijk wachtwoord: %d", s)
	}
	var m userFlags
	l.do("GET", "/api/v1/auth/me", nil, &m)
	if !m.User.MustChangePassword || !m.User.MustSetupTotp {
		t.Fatalf("me: %+v", m.User)
	}
	var actor, via string
	if err := e.pool.QueryRow(ctx, `SELECT actor_type::text, payload->>'via' FROM events WHERE action = 'user.reset' AND subject_id = $1`, pietID).Scan(&actor, &via); err != nil || actor != "user" || via != "gui" {
		t.Fatalf("logboek: %s %s %v", actor, via, err)
	}
}
