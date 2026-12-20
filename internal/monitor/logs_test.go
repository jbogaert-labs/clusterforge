package monitor

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestFirewallFilter(t *testing.T) {
	f, err := firewallFilter(FirewallQuery{Action: "block", Src: "10.0.0.0/8", Dst: "192.0.2.5", Port: "22", Interface: "vtnet1", Host: "fw1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kind:=firewall", "action:=block", `src:ipv4_range("10.0.0.0/8")`, `dst:="192.0.2.5"`, "dst_port:=22", `interface:="vtnet1"`, `(host:="fw1" OR sender:="fw1")`} {
		if !strings.Contains(f, want) {
			t.Errorf("%q misses %q", f, want)
		}
	}
	for _, bad := range []FirewallQuery{{Action: "drop"}, {Src: `x" OR *`}, {Port: "70000"}, {Host: "a b"}} {
		if _, err := firewallFilter(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	h := &engHost{name: "fw1", address: "192.0.2.1"}
	hf, _ := hostLogFilter(h)
	if hf != `(sender:="192.0.2.1" OR host:~"(?i)^fw1(\\.|$)")` {
		t.Errorf("host filter %s", hf)
	}
	if _, _, err := fwParams([]string{"x"}); err == nil {
		t.Error("bad action")
	}
	if _, d, _ := fwParams([]string{"", "600"}); d != 10*time.Minute {
		t.Error("window")
	}
}

func TestFirewallLogs(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	ns, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats not ready")
	}
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	s := NewService(pool, nil, nil)
	if _, _, err := s.QueryLogs(ctx, LogQuery{Query: "*"}); err == nil {
		t.Fatal("no conn must fail")
	}
	s.SetConn(nc)
	if _, _, err := s.QueryLogs(ctx, LogQuery{Query: "*"}); err == nil {
		t.Fatal("no proxies must fail")
	}
	// Two proxies: cf-01 got the firewall lines, cf-02 a few after a failover.
	answers := map[string]func(q string) []map[string]string{
		"cf-01": func(q string) []map[string]string {
			switch {
			case strings.Contains(q, "count_uniq(dst_port)"):
				return []map[string]string{{"src": "203.0.113.7", "hits": "40"}}
			case strings.Contains(q, "stats by (src)"):
				return []map[string]string{{"src": "203.0.113.7", "hits": "90"}, {"src": "198.51.100.3", "hits": "5"}}
			case strings.Contains(q, "stats by (action)"):
				return []map[string]string{{"action": "block", "hits": "95"}}
			case strings.Contains(q, "stats count()"):
				return []map[string]string{{"hits": "95"}}
			case strings.Contains(q, "stats by"):
				return nil
			default:
				return []map[string]string{{"_time": "2026-12-20T10:00:01Z", "src": "203.0.113.7"}, {"_time": "2026-12-20T10:00:03Z", "src": "198.51.100.3"}}
			}
		},
		"cf-02": func(q string) []map[string]string {
			switch {
			case strings.Contains(q, "count_uniq"):
				return nil
			case strings.Contains(q, "stats by (src)"):
				return []map[string]string{{"src": "198.51.100.3", "hits": "100"}}
			case strings.Contains(q, "stats by (action)"):
				return []map[string]string{{"action": "block", "hits": "100"}}
			case strings.Contains(q, "stats"):
				return nil
			default:
				return []map[string]string{{"_time": "2026-12-20T10:00:02Z", "src": "198.51.100.3"}}
			}
		},
	}
	var qmu sync.Mutex
	var lastQuery string
	for name, fn := range answers {
		if _, err := s.hello(ctx, Hello{Name: name, Hostname: name, Address: "192.0.2.1" + name[len(name)-1:],
			Stats: ProxyStats{SyslogPort: 5514, SyslogReceived: 7}}); err != nil {
			t.Fatal(err)
		}
		if _, err := nc.Subscribe(SubjectLogs(name), func(m *nats.Msg) {
			var q LogQuery
			_ = json.Unmarshal(m.Data, &q)
			qmu.Lock()
			lastQuery = q.Query
			qmu.Unlock()
			data, _ := json.Marshal(LogResult{Proxy: name, Rows: fn(q.Query)})
			_ = m.Respond(data)
		}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.FirewallLogs(ctx, FirewallQuery{Window: "1h", Action: "block"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Lines) != 3 || v.Lines[0]["_time"] != "2026-12-20T10:00:03Z" || v.Lines[2]["_time"] != "2026-12-20T10:00:01Z" {
		t.Errorf("lines not merged newest first: %v", v.Lines)
	}
	if v.Totals["block"] != 195 {
		t.Errorf("totals %v", v.Totals)
	}
	if len(v.Sources) != 2 || v.Sources[0].Value != "198.51.100.3" || v.Sources[0].Count != 105 {
		t.Errorf("sources %v", v.Sources)
	}
	if len(v.Receives) != 2 || v.Receives[0].Port != 5514 || !v.Approx || len(v.Errors) != 0 {
		t.Errorf("receivers %+v approx %v errors %v", v.Receives, v.Approx, v.Errors)
	}
	if _, err := s.FirewallLogs(ctx, FirewallQuery{Window: "2y"}); err == nil {
		t.Error("bad window")
	}

	// The built-in items ask the same proxies.
	r := s.newBuiltinRun(ctx, time.Now())
	h := &engHost{name: "fw1", address: "192.0.2.1"}
	for key, want := range map[string]string{"fw.count": "95", "fw.src.max": "105", "fw.dst.ports": "40"} {
		got, err := builtins[key].fn(r, h, nil)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %s", key, got, err, want)
		}
	}
	qmu.Lock()
	lq := lastQuery
	qmu.Unlock()
	if !strings.Contains(lq, `sender:="192.0.2.1"`) {
		t.Errorf("host filter not in query: %s", lq)
	}
}
