package monitor

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestReportDue(t *testing.T) {
	loc := time.UTC
	monday := time.Date(2026, 12, 21, 9, 0, 0, 0, loc)
	r := MonReport{Enabled: true, Period: "week", Weekday: 1, Hour: 8}
	from, to, due := reportDue(r, monday)
	if !due || !to.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, loc)) || !from.Equal(to.AddDate(0, 0, -7)) {
		t.Fatalf("weekly: %v %v %v", from, to, due)
	}
	if _, _, due := reportDue(r, monday.Add(-2*time.Hour)); due {
		t.Fatal("before the hour")
	}
	sent := monday.Add(-30 * time.Minute)
	r.LastSentAt = &sent
	if _, _, due := reportDue(r, monday); due {
		t.Fatal("sent twice")
	}
	m := MonReport{Enabled: true, Period: "month", Hour: 7}
	from, to, due = reportDue(m, time.Date(2027, 1, 1, 7, 5, 0, 0, loc))
	if !due || !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, loc)) || !to.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) {
		t.Fatalf("monthly: %v %v %v", from, to, due)
	}
	if _, _, due := reportDue(m, time.Date(2027, 1, 2, 7, 5, 0, 0, loc)); due {
		t.Fatal("monthly on the 2nd")
	}
}

func TestReports(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	mk := func(name, group string) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "hostgroup", Value: group}}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	a, b := mk("a-1", "Net"), mk("b-1", "Apps")
	now := time.Now()
	add := func(h Host, name string, sev int, from, to time.Duration, suppressed string) {
		var res *time.Time
		if to > 0 {
			r := now.Add(-to)
			res = &r
		}
		if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at, resolved_at, suppressed) VALUES ($1, $2, $3, $4, $5, $6)`,
			h.ID, name, sev, now.Add(-from), res, suppressed); err != nil {
			t.Fatal(err)
		}
	}
	add(a, "Ping down", 4, 50*time.Hour, 48*time.Hour, "")
	add(a, "Ping down", 4, 30*time.Hour, 29*time.Hour, "")
	add(b, "Ping down", 4, 10*time.Hour, 9*time.Hour, "")
	add(b, "Disk", 2, 5*time.Hour, 0, "")
	add(b, "Info only", 1, 5*time.Hour, 4*time.Hour, "")
	add(b, "Patch night", 4, 3*time.Hour, 2*time.Hour, suppressMaint+"patches")

	f := ReportFilter{From: now.Add(-7 * 24 * time.Hour), To: now, MinSeverity: 2}
	av, err := s.AvailabilityReport(ctx, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AvailabilityRow{}
	for _, r := range av {
		got[r.Host] = r
	}
	if r := got["a-1"]; r.Problems != 2 || r.ProblemSeconds != 3*3600 {
		t.Fatalf("a-1: %+v", r)
	}
	if r := got["b-1"]; r.Problems != 2 || r.ProblemSeconds < 6*3600-5 || r.WorstSeverity != 4 {
		t.Fatalf("b-1: %+v", r)
	}
	if av[0].Host != "b-1" {
		t.Fatalf("worst first: %+v", av)
	}

	top, err := s.TopReport(ctx, f, nil)
	if err != nil || len(top) != 2 || top[0].Name != "Ping down" || top[0].Count != 3 || top[0].Hosts != 2 {
		t.Fatalf("top: %+v %v", top, err)
	}
	// Tag filter and scope.
	f.HostTags = []Tag{{Tag: "hostgroup", Value: "Net"}}
	if av, _ := s.AvailabilityReport(ctx, f, nil); len(av) != 1 || av[0].Host != "a-1" {
		t.Fatalf("tag: %+v", av)
	}
	f.HostTags = nil
	if av, _ := s.AvailabilityReport(ctx, f, &Scope{HostTags: []Tag{{Tag: "hostgroup", Value: "Apps"}}, restricted: true}); len(av) != 1 || av[0].Host != "b-1" {
		t.Fatalf("scope: %+v", av)
	}

	// Scheduled report: save, send, last_sent_at set, event written.
	if _, err := s.SaveReport(ctx, admin, nil, MonReportInput{Name: "x", Kind: "bogus"}); err == nil {
		t.Fatal("bad kind accepted")
	}
	r, err := s.SaveReport(ctx, admin, nil, MonReportInput{Name: "Weekly", Kind: "top", Channels: []string{" ops ", ""}})
	if err != nil || r.Period != "week" || len(r.Channels) != 1 || !r.Enabled {
		t.Fatalf("save: %+v %v", r, err)
	}
	if err := s.SendReportNow(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	r, _ = s.reportByID(ctx, r.ID)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, EventReport).Scan(&n); err != nil || n != 1 || r.LastSentAt == nil {
		t.Fatalf("sent: %d %v %+v", n, err, r)
	}
	for _, kind := range []string{"availability", "services"} {
		r.Kind = kind
		if err := s.SendReport(ctx, r, f.From, f.To); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	if err := s.DeleteReport(ctx, admin, r.ID); err != nil {
		t.Fatal(err)
	}
}
