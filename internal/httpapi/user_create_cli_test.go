package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 349: `user create` op de server maakt een lokale gebruiker met een
// tijdelijk wachtwoord; de eerste login vraagt een eigen wachtwoord en 2FA.
func TestCreateLocalUserByCLI(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	res, err := e.auth.CreateLocalUserByCLI(ctx, "nood", store.UserRoleAdmin, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if res.TempPassword == "" || res.ExpiresAt.Before(time.Now().Add(time.Hour)) {
		t.Fatalf("resultaat: %+v", res)
	}
	if _, err := e.auth.CreateLocalUserByCLI(ctx, "nood", store.UserRoleViewer, 0); err == nil {
		t.Fatal("dubbele naam aanvaard")
	}
	c := e.client()
	s, body, _ := c.login("nood", res.TempPassword, "")
	if s != http.StatusOK {
		t.Fatalf("login met tijdelijk wachtwoord: %d %+v", s, body)
	}
	var via string
	if err := e.pool.QueryRow(ctx, `SELECT payload->>'via' FROM events WHERE action = 'user.created' AND payload->>'username' = 'nood'`).Scan(&via); err != nil || via != "cli" {
		t.Fatalf("logboek: %q %v", via, err)
	}
}
