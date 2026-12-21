package monitor

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestAccessPerHostGroup(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	user := func(name, role string) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ($1, 'x', $2) RETURNING id`, name, role).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	boss, net := user("boss", "admin"), user("net", "viewer")
	mk := func(name, group string) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "hostgroup", Value: group}}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	sw, srv := mk("switch-1", "Network"), mk("app-1", "Apps")
	for _, h := range []Host{sw, srv} {
		if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'down', 4)`, h.ID); err != nil {
			t.Fatal(err)
		}
	}

	// No row: everything, as before.
	if sc, err := s.ScopeFor(ctx, net); err != nil || sc != nil {
		t.Fatalf("scope without row: %v %v", sc, err)
	}
	if _, err := s.SaveAccess(ctx, admin, boss, UserAccessInput{CanAck: true}); err == nil {
		t.Fatal("an administrator cannot be limited")
	}
	a, err := s.SaveAccess(ctx, admin, net, UserAccessInput{HostTags: []Tag{{Tag: "HostGroup", Value: "Network"}}, CanAck: true})
	if err != nil || !a.Restricted || !a.CanAck {
		t.Fatalf("save: %+v %v", a, err)
	}
	sc, err := s.ScopeFor(ctx, net)
	if err != nil || !sc.Restricted() {
		t.Fatalf("scope: %+v %v", sc, err)
	}
	hosts, err := s.HostsIn(ctx, sc)
	if err != nil || len(hosts) != 1 || hosts[0].ID != sw.ID {
		t.Fatalf("hosts: %+v %v", hosts, err)
	}
	probs, err := s.ProblemsIn(ctx, sc, false, 0)
	if err != nil || len(probs) != 1 || *probs[0].HostID != sw.ID {
		t.Fatalf("problems: %+v %v", probs, err)
	}
	if err := s.HostAllowed(ctx, sc, srv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other host: %v", err)
	}
	if err := s.HostAllowed(ctx, sc, sw.ID); err != nil {
		t.Fatalf("own host: %v", err)
	}
	var other uuid.UUID
	for _, p := range mustProblems(t, s) {
		if *p.HostID == srv.ID {
			other = p.ID
		}
	}
	if err := s.ProblemAllowed(ctx, sc, other); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other problem: %v", err)
	}

	// Empty input removes the limit again.
	if a, err := s.SaveAccess(ctx, admin, net, UserAccessInput{}); err != nil || a.Restricted {
		t.Fatalf("clear: %+v %v", a, err)
	}
	if sc, _ := s.ScopeFor(ctx, net); sc != nil {
		t.Fatalf("scope after clear: %+v", sc)
	}
	list, err := s.ListAccess(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
}

func mustProblems(t *testing.T, s *Service) []Problem {
	t.Helper()
	list, err := s.ListProblems(context.Background(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	return list
}
