package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// nodata() counts from when an item is first there, on a server that runs
// for hours: for a new host, a new item and a host that is turned on again.
// An item that does not apply never alerts.
func TestNodataNewItem(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "App"})
	if err != nil {
		t.Fatal(err)
	}
	item := func(key string) {
		t.Helper()
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: key}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: no " + key, Expression: "nodata(/App/" + key + ",10m)=1"}); err != nil {
			t.Fatal(err)
		}
	}
	host := func(name string) uuid.UUID {
		t.Helper()
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.10", Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
		return h.ID
	}
	now := time.Now()
	s.eng.started = now.Add(-5 * time.Hour)
	run := func(minutes int, each func()) {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if each != nil {
				each()
			}
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	open := func(want ...string) {
		t.Helper()
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, p := range list {
			got[p.Name] = true
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("no problem %q", w)
			}
		}
		if len(got) != len(want) {
			t.Errorf("open: %v, want %v", got, want)
		}
	}
	item("beat")
	first := host("first")
	beat := func() { s.Record(ctx, first, "beat", now, "1", "") }
	run(3, beat)

	second := host("second")
	run(8, beat)
	open()
	run(4, beat)
	open("second: no beat")
	s.Record(ctx, second, "beat", now, "1", "")
	both := func() { beat(); s.Record(ctx, second, "beat", now, "1", "") }
	run(1, both)
	open()

	// A new item, which does not apply to the second host.
	item("disk")
	run(8, both)
	open()
	s.recordNA(ctx, second, "disk", now, "no disk")
	run(5, both)
	open("first: no disk")
	// It alerted, and only then turns out not to apply.
	s.recordNA(ctx, first, "disk", now, "no disk")
	run(1, both)
	open()
	// It applies after all.
	s.Record(ctx, first, "disk", now, "1", "")
	run(12, both)
	open("first: no disk")
	s.recordNA(ctx, first, "disk", now, "no disk")

	// Off for a while, then on again.
	if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET enabled = false WHERE id = $1`, second); err != nil {
		t.Fatal(err)
	}
	run(30, beat)
	if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET enabled = true WHERE id = $1`, second); err != nil {
		t.Fatal(err)
	}
	run(8, beat)
	open()
	run(4, beat)
	open("second: no beat", "second: no disk")
}
