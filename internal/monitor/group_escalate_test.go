package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A problem on several hosts escalates and reminds as one group, just like
// the same problem on one host, also with a first step after some minutes.
func TestGroupEscalates(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping"}); err != nil {
		t.Fatal(err)
	}
	four := 4
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: no ping", Expression: "last(/Ping/icmpping)=0", Severity: &four}); err != nil {
		t.Fatal(err)
	}
	// Mail at once, the phone after 15 minutes, then every 30 minutes.
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "On call", Steps: []ActionStep{
		{Channels: []string{"mail"}}, {AfterMinutes: 15, RepeatMinutes: 30, Channels: []string{"phone"}}}}); err != nil {
		t.Fatal(err)
	}
	// A delayed action: only after 10 minutes.
	if _, err := s.SaveAction(ctx, admin, nil, ActionInput{Name: "Later", Steps: []ActionStep{{AfterMinutes: 10, Channels: []string{"team"}}}}); err != nil {
		t.Fatal(err)
	}
	var hosts []Host
	for i := 1; i <= 4; i++ {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: fmt.Sprintf("pve%d", i), Address: fmt.Sprintf("192.0.2.%d", 30+i), Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	for i := 0; i < 60; i++ {
		now = now.Add(time.Minute)
		for _, h := range hosts {
			s.Record(ctx, h.ID, "icmpping", now, "0", "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	count := func(action string) (n int, names map[string]bool) {
		names = map[string]bool{}
		rows, err := pool.Query(ctx, `SELECT payload FROM events WHERE action = $1`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var p map[string]any
			_ = rows.Scan(&p)
			n++
			names[fmt.Sprint(p["host"], ": ", p["name"])] = true
		}
		return n, names
	}
	if n, _ := count(EventProblemGrouped); n != 1 {
		t.Fatalf("group alerts: %d", n)
	}
	// Step 2 after 15 minutes, reminders at 45; the delayed action at 10.
	n, names := count(EventProblemEscalated)
	if n < 3 || len(names) != 1 || !names["4 hosts: no ping"] {
		t.Fatalf("escalations: %d %v", n, names)
	}
}
