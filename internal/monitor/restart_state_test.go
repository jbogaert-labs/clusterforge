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

// What the engine remembers survives a restart: a problem closed by hand
// does not open again, and the end of a group matches its alert.
func TestStateAfterRestart(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	newSvc := func() *Service { return NewService(pool, events.NewWriter(store.New(pool), log), log) }
	s := newSvc()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, _ := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Svc"})
	for _, k := range []string{"svc.up", "ping"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: k}); err != nil {
			t.Fatal(err)
		}
	}
	three := 3
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: service down", Expression: "last(/Svc/svc.up)=0", Severity: &three, ManualClose: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME}: no ping", Expression: "last(/Svc/ping)=0", Severity: &three}); err != nil {
		t.Fatal(err)
	}
	var hosts []Host
	for i := 1; i <= 3; i++ {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: fmt.Sprintf("h%d", i), Address: fmt.Sprintf("192.0.2.%d", 40+i), Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	now := time.Now()
	tick := func(s *Service, svc, ping []string) {
		t.Helper()
		now = now.Add(time.Minute)
		for i, h := range hosts {
			s.Record(ctx, h.ID, "svc.up", now, svc[i], "")
			s.Record(ctx, h.ID, "ping", now, ping[i], "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	count := func(action, name string) int {
		var n int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1 AND ($2 = '' OR payload->>'name' = $2)`, action, name).Scan(&n)
		return n
	}
	s.eng.started = now.Add(-time.Hour)
	// h1's service is down; all three stop answering ping (a group).
	tick(s, []string{"0", "1", "1"}, []string{"0", "0", "0"})
	list, _ := s.ListProblems(ctx, false, 0)
	var svc uuid.UUID
	for _, p := range list {
		if p.Name == "h1: service down" {
			svc = p.ID
		}
	}
	if _, err := s.AckProblem(ctx, admin, nil, "admin", svc, "known", true); err != nil {
		t.Fatal(err)
	}
	// Restart while the service is still down and the hosts still silent.
	s = newSvc()
	s.eng.started = now.Add(-time.Hour)
	tick(s, []string{"0", "1", "1"}, []string{"0", "0", "0"})
	if n := count(EventProblemOpened, "h1: service down"); n != 1 {
		t.Fatalf("closed problem opened again after the restart: %d", n)
	}
	// Everything recovers: the end of the group carries the key of its alert.
	tick(s, []string{"1", "1", "1"}, []string{"1", "1", "1"})
	var opened, ended string
	_ = pool.QueryRow(ctx, `SELECT payload->>'group' FROM events WHERE action = $1 ORDER BY id LIMIT 1`, EventProblemGrouped).Scan(&opened)
	_ = pool.QueryRow(ctx, `SELECT payload->>'group' FROM events WHERE action = $1 ORDER BY id LIMIT 1`, EventGroupResolved).Scan(&ended)
	if opened == "" || opened != ended {
		t.Fatalf("group key %q, end %q", opened, ended)
	}
	// After it was OK once, the service problem may open again.
	tick(s, []string{"0", "1", "1"}, []string{"1", "1", "1"})
	if n := count(EventProblemOpened, "h1: service down"); n != 2 {
		t.Fatalf("after OK: %d", n)
	}
}
