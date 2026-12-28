package monproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestCleanName(t *testing.T) {
	if got := cleanName("cf-01.lan"); got != "cf-01-lan" {
		t.Errorf("cleanName = %q", got)
	}
	if got := cleanName("a b*c"); got != "abc" {
		t.Errorf("cleanName = %q", got)
	}
}

func TestChecks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("SSH-2.0-test\r\n"))
			_ = c.Close()
		}
	}()
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ctx := context.Background()
	for _, c := range []struct {
		key  string
		want string
		err  bool
	}{
		{"agent.ping", "1", false},
		{"net.tcp.port[," + port + "]", "1", false},
		{"net.tcp.port[,1]", "0", false},
		{"net.tcp.service[ssh,," + port + "]", "1", false},
		{"net.tcp.service[smtp,," + port + "]", "0", false},
		{"net.tcp.service[bogus,," + port + "]", "", true},
		{"net.tcp.port[,abc]", "", true},
		{"system.run[id]", "", true},
	} {
		got, err := runCheck(ctx, monitor.CheckRequest{Key: c.key, Address: "127.0.0.1", Timeout: 2})
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s = %q, %v; want %q err=%v", c.key, got, err, c.want, c.err)
		}
	}
	got, err := runCheck(ctx, monitor.CheckRequest{Key: "net.tcp.service.perf[ssh,," + port + "]", Address: "127.0.0.1"})
	if err != nil || got == "0" || got == "" {
		t.Errorf("perf = %q, %v", got, err)
	}
}

// TestProxyEndToEnd starts the NATS of the server, a proxy against it, and
// lets the server run a check through the proxy.
func TestProxyEndToEnd(t *testing.T) {
	pool := storetest.DB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ev := events.NewWriter(store.New(pool), log)
	bus, err := agentbus.Start(ctx, "127.0.0.1:0", pool, ev, log, agentbus.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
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
	go mon.Run(ctx)

	opt := Options{
		DatabaseURL: os.Getenv("CF_TEST_DATABASE_URL"),
		NATSURL:     fmt.Sprintf("tls://127.0.0.1:%d", bus.Port()),
		Name:        "test-proxy",
		Version:     "test",
		StateDir:    "", // the shared token only, as before
	}
	if opt.DatabaseURL == "" {
		t.Skip("CF_TEST_DATABASE_URL not set")
	}
	// Create the host before the proxy starts: a new proxy takes its share
	// on its first hello, while a host created later waits for the periodic
	// assignment (30 s), which is longer than the wait below.
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	h, err := mon.CreateHost(ctx, admin, monitor.HostInput{Name: "nats", Address: "127.0.0.1", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = Run(ctx, opt, log) }()
	// Wait until the proxy said hello and got the host. The monitoring
	// service subscribes in its own goroutine, so the first hello can come
	// before it listens; the next one follows HelloEvery later.
	deadline := time.Now().Add(2*monitor.HelloEvery + 5*time.Second)
	for {
		hosts, err := mon.ListHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, x := range hosts {
			if x.ID == h.ID {
				got = x.Proxy
			}
		}
		if got == "test-proxy" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host not assigned to the proxy (proxy %q)", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
	res, err := mon.Check(ctx, h.ID, fmt.Sprintf("net.tcp.port[,%d]", bus.Port()))
	if err != nil || res.Value != "1" || res.Proxy != "test-proxy" {
		t.Fatalf("check through proxy: %+v %v", res, err)
	}
	res, err = mon.Check(ctx, h.ID, "system.run[id]")
	if err != nil || !strings.Contains(res.Error, "niet ondersteund") {
		t.Fatalf("unsupported key: %+v %v", res, err)
	}
	ps, err := mon.ListProxies(ctx)
	if err != nil || len(ps) != 1 || !ps[0].Alive || ps[0].Hosts != 1 {
		t.Fatalf("proxies: %+v %v", ps, err)
	}
}

// A wrong token does not get in.
func TestProxyWrongToken(t *testing.T) {
	pool := storetest.DB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	bus, err := agentbus.Start(ctx, "127.0.0.1:0", pool, nil, log, agentbus.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	mon := monitor.NewService(pool, nil, log)
	// An installation from before own keys: the shared token is on.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ('proxy_security', '{"shared_token":true}')`); err != nil {
		t.Fatal(err)
	}
	if err := mon.LoadProxyToken(ctx); err != nil {
		t.Fatal(err)
	}
	bus.SetProxyAuth(mon.ProxyAuth)
	_, cert, err := readSecrets(ctx, os.Getenv("CF_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	conf, err := pinned(cert)
	if err != nil {
		t.Fatal(err)
	}
	if err := tryConnect(fmt.Sprintf("tls://127.0.0.1:%d", bus.Port()), "wrong", conf); err == nil {
		t.Fatal("wrong token accepted")
	}
}

// An answer too large for one message of the bus goes back as an error.
func TestReplyTooLarge(t *testing.T) {
	var res monitor.CheckResult
	small := monitor.CheckResult{Value: strings.Repeat("a", 1000), Proxy: "p1", TookMS: 12}
	if err := json.Unmarshal(reply(small), &res); err != nil || res != small {
		t.Fatalf("small answer: %+v %v", res, err)
	}
	// Quotes double in JSON: half the limit of them does not fit.
	large := monitor.CheckResult{Value: strings.Repeat(`"`, maxReply/2), Proxy: "p1", TookMS: 12}
	data := reply(large)
	if err := json.Unmarshal(data, &res); err != nil || len(data) > maxReply {
		t.Fatalf("large answer: %d bytes, %v", len(data), err)
	}
	if res.Value != "" || res.Error != "het antwoord is te groot om door te sturen: meer dan 1 MiB" || res.Proxy != "p1" || res.TookMS != 12 {
		t.Fatalf("large answer: %+v", res)
	}
}
