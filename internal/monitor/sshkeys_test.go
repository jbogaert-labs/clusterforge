package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The server keeps the SSH host key of an ssh.run target (CF-14): the first
// key a proxy reports is trusted and sent with every later check; another
// key is noted once as changed until an administrator trusts it. An item
// that pins its own key keeps that pin.
func TestSSHHostKeysCentral(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	ns, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats")
	}
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()

	// A fake proxy whose target presents the key in serverKey; it refuses
	// as the real proxy does when the server sends another known key.
	var mu sync.Mutex
	serverKey := "SHA256:aaa"
	var lastKnown string
	if _, err := nc.Subscribe(SubjectCheck("p1"), func(m *nats.Msg) {
		var req CheckRequest
		_ = json.Unmarshal(m.Data, &req)
		mu.Lock()
		key := serverKey
		known, _ := req.Params[KnownHostKeyParam].(string)
		lastKnown = known
		mu.Unlock()
		res := CheckResult{Proxy: "p1", Value: "ok", HostKey: key}
		if known != "" && known != key {
			res = CheckResult{Proxy: "p1", Error: "changed", HostKey: key}
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	}); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"params": "uptime", "username": "cf"}
	check := func(p map[string]any) CheckResult {
		t.Helper()
		res, err := s.checkWith(ctx, nc, "p1", CheckRequest{Key: "ssh.run[uptime,,2222]", Address: "192.0.2.9", Timeout: 5, Params: p})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	known := func() string { mu.Lock(); defer mu.Unlock(); return lastKnown }

	if res := check(params); res.Value != "ok" || known() != "" {
		t.Fatalf("first contact: %+v known %q", res, known())
	}
	if _, ok := params[KnownHostKeyParam]; ok {
		t.Fatal("the item's parameters were changed")
	}
	keys, err := s.ListSSHHostKeys(ctx)
	if err != nil || len(keys) != 1 || keys[0].Target != "192.0.2.9:2222" || keys[0].Fingerprint != "SHA256:aaa" || keys[0].SeenBy != "p1" {
		t.Fatalf("kept: %+v %v", keys, err)
	}
	if res := check(params); res.Value != "ok" || known() != "SHA256:aaa" {
		t.Fatalf("second check: %+v known %q", res, known())
	}

	// The target gets another key: refused, noted once.
	mu.Lock()
	serverKey = "SHA256:bbb"
	mu.Unlock()
	if res := check(params); res.Error == "" {
		t.Fatalf("changed key accepted: %+v", res)
	}
	check(params)
	keys, _ = s.ListSSHHostKeys(ctx)
	if keys[0].Fingerprint != "SHA256:aaa" || keys[0].ChangedFingerprint != "SHA256:bbb" || keys[0].ChangedAt == nil {
		t.Fatalf("changed: %+v", keys[0])
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, EventSSHHostKeyChanged).Scan(&n); err != nil || n != 1 {
		t.Fatalf("change events: %d %v", n, err)
	}
	// A pinned item does not get the known key.
	check(map[string]any{"params": "uptime", "username": "cf", "host_key": "SHA256:bbb"})
	if known() != "" {
		t.Fatalf("known key sent to a pinned item: %q", known())
	}

	// The administrator trusts the new key; checks work again.
	// Only the key that was shown: the target may show another one by now.
	if err := s.TrustSSHHostKey(ctx, admin, "192.0.2.9:2222", "SHA256:ccc"); !errors.As(err, new(*StaleError)) {
		t.Fatalf("trusted another key than the one shown: %v", err)
	}
	if err := s.TrustSSHHostKey(ctx, admin, "192.0.2.9:2222", ""); err == nil {
		t.Fatal("trusted without a fingerprint")
	}
	if keys, _ = s.ListSSHHostKeys(ctx); keys[0].Fingerprint != "SHA256:aaa" {
		t.Fatalf("trusted after all: %+v", keys[0])
	}
	if err := s.TrustSSHHostKey(ctx, admin, "192.0.2.9:2222", "SHA256:bbb"); err != nil {
		t.Fatal(err)
	}
	if res := check(params); res.Value != "ok" || known() != "SHA256:bbb" {
		t.Fatalf("after trust: %+v known %q", res, known())
	}
	if err := s.TrustSSHHostKey(ctx, admin, "192.0.2.9:2222", "SHA256:bbb"); err == nil || !strings.Contains(err.Error(), "niet veranderd") {
		t.Fatalf("trust without a change: %v", err)
	}
	if err := s.ForgetSSHHostKey(ctx, admin, "192.0.2.9:2222"); err != nil {
		t.Fatal(err)
	}
	if keys, _ := s.ListSSHHostKeys(ctx); len(keys) != 0 {
		t.Fatalf("forgotten: %+v", keys)
	}
	// Other keys are left alone.
	if got := sshTarget(CheckRequest{Key: "net.tcp.port[,22]", Address: "192.0.2.9"}); got != "" {
		t.Fatalf("target of another key: %q", got)
	}
	if got := sshTarget(CheckRequest{Key: "ssh.run[x]", Address: "2001:db8::1"}); got != "[2001:db8::1]:22" {
		t.Fatalf("ipv6 target: %q", got)
	}
}
