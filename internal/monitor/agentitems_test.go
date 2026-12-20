package monitor

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestCollectAgent sends the agent items of a node to its agent in one
// batch, skips the built-in keys and hosts in mode zabbix, and explains an
// agent that does not answer.
func TestCollectAgent(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	var node, old uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('app-01', 'web') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('app-02', 'web') RETURNING id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "App", Macros: []Macro{{Macro: "{$APP.PORT}", Value: "8080"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ItemInput{
		{Key: "net.tcp.listen[{$APP.PORT}]", Type: "agent"},
		{Key: "app.queue[jobs]", Type: "agent"},
		{Key: "agent.ping", Type: "agent"}, // built-in: answered from ClusterForge's own data
	} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, it); err != nil {
			t.Fatal(err)
		}
	}
	cf, _ := s.CreateHost(ctx, admin, HostInput{Name: "app-01", Address: "192.0.2.21", Mode: "cf"})
	zbx, _ := s.CreateHost(ctx, admin, HostInput{Name: "app-02", Address: "192.0.2.22", Mode: "zabbix"})
	for h, n := range map[uuid.UUID]uuid.UUID{cf.ID: node, zbx.ID: old} {
		if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET node_id = $2, kind = 'node' WHERE id = $1`, h, n); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []uuid.UUID{cf.ID, zbx.ID} {
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var asked []protocol.ItemsRequest
	s.SetAgentItems(func(_ context.Context, n uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		mu.Lock()
		asked = append(asked, req)
		mu.Unlock()
		if n != node {
			t.Errorf("asked node %s", n)
		}
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			switch q.Key {
			case "net.tcp.listen[8080]":
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: "1"})
			default:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "item wordt niet ondersteund"})
			}
		}
		return res, nil
	})
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.collectAgent(ctx, cfg, now)
	if len(asked) != 1 || len(asked[0].Items) != 2 {
		t.Fatalf("asked: %+v", asked)
	}
	vals, _ := s.LatestValues(ctx, cf.ID)
	got := map[string]ItemValue{}
	for _, v := range vals {
		got[v.Key] = v
	}
	if got["net.tcp.listen[{$APP.PORT}]"].Value != "1" || got["app.queue[jobs]"].Error != "item wordt niet ondersteund" {
		t.Fatalf("values: %+v", vals)
	}
	// Not due again within the interval.
	s.collectAgent(ctx, cfg, now.Add(time.Second))
	if len(asked) != 1 {
		t.Fatalf("asked again: %d", len(asked))
	}

	// An agent that does not know the subject.
	s.SetAgentItems(func(context.Context, uuid.UUID, protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		return protocol.ItemsResponse{}, ErrAgentUnreachable
	})
	s.collectAgent(ctx, cfg, now.Add(2*time.Minute))
	vals, _ = s.LatestValues(ctx, cf.ID)
	for _, v := range vals {
		if v.Key == "app.queue[jobs]" && v.Error != errAgentTooOld.Error() {
			t.Fatalf("too old: %+v", v)
		}
	}
}
