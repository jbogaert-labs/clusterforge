package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// closedServer gives the address of a server that no longer answers.
func closedServer() string {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

// The address of many channels is the secret itself. The error of a
// delivery says what went wrong, not where it went.
func TestSendErrorWithoutAddress(t *testing.T) {
	base, ctx := closedServer(), context.Background()
	for _, kind := range []string{"ntfy", "discord", "slack", "gotify", "mattermost", "teams", "webhook"} {
		err := Send(ctx, nil, kind, Secret{URL: base + "/hooks-geheim?auth=ook-geheim", Token: "app"}, Message{Title: "t", Body: "b"})
		if err == nil {
			t.Fatalf("%s: no error", kind)
		}
		if strings.Contains(err.Error(), "geheim") || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestHeartbeatErrorWithoutAddress(t *testing.T) {
	pool := storetest.DB(t)
	ctx := t.Context()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Box = box
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "ntfy", Name: "gsm", URL: closedServer() + "/topic-geheim?auth=ook-geheim"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Heartbeat(ctx, nil, "seq", time.Minute, "t", "b"); err == nil || strings.Contains(err.Error(), "geheim") || !strings.Contains(err.Error(), "gsm") {
		t.Errorf("schedule: %v", err)
	}
	if err := s.CancelHeartbeat(ctx, "seq"); err == nil || strings.Contains(err.Error(), "geheim") || !strings.Contains(err.Error(), "gsm") {
		t.Errorf("cancel: %v", err)
	}
}

// The interface shows of an address the host and at most the first
// characters of the path, also for a channel that was saved before.
func TestTargetIsShort(t *testing.T) {
	const hook = "https://home.example/api/webhook/geheim?key=geheim"
	for kind, want := range map[string]string{
		"webhook": "home.example/api…", "ntfy": "home.example/api…", "discord": "home.example", "slack": "home.example",
		"teams": "home.example", "mattermost": "home.example",
	} {
		if got := Target(kind, hook); got != want || ShownTarget(kind, got) != want {
			t.Errorf("%s: %q, saved %q, want %q", kind, got, ShownTarget(kind, got), want)
		}
	}
	for saved, want := range map[string]string{"home.example/api/webhook/geheim": "home.example/api…", "home.example": "home.example", "home.example/in": "home.example/in"} {
		if got := ShownTarget("webhook", saved); got != want {
			t.Errorf("%q: %q, want %q", saved, got, want)
		}
	}
}
