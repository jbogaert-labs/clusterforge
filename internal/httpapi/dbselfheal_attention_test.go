package httpapi

import (
	"context"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Backlog 357: MariaDB-nodes met een agent te oud voor het zelfherstel;
// een cluster met de stand off telt niet mee.
func TestDBSelfHealOldAgentAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO clusters (slug, name, type, environment) VALUES ('zab', 'Zab', 'generic', 'prod'), ('uit', 'Uit', 'generic', 'lab')`)
	exec(`INSERT INTO nodes (hostname, cluster_id) VALUES
		('oud1', (SELECT id FROM clusters WHERE slug = 'zab')), ('nieuw1', (SELECT id FROM clusters WHERE slug = 'zab')),
		('uit1', (SELECT id FROM clusters WHERE slug = 'uit'))`)
	exec(`INSERT INTO db_servers (node_id, engine, running, synced_at) SELECT id, 'mariadb', true, now() FROM nodes WHERE hostname IN ('oud1', 'nieuw1', 'uit1')`)
	exec(`INSERT INTO agents (id, node_id, nkey_public, protocol_version)
		SELECT gen_random_uuid(), id, 'U' || hostname, CASE WHEN hostname = 'nieuw1' THEN $1 ELSE $1 - 1 END FROM nodes WHERE hostname IN ('oud1', 'nieuw1', 'uit1')`, protocol.StuckSince)
	exec(`INSERT INTO db_selfheal (cluster_id, mode) SELECT id, 'off' FROM clusters WHERE slug = 'uit'`)
	items := e.api.dbSelfHealOldAgentAttention(ctx)
	if len(items) != 1 || items[0].Count != 1 || items[0].Id != "db-selfheal-old-agent" || items[0].Detail != "oud1" {
		t.Fatalf("%+v", items)
	}
}

// Backlog 359: de laatste mariadb-upgrade van een node mislukte; een
// geslaagde daarna haalt de node weg.
func TestDBUpgradeFailedAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO nodes (hostname) VALUES ('up1'), ('up2'), ('up3')`)
	ev := func(host, action, ago, errText string) {
		exec(`INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			SELECT now() - $3::interval, 'system', 'node', id::text, $2, jsonb_build_object('hostname', hostname, 'error', $4::text) FROM nodes WHERE hostname = $1`,
			host, action, ago, errText)
	}
	ev("up1", "cluster.database_upgrade_failed", "1 hour", "exit status 124")
	ev("up2", "cluster.database_upgrade_failed", "2 hours", "x")
	ev("up2", "cluster.database_upgrade_ran", "1 hour", "")
	ev("up3", "cluster.database_upgrade_failed", "10 days", "oud")
	items := e.api.dbUpgradeFailedAttention(ctx)
	if len(items) != 1 || items[0].Count != 1 || items[0].Detail != "up1 (exit status 124)" {
		t.Fatalf("%+v", items)
	}
}
