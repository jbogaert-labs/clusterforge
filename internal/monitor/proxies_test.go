package monitor

import (
	"context"
	"net/netip"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestParseKey(t *testing.T) {
	for _, c := range []struct {
		key    string
		name   string
		params []string
	}{
		{"agent.ping", "agent.ping", nil},
		{"net.tcp.service[ssh]", "net.tcp.service", []string{"ssh"}},
		{`net.tcp.service[http,"10.0.0.1",8080]`, "net.tcp.service", []string{"http", "10.0.0.1", "8080"}},
		{"icmpping[,3]", "icmpping", []string{"", "3"}},
		{`proc.num[,,,"a,\"b\""]`, "proc.num", []string{"", "", "", `a,"b"`}},
		{"x[[a,b],c]", "x", []string{"[a,b]", "c"}},
		{"x[ a , b ]", "x", []string{"a", "b"}},
	} {
		name, params := ParseKey(c.key)
		if name != c.name || !reflect.DeepEqual(params, c.params) {
			t.Errorf("ParseKey(%q) = %q %q, want %q %q", c.key, name, params, c.name, c.params)
		}
	}
}

func TestPickProxyStable(t *testing.T) {
	live := []string{"cf-01", "cf-02", "cf-03"}
	moved := 0
	for i := 0; i < 300; i++ {
		h := uuid.New()
		before := pickProxy(h, live)
		if before == "" {
			t.Fatal("no proxy picked")
		}
		after := pickProxy(h, []string{"cf-01", "cf-03"})
		if before != "cf-02" && after != before {
			t.Fatalf("host moved from live proxy %s to %s", before, after)
		}
		if before == "cf-02" {
			moved++
		}
	}
	// Roughly a third of the hosts were on cf-02.
	if moved < 50 || moved > 150 {
		t.Errorf("%d of 300 hosts on cf-02, want about 100", moved)
	}
	if pickProxy(uuid.New(), nil) != "" {
		t.Error("no live proxies must give no proxy")
	}
}

func TestProxies(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	if s.ProxyAuth("x") {
		t.Fatal("auth without token")
	}
	// An installation from before own keys: the shared token is on.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ('proxy_security', '{"shared_token":true}')`); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadProxyToken(ctx); err != nil {
		t.Fatal(err)
	}
	var tok []byte
	if err := pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, TokenSecret).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	if !s.ProxyAuth(string(tok)) || s.ProxyAuth(string(tok)+"x") || s.ProxyAuth("") {
		t.Fatal("ProxyAuth")
	}
	// A second load keeps the same token (another server of the cluster).
	if err := s.LoadProxyToken(ctx); err != nil || !s.ProxyAuth(string(tok)) {
		t.Fatal("token changed on reload")
	}
	off := false
	s.SetEnabled(func() bool { return off })
	if s.ProxyAuth(string(tok)) {
		t.Fatal("auth while plugin off")
	}
	s.SetEnabled(nil)

	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	mk := func(name, mode string) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "127.0.0.1", Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	cfHost, zbxHost := mk("sw-1", "cf"), mk("sw-2", "zabbix")

	for _, n := range []string{"cf-01", "cf-02"} {
		fresh, err := s.hello(ctx, Hello{Name: n, Hostname: n, Version: "test"})
		if err != nil || !fresh {
			t.Fatalf("hello %s: fresh=%v err=%v", n, fresh, err)
		}
	}
	if fresh, _ := s.hello(ctx, Hello{Name: "cf-01"}); fresh {
		t.Fatal("second hello must not be fresh")
	}
	if _, err := s.hello(ctx, Hello{Name: "bad name!"}); err == nil {
		t.Fatal("bad proxy name accepted")
	}
	if _, err := s.Assign(ctx); err != nil {
		t.Fatal(err)
	}
	h, _ := s.host(ctx, cfHost.ID)
	if h.Proxy == "" || h.ProxyFixed {
		t.Fatalf("cf host got no proxy: %+v", h)
	}
	if z, _ := s.host(ctx, zbxHost.ID); z.Proxy != "" {
		t.Fatalf("zabbix host got proxy %s", z.Proxy)
	}

	// The proxy of the host stops: it moves to the other one.
	if _, err := pool.Exec(ctx, `UPDATE mon_proxies SET last_seen = now() - interval '5 minutes' WHERE name = $1`, h.Proxy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Assign(ctx); err != nil {
		t.Fatal(err)
	}
	h2, _ := s.host(ctx, cfHost.ID)
	if h2.Proxy == h.Proxy || h2.Proxy == "" {
		t.Fatalf("host stayed on dead proxy %s", h2.Proxy)
	}
	// Forget the dead proxy; a live one cannot be forgotten.
	if err := s.DeleteProxy(ctx, admin, h2.Proxy); err == nil {
		t.Fatal("deleted a live proxy")
	}
	if err := s.DeleteProxy(ctx, admin, h.Proxy); err != nil {
		t.Fatal(err)
	}
	ps, err := s.ListProxies(ctx)
	if err != nil || len(ps) != 1 || ps[0].Hosts != 1 || !ps[0].Alive {
		t.Fatalf("proxies: %+v %v", ps, err)
	}

	// Fixed by hand: stays, and an unknown proxy is refused.
	dead := h.Proxy
	if _, err := s.UpdateHost(ctx, admin, cfHost.ID, HostInput{Mode: "cf", Name: "sw-1", Address: "127.0.0.1", Proxy: &dead}); err == nil {
		t.Fatal("unknown proxy accepted")
	}
	live := h2.Proxy
	if _, err := s.UpdateHost(ctx, admin, zbxHost.ID, HostInput{Mode: "zabbix", Name: "sw-2", Address: "127.0.0.1", Proxy: &live}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Assign(ctx); err != nil {
		t.Fatal(err)
	}
	if z, _ := s.host(ctx, zbxHost.ID); z.Proxy != live || !z.ProxyFixed {
		t.Fatalf("fixed proxy lost: %+v", z)
	}
	empty := ""
	if _, err := s.UpdateHost(ctx, admin, zbxHost.ID, HostInput{Mode: "zabbix", Name: "sw-2", Address: "127.0.0.1", Proxy: &empty}); err != nil {
		t.Fatal(err)
	}
	if z, _ := s.host(ctx, zbxHost.ID); z.Proxy != "" || z.ProxyFixed {
		t.Fatalf("auto again: %+v", z)
	}
}

// A host goes to a proxy in its own network, the most specific one
// first; elsewhere it is spread over all proxies.
func TestChooseProxy(t *testing.T) {
	mk := func(name string, nets ...string) liveProxy {
		p := liveProxy{name: name}
		for _, n := range nets {
			p.nets = append(p.nets, netip.MustParsePrefix(n))
		}
		return p
	}
	live := []liveProxy{mk("a", "192.0.2.0/24"), mk("b", "198.51.100.0/24", "10.0.0.0/8"), mk("c", "10.1.0.0/16"), mk("d", "10.1.0.0/16")}
	host := uuid.New()
	if p, n := chooseProxy(host, "192.0.2.7", live); p != "a" || n != "192.0.2.0/24" {
		t.Fatalf("own network: %s %s", p, n)
	}
	if p, n := chooseProxy(host, "10.1.2.3", live); (p != "c" && p != "d") || n != "10.1.0.0/16" {
		t.Fatalf("most specific: %s %s", p, n)
	}
	if p, n := chooseProxy(host, "10.9.2.3", live); p != "b" || n != "10.0.0.0/8" {
		t.Fatalf("wider network: %s %s", p, n)
	}
	if p, n := chooseProxy(host, "203.0.113.5", live); p == "" || n != "" {
		t.Fatalf("elsewhere: %s %s", p, n)
	}
	if p, n := chooseProxy(host, "printer.example", live); p == "" || n != "" {
		t.Fatalf("name: %s %s", p, n)
	}
	if got := cleanNetworks([]string{"192.0.2.7/24", "192.0.2.0/24", "bad", " 10.0.0.1/8"}); len(got) != 2 || got[0] != "192.0.2.0/24" || got[1] != "10.0.0.0/8" {
		t.Fatalf("clean: %v", got)
	}
}

// A check only moves to another proxy where that is allowed.
func TestOtherProxy(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	for name, nets := range map[string][]string{"a1": {"192.0.2.0/24"}, "a2": {"192.0.2.0/24", "10.0.0.0/8"}, "b1": {"198.51.100.0/24"}} {
		if _, err := s.hello(ctx, Hello{Name: name, Networks: nets}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		if p := s.otherProxy(ctx, &engHost{proxy: "a1", proxyNetwork: "192.0.2.0/24"}); p != "a2" {
			t.Fatalf("same network: %q", p)
		}
		if p := s.otherProxy(ctx, &engHost{proxy: "a1", proxyNetwork: "192.0.2.0/24", proxyFixed: true}); p != "" {
			t.Fatalf("fixed proxy: %q", p)
		}
		if p := s.otherProxy(ctx, &engHost{proxy: "b1", proxyNetwork: "198.51.100.0/24"}); p != "" {
			t.Fatalf("alone in its network: %q", p)
		}
		if p := s.otherProxy(ctx, &engHost{proxy: "b1"}); p != "a1" && p != "a2" {
			t.Fatalf("no network: %q", p)
		}
	}
	if _, err := s.CreateHost(ctx, events.System(), HostInput{Name: "other-px", Address: "192.0.2.7", Mode: "cf"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Assign(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range cfg.hosts {
		if h.name == "other-px" && (h.proxyNetwork != "192.0.2.0/24" || h.proxyFixed) {
			t.Fatalf("engine host: %+v", h)
		}
	}
}
