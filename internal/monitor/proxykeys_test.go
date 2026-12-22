package monitor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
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

// TestProxyKeyEnroll: a name with an active key only changes hands with a
// code, one address cannot fill the list, and a revoked key stays refused.
func TestProxyKeyEnroll(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var closed []string
	s.SetDisconnectKey(func(k string) { closed = append(closed, k) })
	s.shared.set(true)

	type proxyKey struct {
		pub string
		kp  nkeys.KeyPair
	}
	mk := func() proxyKey {
		kp, err := nkeys.CreateUser()
		if err != nil {
			t.Fatal(err)
		}
		pub, _ := kp.PublicKey()
		return proxyKey{pub, kp}
	}
	req := func(name string, k proxyKey, code string) EnrollRequest {
		sig, err := k.kp.Sign(EnrollMessage(name, k.pub))
		if err != nil {
			t.Fatal(err)
		}
		return EnrollRequest{Name: name, NKey: k.pub, Sig: base64.RawURLEncoding.EncodeToString(sig), Code: code}
	}
	code := func() string {
		c, err := s.NewEnrollCode(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	active := func(k proxyKey) bool { _, ok := s.ProxyKeyAuth(k.pub, "", "192.0.2.9:1"); return ok }

	first, second, third := mk(), mk(), mk()
	if r := s.Enroll(ctx, req("px", first, ""), ""); r.Status != "active" {
		t.Fatalf("first: %+v", r)
	}
	if r := s.Enroll(ctx, req("px", second, ""), ""); r.Error == "" || active(second) || !active(first) {
		t.Fatalf("token took over a name: %+v", r)
	}
	if r := s.EnrollWithCode(ctx, req("px", second, "wrong"), ""); r.Error == "" || !active(first) {
		t.Fatalf("wrong code took over a name: %+v", r)
	}
	if r := s.EnrollWithCode(ctx, req("px", second, code()), ""); r.Status != "active" || !active(second) || active(first) {
		t.Fatalf("code: %+v", r)
	}
	if len(closed) != 1 || closed[0] != first.pub {
		t.Fatalf("connections closed: %v", closed)
	}

	// Revoked, also after it is gone from the list and under another name.
	if err := s.RevokeProxyKey(ctx, admin, "px"); err != nil {
		t.Fatal(err)
	}
	if r := s.EnrollWithCode(ctx, req("px", third, code()), ""); r.Error == "" {
		t.Fatal("a code brought a revoked name back")
	}
	if err := s.ForgetProxyKey(ctx, admin, "px"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []proxyKey{first, second} {
		if r := s.Enroll(ctx, req("px2", k, ""), ""); r.Error == "" {
			t.Error("revoked key enrolled with the token")
		}
		if r := s.EnrollWithCode(ctx, req("px", k, code()), ""); r.Error == "" {
			t.Error("revoked key enrolled with a code")
		}
		if _, ok := s.ProxyEnrollAuth(k.pub, "cf-monproxy-enroll px"); ok {
			t.Error("revoked key may connect to enroll")
		}
		s.ProxyKeyAuth(k.pub, "cf-monproxy px3", "192.0.2.1:1000")
	}
	if keys, err := s.ListProxyKeys(ctx); err != nil || len(keys) != 0 {
		t.Fatalf("revoked key waits again: %+v %v", keys, err)
	}
	if r := s.Enroll(ctx, req("px", third, ""), ""); r.Status != "active" {
		t.Fatalf("new key after forgetting: %+v", r)
	}

	// One address keeps a few waiting keys at most.
	for i := 0; i < maxPendingPerAddress+3; i++ {
		s.ProxyKeyAuth(newProxyKey(t), fmt.Sprintf("cf-monproxy flood%d", i), fmt.Sprintf("192.0.2.1:%d", 2000+i))
	}
	s.ProxyKeyAuth(newProxyKey(t), "cf-monproxy honest", "[2001:db8::1]:2000")
	from := map[string]int{}
	keys, err := s.ListProxyKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Status == "pending" {
			from[k.Remote]++
		}
	}
	if from["192.0.2.1"] != maxPendingPerAddress || from["2001:db8::1"] != 1 {
		t.Fatalf("waiting keys: %v", from)
	}
}
