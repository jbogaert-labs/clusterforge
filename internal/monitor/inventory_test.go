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

func TestInventory(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	var node, hostID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('web-01', 'web') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO mon_hosts (kind, node_id, name, mode) VALUES ('node', $1, 'web-01', 'cf') RETURNING id`, node).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	facts := `{"hostname":"web-01","os":{"id":"debian","version_id":"12","pretty_name":"Debian GNU/Linux 12 (bookworm)"},"kernel":"6.1.0","arch":"amd64",
		"virtualization":"lxc","cpus":2,"memory_bytes":2147483648,"default_gateway":"192.0.2.1",
		"interfaces":[{"name":"lo","mac":"00:00:00:00:00:00","addresses":["127.0.0.1/8"]},{"name":"eth0","mac":"bc:24:11:00:00:01","addresses":["192.0.2.10/24"]}]}`
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, facts, hash, collected_at) VALUES ($1, $2::jsonb, 'x', now())`, node, facts); err != nil {
		t.Fatal(err)
	}
	// An item linked to the serial number field, with a value.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_items (host_id, key, name, type, params) VALUES ($1, 'system.hw.serial', 'Serial', 'agent', '{"inventory_link":"serialno_a"}')`, hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value) VALUES ($1, 'system.hw.serial', 'SN123')`, hostID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.SaveInventory(ctx, admin, hostID, InventoryInput{Fields: map[string]string{"bogus": "x"}}); err == nil {
		t.Fatal("unknown field accepted")
	}
	inv, err := s.SaveInventory(ctx, admin, hostID, InventoryInput{Mode: "automatic", Fields: map[string]string{"location": "Rack 2", "os": "typed by hand", "notes": " "}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"location":     {"Rack 2", "manual"},
		"os":           {"Debian GNU/Linux 12 (bookworm)", "agent"},
		"type":         {"lxc", "agent"},
		"macaddress_a": {"bc:24:11:00:00:01", "agent"},
		"host_router":  {"192.0.2.1", "agent"},
		"serialno_a":   {"SN123", "system.hw.serial"},
		"hardware":     {"2 CPU, 2.0 GiB RAM", "agent"},
	}
	for k, w := range want {
		if inv.Fields[k] != w[0] || inv.Sources[k] != w[1] {
			t.Errorf("%s = %q from %q, want %q from %q", k, inv.Fields[k], inv.Sources[k], w[0], w[1])
		}
	}
	if _, ok := inv.Manual["notes"]; ok || inv.Manual["os"] != "typed by hand" {
		t.Errorf("manual: %v", inv.Manual)
	}

	// Manual mode shows only what was typed; disabled shows nothing.
	inv, err = s.SaveInventory(ctx, admin, hostID, InventoryInput{Mode: "manual", Fields: inv.Manual})
	if err != nil || inv.Fields["os"] != "typed by hand" || inv.Fields["serialno_a"] != "" {
		t.Fatalf("manual: %+v %v", inv.Fields, err)
	}
	inv, err = s.SaveInventory(ctx, admin, hostID, InventoryInput{Mode: "disabled", Fields: inv.Manual})
	if err != nil || len(inv.Fields) != 0 || inv.Manual["location"] != "Rack 2" {
		t.Fatalf("disabled: %+v %v", inv, err)
	}

	// A scope without the host hides it.
	list, err := s.Inventory(ctx, &Scope{HostTags: []Tag{{Tag: "x"}}, restricted: true})
	if err != nil || len(list) != 0 {
		t.Fatalf("scoped: %+v %v", list, err)
	}
}
