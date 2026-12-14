package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/databases"
)

// Backlog 356: vastgelopen MariaDB in Prometheus.
func TestPromDBStuck(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('zabbix', 'Zabbix', 'generic', 'prod') RETURNING id`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for _, h := range []string{"zdb1", "zdb2"} {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (cluster_id, hostname, role) VALUES ($1, $2, 'node') RETURNING id`, cid, h).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO db_servers (node_id, engine, running, synced_at) VALUES ($1, 'mariadb', true, now())`, id); err != nil {
			t.Fatal(err)
		}
		ids[h] = id
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO db_selfheal (cluster_id, mode) VALUES ($1, 'notify')`, cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, cluster_id, action, payload) VALUES
		('system', 'node', $2, $1, 'cluster.database_stuck_killed', '{}'),
		('system', 'node', $2, $1, 'cluster.database_stuck_killed', '{}'),
		('system', 'node', $2, $1, 'cluster.database_stuck_alarm', '{}')`, cid, ids["zdb1"].String()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := &promWriter{}
	e.api.promDBStuckFrom(ctx, m, map[uuid.UUID]databases.StuckNode{ids["zdb1"]: {Since: now.Add(-20 * time.Minute), Reason: "Joined"}}, now)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_db_stuck{cluster="Zabbix",environment="prod",mode="notify",node="zdb1"} 1`,
		`clusterforge_db_stuck{cluster="Zabbix",environment="prod",mode="notify",node="zdb2"} 0`,
		`clusterforge_db_stuck_seconds{cluster="Zabbix",environment="prod",node="zdb1"} 1200`,
		`clusterforge_db_stuck_actions_24h{action="killed",cluster="Zabbix"} 2`,
		`clusterforge_db_stuck_actions_24h{action="alarm",cluster="Zabbix"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %s in\n%s", want, out)
		}
	}
	if strings.Contains(out, `clusterforge_db_stuck_seconds{cluster="Zabbix",environment="prod",node="zdb2"}`) {
		t.Errorf("zdb2 zit niet vast:\n%s", out)
	}
}
