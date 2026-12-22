package monitor

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A problem suppressed by a dependency or a mute alerts once that reason
// is gone while the problem is still there.
func TestSuppressionLifted(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Disk"})
	for _, k := range []string{"disk.free", "load"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: k}); err != nil {
			t.Fatal(err)
		}
	}
	five, two := 5, 2
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: disk critical", Expression: "last(/Disk/disk.free)<5", Severity: &five}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: disk low", Expression: "last(/Disk/disk.free)<20", Severity: &two,
		DependsOn: []string{"{HOST.NAME}: disk critical"}}); err != nil {
		t.Fatal(err)
	}
	load, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: load high", Expression: "last(/Disk/load)>10", Severity: &two})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "web1", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	if _, err := s.CreateMute(ctx, admin, "admin", MuteInput{TriggerID: &load.ID, Until: now.Add(10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	tick := func(d time.Duration, disk, ld string) {
		now = now.Add(d)
		s.Record(ctx, h.ID, "disk.free", now, disk, "")
		s.Record(ctx, h.ID, "load", now, ld, "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	alerted := func(name string) (n int, why string) {
		rows, err := pool.Query(ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id`, EventProblemOpened)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var p map[string]any
			_ = rows.Scan(&p)
			if p["name"] == name && p["notify"] != false {
				n++
				why, _ = p["why"].(string)
			}
		}
		return n, why
	}
	suppressed := func(name string) string {
		list, _ := s.ListProblems(ctx, false, 0)
		for _, p := range list {
			if p.Name == name {
				return p.Suppressed
			}
		}
		return "<none>"
	}
	// Disk at 3%: critical alerts, low depends on it; load is muted.
	tick(time.Minute, "3", "50")
	if got := suppressed("web1: disk low"); got != "afhankelijk van web1: disk critical" {
		t.Fatalf("dependency: %q", got)
	}
	if got := suppressed("web1: load high"); !strings.HasPrefix(got, "gedempt tot ") {
		t.Fatalf("mute: %q", got)
	}
	// Disk back to 10%: critical recovers, low is still there and alerts.
	tick(time.Minute, "10", "50")
	if n, _ := alerted("web1: disk low"); n != 1 || suppressed("web1: disk low") != "" {
		t.Fatalf("after the dependency recovered: %d alerts, %q", n, suppressed("web1: disk low"))
	}
	if n, _ := alerted("web1: load high"); n != 0 {
		t.Fatal("muted problem alerted")
	}
	// The mute ends: the load problem alerts.
	tick(15*time.Minute, "10", "50")
	if n, _ := alerted("web1: load high"); n != 1 || suppressed("web1: load high") != "" {
		t.Fatalf("after the mute: %d alerts, %q", n, suppressed("web1: load high"))
	}
}
