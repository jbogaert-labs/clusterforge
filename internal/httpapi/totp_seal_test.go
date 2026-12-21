package httpapi

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestTOTPSecretsSealed: with a master key, new TOTP secrets are stored
// sealed, plain ones from before are sealed at start-up, and both keep
// working for sign-in (security review CF-12).
func TestTOTPSecretsSealed(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}

	// A secret stored before the update, in plain text.
	e.createUser("oud", "een-lang-wachtwoord", store.UserRoleAdmin)
	c := e.client()
	if s, _, _ := c.login("oud", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("login: %d", s)
	}
	oldSecret := enableTOTP(t, c)
	stored := func(user string) string {
		var v string
		if err := e.pool.QueryRow(ctx, `SELECT totp_secret FROM users WHERE username = $1`, user).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if stored("oud") != oldSecret {
		t.Fatalf("without a box the secret stays plain")
	}

	e.auth.SetBox(box)
	if n, err := e.auth.SealTOTPSecrets(ctx); err != nil || n != 1 {
		t.Fatalf("seal existing: %d %v", n, err)
	}
	if v := stored("oud"); !strings.HasPrefix(v, "cfbox1:") || strings.Contains(v, oldSecret) {
		t.Fatalf("sealed value: %q", v)
	}
	if n, _ := e.auth.SealTOTPSecrets(ctx); n != 0 {
		t.Fatalf("sealed twice: %d", n)
	}
	code, _ := totp.GenerateCode(oldSecret, time.Now().Add(30*time.Second))
	if s, _, er := e.client().login("oud", "een-lang-wachtwoord", code); s != 200 {
		t.Fatalf("login with sealed old secret: %d %+v", s, er)
	}

	// A new secret is sealed right away.
	e.createUser("nieuw", "een-lang-wachtwoord", store.UserRoleAdmin)
	n := e.client()
	if s, _, _ := n.login("nieuw", "een-lang-wachtwoord", ""); s != 200 {
		t.Fatalf("login: %d", s)
	}
	newSecret := enableTOTP(t, n)
	if v := stored("nieuw"); !strings.HasPrefix(v, "cfbox1:") {
		t.Fatalf("new secret not sealed: %q", v)
	}
	code, _ = totp.GenerateCode(newSecret, time.Now().Add(30*time.Second))
	if s, _, er := e.client().login("nieuw", "een-lang-wachtwoord", code); s != 200 {
		t.Fatalf("login with sealed new secret: %d %+v", s, er)
	}
}
