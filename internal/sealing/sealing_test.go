package sealing

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func box(t *testing.T, b byte) *secrets.Box {
	t.Helper()
	x, err := secrets.New(bytes.Repeat([]byte{b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestSealOpen(t *testing.T) {
	s := New(box(t, 1))
	v := s.Seal("geheim", "a")
	if !Sealed(v) || strings.Contains(v, "geheim") || s.Seal(v, "a") != v || s.Seal("", "a") != "" {
		t.Fatalf("sealed: %q", v)
	}
	if got, err := s.Open(v, "a"); err != nil || got != "geheim" {
		t.Fatalf("open: %q %v", got, err)
	}
	if got, err := s.Open("open waarde", "a"); err != nil || got != "open waarde" {
		t.Fatalf("plain: %q %v", got, err)
	}
	for name, x := range map[string]*Sealer{"another key": New(box(t, 2)), "no key": New(nil), "nil": nil} {
		if _, err := x.Open(v, "a"); err == nil {
			t.Errorf("%s opened it", name)
		}
	}
	if _, err := s.Open(v, "b"); err == nil {
		t.Error("opened in another place")
	}
	if New(nil).Seal("x", "a") != "x" || (*Sealer)(nil).Seal("x", "a") != "x" {
		t.Error("sealed without a key")
	}
}

// TestBegin: a new installation seals at once; an existing one a day later,
// and then what is already there too.
func TestBegin(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := New(box(t, 1))
	if err := s.Begin(ctx, pool); err != nil || !s.Active() {
		t.Fatalf("new installation: %v %v", s.Active(), err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM server_secrets`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO server_secrets (name, value) VALUES ('k', 'open sleutel')`); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		var v []byte
		if err := pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = 'k'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	s = New(box(t, 1))
	s.AddSweep("k", s.SweepServerSecrets(pool, "k", "missing"))
	if err := s.Begin(ctx, pool); err != nil || s.Active() {
		t.Fatalf("existing installation seals at once: %v", err)
	}
	s.Sweep(ctx, log)
	if s.Seal("x", "a") != "x" || stored() != "open sleutel" {
		t.Fatal("sealed on the first day")
	}
	if _, err := pool.Exec(ctx, `UPDATE server_secrets SET value = '2020-01-01T00:00:00Z' WHERE name = $1`, startKey); err != nil {
		t.Fatal(err)
	}
	if err := s.Begin(ctx, pool); err != nil || !s.Active() {
		t.Fatalf("a day later: %v %v", s.Active(), err)
	}
	s.Sweep(ctx, log)
	v := stored()
	if got, err := s.Open(v, ServerSecretAAD("k")); !Sealed(v) || err != nil || got != "open sleutel" {
		t.Fatalf("after the sweep: %q %q %v", v, got, err)
	}
	s.Sweep(ctx, log)
	if stored() != v {
		t.Fatal("sealed twice")
	}
}
