package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestNoise(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	three := 3

	if st, err := s.Settings(ctx); err != nil || !reflect.DeepEqual(st, DefaultSettings) {
		t.Fatalf("defaults: %+v %v", st, err)
	}
	if _, err := s.SaveSettings(ctx, admin, Settings{GroupThreshold: 1}); err == nil {
		t.Fatal("threshold 1 accepted")
	}

	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Linux"})
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "freshclam.age"}); err != nil {
		t.Fatal(err)
	}
	trig, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: ClamAV database old", Expression: "last(/Linux/freshclam.age)>2", Severity: &three})
	if err != nil {
		t.Fatal(err)
	}
	var hosts []Host
	for i := 1; i <= 5; i++ {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: fmt.Sprintf("n%d", i), Address: fmt.Sprintf("192.0.2.%d", i), Mode: "cf"})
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
	tick := func(d time.Duration, vals map[int]string) {
		now = now.Add(d)
		for i, v := range vals {
			s.Record(ctx, hosts[i].ID, "freshclam.age", now, v, "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	events := func(action string) []map[string]any {
		rows, err := pool.Query(ctx, `SELECT payload FROM events WHERE action = $1 ORDER BY id`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []map[string]any
		for rows.Next() {
			var p map[string]any
			if err := rows.Scan(&p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return out
	}
	alerts := func() int {
		n := 0
		for _, p := range events(EventProblemOpened) {
			if p["notify"] == true {
				n++
			}
		}
		return n
	}

	// One host: a normal alert.
	tick(time.Minute, map[int]string{0: "5", 1: "1", 2: "1", 3: "1", 4: "1"})
	if alerts() != 1 || len(events(EventProblemGrouped)) != 0 {
		t.Fatalf("first: %d alerts", alerts())
	}
	// Four more at once: 5 >= 3, one group alert, no single alerts.
	tick(time.Minute, map[int]string{0: "5", 1: "5", 2: "5", 3: "5", 4: "1"})
	g := events(EventProblemGrouped)
	if alerts() != 1 || len(g) != 1 || g[0]["name"] != "ClamAV database old" || g[0]["count"] != float64(4) {
		t.Fatalf("grouped: %d alerts, %+v", alerts(), g)
	}
	// The fifth joins the open group: another group update, still no single alert.
	tick(time.Minute, map[int]string{0: "5", 1: "5", 2: "5", 3: "5", 4: "5"})
	if alerts() != 1 || len(events(EventProblemGrouped)) != 2 {
		t.Fatalf("joined: %d alerts", alerts())
	}
	list, _ := s.ListProblems(ctx, false, 0)
	grouped := 0
	for _, p := range list {
		if strings.HasPrefix(p.Suppressed, groupedPrefix) {
			grouped++
		}
	}
	if len(list) != 5 || grouped != 4 {
		t.Fatalf("problems %d, grouped %d", len(list), grouped)
	}
	// All fixed: the group resolves once.
	tick(time.Minute, map[int]string{0: "0", 1: "0", 2: "0", 3: "0", 4: "0"})
	if r := events(EventGroupResolved); len(r) != 1 || r[0]["group"] != g[0]["group"] {
		t.Fatalf("group resolved: %+v", r)
	}

	// Mute n1 until tomorrow: its problem is recorded without alert.
	if _, err := s.CreateMute(ctx, admin, "morgan", MuteInput{Until: time.Now().Add(-time.Hour)}); err == nil {
		t.Fatal("mute without target accepted")
	}
	m, err := s.CreateMute(ctx, admin, "morgan", MuteInput{HostID: &hosts[0].ID, TriggerID: &trig.ID, Until: time.Now().Add(24 * time.Hour), Reason: "update loopt"})
	if err != nil || m.HostName != "n1" {
		t.Fatalf("mute: %+v %v", m, err)
	}
	tick(time.Minute, map[int]string{0: "9"})
	list, _ = s.ListProblems(ctx, false, 0)
	if len(list) != 1 || !strings.HasPrefix(list[0].Suppressed, "gedempt tot") || !strings.HasSuffix(list[0].Suppressed, ": update loopt") {
		t.Fatalf("muted: %+v", list)
	}
	if err := s.DeleteMute(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}

	// Autoclose: unchanged for 15 days closes it, and it stays closed.
	tick(15*24*time.Hour, map[int]string{0: "9"})
	tick(time.Minute, map[int]string{0: "9"})
	list, _ = s.ListProblems(ctx, false, 0)
	if len(list) != 0 {
		t.Fatalf("not autoclosed: %+v", list)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT closed_reason FROM mon_problems WHERE host_id = $1 ORDER BY opened_at DESC LIMIT 1`, hosts[0].ID).Scan(&reason); err != nil || !strings.HasPrefix(reason, "vanzelf gesloten na 14 dagen") {
		t.Fatalf("reason %q %v", reason, err)
	}

	// Noise report: the trigger is on top.
	rows, err := s.Noise(ctx, 7)
	if err != nil || len(rows) != 1 || rows[0].Opened != 6 || rows[0].Name != "ClamAV database old" || rows[0].Hosts != 5 || rows[0].Autoclosed != 1 {
		t.Fatalf("noise: %+v %v", rows, err)
	}
	monday := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	if err := s.maybeNoiseReport(ctx, monday); err != nil {
		t.Fatal(err)
	}
	if err := s.maybeNoiseReport(ctx, monday.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := events(EventNoiseReport); len(r) != 1 || r[0]["notify"] != true {
		t.Fatalf("noise report: %+v", r)
	}
}
