package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// fakeZabbix answers the API calls of the migration from fixed data.
type fakeZabbix struct{ calls []string }

func (f *fakeZabbix) Version(context.Context) (string, error) { return "7.0.5", nil }

func (f *fakeZabbix) Call(_ context.Context, method string, params, out any) error {
	f.calls = append(f.calls, method)
	var v any
	switch method {
	case "host.get":
		v = []map[string]any{
			{"hostid": "1", "host": "switch-1", "name": "Core switch", "status": "0",
				"parentTemplates": []map[string]any{{"templateid": "10", "host": "Ping check"}},
				"interfaces": []map[string]any{
					{"type": "2", "main": "1", "useip": "1", "ip": "192.0.2.50", "dns": "", "port": "161",
						"details": map[string]any{"version": "2", "community": "public"}},
				},
				"macros":     []map[string]any{{"macro": "{$PING.LOSS}", "value": "20", "type": "0"}, {"macro": "{$SECRET}", "value": "", "type": "1"}},
				"tags":       []map[string]any{{"tag": "site", "value": "lab"}},
				"hostgroups": []map[string]any{{"name": "Network"}}},
			{"hostid": "2", "host": "node-a", "name": "node-a", "status": "0",
				"parentTemplates": []map[string]any{{"templateid": "11", "host": "Linux by Zabbix agent"}},
				"interfaces":      []map[string]any{{"type": "1", "main": "1", "useip": "1", "ip": "192.0.2.60", "port": "10050"}}},
			{"hostid": "3", "host": "old", "name": "old", "status": "1"},
		}
	case "template.get":
		v = []map[string]any{{"templateid": "10", "host": "Ping check", "parentTemplates": []map[string]any{{"templateid": "12", "host": "Base"}}}}
	case "configuration.export":
		v = `zabbix_export:
  version: '7.0'
  templates:
    - template: 'Ping check'
      name: 'Ping check'
      items:
        - name: Ping
          type: SIMPLE
          key: icmpping
      macros:
        - macro: '{$PING.LOSS}'
          value: '50'
    - template: 'Base'
      name: 'Base'
      items:
        - name: Uptime
          type: SIMPLE
          key: icmppingsec
`
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func TestMigrateFromZabbix(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	fz := &fakeZabbix{}
	s.SetZabbixAPI(func(context.Context) (ZabbixCaller, error) { return fz, nil })

	// node-a is a ClusterForge node already.
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('node-a', 'app') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}

	dry, err := s.MigrateFromZabbix(ctx, admin, MigrateInput{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dry.ZabbixVersion != "7.0.5" || len(dry.Templates.Templates) != 2 || len(dry.Hosts) != 2 || dry.SecretMacros != 1 {
		t.Fatalf("dry run: %+v", dry)
	}
	byName := map[string]MigrateHost{}
	for _, h := range dry.Hosts {
		byName[h.Name] = h
	}
	if byName["switch-1"].Action != "created" || byName["node-a"].Action != "node" || len(byName["switch-1"].Missing) != 0 {
		t.Fatalf("dry hosts: %+v", dry.Hosts)
	}
	if !slices.Equal(byName["node-a"].Missing, []string{"Linux by Zabbix agent"}) {
		t.Fatalf("missing: %+v", byName["node-a"])
	}
	if hs, _ := s.ListHosts(ctx); len(hs) != 1 {
		t.Fatal("dry run wrote hosts")
	}

	rep, err := s.MigrateFromZabbix(ctx, admin, MigrateInput{})
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sw Host
	for _, h := range hosts {
		if h.Name == "switch-1" {
			sw = h
		}
	}
	if sw.Address != "192.0.2.50" || sw.Mode != "both" || !slices.Equal(sw.Templates, []string{"Ping check"}) {
		t.Fatalf("switch: %+v (report %+v)", sw, rep.Hosts)
	}
	macro := func(name string) string {
		for _, m := range sw.Macros {
			if m.Macro == name {
				return m.Value
			}
		}
		return ""
	}
	if macro("{$PING.LOSS}") != "20" || macro("{$SNMP_COMMUNITY}") != "public" || macro("{$CF.SNMP.VERSION}") != "2c" || macro("{$SECRET}") != "" {
		t.Fatalf("macros: %+v", sw.Macros)
	}
	if !slices.Contains(sw.Tags, Tag{Tag: "hostgroup", Value: "Network"}) || !slices.Contains(sw.Tags, Tag{Tag: "site", Value: "lab"}) {
		t.Fatalf("tags: %+v", sw.Tags)
	}
	// Again: nothing doubles.
	if _, err := s.MigrateFromZabbix(ctx, admin, MigrateInput{}); err != nil {
		t.Fatal(err)
	}
	var links int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_template_links WHERE host_id = $1`, sw.ID).Scan(&links); err != nil || links != 1 {
		t.Fatalf("links: %d %v", links, err)
	}
}
