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

func TestIntervals(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	m := mergeIntervals([]interval{{at(1), at(3), []string{"a"}}, {at(2), at(4), []string{"b"}}, {at(6), at(7), []string{"c"}}})
	if len(m) != 2 || !m[0].end.Equal(at(4)) || len(m[0].names) != 2 {
		t.Fatalf("merge: %+v", m)
	}
	x := intersectAll([][]interval{{{at(1), at(5), []string{"a"}}}, {{at(3), at(8), []string{"b"}}}})
	if len(x) != 1 || !x[0].start.Equal(at(3)) || !x[0].end.Equal(at(5)) {
		t.Fatalf("intersect: %+v", x)
	}
	if u := uptime(m, at(0), at(10)); u != 60 {
		t.Fatalf("uptime %v", u)
	}
}

func TestServicesSLA(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	mk := func(name, app string) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "app", Value: app}}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	web1, web2, db := mk("web-1", "web"), mk("web-2", "web"), mk("db-1", "db")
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
	// web-1 was down 2 h two days ago; web-2 1 h overlapping it, and is
	// down now; db had 3 h in a maintenance window and a low problem.
	add(web1, "HTTP down", 4, 50*time.Hour, 48*time.Hour, "")
	add(web2, "HTTP down", 4, 49*time.Hour, 48*time.Hour, "")
	add(web2, "HTTP slow", 3, time.Hour, 0, "")
	add(db, "DB down", 5, 30*time.Hour, 27*time.Hour, suppressMaint+"patch")
	add(db, "Disk 80%", 1, 10*time.Hour, 0, "")

	save := func(id *uuid.UUID, in MonServiceInput) MonService {
		sv, err := s.SaveMonService(ctx, admin, id, in)
		if err != nil {
			t.Fatal(err)
		}
		return sv
	}
	shop := save(nil, MonServiceInput{Name: "Shop", Algorithm: "worst", SLATarget: 99})
	front := save(nil, MonServiceInput{Name: "Frontend", ParentID: &shop.ID, Algorithm: "all"})
	w1 := save(nil, MonServiceInput{Name: "web-1", ParentID: &front.ID, ProblemTags: []Tag{{Tag: "app", Value: "web"}, {Tag: "host", Value: ""}}})
	_ = w1
	// Leaves per web host: tag app=web on both, so split them by name
	// through a second tag that only one host has.
	if _, err := s.UpdateHost(ctx, admin, web1.ID, HostInput{Mode: "cf", Name: "web-1", Address: "192.0.2.1", Tags: []Tag{{Tag: "app", Value: "web"}, {Tag: "node", Value: "1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateHost(ctx, admin, web2.ID, HostInput{Mode: "cf", Name: "web-2", Address: "192.0.2.1", Tags: []Tag{{Tag: "app", Value: "web"}, {Tag: "node", Value: "2"}}}); err != nil {
		t.Fatal(err)
	}
	save(&w1.ID, MonServiceInput{Name: "web-1", ParentID: &front.ID, ProblemTags: []Tag{{Tag: "node", Value: "1"}}})
	save(nil, MonServiceInput{Name: "web-2", ParentID: &front.ID, ProblemTags: []Tag{{Tag: "node", Value: "2"}}})
	save(nil, MonServiceInput{Name: "Database", ParentID: &shop.ID, ProblemTags: []Tag{{Tag: "app", Value: "db"}}, MinSeverity: 2})

	if _, err := s.SaveMonService(ctx, admin, &shop.ID, MonServiceInput{Name: "Shop", ParentID: &w1.ID}); err == nil {
		t.Error("a cycle must be refused")
	}

	list, err := s.Services(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]MonService{}
	for _, sv := range list {
		by[sv.Name] = sv
	}
	// Frontend (all): both web hosts down together only 1 h; web-2 is down
	// now but web-1 is not, so Frontend and Shop are up now.
	if by["web-2"].Down != true || by["Frontend"].Down || by["Shop"].Down || by["Database"].Down {
		t.Fatalf("state: %+v", by)
	}
	hour30 := 100 - 100*3600/(30*24*3600.0)
	if d := by["Frontend"].SLA30 - hour30; d > 0.001 || d < -0.001 {
		t.Errorf("Frontend 30d %v, want %v", by["Frontend"].SLA30, hour30)
	}
	// The database's maintenance window and low problem do not count.
	if by["Database"].SLA30 != 100 || by["Shop"].SLA30 != by["Frontend"].SLA30 {
		t.Errorf("Database %v, Shop %v", by["Database"].SLA30, by["Shop"].SLA30)
	}
	rep, err := s.ServiceSLA(ctx, by["web-1"].ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Periods) != 1 || rep.DowntimeSeconds < 7190 || rep.DowntimeSeconds > 7210 || rep.Met {
		t.Fatalf("web-1 SLA: %+v", rep)
	}
	// Deleting Frontend moves its children up to Shop.
	if err := s.DeleteMonService(ctx, admin, front.ID); err != nil {
		t.Fatal(err)
	}
	sv, err := s.MonServiceByID(ctx, w1.ID)
	if err != nil || sv.ParentID == nil || *sv.ParentID != shop.ID {
		t.Fatalf("after delete: %v %+v", err, sv)
	}
}
