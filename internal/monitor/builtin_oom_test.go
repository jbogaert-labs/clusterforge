package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestOOMItems counts the OOM kills of the journal on the host they belong
// to: a kill in a container on the container when it is a node of
// ClusterForge, and on the Proxmox host otherwise.
func TestOOMItems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	conn := uuid.New()
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at) VALUES ($1, 'pve', 'https://pve.example.com:8006', 't', 'x', 'k', now())`, conn)
	node := func(name string, vmid any, f *protocol.Facts) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		var link any // a guest knows its Proxmox connection, a host does not
		if vmid != nil {
			link = conn
		}
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid) VALUES ($1, 'web', $2, $3) RETURNING id`, name, link, vmid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(f)
		exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, $2, $3, now())`, id, name, raw)
		return id
	}
	pve := node("pve-01", nil, &protocol.Facts{Proxmox: &protocol.PVEFacts{Version: "9.0", Node: "pve1"}})
	other := node("pve-02", nil, &protocol.Facts{Proxmox: &protocol.PVEFacts{Version: "9.0", Node: "pve2"}})
	ct := node("ct-01", 105, &protocol.Facts{Virtualization: "lxc"})
	vm := node("vm-01", 210, &protocol.Facts{Virtualization: "kvm"})
	exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
		($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{}', now()),
		($1, 'lxc/105', 'lxc', 'pve1', 105, 'ct-01', 'running', '{}', now()),
		($1, 'qemu/210', 'qemu', 'pve1', 210, 'vm-01', 'running', '{}', now()),
		($1, 'lxc/300', 'lxc', 'pve1', 300, 'unmanaged', 'running', '{}', now())`, conn)
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	kill := func(node uuid.UUID, ago time.Duration, process string, detail map[string]string) {
		t.Helper()
		raw := []byte("{}")
		if detail != nil {
			raw, _ = json.Marshal(detail)
		}
		exec(`INSERT INTO node_changes (node_id, ts, source, kind, subject, action, summary, detail) VALUES ($1, $2, 'agent', 'oom', $3, 'killed', $3, $4)`, node, now.Add(-ago), process, raw)
	}
	// In the container, twice, reported by its host.
	kill(pve, 5*time.Minute, "mariadbd", map[string]string{"limit": "cgroup", "guest": "105", "unit": "mariadb.service"})
	kill(pve, 20*time.Minute, "mariadbd", map[string]string{"limit": "cgroup", "guest": "105", "unit": "mariadb.service"})
	// In a guest that is no node of ClusterForge.
	kill(pve, 10*time.Minute, "java", map[string]string{"limit": "cgroup", "guest": "300"})
	// The host itself ran out and stopped a virtual machine.
	kill(pve, 30*time.Minute, "kvm", map[string]string{"limit": "node", "guest": "210", "unit": "210.scope"})
	// A service with a limit of its own on the host, and one on the
	// virtual machine, reported by an agent that sends no detail yet.
	kill(pve, 40*time.Minute, "pvestatd", map[string]string{"limit": "cgroup", "unit": "pvestatd.service"})
	kill(vm, 50*time.Minute, "php-fpm8.3", nil)
	// The same VMID on another Proxmox node is another guest.
	kill(other, 15*time.Minute, "redis-server", map[string]string{"limit": "cgroup", "guest": "105"})
	// Too long ago for the default hour.
	kill(pve, 3*time.Hour, "old", nil)
	// Another kind of change with the same fields does not count.
	exec(`INSERT INTO node_changes (node_id, ts, source, kind, subject, action, summary) VALUES ($1, now(), 'agent', 'service', 'mariadb.service', 'restart', 'x')`, ct)

	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	host := func(name string) *engHost {
		t.Helper()
		for _, h := range cfg.hosts {
			if h.name == name {
				return h
			}
		}
		t.Fatalf("no host %s", name)
		return nil
	}
	r := s.newBuiltinRun(ctx, now)
	for _, c := range []struct{ host, key, want string }{
		{"ct-01", "cf.oom.kills", "2"},
		{"ct-01", "cf.oom.list", "mariadbd (mariadb.service) 2×"},
		{"ct-01", "cf.oom.kills[10]", "1"},
		{"vm-01", "cf.oom.kills", "2"},
		{"vm-01", "cf.oom.list", "kvm (210.scope), php-fpm8.3"},
		{"pve-01", "cf.oom.kills", "3"},
		{"pve-01", "cf.oom.list", "java (VMID 300), kvm (VMID 210), pvestatd"},
		{"pve-01", "cf.oom.kills[240]", "4"},
		{"pve-01", "cf.oom.list[240]", "java (VMID 300), kvm (VMID 210), pvestatd, old"},
		{"pve-02", "cf.oom.kills", "1"},
		{"pve-02", "cf.oom.list", "redis-server (VMID 105)"},
	} {
		if v, err := r.value(host(c.host), c.key); err != nil || v != c.want {
			t.Errorf("%s %s = %q (%v), want %q", c.host, c.key, v, err, c.want)
		}
	}
	for _, key := range []string{"cf.oom.kills[0]", "cf.oom.kills[x]", "cf.oom.kills[1441]"} {
		if _, err := r.value(host("ct-01"), key); err == nil {
			t.Errorf("%s: no error", key)
		}
	}
	// The trigger of the Linux node opens on a kill and closes when the
	// hour has passed.
	tr := shippedTrigger(t, "ClusterForge Linux-node", "Proces gestopt wegens geheugentekort (OOM)")
	for _, c := range []struct {
		name   string
		values []string
		want   bool
	}{
		{"no kill", []string{"0", "0", "0"}, false},
		{"a kill just now", []string{"1", "0", "0"}, true},
		{"the hour has passed", []string{"0", "1", "2"}, false},
	} { // the newest value first
		got, ok := evalTrigger(t, "ClusterForge Linux-node", tr, now, map[string][]Sample{"cf.oom.kills": series(now, time.Minute, c.values...)}, nil)
		if !ok || got != c.want {
			t.Errorf("trigger, %s: got %v (known %v), want %v", c.name, got, ok, c.want)
		}
	}

	// A host without an agent has no journal.
	if _, err := r.value(&engHost{name: "switch"}, "cf.oom.kills"); err == nil {
		t.Error("a host without an agent got a value")
	}

	// Without kills the items say so: 0 and an empty list.
	exec(`DELETE FROM node_changes WHERE kind = 'oom'`)
	r = s.newBuiltinRun(ctx, now)
	if v, err := r.value(host("ct-01"), "cf.oom.kills"); err != nil || v != "0" {
		t.Errorf("no kills: %q (%v)", v, err)
	}
	if v, err := r.value(host("ct-01"), "cf.oom.list"); err != nil || v != "" {
		t.Errorf("no kills, list: %q (%v)", v, err)
	}
}
