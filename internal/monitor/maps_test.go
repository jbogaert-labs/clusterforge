package monitor

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestMaps(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	sw, err := s.CreateHost(ctx, admin, HostInput{Name: "switch-1", Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "hostgroup", Value: "Network"}}})
	if err != nil {
		t.Fatal(err)
	}
	ups, err := s.CreateHost(ctx, admin, HostInput{Name: "ups-1", Address: "192.0.2.2", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'down', 4), ($1, 'slow', 2)`, sw.ID); err != nil {
		t.Fatal(err)
	}

	// Bad input.
	if _, err := s.SaveMap(ctx, admin, nil, MapInput{Name: "x", Links: []MapLink{{From: "a", To: "b"}}}); err == nil {
		t.Fatal("link to unknown elements accepted")
	}
	if _, err := s.SaveMap(ctx, admin, nil, MapInput{Name: "x", Elements: []MapElement{{ID: "a", Kind: "host"}}}); err == nil {
		t.Fatal("host element without ref accepted")
	}

	m, err := s.SaveMap(ctx, admin, nil, MapInput{Name: "Core", Elements: []MapElement{
		{ID: "sw", Kind: "host", Ref: &sw.ID, X: 100, Y: 100},
		{ID: "ups", Kind: "host", Ref: &ups.ID, X: 300, Y: 100},
		{ID: "txt", Kind: "label", Label: "Rack 1", X: 9000, Y: 50},
	}, Links: []MapLink{{From: "sw", To: "ups", Follow: true}, {From: "ups", To: "txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Elements[2].X != m.Width {
		t.Fatalf("x not clamped: %d", m.Elements[2].X)
	}
	st := m.Elements[0].State
	if st == nil || st.Name != "switch-1" || st.Severity != 4 || st.Problems != 2 {
		t.Fatalf("switch state: %+v", st)
	}
	if m.Elements[1].State.Severity != -1 || *m.Links[0].Severity != 4 || *m.Links[1].Severity != -1 {
		t.Fatalf("ups/link state: %+v %+v", m.Elements[1].State, m.Links)
	}

	// A scope without the switch hides it.
	sc := &Scope{HostTags: []Tag{{Tag: "hostgroup", Value: "Apps"}}, restricted: true}
	limited, err := s.Map(ctx, m.ID, sc)
	if err != nil || !limited.Elements[0].State.Missing || limited.Elements[0].State.Name != "" || *limited.Links[0].Severity != -1 {
		t.Fatalf("limited: %+v %v", limited.Elements[0].State, err)
	}

	// A submap shows the worst of its hosts.
	top, err := s.SaveMap(ctx, admin, nil, MapInput{Name: "Top", Elements: []MapElement{{ID: "core", Kind: "map", Ref: &m.ID, X: 10, Y: 10}}})
	if err != nil || top.Elements[0].State.Severity != 4 || top.Elements[0].State.Name != "Core" {
		t.Fatalf("submap: %+v %v", top.Elements[0].State, err)
	}

	// Generated map: hosts without a cluster on a row.
	gen, err := s.GenerateMap(ctx, admin, MapGenerateInput{Name: "All"})
	if err != nil || len(gen.Elements) < 2 {
		t.Fatalf("generate: %+v %v", gen, err)
	}
	if err := s.DeleteMap(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}
	top, err = s.Map(ctx, top.ID, nil)
	if err != nil || !top.Elements[0].State.Missing {
		t.Fatalf("deleted submap: %+v %v", top.Elements[0].State, err)
	}
	list, err := s.Maps(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %d %v", len(list), err)
	}
}
