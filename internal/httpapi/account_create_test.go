package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 325: een lokale gebruiker aanmaken vanuit de GUI.
func TestCreateAccount(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var er apiErr
	if s := c.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "lezer", "role": "viewer", "password": "fout"}, &er); s != http.StatusBadRequest || er.Code != "invalid_credentials" {
		t.Fatalf("fout wachtwoord: %d %+v", s, er)
	}
	var res struct {
		ID           string    `json:"id"`
		Username     string    `json:"username"`
		Role         string    `json:"role"`
		TempPassword string    `json:"temp_password"`
		ExpiresAt    time.Time `json:"expires_at"`
	}
	if s := c.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "lezer", "role": "viewer", "valid_hours": 2, "password": "een-lang-wachtwoord"}, &res); s != http.StatusCreated {
		t.Fatalf("aanmaken: %d", s)
	}
	if res.Role != "viewer" || len(res.TempPassword) < 20 || time.Until(res.ExpiresAt) > 2*time.Hour+time.Minute {
		t.Fatalf("antwoord: %+v", res)
	}
	if s := c.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "Lezer", "role": "admin", "password": "een-lang-wachtwoord"}, &er); s != http.StatusConflict || er.Code != "username_taken" {
		t.Fatalf("dubbel: %d %+v", s, er)
	}
	if s := c.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "x", "role": "viewer", "password": "een-lang-wachtwoord"}, &er); s != http.StatusBadRequest {
		t.Fatalf("te korte naam: %d %+v", s, er)
	}
	// Backlog 335: de lijst toont het openstaande tijdelijke wachtwoord.
	tempOpen := func() bool {
		var list struct {
			Items []struct {
				Username string     `json:"username"`
				Temp     *time.Time `json:"temp_password_expires_at"`
			} `json:"items"`
		}
		c.do("GET", "/api/v1/auth/oidc/accounts", nil, &list)
		for _, a := range list.Items {
			if a.Username == "lezer" {
				return a.Temp != nil
			}
		}
		t.Fatal("lezer staat niet in de lijst")
		return false
	}
	if !tempOpen() {
		t.Fatal("tijdelijk wachtwoord staat niet open")
	}
	// De nieuwe gebruiker meldt aan met het tijdelijke wachtwoord en moet
	// eerst een eigen wachtwoord en 2FA instellen.
	l := e.client()
	if s, _, _ := l.login("lezer", res.TempPassword, ""); s != http.StatusOK {
		t.Fatalf("eerste login: %d", s)
	}
	var m userFlags
	l.do("GET", "/api/v1/auth/me", nil, &m)
	if !m.User.MustChangePassword || !m.User.MustSetupTotp {
		t.Fatalf("me: %+v", m.User)
	}
	if s := l.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "nog", "role": "admin"}, nil); s == http.StatusCreated {
		t.Fatalf("kijker maakt account: %d", s)
	}
	if s, _, _ := e.client().login("lezer", res.TempPassword, ""); s == http.StatusOK {
		t.Fatal("tijdelijk wachtwoord werkt twee keer")
	}
	if tempOpen() {
		t.Fatal("gebruikt tijdelijk wachtwoord staat nog open")
	}
	var role store.UserRole
	var actor string
	if err := e.pool.QueryRow(ctx, `SELECT u.role, ev.actor_type FROM users u JOIN events ev ON ev.subject_id = u.id::text AND ev.action = 'user.created' WHERE u.username = 'lezer'`).Scan(&role, &actor); err != nil || role != store.UserRoleViewer || actor != "user" {
		t.Fatalf("rol/logboek: %v %v %v", role, actor, err)
	}
}
