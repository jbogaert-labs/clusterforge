package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestBuiltin answers built-in keys from a fake VictoriaMetrics, the agent
// tables, the Proxmox inventory and a PBS hook, collects them in a round
// and fires a trigger of the shipped Linux template.
func TestBuiltin(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var node, fw uuid.UUID
	conn := uuid.New()
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at) VALUES ($1, 'pve', 'https://pve:8006', 't', 'x', 'k', now() - interval '20 seconds')`, conn)
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid) VALUES ('web-01', 'web', $1, 101) RETURNING id`, conn).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('fw-01', 'firewall') RETURNING id`).Scan(&fw); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now()), ($2, now() - interval '5 minutes')`, node, fw)
	exec(`INSERT INTO unit_failed (node_id, unit, since) VALUES ($1, 'nginx.service', now())`, node)
	facts, _ := json.Marshal(map[string]any{"opnsense": map[string]any{"version": "26.1.2", "carp": map[string]any{"demotion": 240, "allow": true},
		"vips": []map[string]any{{"interface": "lan", "address": "10.0.0.1/24", "vhid": 1, "state": "MASTER"}, {"interface": "wan", "address": "x", "vhid": 2, "state": "BACKUP"}},
		"ha":   map[string]any{"pfsync_up": true}}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, fw, facts)
	webFacts, _ := json.Marshal(map[string]any{"hostname": "web-01", "reboot_required": true, "faults": []string{"disk almost full"}})
	exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'y', $2, now())`, node, webFacts)
	exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
		($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{"cpu": 0.25, "mem": 3, "maxmem": 4}', now()),
		($1, 'lxc/101', 'lxc', 'pve1', 101, 'web-01', 'running', '{"cpu": 0.875, "maxcpu": 2, "mem": 1, "maxmem": 4}', now()),
		($1, 'storage/pve1/local-zfs', 'storage', 'pve1', NULL, 'local-zfs', 'available', '{"storage": "local-zfs", "disk": 50, "maxdisk": 200}', now())`, conn)
	exec(`INSERT INTO proxmox_tasks (connection_id, upid, pve_node, type, username, exitstatus, started_at, ended_at) VALUES
		($1, 'UPID:1', 'pve1', 'vzdump', 'root@pam', 'job errors', now() - interval '2 hours', now() - interval '1 hour'),
		($1, 'UPID:2', 'pve1', 'vzdump', 'root@pam', 'OK', now() - interval '2 hours', now() - interval '1 hour')`, conn)

	// A fake VictoriaMetrics: every query gets one value for web-01.
	var queries []string
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		queries = append(queries, q)
		v := "42.5"
		if strings.Contains(q, "mountpoint=\"/\"") && strings.Contains(q, "100 * (") {
			v = "95"
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	s.SetPBS(func(_ context.Context, id uuid.UUID) (PBSStatus, error) {
		return PBSStatus{Datastores: map[string]PBSDatastore{"main": {Used: 30, Total: 120, FullAt: time.Now().Add(49 * time.Hour).Unix()}}, FailedTasks: 2}, nil
	})
	s.SetOPNsenseAPI(func(_ context.Context, id uuid.UUID, path string) (json.RawMessage, error) {
		if id != fw {
			return nil, fmt.Errorf("not a firewall")
		}
		switch path {
		case "routes/gateway/status":
			return json.RawMessage(`{"items":[{"name":"WAN_DHCP","status":"none","loss":"0.5 %","delay":"12.0 ms"},{"name":"WAN2","status":"force_down","loss":"~","delay":"~"}],"status":"ok"}`), nil
		case "core/service/search":
			return json.RawMessage(`{"rows":[{"name":"unbound","description":"Unbound DNS","running":1},{"name":"dhcpd","description":"DHCPv4","running":"0"}]}`), nil
		case "core/firmware/status":
			return json.RawMessage(`{"status":"update"}`), nil
		case "diagnostics/system/systemResources":
			return json.RawMessage(`{"memory":{"total":"1000","used":250}}`), nil
		}
		return nil, fmt.Errorf("path %s", path)
	})
	s.SetProxmoxAPI(func(_ context.Context, c uuid.UUID, path string) (json.RawMessage, error) {
		switch path {
		case "/cluster/status":
			return json.RawMessage(`[{"type":"cluster","name":"lab","quorate":1},{"type":"node","name":"pve1"}]`), nil
		case "/cluster/ha/status/current":
			return json.RawMessage(`[{"type":"quorum","status":"OK"},{"type":"service","id":"vm:100","state":"error"},{"type":"service","id":"ct:101","state":"started"}]`), nil
		}
		return nil, fmt.Errorf("path %s", path)
	})
	s.SetCerts(func(context.Context) ([]CertInfo, error) {
		return []CertInfo{
			{Name: "web.example", DNSNames: []string{"www.web.example"}, NodeID: &node, Days: 10, Known: true},
			{Name: "old.example", Days: -2, Known: true},
			{Name: "far.example", Days: 300, Known: true},
			{Name: "nodate.example"},
		}, nil
	})
	exec(`INSERT INTO backup_status (connection_id, vmid, freshness, latest_backup_at) VALUES
		($1, 101, 'ok', now() - interval '5 hours'), ($1, 102, 'stale', now() - interval '100 hours'), ($1, 103, 'missing', NULL)`, conn)
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]*engHost{}
	for _, h := range cfg.hosts {
		hosts[h.name] = h
	}
	web, fwh := hosts["web-01"], hosts["fw-01"]
	if web == nil || fwh == nil || web.nodeID == nil {
		t.Fatalf("hosts: %+v", hosts)
	}
	web.name = "pve1" // as a Proxmox host whose name is the Proxmox node

	run := s.newBuiltinRun(ctx, time.Now())
	for _, c := range []struct {
		h        *engHost
		key, val string
		err      string
	}{
		{web, "agent.ping", "1", ""},
		{fwh, "agent.ping", "0", ""},
		{web, "system.cpu.util", "42.5000", ""},
		{web, "vfs.fs.size[/,pused]", "95", ""},
		{web, "vfs.fs.size[,pused]", "", "koppelpunt"},
		{web, `vfs.fs.size[/"x,pused]`, "", "koppelpunt"},
		{web, "system.cpu.load[nope]", "", "onbekende cpu"},
		{web, "cf.units.failed", "1", ""},
		{web, "cf.unit.failed[nginx]", "1", ""},
		{web, "cf.unit.failed[ssh]", "0", ""},
		{fwh, "opnsense.carp.demotion", "240", ""},
		{fwh, "opnsense.carp.masters", "1", ""},
		{fwh, "opnsense.carp.state[2]", "BACKUP", ""},
		{fwh, "opnsense.pfsync.up", "1", ""},
		{web, "opnsense.version", "", "OPNsense"},
		{web, "pve.node.status", "1", ""},
		{web, "pve.node.cpu", "25", ""},
		{web, "pve.node.mem.pused", "75", ""},
		{web, "pve.guest.status", "1", ""},
		{web, "pve.guest.mem.pused[101]", "25", ""},
		{web, "pve.guest.cpu[101]", "87.5000", ""},
		{web, "pve.storage.pused[pve1,local-zfs]", "25", ""},
		{web, "pve.tasks.failed", "1", ""},
		{web, "pbs.datastore.pused[main]", "25", ""},
		{web, "pbs.datastore.full_days[main]", "2", ""},
		{web, "pbs.tasks.failed", "2", ""},
		{web, "pbs.api.up", "1", ""},
		{web, "pbs.datastore.discovery", `[{"{#DATASTORE}":"main"}]`, ""},
		{fwh, "opnsense.api.up", "1", ""},
		{web, "opnsense.api.up", "0", ""},
		{fwh, "opnsense.gateway.discovery", `[{"{#GATEWAY}":"WAN_DHCP"},{"{#GATEWAY}":"WAN2"}]`, ""},
		{fwh, "opnsense.gateway.state[WAN_DHCP]", "online", ""},
		{fwh, "opnsense.gateway.up[WAN2]", "0", ""},
		{fwh, "opnsense.gateway.loss[WAN_DHCP]", "0.5000", ""},
		{fwh, "opnsense.gateway.delay[WAN_DHCP]", "0.0120", ""},
		{fwh, "opnsense.gateway.loss[WAN2]", "", "geen meetwaarde"},
		{fwh, "opnsense.gateway.up[NOPE]", "", "niet gevonden"},
		{fwh, "opnsense.services.stopped", "1", ""},
		{fwh, "opnsense.services.stopped.list", "dhcpd (DHCPv4)", ""},
		{fwh, "opnsense.firmware.updates", "1", ""},
		{fwh, "opnsense.memory.pused", "25", ""},
		{web, "pve.cluster.quorate", "1", ""},
		{web, "pve.ha.problems", "1", ""},
		{web, "pve.storage.discovery", `[{"{#FSNAME}":"","{#NODE}":"pve1","{#POOL}":"","{#PRIMARY}":"1","{#SHARED}":"0","{#STORAGE}":"local-zfs","{#TYPE}":""}]`, ""},
		{fwh, "pve.cluster.quorate", "", "niet gevonden"},
		{&engHost{name: "ups"}, "agent.ping", "", "geen ClusterForge-agent"},
		{web, "cf.cert.days", "10", ""},
		{web, "cf.cert.days[www.web.example]", "10", ""},
		{web, "cf.cert.days[nope.example]", "", "niet gevonden"},
		{web, "cf.certs.expiring", "2", ""},
		{web, "cf.certs.expiring[400]", "3", ""},
		{web, "pve.backup.age", "5", ""},
		{web, "pve.backup.age[103]", "-1", ""},
		{web, "pve.backup.age[999]", "", "back-upcontrole"},
		{web, "cf.backups.stale", "1", ""},
		{web, "cf.backups.missing", "1", ""},
	} {
		v, err := run.value(c.h, c.key)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: want error %q, got %q, %v", c.key, c.err, v, err)
			}
			continue
		}
		if err != nil || v != c.val {
			t.Errorf("%s on %s: %q, %v; want %q", c.key, c.h.name, v, err, c.val)
		}
	}
	// One query per expression, not per host.
	n := len(queries)
	if _, err := run.value(fwh, "system.cpu.util"); err == nil || len(queries) != n {
		t.Errorf("cached query: %v, %d queries", err, len(queries)-n)
	}
	kc := &engConfig{templates: map[uuid.UUID]*engTemplate{}}
	mh := &engHost{name: "site", address: "192.0.2.7", macros: []Macro{{Macro: "{$WEB.URL}", Value: "https://{HOST.CONN}/x"}}}
	if k := kc.expandKey(mh, "http.status[{$WEB.URL}]"); k != "http.status[https://192.0.2.7/x]" {
		t.Errorf("expandKey: %s", k)
	}
	if !isBuiltin("agent", "vfs.fs.size[/,pused]") || isBuiltin("agent", "pve.node.status") || isBuiltin("simple", "agent.ping") {
		t.Error("isBuiltin")
	}

	// The shipped templates install, and once only.
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_templates WHERE source = 'builtin'`).Scan(&count); err != nil || count != len(shippedTemplates()) {
		t.Fatalf("shipped: %d, %v", count, err)
	}
	var tplID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_templates WHERE name = 'ClusterForge Linux-node'`).Scan(&tplID); err != nil {
		t.Fatal(err)
	}
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	webID := web.id
	if _, err := s.CreateLink(ctx, admin, tplID, LinkInput{HostID: &webID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tplID, ItemInput{Key: "nope.key", Type: "builtin"}); err == nil {
		t.Error("unknown builtin key accepted")
	}
	// A round collects the items and opens the problems of the facts.
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	vals, err := s.LatestValues(ctx, web.id)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range vals {
		got[v.Key] = v.Value
	}
	if got["agent.ping"] != "1" || got["cf.reboot.required"] != "1" || got["cf.faults"] != "1" || got["cf.units.failed.list"] != "nginx.service" {
		t.Fatalf("values: %+v", got)
	}
	// The Linux template builds on the own base template; nothing is
	// imported for it any more.
	var zbx int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_templates WHERE source = 'zabbix'`).Scan(&zbx); err != nil || zbx != 0 {
		t.Fatalf("imported templates: %d, %v", zbx, err)
	}
	cfg2, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range cfg2.hosts {
		if h.id == web.id && len(h.templates) != 2 {
			t.Fatalf("templates of web: %v", h.templates)
		}
	}
	list, err := s.ListProblems(ctx, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, p := range list {
		names[p.Name] = p.Suppressed
	}
	if sup, ok := names["De agent vindt fouten op de node"]; !ok || sup != "" {
		t.Fatalf("problems: %v", names)
	}
	if _, ok := names["Gefaalde systemd-unit"]; !ok {
		t.Fatalf("problems: %v", names)
	}
}
