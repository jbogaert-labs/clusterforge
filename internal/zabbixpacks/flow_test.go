package zabbixpacks

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type fakeBus struct {
	mu      sync.Mutex
	scripts []string
}

func (b *fakeBus) Run(_ context.Context, _ uuid.UUID, req protocol.RunRequest) (protocol.RunResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.Op == protocol.RunStart {
		b.scripts = append(b.scripts, req.Spec.Script)
	}
	now := time.Now()
	exit := 0
	return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunOK, StartedAt: now, EndedAt: &now, Exit: &exit}, Output: "klaar\n", Offset: 6}, nil
}

func TestFlow(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	bus := &fakeBus{}
	zbx := &fakeZabbix{hosts: map[string]string{"cf-01": "55"}}
	srv := httptest.NewServer(zbx)
	defer srv.Close()
	zba := zabbixagent.NewService(pool, ev, nil, bus, log)
	box, _ := secrets.New(make([]byte, 32))
	zba.Box = box
	zba.API = func(_, tok string) *zabbixagent.Client { return &zabbixagent.Client{URL: srv.URL, Token: tok} }
	s := NewService(pool, ev, runner, bus, zba, log)
	s.Run.Poll = 10 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	spec, _ := json.Marshal(map[string]any{"params": map[string]any{"vip": "10.0.0.10", "db_vip": "10.0.0.11", "nodes": 3}})
	var cid uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, spec) VALUES ('cf', 'CF', 'generic', 'test', 'clusterforge', $1) RETURNING id`, spec).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	var nid uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, primary_ip) VALUES ('cf-01', $1, '10.0.0.1') RETURNING id`, cid).Scan(&nid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'UCF01', $2)`, nid, protocol.RunSince); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, addresses, services) VALUES ($1, now(), '{}', '{"zabbix-agent2":"active"}')`, nid); err != nil {
		t.Fatal(err)
	}
	// Zonder API-instellingen: niets.
	if err := s.Tick(ctx, false, ""); err == nil {
		t.Fatal("verwacht ErrNotConfigured")
	}
	tok := "tok"
	if _, err := zba.UpdateSettings(ctx, events.System(), nil, zabbixagent.SettingsInput{Settings: zabbixagent.Settings{
		Server: "10.0.0.5", Version: "8.0", HostMetadata: "Linux", APIURL: srv.URL + "/api_jsonrpc.php", HostGroup: "ClusterForge",
	}, Token: &tok}); err != nil {
		t.Fatal(err)
	}
	// A change freeze: the template goes into Zabbix, the node waits.
	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.ZabbixPacks)
	held, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("%d tasks during a change freeze (%v)", queued, err)
	}
	if got, err := frz.Get(ctx, held.ID); err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.ZabbixPacks || got.Held[0].Target != "cf-01" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}
	if _, err := frz.End(ctx, events.System(), held.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	entry := func() Entry {
		es, ready, err := s.Overview(ctx)
		if err != nil || !ready {
			t.Fatalf("%v %v", ready, err)
		}
		return es[0]
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		e := entry()
		if len(e.Nodes) == 1 && !e.Nodes[0].Pending && !e.Nodes[0].Running {
			if !e.Imported || !slices.Equal(e.Nodes[0].Templates, []string{"ClusterForge node by Zabbix agent"}) {
				t.Fatalf("%+v", e)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("niet toegepast: %+v", e.Nodes)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Tweede ronde: hulphost voor het cluster, niets opnieuw op de node.
	n := len(bus.scripts)
	if err := s.Tick(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(bus.scripts) != n {
		t.Fatal("node opnieuw toegepast zonder wijziging")
	}
	e := entry()
	if len(e.Hosts) != 1 || e.Hosts[0].Host != "cf-cluster" || e.Hosts[0].HostID != "99" || e.Hosts[0].Error != "" {
		t.Fatalf("hulphost: %+v", e.Hosts)
	}
	var macros []any
	for i, c := range zbx.calls {
		if c == "host.create" {
			macros = zbx.params[i]["macros"].([]any)
		}
	}
	if !strings.Contains(mustJSON(macros), `"{$CF.URL}","value":"http://10.0.0.10:8080"`) {
		t.Fatalf("macro's: %s", mustJSON(macros))
	}
	joined := strings.Join(bus.scripts, "\n")
	for _, want := range []string{"APP_VIP=10.0.0.10", "UserParameter=clusterforge.status", "UNIT='cf-zbx-clusterforge'"} {
		if !strings.Contains(joined, want) {
			t.Errorf("scripts missen %q", want)
		}
	}
	// Ingebouwd pakket: nodes kiezen bewaart, niets kiezen houdt de standaard.
	if _, err := s.Save(ctx, events.System(), nil, Pack{Key: "aiverslag", Enabled: false, MatchAll: true}); err != nil {
		t.Fatal(err)
	}
	es, _, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Key == "aiverslag" && !e.MatchAll {
			t.Fatal("aiverslag: gekozen nodes niet bewaard")
		}
	}
	// Uitzetten: van de node, template eraf.
	if _, err := s.Save(ctx, events.System(), nil, Pack{Key: "clusterforge", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for len(entry().Nodes) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("niet weggehaald: %+v", entry().Nodes)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !slices.Contains(zbx.calls, "host.massremove") || !strings.Contains(bus.scripts[len(bus.scripts)-1], "echo weg") {
		t.Fatalf("weghalen: %v", zbx.calls)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
