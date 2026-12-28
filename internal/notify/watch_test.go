package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestWatchMessages: every channel gets a ready-made message with the
// placeholders still in it, always the same for the same settings; mail
// needs ClusterForge and is skipped.
func TestWatchMessages(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Box = box
	st, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{
		{Kind: "ntfy", Name: "phone", URL: "https://ntfy.example.org/alerts", Token: "tk"},
		{Kind: "webhook", Name: "hook", URL: "https://hook.example.org/x"},
		{Kind: "email", Name: "mail", URL: "ops@example.org"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg, skipped, err := s.WatchMessages(ctx, nil)
	if err != nil || len(cfg.Down) != 2 || len(cfg.Up) != 2 || len(cfg.Test) != 2 || len(skipped) != 1 || skipped[0] != "mail" {
		t.Fatalf("%+v %v %v", cfg, skipped, err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(cfg.Down[0].Body), &m); err != nil {
		t.Fatal(err)
	}
	body, _ := m["message"].(string)
	if m["topic"] != "alerts" || m["sequence_id"] != "cf-watch" || cfg.Down[0].Headers["Authorization"] != "Bearer tk" ||
		!strings.Contains(body, protocol.WatchVarMinutes) || !strings.Contains(body, protocol.WatchVarReason) || !strings.Contains(body, protocol.WatchVarNode) {
		t.Fatalf("ntfy: %+v", cfg.Down[0])
	}
	if err := json.Unmarshal([]byte(cfg.Up[1].Body), &m); err != nil || m["at"] != protocol.WatchVarAt || m["resolved"] != true {
		t.Fatalf("webhook: %v %v", m, err)
	}
	// Every reason a watching node can give has its words.
	for _, r := range []string{protocol.WatchUnreachable, protocol.WatchHTTPError, protocol.WatchStalled,
		protocol.WatchDatabase, protocol.WatchReadOnly, protocol.WatchNATS, protocol.WatchWriteFailed} {
		if cfg.Reasons[r] == "" {
			t.Errorf("no text for the reason %s", r)
		}
	}
	again, _, err := s.WatchMessages(ctx, nil)
	if err != nil || again.Hash() != cfg.Hash() {
		t.Fatalf("not the same twice: %v", err)
	}
	one, _, err := s.WatchMessages(ctx, []string{st.Channels[1].ID})
	if err != nil || len(one.Down) != 1 || one.Down[0].Channel != "hook" {
		t.Fatalf("one channel: %+v %v", one, err)
	}
}
