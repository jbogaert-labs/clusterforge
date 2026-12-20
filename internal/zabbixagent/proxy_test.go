package zabbixagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPickProxy(t *testing.T) {
	ps := []Proxy{{ID: "1", Name: "proxy-a", Online: true}, {ID: "2", Name: "proxy-b", Online: true}, {ID: "3", Name: "proxy-c"}}
	counts := map[string]int{}
	for _, h := range []string{"node-01", "node-02", "node-03", "node-04", "node-05", "node-06", "node-07", "node-08"} {
		p, ok := PickProxy(h, ps)
		if !ok {
			t.Fatalf("%s: no proxy", h)
		}
		if p.Name == "proxy-c" {
			t.Fatalf("%s: offline proxy chosen", h)
		}
		// Stable: the same host always gets the same proxy.
		if q, _ := PickProxy(h, ps); q.ID != p.ID {
			t.Fatalf("%s: not stable", h)
		}
		counts[p.Name]++
	}
	if counts["proxy-a"] == 0 || counts["proxy-b"] == 0 {
		t.Fatalf("hosts not spread over the proxies: %v", counts)
	}
	// Removing a proxy only moves the hosts that were on it.
	for _, h := range []string{"node-01", "node-02", "node-03", "node-04"} {
		before, _ := PickProxy(h, ps)
		after, _ := PickProxy(h, ps[1:])
		if before.Name == "proxy-b" && after.Name != "proxy-b" {
			t.Fatalf("%s moved off proxy-b although proxy-b stayed", h)
		}
	}
	if _, ok := PickProxy("node-01", []Proxy{{ID: "9", Name: "down"}}); ok {
		t.Fatal("offline only: expected the server")
	}
}

// TestResolveAndMove: automatic picks an online proxy, "-" keeps the server,
// and a host on the server with an agent interface is reported and moved.
func TestResolveAndMove(t *testing.T) {
	var moved []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "proxy.get":
			result = []map[string]string{{"proxyid": "7", "name": "zabbix-proxy-01", "state": "2"}, {"proxyid": "8", "name": "old", "state": "1"}}
		case "host.get":
			result = []map[string]any{
				{"hostid": "1", "monitored_by": "0", "interfaces": []map[string]string{{"type": "1"}}},
				{"hostid": "2", "monitored_by": "1", "interfaces": []map[string]string{{"type": "1"}}},
				{"hostid": "3", "monitored_by": "0", "interfaces": []map[string]string{}},
			}
		case "host.update":
			moved = append(moved, req.Params)
			result = map[string]any{"hostids": []string{req.Params["hostid"].(string)}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "result": result, "id": 1})
	}))
	defer srv.Close()
	api := &Client{URL: srv.URL, Token: "t"}
	ctx := context.Background()
	p, ok, err := resolveProxy(ctx, api, "", "node-01")
	if err != nil || !ok || p.ID != "7" {
		t.Fatalf("automatic: %+v %v %v", p, ok, err)
	}
	if _, ok, _ := resolveProxy(ctx, api, ProxyServer, "node-01"); ok {
		t.Fatal("'-' should keep the server")
	}
	on, err := api.HostOnServer(ctx, []string{"1", "2", "3"})
	if err != nil || len(on) != 1 || on[0] != "1" {
		t.Fatalf("on server: %v %v", on, err)
	}
	if err := api.SetProxy(ctx, "1", "7"); err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || moved[0]["proxyid"] != "7" || moved[0]["monitored_by"] != float64(1) {
		t.Fatalf("moved: %v", moved)
	}
}
