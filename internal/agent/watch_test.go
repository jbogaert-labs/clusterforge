package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestWatch follows an outage of ClusterForge as a watching node sees it:
// the alarm after the set time, again when nothing arrived, a reminder, also
// after a restart of the agent, and "works again" after two good checks.
func TestWatch(t *testing.T) {
	var state atomic.Value // "ok", "stalled", "http"
	state.Store("ok")
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocol.WatchPath {
			t.Errorf("path %s", r.URL.Path)
		}
		switch state.Load() {
		case "stalled":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"monitoring":"stalled"}`)
		case "http":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer cf.Close()
	var mu sync.Mutex
	var got []string
	var broken atomic.Bool
	ch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var m struct{ Message string }
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("body: %v", err)
		}
		if r.Header.Get("Authorization") != "Bearer tk" {
			t.Error("header missing")
		}
		mu.Lock()
		got = append(got, m.Message)
		mu.Unlock()
	}))
	defer ch.Close()
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}

	dir := t.TempDir()
	newAgent := func() *Agent {
		return &Agent{Config: &Config{ServerURL: cf.URL}, StatePath: filepath.Join(dir, "agent-state.json"),
			Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	a := newAgent()
	ask := func(req protocol.WatchRequest) protocol.WatchResponse {
		data, err := envelope(protocol.TypeWatchRequest, req)
		if err != nil {
			t.Fatal(err)
		}
		return a.handleWatch(data)
	}
	msg := func(text string) []protocol.WatchMessage {
		return []protocol.WatchMessage{{Channel: "phone", URL: ch.URL, Headers: map[string]string{"Authorization": "Bearer tk"}, Body: `{"message":"` + text + `"}`}}
	}
	cfg := &protocol.WatchConfig{AfterMinutes: 5, RepeatMinutes: 60, Reasons: map[string]string{"stalled": `stands "still"`},
		Down: msg("down {{minutes}} {{reason}} {{node}}"), Up: msg("up {{minutes}}"), Test: msg("test {{node}}")}

	if r := ask(protocol.WatchRequest{Op: protocol.WatchOpTest}); r.Error == "" {
		t.Fatal("test without a configuration")
	}
	if r := ask(protocol.WatchRequest{Op: protocol.WatchOpSet, Config: cfg}); r.Error != "" || !r.Status.Active || r.Status.Hash != cfg.Hash() {
		t.Fatalf("set: %+v", r)
	}
	if fi, err := os.Stat(filepath.Join(dir, "watch.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	host, _ := os.Hostname()
	if r := ask(protocol.WatchRequest{Op: protocol.WatchOpTest}); r.Error != "" || !r.Status.OK || len(r.Deliveries) != 1 || !r.Deliveries[0].OK {
		t.Fatalf("test: %+v", r)
	}
	if m := take(); len(m) != 1 || m[0] != "test "+host {
		t.Fatalf("test message: %v", m)
	}

	ctx := context.Background()
	t0 := time.Now()
	at := func(min float64) { a.watchTick(ctx, t0.Add(time.Duration(min*float64(time.Minute)))) }
	// A short restart of ClusterForge says nothing.
	at(0)
	state.Store("http")
	at(1)
	state.Store("ok")
	at(2)
	at(2.5)
	if m := take(); len(m) != 0 || a.watchStatus().DownSince != nil {
		t.Fatalf("short outage: %v %+v", m, a.watchStatus())
	}
	state.Store("stalled")
	at(10)
	at(14)
	if m := take(); len(m) != 0 {
		t.Fatalf("too early: %v", m)
	}
	// The channel does not answer: the next check tries again.
	broken.Store(true)
	at(15)
	if a.watchStatus().AlertedAt != nil {
		t.Fatal("alerted without a delivery")
	}
	broken.Store(false)
	at(15.5)
	if m := take(); len(m) != 1 || m[0] != `down 5 stands "still" `+host {
		t.Fatalf("alarm: %q", m)
	}
	at(16)
	// A restarted agent knows it already sent the alarm.
	a = newAgent()
	at(17)
	if m := take(); len(m) != 0 {
		t.Fatalf("repeated: %v", m)
	}
	at(76)
	if m := take(); len(m) != 1 || !strings.HasPrefix(m[0], "down 66") {
		t.Fatalf("reminder: %v", m)
	}
	state.Store("ok")
	at(80)
	if m := take(); len(m) != 0 {
		t.Fatalf("up after one check: %v", m)
	}
	at(80.5)
	at(81)
	if m := take(); len(m) != 1 || m[0] != "up 70" {
		t.Fatalf("up: %v", m)
	}

	// No answer at all.
	cf.Close()
	at(90)
	if st := a.watchStatus(); st.OK || st.Reason != protocol.WatchUnreachable {
		t.Fatalf("unreachable: %+v", st)
	}
	if r := ask(protocol.WatchRequest{Op: protocol.WatchOpClear}); r.Error != "" || r.Status.Active {
		t.Fatalf("clear: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "watch.json")); !os.IsNotExist(err) {
		t.Fatal("file still there")
	}
	at(100)
	if m := take(); len(m) != 0 {
		t.Fatalf("after clear: %v", m)
	}
}

// TestWatchPostHidesAddress: a bot token in the address stays out of the
// error.
func TestWatchPostHidesAddress(t *testing.T) {
	err := watchPost(context.Background(), &http.Client{Timeout: time.Second}, protocol.WatchMessage{URL: "http://127.0.0.1:1/botSECRET/send"}, "{}")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error: %v", err)
	}
}

// TestWatchProbeReason: a server that answers but does not work says why,
// and that is the reason when the configuration has a text for it. A state
// without a text stays the general error, and so does a server that would
// call itself unreachable.
func TestWatchProbeReason(t *testing.T) {
	var code atomic.Int32
	var body atomic.Value
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(code.Load()))
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	defer cf.Close()
	a := &Agent{Config: &Config{ServerURL: cf.URL}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cfg := &protocol.WatchConfig{Reasons: map[string]string{
		protocol.WatchUnreachable: "cannot be reached", protocol.WatchHTTPError: "gives an error",
		protocol.WatchStalled: "stands still", protocol.WatchReadOnly: "only reads"}}
	for _, c := range []struct {
		code int
		body string
		cfg  *protocol.WatchConfig
		want string
	}{
		{http.StatusOK, `{"monitoring":"ok"}`, cfg, ""},
		// The status decides, not the word.
		{http.StatusOK, `{"monitoring":"read_only"}`, cfg, ""},
		{http.StatusServiceUnavailable, `{"monitoring":"read_only"}`, cfg, protocol.WatchReadOnly},
		{http.StatusServiceUnavailable, `{"monitoring":"stalled"}`, cfg, protocol.WatchStalled},
		// A configuration from before the server named its state.
		{http.StatusServiceUnavailable, `{"monitoring":"stalled"}`, &protocol.WatchConfig{}, protocol.WatchStalled},
		{http.StatusServiceUnavailable, `{"monitoring":"stalled"}`, nil, protocol.WatchStalled},
		{http.StatusServiceUnavailable, `{"monitoring":"read_only"}`, &protocol.WatchConfig{}, protocol.WatchHTTPError},
		// No text for this state.
		{http.StatusServiceUnavailable, `{"monitoring":"nats"}`, cfg, protocol.WatchHTTPError},
		{http.StatusServiceUnavailable, `{"monitoring":"unreachable"}`, cfg, protocol.WatchHTTPError},
		{http.StatusServiceUnavailable, `{"monitoring":""}`, cfg, protocol.WatchHTTPError},
		{http.StatusServiceUnavailable, `no JSON`, cfg, protocol.WatchHTTPError},
		{http.StatusBadGateway, ``, cfg, protocol.WatchHTTPError},
	} {
		code.Store(int32(c.code))
		body.Store(c.body)
		if got := a.watchProbe(context.Background(), c.cfg); got != c.want {
			t.Errorf("%d %s: reason %q, want %q", c.code, c.body, got, c.want)
		}
	}
	cf.Close()
	if got := a.watchProbe(context.Background(), cfg); got != protocol.WatchUnreachable {
		t.Errorf("no answer: reason %q", got)
	}
}
