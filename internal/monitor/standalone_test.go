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

// On an installation without Zabbix new hosts start in mode cf, so
// ClusterForge Monitoring works on its own; next to a Zabbix that still
// monitors they start in mode zabbix. Changing a host without a mode keeps
// its mode.
func TestDefaultModeStandalone(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	mode := func(name string) string {
		t.Helper()
		var m string
		if err := pool.QueryRow(ctx, `SELECT mode FROM mon_hosts WHERE name = $1`, name).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	node := func(name string) {
		if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
	}

	// Fresh installation, no Zabbix.
	node("node-a")
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	dev, err := s.CreateHost(ctx, admin, HostInput{Name: "switch-1", Address: "192.0.2.5"})
	if err != nil {
		t.Fatal(err)
	}
	if mode("node-a") != "cf" || dev.Mode != "cf" {
		t.Fatalf("without Zabbix: node %s, device %s", mode("node-a"), dev.Mode)
	}

	// Zabbix still does the monitoring.
	s.SetZabbixInUse(func() bool { return true })
	node("node-b")
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	ups, _ := s.CreateHost(ctx, admin, HostInput{Name: "ups-1", Address: "192.0.2.6"})
	if mode("node-b") != "zabbix" || ups.Mode != "zabbix" || mode("node-a") != "cf" {
		t.Fatalf("with Zabbix: node-b %s, ups %s, node-a %s", mode("node-b"), ups.Mode, mode("node-a"))
	}

	// An update without a mode keeps it.
	if _, err := s.UpdateHost(ctx, admin, dev.ID, HostInput{Name: "switch-1", Address: "192.0.2.7"}); err != nil {
		t.Fatal(err)
	}
	if mode("switch-1") != "cf" {
		t.Fatalf("update changed the mode to %s", mode("switch-1"))
	}
}
