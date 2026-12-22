package monitor

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func newProxyKey(t *testing.T) string {
	t.Helper()
	kp, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// TestApproveProxyKeyShown: an approval counts only for the key that was
// shown, and a waiting key is not replaced by a later one.
func TestApproveProxyKeyShown(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	first, second := newProxyKey(t), newProxyKey(t)

	key := func() ProxyKey {
		t.Helper()
		keys, err := s.ListProxyKeys(ctx)
		if err != nil || len(keys) != 1 {
			t.Fatalf("keys: %+v %v", keys, err)
		}
		return keys[0]
	}
	for _, k := range []string{first, second} {
		if _, ok := s.ProxyKeyAuth(k, "cf-monproxy px", "192.0.2.1"); ok {
			t.Fatal("unknown key let in")
		}
	}
	if k := key(); k.NKey != first || k.Status != "pending" {
		t.Fatalf("waiting key replaced: %+v", k)
	}
	if err := s.ApproveProxyKey(ctx, admin, "px", second); !errors.As(err, new(*StaleError)) {
		t.Fatalf("approved another key than the waiting one: %v", err)
	}
	if err := s.ApproveProxyKey(ctx, admin, "px", ""); err == nil {
		t.Fatal("approved without a key")
	}
	if k := key(); k.Status != "pending" {
		t.Fatalf("approved after all: %+v", k)
	}
	// Refusing the first one makes room for the second.
	if err := s.RevokeProxyKey(ctx, admin, "px"); err != nil {
		t.Fatal(err)
	}
	s.ProxyKeyAuth(second, "cf-monproxy px", "192.0.2.1")
	if err := s.ApproveProxyKey(ctx, admin, "px", second); err != nil {
		t.Fatal(err)
	}
	if name, ok := s.ProxyKeyAuth(second, "", "192.0.2.1"); !ok || name != "px" {
		t.Fatalf("approved key refused: %q %v", name, ok)
	}
	if _, ok := s.ProxyKeyAuth(first, "cf-monproxy px", "192.0.2.1"); ok || key().NKey != second {
		t.Fatal("old key let in")
	}
}
