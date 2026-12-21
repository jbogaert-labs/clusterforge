package monproxy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func waitFile(t *testing.T, path string, present bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, err := os.Stat(path)
		if (err == nil) == present {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s present=%v never happened (%v)", path, present, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A new proxy without database access and without the shared token signs in
// with its own key: the server on its node leaves the NATS certificate and
// a one-time code in its state directory, the proxy hands the code in over
// an enroll-only connection and is active at once (security review CF-06).
func TestProxyEnrollsWithCodeWithoutDatabase(t *testing.T) {
	if agentbus.ProxyEnrollSubject != monitor.SubjectEnrollCode {
		t.Fatalf("bus allows %q, server listens on %q", agentbus.ProxyEnrollSubject, monitor.SubjectEnrollCode)
	}
	e := newKeyEnv(t)
	if _, err := e.mon.SaveProxySecurity(e.ctx, e.admin, monitor.ProxySecurity{SharedToken: false}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	go e.mon.RunBootstrap(e.ctx, dir)
	waitFile(t, filepath.Join(dir, monitor.EnrollCodeFile), true)
	if fi, err := os.Stat(filepath.Join(dir, monitor.EnrollCodeFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("code file: %v %v", fi, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, monitor.NATSCertFile)); err != nil || string(b) != string(e.cert) {
		t.Fatalf("certificate: %v", err)
	}

	opt := Options{NATSURL: e.url, Name: "px-new", Version: "test", StateDir: dir}
	ctx, stop := context.WithCancel(e.ctx)
	defer stop()
	go func() { _ = Run(ctx, opt, e.log) }()
	k := e.waitKey(t, "px-new", "active")
	if k.Source != "enroll-code" {
		t.Fatalf("source = %q", k.Source)
	}
	e.waitAlive(t, "px-new")
	waitFile(t, filepath.Join(dir, monitor.EnrollCodeFile), false)
	if b, err := os.ReadFile(filepath.Join(dir, monitor.EnrolledFile)); err != nil || strings.TrimSpace(string(b)) != "px-new" {
		t.Fatalf("enrolled: %q %v", b, err)
	}
	// With the proxy enrolled, the server writes no new code.
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, monitor.EnrollCodeFile)); err == nil {
		t.Fatal("a code came back after the proxy enrolled")
	}
}

// A code works once, only on its own subject, and an enroll-only connection
// can do nothing else.
func TestEnrollCodeOnceAndEnrollOnlyRights(t *testing.T) {
	e := newKeyEnv(t)
	code, err := e.mon.NewEnrollCode(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	conf, err := pinned(e.cert)
	if err != nil {
		t.Fatal(err)
	}
	connect := func(kp nkeys.KeyPair, name string) *nats.Conn {
		t.Helper()
		opt, _, err := keyOption(kp)
		if err != nil {
			t.Fatal(err)
		}
		nc, err := nats.Connect(e.url, opt, nats.Secure(conf), nats.Name("cf-monproxy-enroll "+name),
			nats.CustomInboxPrefix(monitor.ProxyInbox(name)), nats.Timeout(5*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(nc.Close)
		return nc
	}
	kp1, _ := nkeys.CreateUser()
	nc1 := connect(kp1, "px-one")

	// The enroll-only connection may not publish anywhere else, so no hello,
	// no trap and no enroll on the shared-token subject.
	perm := make(chan error, 4)
	nc1.SetErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
		select {
		case perm <- err:
		default:
		}
	})
	data, _ := json.Marshal(map[string]string{"name": "px-one"})
	_ = nc1.Publish(monitor.SubjectProxyHello("px-one"), data)
	_ = nc1.Flush()
	select {
	case err := <-perm:
		if !strings.Contains(strings.ToLower(err.Error()), "permissions violation") {
			t.Fatalf("publish outside the enroll subject: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish outside the enroll subject was allowed")
	}
	if _, err := enroll(e.ctx, nc1, "px-one", kp1, monitor.SubjectEnroll, ""); err == nil {
		t.Fatal("enroll on the shared-token subject from an enroll-only connection")
	}

	// A wrong code does nothing.
	if res, err := enroll(e.ctx, nc1, "px-one", kp1, monitor.SubjectEnrollCode, "nope"); err != nil || res.Status == "active" {
		t.Fatalf("wrong code: %+v %v", res, err)
	}
	if res, err := enroll(e.ctx, nc1, "px-one", kp1, monitor.SubjectEnrollCode, code); err != nil || res.Status != "active" {
		t.Fatalf("enroll with code: %+v %v", res, err)
	}
	// The same code a second time, for another key: refused.
	kp2, _ := nkeys.CreateUser()
	nc2 := connect(kp2, "px-two")
	if res, err := enroll(e.ctx, nc2, "px-two", kp2, monitor.SubjectEnrollCode, code); err != nil || res.Status == "active" || !strings.Contains(res.Error, "inschrijfcode") {
		t.Fatalf("second use: %+v %v", res, err)
	}
	// An active key cannot open an enroll-only connection (it signs in
	// normally), nor can a revoked one.
	opt, _, _ := keyOption(kp1)
	if _, err := nats.Connect(e.url, opt, nats.Secure(conf), nats.Name("cf-monproxy-enroll px-one"), nats.Timeout(5*time.Second)); err == nil {
		t.Fatal("enroll-only connection with an active key")
	}
}
