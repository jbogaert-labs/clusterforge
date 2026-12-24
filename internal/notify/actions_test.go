package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestNtfyActions: the buttons of a message are in what ntfy receives, as
// ntfy wants them, and in what no other kind of channel receives.
func TestNtfyActions(t *testing.T) {
	const to = "https://cf.example.com/api/v1/notify/button"
	four := []Action{
		{Label: "Bevestigen", URL: to, Body: "key-1", Clear: true},
		{Label: "1 uur stil", URL: to, Body: "key-2", Clear: true},
		{Label: "Herstellen", URL: to, Body: "key-3"},
		{Label: "Te veel", URL: to, Body: "key-4"},
	}
	m := Message{Title: "db-1: down", Body: "Probleem", Level: "critical", Actions: four}
	_, _, raw, err := request("ntfy", Secret{URL: "https://ntfy.example.com/topic"}, m)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Actions []map[string]any `json:"actions"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	// ntfy shows three buttons at most.
	if len(got.Actions) != 3 {
		t.Fatalf("%d buttons sent, want 3: %s", len(got.Actions), raw)
	}
	for i, a := range got.Actions {
		want := map[string]any{"action": "http", "label": four[i].Label, "url": to, "method": "POST", "body": four[i].Body, "clear": four[i].Clear}
		if len(a) != len(want) {
			t.Errorf("button %d: %v", i, a)
		}
		for k, v := range want {
			if a[k] != v {
				t.Errorf("button %d: %s is %v, want %v", i, k, a[k], v)
			}
		}
	}
	// A message without buttons says nothing about them.
	_, _, raw, err = request("ntfy", Secret{URL: "https://ntfy.example.com/topic"}, Message{Title: "T", Body: "B"})
	if err != nil || strings.Contains(string(raw), "actions") {
		t.Fatalf("without buttons: %s (%v)", raw, err)
	}
	// A ntfy server refuses a message that is too long, and the message
	// matters more than its buttons: with the longest text and the longest
	// keys it still goes out, without them when they do not fit.
	long := Message{Title: "db-1: down", Body: strings.Repeat("regel van de melding\n", 200), Level: "critical"}
	for _, size := range []int{1024, 2500} {
		long.Actions = nil
		for _, a := range four[:3] {
			a.Body = strings.Repeat("k", size)
			long.Actions = append(long.Actions, a)
		}
		_, _, raw, err = request("ntfy", Secret{URL: "https://ntfy.example.com/topic"}, long)
		if err != nil {
			t.Fatal(err)
		}
		got.Actions = nil
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if len(raw) > 8192 {
			t.Errorf("keys of %d bytes: a message of %d bytes, more than a ntfy server takes", size, len(raw))
		}
		// The longest key a button can carry fits beside the longest text.
		if want := map[int]int{1024: 3, 2500: 0}[size]; len(got.Actions) != want {
			t.Errorf("keys of %d bytes: %d buttons in a message of %d bytes, want %d", size, len(got.Actions), len(raw), want)
		}
		if !strings.Contains(string(raw), "regel van de melding") {
			t.Errorf("keys of %d bytes: the text is gone", size)
		}
	}
	// The key of a button goes to ntfy only.
	for _, kind := range Kinds {
		if kind == "ntfy" {
			continue
		}
		_, _, raw, err := request(kind, Secret{URL: "https://hook.example.com/x", Token: "t"}, m)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if strings.Contains(string(raw), "key-") {
			t.Errorf("%s received the key of a button: %s", kind, raw)
		}
	}
}

// TestSendButtons: the buttons are asked for per channel at the moment of
// sending, only for ntfy, and never for a test message.
func TestSendButtons(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ntfy, hookA := &hook{}, &hook{}
	sn, sh := httptest.NewServer(ntfy), httptest.NewServer(hookA)
	defer sn.Close()
	defer sh.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, sn.Client()
	s.Now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	down := []DownAlert{{Key: "cluster:1", Title: "Cluster Media ligt plat", Path: "/clusters"}}
	s.Down = func(context.Context) ([]DownAlert, error) { return down, nil }
	var mu sync.Mutex
	var asked []string
	s.Buttons = func(_ context.Context, c Channel, m Message) []Action {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, c.Name+" "+m.Event+" "+m.Key)
		return []Action{{Label: "Bevestigen", URL: "https://cf.example.com/api/v1/notify/button", Body: "key for " + c.Name, Clear: true}}
	}
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{
		{Kind: "ntfy", Name: "phone", URL: sn.URL + "/topic"},
		{Kind: "webhook", Name: "hook", URL: sh.URL},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := ntfy.take()
	if len(got) != 1 {
		t.Fatalf("ntfy received %d messages", len(got))
	}
	actions, _ := got[0]["actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("ntfy received the buttons %v", got[0]["actions"])
	}
	if a, _ := actions[0].(map[string]any); a["body"] != "key for phone" || a["label"] != "Bevestigen" || a["clear"] != true {
		t.Fatalf("button: %v", actions[0])
	}
	other := hookA.take()
	if len(other) != 1 {
		t.Fatalf("the webhook received %d messages", len(other))
	}
	if raw, _ := json.Marshal(other[0]); strings.Contains(string(raw), "key for") {
		t.Fatalf("the webhook received a button: %s", raw)
	}
	if !slices.Equal(asked, []string{"phone service.down cluster:1"}) {
		t.Fatalf("buttons asked for %q", asked)
	}
	// A test message is no alert: no buttons, and nobody is asked.
	if _, err := s.Test(ctx, ""); err != nil {
		t.Fatal(err)
	}
	got = ntfy.take()
	if len(got) != 1 || got[0]["actions"] != nil {
		t.Fatalf("test message: %+v", got)
	}
	if len(asked) != 1 {
		t.Fatalf("buttons asked for a test message: %q", asked)
	}
	// No source of buttons: the alert goes out as before.
	s.Buttons = nil
	down = append(down, DownAlert{Key: "cluster:2", Title: "Cluster Web ligt plat"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := ntfy.take(); len(got) != 1 || got[0]["actions"] != nil {
		t.Fatalf("without a source of buttons: %+v", got)
	}
}
