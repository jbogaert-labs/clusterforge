package monproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

type keyEnv struct {
	ctx   context.Context
	bus   *agentbus.Bus
	mon   *monitor.Service
	url   string
	cert  []byte
	log   *slog.Logger
	admin events.Actor
}

func newKeyEnv(t *testing.T) *keyEnv {
	t.Helper()
	dbURL := os.Getenv("CF_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("CF_TEST_DATABASE_URL not set")
	}
	pool := storetest.DB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ev := events.NewWriter(store.New(pool), log)
	bus, err := agentbus.Start(ctx, "127.0.0.1:0", pool, ev, log, agentbus.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	mon := monitor.NewService(pool, ev, log)
	mon.SetConn(bus.Conn())
	// An installation from before own keys: the shared token is on.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ('proxy_security', '{"shared_token":true}')`); err != nil {
		t.Fatal(err)
	}
	if err := mon.LoadProxyToken(ctx); err != nil {
		t.Fatal(err)
	}
	bus.SetProxyAuth(mon.ProxyAuth)
	bus.SetProxyKeyAuth(mon.ProxyKeyAuth)
	bus.SetProxyKeyed(mon.KeyedProxies)
	bus.SetProxyEnrollAuth(mon.ProxyEnrollAuth)
	mon.SetDisconnectKey(bus.Disconnect)
	mon.SetDisconnectShared(bus.DisconnectSharedProxies)
	go mon.Run(ctx)
	_, cert, err := readSecrets(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	return &keyEnv{ctx: ctx, bus: bus, mon: mon, url: fmt.Sprintf("tls://127.0.0.1:%d", bus.Port()), cert: cert, log: log,
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
}

func (e *keyEnv) waitKey(t *testing.T, name, status string) monitor.ProxyKey {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		keys, err := e.mon.ListProxyKeys(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if k.Name == name && k.Status == status {
				return k
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s key for %s: %+v", status, name, keys)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *keyEnv) waitAlive(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		ps, err := e.mon.ListProxies(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.Name == name && p.Alive {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("proxy %s never said hello: %+v", name, ps)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// An existing proxy (shared token in the database) registers its own key,
// switches to it, keeps working after the shared token is turned off, and
// is shut out when its key is revoked (security review CF-06).
func TestProxyMovesToOwnKey(t *testing.T) {
	e := newKeyEnv(t)
	dir := t.TempDir()
	opt := Options{DatabaseURL: os.Getenv("CF_TEST_DATABASE_URL"), NATSURL: e.url, Name: "px-a", Version: "test", StateDir: dir}
	ctx, stop := context.WithCancel(e.ctx)
	go func() { _ = Run(ctx, opt, e.log) }()
	k := e.waitKey(t, "px-a", "active")
	if k.Source != "shared-token" {
		t.Fatalf("source = %q", k.Source)
	}
	e.waitAlive(t, "px-a")
	if fi, err := os.Stat(filepath.Join(dir, keyFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", fi, err)
	}

	h, err := e.mon.CreateHost(e.ctx, e.admin, monitor.HostInput{Name: "nats", Address: "127.0.0.1", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	// A host without a fixed proxy goes to any proxy: the server picks
	// one, since a proxy with a key only listens on its own subjects.
	res, err := e.mon.Check(e.ctx, h.ID, fmt.Sprintf("net.tcp.port[,%d]", e.bus.Port()))
	if err != nil || res.Value != "1" {
		t.Fatalf("check through the proxy with its own key: %+v %v", res, err)
	}

	if _, err := e.mon.SaveProxySecurity(e.ctx, e.admin, monitor.ProxySecurity{SharedToken: false}); err != nil {
		t.Fatal(err)
	}
	conf, _ := pinned(e.cert)
	tok, _, _ := readSecrets(e.ctx, opt.DatabaseURL)
	if err := tryConnect(e.url, tok, conf); err == nil {
		t.Fatal("shared token still accepted after turning it off")
	}

	// Restart without the database: the key and the certificate in the
	// state directory are enough.
	stop()
	time.Sleep(200 * time.Millisecond)
	opt.DatabaseURL = ""
	ctx, stop = context.WithCancel(e.ctx)
	defer stop()
	go func() { _ = Run(ctx, opt, e.log) }()
	res, err = e.mon.Check(e.ctx, h.ID, fmt.Sprintf("net.tcp.port[,%d]", e.bus.Port()))
	for i := 0; i < 50 && (err != nil || res.Value != "1"); i++ {
		time.Sleep(200 * time.Millisecond)
		res, err = e.mon.Check(e.ctx, h.ID, fmt.Sprintf("net.tcp.port[,%d]", e.bus.Port()))
	}
	if err != nil || res.Value != "1" {
		t.Fatalf("check without database: %+v %v", res, err)
	}

	if err := e.mon.RevokeProxyKey(e.ctx, e.admin, "px-a"); err != nil {
		t.Fatal(err)
	}
	kp, err := loadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	keyOpt, _, _ := keyOption(kp)
	p := &Proxy{opt: opt, log: e.log}
	if err := p.probe(keyOpt, conf); !errors.Is(err, nats.ErrAuthorization) {
		t.Fatalf("revoked key: %v", err)
	}
}

// A new proxy without the shared token waits as pending until an
// administrator approves it; with its key it can only use its own subjects.
func TestProxyKeyApprovalAndRights(t *testing.T) {
	e := newKeyEnv(t)
	dir := t.TempDir()
	certPath := filepath.Join(t.TempDir(), "nats.pem")
	if err := os.WriteFile(certPath, e.cert, 0o600); err != nil {
		t.Fatal(err)
	}
	opt := Options{NATSURL: e.url, Name: "px-b", Version: "test", StateDir: dir, NATSCertFile: certPath}
	kp, err := loadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	keyOpt, pub, _ := keyOption(kp)
	conf, _ := pinned(e.cert)
	p := &Proxy{opt: opt, log: e.log}
	if err := p.probe(keyOpt, conf); !errors.Is(err, nats.ErrAuthorization) {
		t.Fatalf("unknown key let in: %v", err)
	}
	k := e.waitKey(t, "px-b", "pending")
	if k.NKey != pub {
		t.Fatalf("pending key %s, want %s", k.NKey, pub)
	}
	if err := e.mon.ApproveProxyKey(e.ctx, e.admin, "px-b", pub); err != nil {
		t.Fatal(err)
	}

	// The shared token can no longer speak for a proxy with its own key,
	// but still for a proxy without one (security review CF-33).
	tok, _, err := readSecrets(e.ctx, os.Getenv("CF_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	sharedViolations := make(chan string, 8)
	shared, err := nats.Connect(e.url, nats.Token(tok), nats.Secure(conf), nats.CustomInboxPrefix(agentbus.ProxyInbox),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { sharedViolations <- err.Error() }))
	if err != nil {
		t.Fatal(err)
	}
	if err := shared.Publish(monitor.SubjectProxyHello("px-b"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-sharedViolations:
		if !strings.Contains(strings.ToLower(v), "permissions violation") {
			t.Fatal(v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shared token published for a proxy with its own key")
	}
	if err := shared.Publish(monitor.SubjectProxyHello("px-legacy"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := shared.Flush(); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-sharedViolations:
		t.Fatalf("shared token refused for a proxy without a key: %s", v)
	case <-time.After(500 * time.Millisecond):
	}
	shared.Close()

	// Rights: own subjects yes, another proxy's checks and the shared
	// subjects no.
	violations := make(chan string, 8)
	nc, err := nats.Connect(e.url, keyOpt, nats.Secure(conf), nats.Name("cf-monproxy px-b"),
		nats.CustomInboxPrefix(monitor.ProxyInbox("px-b")),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { violations <- err.Error() }))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	for _, subj := range []string{monitor.SubjectCheck("other"), monitor.SubjectCheckAny, monitor.SubjectHello} {
		if _, err := nc.SubscribeSync(subj); err != nil {
			t.Fatal(err)
		}
		select {
		case v := <-violations:
			if !strings.Contains(strings.ToLower(v), "permissions violation") {
				t.Fatalf("%s: %s", subj, v)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("subscribing to %s was allowed", subj)
		}
	}
	if err := nc.Publish(monitor.SubjectProxyHello("other"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-violations:
		if !strings.Contains(strings.ToLower(v), "permissions violation") {
			t.Fatal(v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publishing as another proxy was allowed")
	}
	if _, err := nc.SubscribeSync(monitor.SubjectCheck("px-b")); err != nil {
		t.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-violations:
		t.Fatalf("own subject refused: %s", v)
	case <-time.After(500 * time.Millisecond):
	}
	nc.Close()

	go func() { _ = Run(e.ctx, opt, e.log) }()
	e.waitAlive(t, "px-b")
}

// A forged registration (signature of another key) is refused.
func TestEnrollNeedsSignature(t *testing.T) {
	e := newKeyEnv(t)
	a, _ := nkeys.CreateUser()
	b, _ := nkeys.CreateUser()
	pubA, _ := a.PublicKey()
	sig, _ := b.Sign(monitor.EnrollMessage("px-c", pubA))
	res := e.mon.Enroll(e.ctx, monitor.EnrollRequest{Name: "px-c", NKey: pubA, Sig: encodeSig(sig)}, "")
	if res.Status == "active" || res.Error == "" {
		t.Fatalf("forged enrolment: %+v", res)
	}
}
