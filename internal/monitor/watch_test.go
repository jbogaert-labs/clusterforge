package monitor

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestWatch chooses watching nodes, keeps their configuration up to date,
// tests one, removes one that is offline, and reports the ways an alarm can
// go out.
func TestWatch(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(store.New(pool), nil), nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (name, slug, type, environment) VALUES ('ClusterForge', 'clusterforge', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	node := func(name string, cl *uuid.UUID, proto int) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id`, name, cl).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, $3)`, id, "U"+name, proto); err != nil {
			t.Fatal(err)
		}
		return id
	}
	own := node("cf-01", &cluster, protocol.Version)
	a, b := node("web-01", nil, protocol.Version), node("web-02", nil, protocol.Version)
	old := node("old-01", nil, protocol.WatchSince-1)

	var mu sync.Mutex
	hash := map[uuid.UUID]string{}
	offline := map[uuid.UUID]bool{}
	sets := 0
	title := "one"
	s.SetWatch(func(_ context.Context, id uuid.UUID, req protocol.WatchRequest) (protocol.WatchResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		if offline[id] {
			return protocol.WatchResponse{}, ErrAgentUnreachable
		}
		var r protocol.WatchResponse
		switch req.Op {
		case protocol.WatchOpSet:
			sets++
			hash[id] = req.Config.Hash()
		case protocol.WatchOpClear:
			delete(hash, id)
		case protocol.WatchOpTest:
			r.Deliveries = []protocol.WatchDelivery{{Channel: "phone", OK: true}, {Channel: "chat", Error: "HTTP 500"}}
		}
		r.Status = protocol.WatchStatus{Active: hash[id] != "", Hash: hash[id], OK: true}
		return r, nil
	}, func(_ context.Context, ids []string) (protocol.WatchConfig, []string, error) {
		if len(ids) == 1 && ids[0] == "mail" {
			return protocol.WatchConfig{}, []string{"Mail"}, nil
		}
		return protocol.WatchConfig{Down: []protocol.WatchMessage{{Channel: "phone", Body: title}}}, nil, nil
	}, "clusterforge")

	paths := func() string {
		t.Helper()
		v, err := watchPaths(s.newBuiltinRun(ctx, time.Now()), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if paths() != "0" {
		t.Fatal("paths without nodes")
	}
	w, err := s.Watch(ctx)
	if err != nil || w.Settings.AfterMinutes != 5 || len(w.Nodes) != 0 || len(w.Candidates) != 3 {
		t.Fatalf("start: %+v %v", w, err)
	}
	for _, c := range w.Candidates {
		if c.NodeID == own || c.TooOld != (c.NodeID == old) {
			t.Fatalf("candidate %+v", c)
		}
	}
	in := func(ids ...uuid.UUID) WatchInput { return WatchInput{WatchSettings: DefaultWatchSettings, Nodes: ids} }
	bad := in(a)
	bad.AfterMinutes = 1
	mail := in(a)
	mail.Channels = []string{"mail"}
	for name, x := range map[string]WatchInput{"own node": in(own), "old agent": in(old), "minutes": bad, "only mail": mail} {
		if _, err := s.SaveWatch(ctx, admin, x); !isInvalid(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if w, err = s.SaveWatch(ctx, admin, in(a, b)); err != nil || len(w.Nodes) != 2 || !w.Nodes[0].Current || w.Nodes[0].Status == nil || sets != 2 {
		t.Fatalf("saved: %+v %v sets %d", w, err, sets)
	}
	if paths() != "2" {
		t.Fatalf("paths %s", paths())
	}
	// Nothing changed: no new configuration; a changed channel: a new one.
	if err := s.SyncWatch(ctx); err != nil || sets != 2 {
		t.Fatalf("sync: %v sets %d", err, sets)
	}
	title = "two"
	if err := s.SyncWatch(ctx); err != nil || sets != 4 {
		t.Fatalf("sync after a change: %v sets %d", err, sets)
	}

	res, err := s.TestWatch(ctx, admin, a)
	if err != nil || len(res.Deliveries) != 2 || res.Deliveries[1].OK {
		t.Fatalf("test: %+v %v", res, err)
	}
	if _, err := s.TestWatch(ctx, admin, old); !errors.Is(err, ErrNotFound) {
		t.Fatalf("test of another node: %v", err)
	}

	// A removed node that is offline stops as soon as it is back.
	offline[b] = true
	if w, err = s.SaveWatch(ctx, admin, in(a)); err != nil || len(w.Nodes) != 1 {
		t.Fatalf("removed: %+v %v", w, err)
	}
	if hash[b] == "" {
		t.Fatal("offline node lost its configuration")
	}
	offline[b] = false
	if err := s.SyncWatch(ctx); err != nil || hash[b] != "" {
		t.Fatalf("clear: %v %q", err, hash[b])
	}
	offline[a] = true
	if _, err := s.TestWatch(ctx, admin, a); !isInvalid(err) || !strings.Contains(err.Error(), "web-01") {
		t.Fatalf("test offline: %v", err)
	}
	if w, _ = s.Watch(ctx); w.Nodes[0].Error == "" || paths() != "0" {
		t.Fatalf("offline: %+v", w.Nodes[0])
	}

	// What the nodes read.
	if st, err := s.MonitoringState(ctx); err != nil || st != "ok" {
		t.Fatalf("state %s %v", st, err)
	}
	now := time.Now()
	s.roundDone(ctx, now.Add(-time.Hour), now.Add(-time.Hour))
	if st, _ := s.MonitoringState(ctx); st != "stalled" {
		t.Fatalf("state %s", st)
	}
	s.SetEnabled(func() bool { return false })
	if st, _ := s.MonitoringState(ctx); st != "off" {
		t.Fatalf("state %s", st)
	}
	offline[a] = false
	s.stopWatch(ctx)
	if hash[a] != "" {
		t.Fatal("still watching with the plugin off")
	}
}

func isInvalid(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}
