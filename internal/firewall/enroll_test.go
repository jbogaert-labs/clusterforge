package firewall

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestEnrollTemplates(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	s := NewService(pool, ev, jobs.NewRunner(pool, ev, log), newFakeBus(), log)

	var relay, losse uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name) VALUES ('relay', 'Relay', 'generic', 'prod', 'postfix-relay') RETURNING id`).Scan(&relay); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('eigen', 'Eigen', 'generic', 'lab') RETURNING id`).Scan(&losse); err != nil {
		t.Fatal(err)
	}
	mail := seed(t, pool, "mailrelay-01", "192.168.109.11", &relay, protocol.FirewallSince)
	uit := seed(t, pool, "mailrelay-02", "192.168.109.12", &relay, protocol.FirewallSince)
	oud := seed(t, pool, "mailrelay-03", "192.168.109.13", &relay, protocol.FirewallSince-1)
	eigen := seed(t, pool, "eigen-01", "192.168.10.50", &losse, protocol.FirewallSince)
	if _, err := pool.Exec(ctx, `INSERT INTO firewall_nodes (node_id, mode) VALUES ($1, 'off')`, uit); err != nil {
		t.Fatal(err)
	}
	if err := s.enrollTemplates(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]string{mail: "managed", uit: "off", oud: "off", eigen: "off"} {
		n, err := s.Node(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if n.Mode != want {
			t.Errorf("%s: %s, wil %s", n.Hostname, n.Mode, want)
		}
	}
}
