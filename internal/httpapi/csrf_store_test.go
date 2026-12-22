package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/sealing"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestCSRFTokenStored: the database only has the hash of the CSRF token, and
// a page from before the update keeps working with its old token.
func TestCSRFTokenStored(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	e.createUser("beheer", "een-lang-wachtwoord", store.UserRoleAdmin)
	c := e.client()
	if s, _, _ := c.login("beheer", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("login: %d", s)
	}
	stored := func() string {
		var v string
		if err := e.pool.QueryRow(ctx, `SELECT csrf_token FROM sessions`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := stored(); !strings.HasPrefix(v, "sha256:") || strings.Contains(v, c.csrf) {
		t.Fatalf("stored: %q", v)
	}
	write := func(csrf string) int {
		c.csrf = csrf
		return c.do("POST", "/api/v1/clusters", map[string]any{}, nil)
	}
	good := c.csrf
	if s := write(good); s == http.StatusForbidden {
		t.Fatal("own token refused")
	}
	for _, bad := range []string{"", "x", stored(), strings.TrimPrefix(stored(), "sha256:")} {
		if s := write(bad); s != http.StatusForbidden {
			t.Fatalf("token %q accepted: %d", bad, s)
		}
	}

	// A session of an older server, with the token itself in the database.
	if _, err := e.pool.Exec(ctx, `UPDATE sessions SET csrf_token = 'oud-token'`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, ok := range []string{"oud-token", good} {
			if s := write(ok); s == http.StatusForbidden {
				t.Fatalf("token %q refused", ok)
			}
		}
		if _, err := e.auth.HashCSRFTokens(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if v := stored(); strings.Contains(v, "oud-token") || !strings.HasPrefix(v, "sha256:") {
		t.Fatalf("still open: %q", v)
	}
	if n, err := e.auth.HashCSRFTokens(ctx); err != nil || n != 0 {
		t.Fatalf("hashed twice: %d %v", n, err)
	}
}

// TestNATSKeySealed: the key of the NATS certificate is sealed when it is
// made, an older one by the sweep, and the certificate stays the same.
func TestNATSKeySealed(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	start := func(x *sealing.Sealer) string {
		t.Helper()
		b, err := agentbus.Start(ctx, "127.0.0.1:0", pool, nil, log, agentbus.Hooks{Sealer: x})
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		return b.Fingerprint()
	}
	key := func() string {
		var v []byte
		if err := pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = 'nats_tls_key'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	fp := start(nil)
	if !strings.Contains(key(), "PRIVATE KEY") {
		t.Fatal("no key")
	}
	x := sealing.New(box)
	if start(x) != fp {
		t.Fatal("another certificate")
	}
	x.Sweep(ctx, log)
	if !sealing.Sealed(key()) || start(x) != fp {
		t.Fatalf("after the sweep: %.20q", key())
	}
	if _, err := agentbus.Start(ctx, "127.0.0.1:0", pool, nil, log, agentbus.Hooks{}); err == nil {
		t.Fatal("started without the master key")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM server_secrets`); err != nil {
		t.Fatal(err)
	}
	if start(x); !sealing.Sealed(key()) {
		t.Fatal("a new key is stored open")
	}
}
