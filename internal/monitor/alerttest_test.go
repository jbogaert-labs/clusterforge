package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestAlertTest sends a test alarm through an alert action and reads back
// what the notifications did with it by its reference.
func TestAlertTest(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	a, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "Team", Steps: []ActionStep{
		{Channels: []string{"phone"}},
		{AfterMinutes: 10, Channels: []string{"mail", "phone"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendAlertTest(ctx, admin, uuid.New()); err == nil {
		t.Fatal("unknown action accepted")
	}
	at, err := s.SendAlertTest(ctx, admin, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(at.Ref, "test:") || at.AllChannels || !slices.Equal(at.Channels, []string{"phone", "mail"}) {
		t.Fatalf("test alarm: %+v", at)
	}
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM events WHERE action = $1`, EventAlertTest).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	if p["ref"] != at.Ref || p["notify"] != true || p["action"] != "Team" || len(p["channels"].([]any)) != 2 {
		t.Fatalf("payload: %v", p)
	}

	// The default action has no channels of its own: all channels.
	list, _ := s.Actions(ctx)
	for _, x := range list {
		if x.Name == "Alle problemen" {
			if all, err := s.SendAlertTest(ctx, admin, x.ID); err != nil || !all.AllChannels {
				t.Fatalf("default action: %+v %v", all, err)
			}
		}
	}

	// What the notifications write is found by the reference.
	if _, err := pool.Exec(ctx, `INSERT INTO notify_log (event, level, title, key, outcome, channels, ref)
		VALUES ($1, 'warning', 'Testalarm', 'k', 'sent', 2, $2), ($1, 'warning', 'x', 'k2', 'sent', 1, 'other')`, EventAlertTest, at.Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO notify_deliveries (channel_id, channel, kind, event, ok, ref)
		VALUES ('c1', 'Telefoon', 'ntfy', $1, true, $2), ('c2', 'Mail', 'email', $1, false, $2)`, EventAlertTest, at.Ref); err != nil {
		t.Fatal(err)
	}
	d, err := s.AlertDeliveriesFor(ctx, at.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Outcomes) != 1 || d.Outcomes[0].Channels != 2 || len(d.Deliveries) != 2 || d.Deliveries[1].OK {
		t.Fatalf("deliveries: %+v", d)
	}
	if _, err := s.AlertDeliveriesFor(ctx, ""); err == nil {
		t.Fatal("empty ref accepted")
	}
	if _, err := s.AlertDeliveriesFor(ctx, strings.Repeat("x", 65)); err == nil {
		t.Fatal("long ref accepted")
	}
}
