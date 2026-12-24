package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestMoreBelowTheText: the lines of More come below the text in what every
// kind of channel receives, and a message without them is as it was.
func TestMoreBelowTheText(t *testing.T) {
	more := []string{"Kort hiervoor veranderd:", "13:02 web-01: nginx bijgewerkt van 1.24.0 naar 1.26.0",
		"Draaiboek: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek"}
	with := Message{Title: "web-01: nginx antwoordt niet", Body: "Probleem (hoog) op web-01.", Level: "critical", More: more}
	without := with
	without.More = nil
	// As a channel shows it: the text, an empty line, the lines.
	want := "Probleem (hoog) op web-01.\n\n" + strings.Join(more, "\n")
	if got := Localize(with); got.Body != want || got.More != nil {
		t.Fatalf("Localize: body %q, more %q", got.Body, got.More)
	}
	if got := Localize(Message{More: more[:1]}); got.Body != more[0] {
		t.Errorf("without a text the lines are the text: %q", got.Body)
	}
	if got := Localize(without); got.Body != without.Body {
		t.Errorf("without lines the text stays as it is: %q", got.Body)
	}
	for _, kind := range Kinds {
		sec := Secret{URL: "https://hook.example.com/x", Token: "t"}
		_, _, raw, err := request(kind, sec, with)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		// What arrives, as JSON text: a line end is \n there.
		enc, _ := json.Marshal(want)
		if !strings.Contains(string(raw), strings.Trim(string(enc), `"`)) {
			t.Errorf("%s did not receive the lines below the text: %s", kind, raw)
		}
		_, _, raw, err = request(kind, sec, without)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if strings.Contains(string(raw), "Kort hiervoor") || strings.Contains(string(raw), `web-01.\n`) {
			t.Errorf("%s: a message without lines changed: %s", kind, raw)
		}
	}
}

// A text that is too long gives way to the lines: they arrive whole, and
// the cut never leaves half a character.
func TestLongTextKeepsTheLines(t *testing.T) {
	more := []string{"Kort hiervoor veranderd:", "13:02 web-01: nginx bijgewerkt van 1.24.0 naar 1.26.0",
		"Draaiboek: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek"}
	lines := strings.Join(more, "\n")
	long := strings.Repeat("é", 1500) // 3000 bytes
	got := localize(Message{Body: long, More: more}, maxBody)
	text, below, ok := strings.Cut(got.Body, "…\n\n")
	if !ok || below != lines {
		t.Fatalf("the lines are not whole below the text: %q", got.Body[len(got.Body)-200:])
	}
	// The bound is on the text and the lines; the mark of the cut comes on top.
	if len(got.Body) > maxBody+len("…") || len(text) < maxBody-len(lines)-10 || strings.Trim(text, "é") != "" {
		t.Errorf("the text takes the room the lines leave: %d bytes in all, %d of text", len(got.Body), len(text))
	}
	// Without lines the text is cut at the bound, as before.
	got = localize(Message{Body: long}, maxBody)
	if want := strings.Repeat("é", maxBody/2) + "…"; got.Body != want {
		t.Errorf("without lines: %d bytes, want %d", len(got.Body), len(want))
	}
	// A text that fits stays as it is, and Localize itself never cuts.
	if got := localize(Message{Body: "kort", More: more}, maxBody); got.Body != "kort\n\n"+lines {
		t.Errorf("a text that fits: %q", got.Body)
	}
	if got := Localize(Message{Body: long, More: more}); got.Body != long+"\n\n"+lines {
		t.Errorf("Localize cut the text: %d bytes", len(got.Body))
	}
	// What a channel receives.
	_, _, raw, err := request("webhook", Secret{URL: "https://hook.example.com/x"}, Message{Title: "t", Body: long, More: more})
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(raw, &sent); err != nil {
		t.Fatal(err)
	}
	if msg, _ := sent["message"].(string); !strings.HasSuffix(msg, "…\n\n"+lines) || len(msg) > maxBody+len("…") {
		t.Errorf("the channel received %d bytes ending in %q", len(msg), msg[max(len(msg)-60, 0):])
	}
}

// flaky is a channel that refuses while down is set.
type flaky struct {
	hook
	mu   sync.Mutex
	down bool
}

func (f *flaky) set(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

func (f *flaky) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	f.hook.ServeHTTP(w, r)
}

// TestContextHook: the lines are asked for once when an alert is made, for
// an alert from the logbook and for a service that is down, with the
// address of ClusterForge; not for the end of a problem; and a later try
// sends the lines that were saved.
func TestContextHook(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ch := &flaky{}
	srv := httptest.NewServer(ch)
	defer srv.Close()
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	s.Now = func() time.Time { return clock }
	down := []DownAlert{{Key: "cluster:1", Title: "Cluster Media ligt plat", Body: "Geen enkele node antwoordt.", Path: "/clusters",
		Since: clock.Add(-7 * time.Minute)}}
	s.Down = func(context.Context) ([]DownAlert, error) { return down, nil }
	// asked is what the source of the lines heard: the event, the problem,
	// the address of ClusterForge and how long the problem lasts already.
	var asked []string
	s.Context = func(_ context.Context, m Message, link string) []string {
		age := "new"
		if !m.Since.IsZero() {
			age = m.At.Sub(m.Since).String()
		}
		asked = append(asked, m.Event+" "+m.Key+" "+link+" "+age)
		return []string{"Kort hiervoor veranderd:", "11:58 iets voor " + m.Event}
	}
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	rules := DefaultRules
	rules.Link = "https://cf.example.com"
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "hook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	texts := func() []string {
		t.Helper()
		var out []string
		for _, m := range ch.take() {
			s, _ := m["message"].(string)
			out = append(out, s)
		}
		return out
	}
	lines := func(event string) string { return "\n\nKort hiervoor veranderd:\n11:58 iets voor " + event }

	// A service that is down.
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 1 || got[0] != "Geen enkele node antwoordt."+lines("service.down") {
		t.Fatalf("service down: %q", got)
	}
	if want := []string{"service.down cluster:1 https://cf.example.com 7m0s"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %q, want %q", asked, want)
	}

	// It works again: the end of a problem gets no lines, and nobody is asked.
	down = nil
	clock = clock.Add(time.Minute)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 1 || strings.Contains(got[0], "Kort hiervoor") {
		t.Fatalf("works again: %q", got)
	}
	if len(asked) != 1 {
		t.Fatalf("asked for the end of a problem: %q", asked)
	}

	// An alert from the logbook, while the channel refuses: asked once, and
	// the try a minute later sends the same lines without asking again.
	node := uuid.New()
	ch.set(true)
	if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: node.String(),
		Action: "node.service_failed_long", Payload: map[string]any{"hostname": "web-01", "unit": "nginx.service", "since_seconds": 3600}}); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 0 {
		t.Fatalf("the channel refused, and received %q", got)
	}
	key := "unit:" + node.String() + ":nginx.service"
	// The service failed an hour before its alert.
	if want := "node.service_failed_long " + key + " https://cf.example.com 1h0m0s"; len(asked) != 2 || asked[1] != want {
		t.Fatalf("asked %q, want a second %q", asked, want)
	}
	ch.set(false)
	clock = clock.Add(2 * time.Minute)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 1 || !strings.HasSuffix(got[0], lines("node.service_failed_long")) {
		t.Fatalf("the later try: %q", got)
	}
	if len(asked) != 2 {
		t.Fatalf("asked again for a later try: %q", asked)
	}

	// The service runs again: also the end of a problem from the logbook
	// gets no lines.
	if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: node.String(),
		Action: "node.service_failed_recovered", Payload: map[string]any{"hostname": "web-01", "unit": "nginx.service"}}); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 1 || strings.Contains(got[0], "Kort hiervoor") {
		t.Fatalf("the service runs again: %q", got)
	}
	if len(asked) != 2 {
		t.Fatalf("asked for the end of a problem from the logbook: %q", asked)
	}

	// No source of lines: the alert goes out as before.
	s.Context = nil
	down = []DownAlert{{Key: "cluster:2", Title: "Cluster Web ligt plat", Body: "Geen enkele node antwoordt."}}
	clock = clock.Add(time.Minute)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 1 || got[0] != "Geen enkele node antwoordt." {
		t.Fatalf("without a source of lines: %q", got)
	}
}

// A message of an alert action says since when its problem lasts and
// whether it is a reminder: the source of the lines needs both.
func TestMonitorSinceAndReminder(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	payload := func(extra map[string]any) map[string]any {
		p := map[string]any{"problem_id": "p1", "name": "db down", "host": "db-1", "severity": float64(4), "notify": true}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	for _, c := range []struct {
		name, action string
		extra        map[string]any
		since        time.Time
		reminder     bool
	}{
		{"the first alert", "monitor.problem_opened", nil, time.Time{}, false},
		{"a next step", "monitor.problem_escalated", map[string]any{"step": float64(2), "minutes": float64(30)}, at.Add(-30 * time.Minute), false},
		{"a reminder", "monitor.problem_escalated", map[string]any{"step": float64(1), "minutes": float64(45), "reminder": true}, at.Add(-45 * time.Minute), true},
		{"a step in the first minute", "monitor.problem_escalated", map[string]any{"step": float64(1), "minutes": float64(0)}, time.Time{}, false},
	} {
		m, ok := monitorMessage(audit.Entry{Ts: at, Action: c.action, Payload: payload(c.extra)})
		if !ok || !m.Since.Equal(c.since) || m.Reminder != c.reminder {
			t.Errorf("%s: since %v, reminder %v (%v)", c.name, m.Since, m.Reminder, ok)
		}
	}
}

// What is down says since when, where the list knows it.
func TestServiceDownSince(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	conn := uuid.New()
	since := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'pve', 'https://pve.example.com:8006', 't', 'x', 'k')`, []any{conn}},
		{`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at, status_since)
			VALUES ($1, 'lxc/101', 'lxc', 'pve', 101, 'ct101', 'stopped', '{}', now(), $2)`, []any{conn, since}},
		{`INSERT INTO proxmox_guest_config (connection_id, vmid, onboot, read_at) VALUES ($1, 101, true, now())`, []any{conn}},
		{`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'down')`, nil},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	list, err := ServiceDown(store.New(pool), time.Now)(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("down: %+v, %v", list, err)
	}
	for _, d := range list {
		switch {
		case strings.HasPrefix(d.Key, "guest:"):
			if !d.Since.Equal(since) {
				t.Errorf("a guest that is off: since %v, want %v", d.Since, since)
			}
		case !d.Since.IsZero():
			t.Errorf("%s: since %v, and the list does not know it", d.Key, d.Since)
		}
	}
}
