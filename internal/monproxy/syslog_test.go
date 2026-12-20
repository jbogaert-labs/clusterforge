package monproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestParseSyslog(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	e := ParseSyslog(`<134>1 2026-12-20T11:59:58+01:00 fw1.lan filterlog 812 - [meta sequenceId="4"] 96,,,fae5593,vtnet1,match,block,in,4,0x0,,64,0,0,DF,6,tcp,60,203.0.113.7,192.0.2.50,52144,445,0,S,1,,64240,,mss`, "198.51.100.1", now)
	want := map[string]string{"host": "fw1.lan", "app": "filterlog", "kind": "firewall", "action": "block", "interface": "vtnet1",
		"direction": "in", "proto": "tcp", "src": "203.0.113.7", "dst": "192.0.2.50", "src_port": "52144", "dst_port": "445",
		"rule": "fae5593", "facility": "local0", "severity": "info", "sender": "198.51.100.1", "_time": "2026-12-20T10:59:58Z"}
	for k, v := range want {
		if e[k] != v {
			t.Errorf("5424 %s = %q, want %q", k, e[k], v)
		}
	}
	if !strings.HasPrefix(e["_msg"], "96,,,fae5593") {
		t.Errorf("msg = %q", e["_msg"])
	}

	e = ParseSyslog(`<38>Dec 20 11:58:00 pve1 sshd[4242]: Accepted publickey for root`, "198.51.100.2", now)
	if e["host"] != "pve1" || e["app"] != "sshd" || e["procid"] != "4242" || e["_msg"] != "Accepted publickey for root" || e["facility"] != "auth" || e["severity"] != "info" {
		t.Errorf("3164: %v", e)
	}
	if e["kind"] != "" {
		t.Error("no kind for a plain line")
	}

	// IPv6 and udp without ports in range.
	e = ParseSyslog(`<134>1 2026-12-20T11:00:00Z fw filterlog - - - 5,,,lbl,igb0,match,pass,out,6,0x00,0x00000,64,udp,17,40,2001:db8::1,2001:db8::2,53000,53,40`, "x", now)
	if e["src"] != "2001:db8::1" || e["dst_port"] != "53" || e["ip"] != "ipv6" || e["action"] != "pass" {
		t.Errorf("ipv6: %v", e)
	}

	// Garbage and a clock far off.
	e = ParseSyslog(`hello world`, "192.0.2.9", now)
	if e["_msg"] != "hello world" || e["host"] != "192.0.2.9" || e["_time"] != now.Format(time.RFC3339Nano) {
		t.Errorf("garbage: %v", e)
	}
	e = ParseSyslog(`<134>1 2031-01-01T00:00:00Z h a - - - m`, "s", now)
	if e["_time"] != now.Format(time.RFC3339Nano) || e["_msg"] != "m" {
		t.Errorf("future: %v", e)
	}
	if _, ok := ParseFilterLog("1,2,3"); ok {
		t.Error("short csv")
	}
}

// fakeVL is a VictoriaLogs that keeps what it gets and answers queries with
// fixed rows.
type fakeVL struct {
	mu    sync.Mutex
	got   []map[string]string
	query string
}

func (f *fakeVL) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/insert/jsonline":
		sc := bufio.NewScanner(r.Body)
		for sc.Scan() {
			var m map[string]string
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				f.mu.Lock()
				f.got = append(f.got, m)
				f.mu.Unlock()
			}
		}
	case "/select/logsql/query":
		_ = r.ParseForm()
		f.mu.Lock()
		f.query = r.Form.Get("query")
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"src":"203.0.113.7","hits":"12"}`+"\n"+`{"src":"203.0.113.8","hits":"3"}`+"\n")
	case "/health":
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeVL) lines() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]string(nil), f.got...)
}

func TestSyslogReceiver(t *testing.T) {
	vl := &fakeVL{}
	srv := httptest.NewServer(vl)
	defer srv.Close()
	p := &Proxy{opt: Options{Name: "t", LogsURL: srv.URL}, log: slog.New(slog.DiscardHandler),
		http: srv.Client(), logsHTTP: srv.Client()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := freeAddr(t)
	r := newReceiver(p)
	if err := r.listen(ctx, addr); err != nil {
		t.Fatal(err)
	}
	u, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = u.Write([]byte(`<134>1 2026-12-20T11:59:58Z fw filterlog 1 - - 96,,,r1,vtnet1,match,block,in,4,0x0,,64,0,0,DF,6,tcp,60,203.0.113.7,192.0.2.50,52144,22,0,S`))
	_ = u.Close()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	msg := `<38>1 2026-12-20T11:59:59Z pve1 sshd 1 - - octet counted`
	_, _ = io.WriteString(c, itoa(len(msg))+" "+msg+"<38>Dec 20 11:59:59 pve2 cron[1]: line framed\n")
	_ = c.Close()
	deadline := time.Now().Add(5 * time.Second)
	for len(vl.lines()) < 3 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	got := vl.lines()
	if len(got) != 3 {
		t.Fatalf("got %d lines: %v", len(got), got)
	}
	seen := map[string]bool{}
	for _, g := range got {
		seen[g["_msg"]] = true
		if g["app"] == "filterlog" && (g["dst_port"] != "22" || g["action"] != "block") {
			t.Errorf("filterlog: %v", g)
		}
	}
	if !seen["octet counted"] || !seen["line framed"] {
		t.Errorf("tcp lines: %v", got)
	}
	if p.lines.Load() != 3 || r.stats.received.Load() != 3 {
		t.Errorf("counters: %d %d", p.lines.Load(), r.stats.received.Load())
	}

	res := p.queryLogs(ctx, monitor.LogQuery{Query: "kind:firewall | stats by (src) count() hits", Limit: 1})
	if res.Error != "" || len(res.Rows) != 1 || !res.Truncated || res.Rows[0]["hits"] != "12" {
		t.Errorf("query: %+v", res)
	}
	if !strings.Contains(vl.query, "stats by (src)") {
		t.Errorf("query sent: %q", vl.query)
	}
	if res := p.queryLogs(ctx, monitor.LogQuery{}); res.Error == "" {
		t.Error("empty query must fail")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	for range 20 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		if pc, err := net.ListenPacket("udp", addr); err == nil {
			_ = pc.Close()
			return addr
		}
	}
	t.Fatal("no free port")
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestSweepLimits(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"", "10.0.0.0/8", "2001:db8::/120", "x"} {
		if _, err := runCheck(ctx, monitor.CheckRequest{Key: "net.sweep[" + bad + "]"}); err == nil {
			t.Errorf("sweep %q accepted", bad)
		}
	}
	// 127.0.0.0/30 pings 127.0.0.1 and .2; without ICMP rights it just
	// finds nothing.
	if _, err := runCheck(ctx, monitor.CheckRequest{Key: "net.sweep[127.0.0.0/30]"}); err != nil {
		t.Fatal(err)
	}
}
