package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// TestMonitorCompatAPI covers the compatible JSON-RPC API: version without
// a token, the scopes, hosts, items with their last value, triggers,
// problems and acknowledging, and a batch.
func TestMonitorCompatAPI(t *testing.T) {
	e, c := adminClient(t)
	if s := c.do("PUT", "/api/v1/plugins/monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	mint := func(scopes ...string) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "grafana", "scopes": scopes}, &tok); s != http.StatusCreated {
			t.Fatalf("token %v: %d", scopes, s)
		}
		return tok.Token
	}
	read, ack, other := mint("monitor.api"), mint("monitor.api", "monitor.ack"), mint("metrics")

	type rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int    `json:"code"`
			Data string `json:"data"`
		} `json:"error"`
		ID json.RawMessage `json:"id"`
	}
	call := func(path, token string, body any) (int, []byte) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", c.base+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json-rpc")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}
	rpc := func(token, method string, params any, out any) *rpcResp {
		t.Helper()
		s, body := call("/api/v1/monitor/jsonrpc", token, map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": 7})
		if s != http.StatusOK {
			t.Fatalf("%s: %d %s", method, s, body)
		}
		var r rpcResp
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatalf("%s: %s", method, body)
		}
		if string(r.ID) != "7" {
			t.Fatalf("%s: id %s", method, r.ID)
		}
		if r.Error == nil && out != nil {
			if err := json.Unmarshal(r.Result, out); err != nil {
				t.Fatalf("%s result: %s", method, r.Result)
			}
		}
		return &r
	}

	// The version needs no token, on both paths.
	var version string
	if r := rpc("", "apiinfo.version", []any{}, &version); r.Error != nil || version == "" {
		t.Fatalf("version: %+v %q", r.Error, version)
	}
	if s, body := call("/api_jsonrpc.php", "", map[string]any{"jsonrpc": "2.0", "method": "apiinfo.version", "params": []any{}, "id": 1}); s != http.StatusOK || !bytes.Contains(body, []byte(`"result":"7.0.0"`)) {
		t.Fatalf("alias: %d %s", s, body)
	}
	// Anything else needs a token with the scope.
	if s, _ := call("/api/v1/monitor/jsonrpc", "", map[string]any{"jsonrpc": "2.0", "method": "host.get", "id": 1}); s != http.StatusUnauthorized {
		t.Fatalf("no token: %d", s)
	}
	if s, _ := call("/api/v1/monitor/jsonrpc", other, map[string]any{"jsonrpc": "2.0", "method": "host.get", "id": 1}); s != http.StatusForbidden {
		t.Fatalf("wrong scope: %d", s)
	}
	// Older clients put the token in the body.
	if s, body := call("/api/v1/monitor/jsonrpc", "", map[string]any{"jsonrpc": "2.0", "method": "host.get", "auth": read, "id": 1}); s != http.StatusOK || !bytes.Contains(body, []byte(`"result":[]`)) {
		t.Fatalf("auth in body: %d %s", s, body)
	}

	// A host with a template: one item with a value and a trigger with a problem.
	var host struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/monitor/hosts", map[string]any{"name": "ups", "address": "192.0.2.9", "mode": "cf", "tags": []map[string]string{{"tag": "site", "value": "lab"}}}, &host); s != http.StatusCreated {
		t.Fatalf("host: %d", s)
	}
	var tpl struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/monitor/templates", map[string]any{"name": "UPS"}, &tpl); s != http.StatusCreated {
		t.Fatalf("template: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/items", map[string]any{"key": "ups.load", "name": "UPS load", "type": "trap", "value_type": "float", "units": "%"}, nil); s != http.StatusCreated {
		t.Fatalf("item: %d", s)
	}
	var trig struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/triggers",
		map[string]any{"name": "UPS overloaded", "expression": "last(/UPS/ups.load)>90", "severity": 4, "manual_close": true}, &trig); s != http.StatusCreated {
		t.Fatalf("trigger: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/links", map[string]any{"host_id": host.ID}, nil); s != http.StatusCreated {
		t.Fatalf("link: %d", s)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO mon_item_values (host_id, key, value, clock) VALUES ($1, 'ups.load', '95', now())`, host.ID); err != nil {
		t.Fatal(err)
	}
	var problemID string
	if err := e.pool.QueryRow(t.Context(), `INSERT INTO mon_problems (host_id, trigger_id, name, severity) VALUES ($1, $2, 'UPS overloaded', 4) RETURNING id`, host.ID, trig.ID).Scan(&problemID); err != nil {
		t.Fatal(err)
	}

	var hosts []map[string]any
	if r := rpc(read, "host.get", map[string]any{"output": []string{"hostid", "host"}, "selectTags": "extend", "selectGroups": "extend", "filter": map[string]any{"host": []string{"ups"}}}, &hosts); r.Error != nil || len(hosts) != 1 ||
		hosts[0]["hostid"] != host.ID || hosts[0]["status"] != nil || len(hosts[0]["tags"].([]any)) != 1 || len(hosts[0]["groups"].([]any)) != 1 {
		t.Fatalf("host.get: %+v %v", r.Error, hosts)
	}
	var count string
	if r := rpc(read, "host.get", map[string]any{"countOutput": true, "search": map[string]any{"host": "nothing"}}, &count); r.Error != nil || count != "0" {
		t.Fatalf("count: %+v %q", r.Error, count)
	}
	var items []map[string]any
	if r := rpc(read, "item.get", map[string]any{"hostids": host.ID, "search": map[string]any{"key_": "ups"}}, &items); r.Error != nil || len(items) != 1 ||
		items[0]["lastvalue"] != "95" || items[0]["units"] != "%" || items[0]["type"] != "2" || items[0]["value_type"] != "0" {
		t.Fatalf("item.get: %+v %v", r.Error, items)
	}
	var hist []map[string]any
	if r := rpc(read, "history.get", map[string]any{"itemids": []any{items[0]["itemid"]}, "history": 0}, &hist); r.Error != nil || len(hist) != 1 || hist[0]["value"] != "95" {
		t.Fatalf("history.get: %+v %v", r.Error, hist)
	}
	var triggers []map[string]any
	if r := rpc(read, "trigger.get", map[string]any{"only_true": true, "selectHosts": []string{"host"}}, &triggers); r.Error != nil || len(triggers) != 1 ||
		triggers[0]["value"] != "1" || triggers[0]["priority"] != "4" || triggers[0]["expression"] != "last(/UPS/ups.load)>90" {
		t.Fatalf("trigger.get: %+v %v", r.Error, triggers)
	}
	var problems []map[string]any
	if r := rpc(read, "problem.get", map[string]any{"severities": []int{4, 5}, "acknowledged": false}, &problems); r.Error != nil || len(problems) != 1 ||
		problems[0]["eventid"] != problemID || problems[0]["objectid"] != triggers[0]["triggerid"] {
		t.Fatalf("problem.get: %+v %v", r.Error, problems)
	}

	// Acknowledging needs the scope monitor.ack.
	if r := rpc(read, "event.acknowledge", map[string]any{"eventids": problemID, "action": 6, "message": "on it"}, nil); r.Error == nil {
		t.Fatal("ack without scope")
	}
	if r := rpc(ack, "event.acknowledge", map[string]any{"eventids": problemID, "action": 16}, nil); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("unsupported action: %+v", r.Error)
	}
	var acked struct {
		EventIDs []string `json:"eventids"`
	}
	if r := rpc(ack, "event.acknowledge", map[string]any{"eventids": []string{problemID}, "action": 7, "message": "fixed the load"}, &acked); r.Error != nil || len(acked.EventIDs) != 1 {
		t.Fatalf("ack: %+v %v", r.Error, acked)
	}
	var events []map[string]any
	if r := rpc(read, "event.get", map[string]any{"eventids": problemID, "selectAcknowledges": "extend"}, &events); r.Error != nil || len(events) != 1 ||
		events[0]["acknowledged"] != "1" || events[0]["r_eventid"] == "0" || len(events[0]["acknowledges"].([]any)) != 1 {
		t.Fatalf("event.get: %+v %v", r.Error, events)
	}

	// Unknown methods and a batch.
	if r := rpc(read, "configuration.export", map[string]any{}, nil); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", r.Error)
	}
	s, body := call("/api/v1/monitor/jsonrpc", read, []map[string]any{
		{"jsonrpc": "2.0", "method": "apiinfo.version", "id": 1},
		{"jsonrpc": "2.0", "method": "hostgroup.get", "params": map[string]any{"selectHosts": "extend"}, "id": 2},
	})
	var batch []rpcResp
	if err := json.Unmarshal(body, &batch); s != http.StatusOK || err != nil || len(batch) != 2 || batch[1].Error != nil {
		t.Fatalf("batch: %d %s", s, body)
	}
}
