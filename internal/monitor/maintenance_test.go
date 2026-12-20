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

func mustMaint(t *testing.T, in MaintenanceInput) Maintenance {
	t.Helper()
	loc, err := in.normalize()
	if err != nil {
		t.Fatal(err)
	}
	return Maintenance{Name: in.Name, ActiveSince: *in.ActiveSince, ActiveTill: in.ActiveTill, Collect: *in.Collect,
		HostIDs: in.HostIDs, ClusterIDs: in.ClusterIDs, HostTags: in.HostTags, Periods: in.Periods, loc: loc}
}

func TestMaintenancePeriods(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Brussels")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	since := at("2026-12-01 00:00") // a Tuesday
	host := uuid.New()
	base := func(p ...Period) MaintenanceInput {
		return MaintenanceInput{Name: "w", ActiveSince: &since, Timezone: "Europe/Brussels", HostIDs: []uuid.UUID{host}, Periods: p}
	}
	cases := []struct {
		name string
		p    Period
		now  string
		on   bool
	}{
		{"once inside", Period{Type: "once", Start: ptrTime(at("2026-12-20 22:00")), Duration: "2h"}, "2026-12-20 23:30", true},
		{"once after", Period{Type: "once", Start: ptrTime(at("2026-12-20 22:00")), Duration: "2h"}, "2026-12-21 00:00", false},
		{"daily", Period{Type: "daily", StartTime: "02:00", Duration: "1h"}, "2026-12-15 02:30", true},
		{"daily outside", Period{Type: "daily", StartTime: "02:00", Duration: "1h"}, "2026-12-15 03:00", false},
		{"every 2 days, off day", Period{Type: "daily", Every: 2, StartTime: "02:00", Duration: "1h"}, "2026-12-02 02:30", false},
		{"every 2 days, on day", Period{Type: "daily", Every: 2, StartTime: "02:00", Duration: "1h"}, "2026-12-03 02:30", true},
		{"over midnight", Period{Type: "daily", StartTime: "23:00", Duration: "3h"}, "2026-12-16 01:00", true},
		{"weekly sunday", Period{Type: "weekly", Days: []int{7}, StartTime: "03:00", Duration: "2h"}, "2026-12-20 04:00", true},
		{"weekly monday not", Period{Type: "weekly", Days: []int{7}, StartTime: "03:00", Duration: "2h"}, "2026-12-21 04:00", false},
		{"every 2 weeks, off week", Period{Type: "weekly", Every: 2, Days: []int{2}, StartTime: "03:00", Duration: "1h"}, "2026-12-08 03:30", false},
		{"every 2 weeks, on week", Period{Type: "weekly", Every: 2, Days: []int{2}, StartTime: "03:00", Duration: "1h"}, "2026-12-15 03:30", true},
		{"monthly day 15", Period{Type: "monthly", Day: 15, StartTime: "01:00", Duration: "1h"}, "2026-12-15 01:10", true},
		{"monthly wrong month", Period{Type: "monthly", Day: 15, Months: []int{1}, StartTime: "01:00", Duration: "1h"}, "2026-12-15 01:10", false},
		{"first sunday", Period{Type: "monthly", Week: 1, Days: []int{7}, StartTime: "05:00", Duration: "1h"}, "2026-12-06 05:10", true},
		{"second sunday is not first", Period{Type: "monthly", Week: 1, Days: []int{7}, StartTime: "05:00", Duration: "1h"}, "2026-12-13 05:10", false},
		{"last sunday", Period{Type: "monthly", Week: 5, Days: []int{7}, StartTime: "05:00", Duration: "1h"}, "2026-12-27 05:10", true},
		{"before active since", Period{Type: "daily", StartTime: "02:00", Duration: "1h"}, "2026-11-30 02:30", false},
	}
	for _, c := range cases {
		m := mustMaint(t, base(c.p))
		if on, _ := m.activeAt(at(c.now)); on != c.on {
			t.Errorf("%s: active=%v, want %v", c.name, on, c.on)
		}
	}
	m := mustMaint(t, base(Period{Type: "daily", StartTime: "23:00", Duration: "3h"}))
	if _, until := m.activeAt(at("2026-12-16 01:00")); !until.Equal(at("2026-12-16 02:00")) {
		t.Errorf("until %v", until)
	}

	bad := []MaintenanceInput{
		{Name: "", Periods: []Period{{Type: "daily", StartTime: "02:00", Duration: "1h"}}, HostIDs: []uuid.UUID{host}},
		{Name: "x", Periods: []Period{{Type: "daily", StartTime: "02:00", Duration: "1h"}}},
		{Name: "x", HostIDs: []uuid.UUID{host}},
		{Name: "x", HostIDs: []uuid.UUID{host}, Periods: []Period{{Type: "daily", StartTime: "25:00", Duration: "1h"}}},
		{Name: "x", HostIDs: []uuid.UUID{host}, Periods: []Period{{Type: "weekly", StartTime: "02:00", Duration: "1h"}}},
		{Name: "x", HostIDs: []uuid.UUID{host}, Periods: []Period{{Type: "once", Duration: "1h"}}},
		{Name: "x", HostIDs: []uuid.UUID{host}, Periods: []Period{{Type: "daily", StartTime: "02:00", Duration: "40d"}}},
		{Name: "x", HostIDs: []uuid.UUID{host}, Timezone: "Mars/Base", Periods: []Period{{Type: "daily", StartTime: "02:00", Duration: "1h"}}},
	}
	for i, in := range bad {
		if _, err := in.normalize(); err == nil {
			t.Errorf("bad %d accepted", i)
		}
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestMaintenanceCovers(t *testing.T) {
	cl := uuid.New()
	h := &engHost{id: uuid.New(), clusterID: &cl, role: "db", tags: []Tag{{Tag: "hostgroup", Value: "Switches"}}}
	other := &engHost{id: uuid.New()}
	m := Maintenance{ClusterIDs: []uuid.UUID{cl}}
	if !m.covers(h) || m.covers(other) {
		t.Fatal("cluster scope")
	}
	if !m.covers(&engHost{id: cl, isCluster: true}) {
		t.Fatal("cluster stand-in")
	}
	m = Maintenance{HostTags: []Tag{{Tag: "hostgroup", Value: "Switches"}, {Tag: "role"}}}
	if !m.covers(h) || m.covers(other) {
		t.Fatal("tag scope")
	}
	m.Collect = false
	if nd := noDataHosts([]Maintenance{m}, []*engHost{h, other}); !nd[h.id] || nd[other.id] {
		t.Fatalf("no data %v", nd)
	}
}

func TestMaintenanceStore(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	host := uuid.New()
	start := time.Now().Add(-time.Minute)
	m, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Updates", HostIDs: []uuid.UUID{host},
		Periods: []Period{{Type: "once", Start: &start, Duration: "1h"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Active || m.ActiveUntil == nil || !m.Collect {
		t.Fatalf("saved %+v", m)
	}
	act, err := s.activeMaintenances(ctx, time.Now())
	if err != nil || len(act) != 1 {
		t.Fatalf("active %v %v", act, err)
	}
	if name, ok := maintenanceFor(act, &engHost{id: host}); !ok || name != "Updates" {
		t.Fatal("not covered")
	}
	no := false
	later := time.Now().Add(time.Hour)
	if _, err := s.SaveMaintenance(ctx, admin, &m.ID, MaintenanceInput{Name: "Updates", Collect: &no, HostIDs: []uuid.UUID{host},
		Periods: []Period{{Type: "once", Start: &later, Duration: "1h"}}}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Maintenances(ctx)
	if err != nil || len(list) != 1 || list[0].Active || list[0].Collect {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := s.DeleteMaintenance(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Maintenance(ctx, m.ID); err != ErrNotFound {
		t.Fatalf("after delete: %v", err)
	}
}

// TestMaintenanceEngine: a problem of a host in a maintenance window opens
// held back and alerts once the window is gone; without data collection
// the values of the host are dropped.
func TestMaintenanceEngine(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} weg", Expression: "last(/Ping/icmpping)=0", Severity: sev(3)}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "switch-1", Address: "192.0.2.10", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	m, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Firmware", HostIDs: []uuid.UUID{h.ID},
		Periods: []Period{{Type: "once", Start: &start, Duration: "1h"}}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(v string) map[string]Problem {
		t.Helper()
		now = now.Add(time.Minute)
		s.Record(ctx, h.ID, "icmpping", now, v, "")
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			out[p.Name] = p
		}
		return out
	}
	got := step("0")
	if p, ok := got["switch-1 weg"]; !ok || p.Suppressed != suppressMaint+"Firmware" {
		t.Fatalf("in maintenance: %+v", got)
	}
	if err := s.DeleteMaintenance(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}
	got = step("0")
	if p := got["switch-1 weg"]; p.Suppressed != "" {
		t.Fatalf("after maintenance: %+v", p)
	}

	// Without data collection the next value is not kept.
	no := false
	if _, err := s.SaveMaintenance(ctx, admin, nil, MaintenanceInput{Name: "Stil", Collect: &no, HostIDs: []uuid.UUID{h.ID},
		Periods: []Period{{Type: "once", Start: &start, Duration: "1h"}}}); err != nil {
		t.Fatal(err)
	}
	step("0") // the round that learns about the window
	step("1")
	if v, ok := s.historyOf(h.ID)("icmpping"); !ok || v[0].Value != "0" {
		t.Fatalf("value kept during no-data maintenance: %+v", v)
	}
}
