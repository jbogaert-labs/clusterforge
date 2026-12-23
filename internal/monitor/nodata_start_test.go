package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A nodata() trigger also fires for an item that never gave a value since
// the server started (a target that was already down), but not before the
// period has passed since the start.
func TestNodataNeverSeen(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Web"})
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "web.ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: site down", Expression: "nodata(/Web/web.ok,10m)=1"}); err != nil {
		t.Fatal(err)
	}
	// A trigger on a key that is not an item of the host stays unknown.
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: typo", Expression: "nodata(/Web/web.typo,10m)=1"}); err != nil {
		t.Fatal(err)
	}
	var hosts []Host
	for _, n := range []string{"down", "seen"} {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: n, Address: "192.0.2.10", Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	now := time.Now()
	s.eng.started = now
	open := func() map[string]bool {
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, p := range list {
			out[p.Name] = true
		}
		return out
	}
	s.Record(ctx, hosts[1].ID, "web.ok", now, "1", "")
	for i := 0; i < 30; i++ {
		now = now.Add(time.Minute)
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		if i == 5 && len(open()) != 0 {
			t.Fatalf("problem before the period passed since the start: %v", open())
		}
	}
	got := open()
	if !got["down: site down"] || !got["seen: site down"] || len(got) != 2 {
		t.Fatalf("problems after 30 minutes: %v", got)
	}
}
