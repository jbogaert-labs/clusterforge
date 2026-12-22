package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestMonitorTokenClusters: a token for one cluster only reaches the hosts
// and problems of that cluster, with every monitoring scope.
func TestMonitorTokenClusters(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	if s := c.do("PUT", "/api/v1/plugins/monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(ctx); err != nil {
		t.Fatal(err)
	}
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Two clusters with the same set-up; everything of the second one has
	// "hidden" in its name.
	clusters, hosts, problems := map[string]uuid.UUID{}, map[string]uuid.UUID{}, map[string]uuid.UUID{}
	for _, n := range []string{"mine", "hidden"} {
		cl := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ($1, $1, 'generic', 'test', 'healthy') RETURNING id`, "tok-"+n)
		node := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ($1, 'web', $2) RETURNING id`, n+"-01", cl)
		h := one(`INSERT INTO mon_hosts (name, kind, node_id, mode) VALUES ($1, 'node', $2, 'cf') RETURNING id`, n+"-01", node)
		tpl := one(`INSERT INTO mon_templates (name) VALUES ($1) RETURNING id`, "tpl-"+n)
		one(`INSERT INTO mon_items (template_id, key, name, type, delay) VALUES ($1, $2, $2, 'trap', '0') RETURNING id`, tpl, "sent."+n)
		trig := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, $2, $3) RETURNING id`, tpl, "trigger "+n, "last(/T/sent."+n+")=0")
		one(`INSERT INTO mon_template_links (template_id, host_id) VALUES ($1, $2) RETURNING id`, tpl, h)
		problems[n] = one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity) VALUES ($1, $2, $3, 4) RETURNING id`, trig, h, "problem "+n)
		one(`INSERT INTO mon_problems (cluster_id, name, severity) VALUES ($1, $2, 4) RETURNING id`, cl, "cluster problem "+n)
		if s := c.do("POST", "/api/v1/monitor/maintenances", map[string]any{"name": "window " + n, "host_ids": []uuid.UUID{h},
			"active_since": "2026-01-01T00:00:00Z", "active_till": "2036-01-01T00:00:00Z",
			"periods": []map[string]any{{"type": "daily", "start_time": "02:00", "duration": "1h"}}}, nil); s != http.StatusCreated {
			t.Fatalf("maintenance: %d", s)
		}
		clusters[n], hosts[n] = cl, h
	}
	mint := func(ids ...uuid.UUID) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "limited", "cluster_ids": ids,
			"scopes": []string{"monitor.api", "monitor.ack", "monitor.bi", "monitor.send"}}, &tok); s != http.StatusCreated {
			t.Fatalf("token: %d", s)
		}
		return tok.Token
	}
	limited, all := mint(clusters["mine"]), mint()
	call := func(token, method, path string, body any) (int, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, c.base+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.String()
	}
	rpc := func(token, method string, params any) string {
		t.Helper()
		s, body := call(token, "POST", "/api/v1/monitor/jsonrpc", map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": 1})
		if s != http.StatusOK {
			t.Fatalf("%s: %d %s", method, s, body)
		}
		return body
	}
	check := func(what string, read func(token string) string) {
		t.Helper()
		if got := read(limited); !strings.Contains(got, "mine") || strings.Contains(got, "hidden") {
			t.Errorf("%s with a limited token: %s", what, got)
		}
		if got := read(all); !strings.Contains(got, "mine") || !strings.Contains(got, "hidden") {
			t.Errorf("%s with a token for everything: %s", what, got)
		}
	}
	for _, m := range []string{"hostgroup.get", "host.get", "template.get", "item.get", "trigger.get", "problem.get", "event.get", "maintenance.get"} {
		check(m, func(token string) string { return rpc(token, m, map[string]any{"output": "extend"}) })
	}
	for _, set := range []string{"Hosts", "Items", "Problems"} {
		check(set, func(token string) string {
			s, body := call(token, "GET", "/api/v1/monitor/odata/"+set, nil)
			if s != http.StatusOK {
				t.Fatalf("%s: %d %s", set, s, body)
			}
			return body
		})
	}
	// Asking for the other host by id does not help.
	if got := rpc(limited, "host.get", map[string]any{"hostids": hosts["hidden"]}); !strings.Contains(got, `"result":[]`) {
		t.Errorf("host by id: %s", got)
	}

	ack := func(id uuid.UUID) string {
		return rpc(limited, "event.acknowledge", map[string]any{"eventids": id, "action": 2})
	}
	if got := ack(problems["hidden"]); !strings.Contains(got, "unknown event") {
		t.Errorf("acknowledged a problem of another cluster: %s", got)
	}
	if got := ack(problems["mine"]); !strings.Contains(got, `"eventids"`) {
		t.Errorf("acknowledge: %s", got)
	}

	s, body := call(limited, "POST", "/api/v1/monitor/sender", map[string]any{"data": []map[string]any{
		{"host": "mine-01", "key": "sent.mine", "value": "1"}, {"host": "hidden-01", "key": "sent.hidden", "value": "1"}}})
	if s != http.StatusOK || !strings.Contains(body, `"processed":1`) || !strings.Contains(body, `"failed":1`) {
		t.Errorf("sender: %d %s", s, body)
	}
	if s, _ := call(limited, "GET", "/api/v1/monitor/bi-files/"+uuid.NewString(), nil); s != http.StatusForbidden {
		t.Errorf("export with every host: %d", s)
	}
	if s, _ := call(all, "GET", "/api/v1/monitor/bi-files/"+uuid.NewString(), nil); s != http.StatusNotFound {
		t.Errorf("unknown export: %d", s)
	}
}
