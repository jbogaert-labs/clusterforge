package auth

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The browser chooses the User-Agent; whatever is in it, the login works.
func TestSessionUserAgent(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	s, err := NewService(q, events.NewWriter(q, slog.New(slog.DiscardHandler)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var user store.User
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('admin', 'x', 'admin') RETURNING id`).Scan(&user.ID); err != nil {
		t.Fatal(err)
	}
	for _, ua := range []string{"Mozilla/5.0", "caf\xe9", strings.Repeat("a", 511) + "é"} {
		if _, err := s.newSession(ctx, user, "192.0.2.1", ua, MethodPassword, false, nil); err != nil {
			t.Errorf("User-Agent of %d bytes: %v", len(ua), err)
		}
	}
}
