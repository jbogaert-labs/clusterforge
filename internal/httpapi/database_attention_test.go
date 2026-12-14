package httpapi

import (
	"context"
	"strings"
	"testing"
)

func TestDatabaseAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cl string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'Databases', 'generic', 'prod') RETURNING id::text`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	galera := func(state string, code int) string {
		return `{"galera":{"cluster_status":"Primary","cluster_size":3,"state":"` + state + `","state_code":` + string(rune('0'+code)) + `,"ready":true}}`
	}
	for i, st := range []string{galera("Synced", 4), galera("Synced", 4), galera("Donor/Desynced", 2)} {
		var id string
		if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id::text`, "db"+string(rune('1'+i)), cl).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO db_servers (node_id, engine, unit, active, running, version, status, synced_at, ok_at)
			VALUES ($1, 'mariadb', 'mariadb', 'active', true, '11.8.3', $2, now(), now())`, id, st); err != nil {
			t.Fatal(err)
		}
	}
	// Een losse server waarvan de agent offline is: staat al bij de agents.
	var off string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('weg01') RETURNING id::text`).Scan(&off); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO db_servers (node_id, engine, error_kind, synced_at) VALUES ($1, 'mariadb', 'offline', now())`, off); err != nil {
		t.Fatal(err)
	}
	items := e.api.databaseAttention(ctx)
	if len(items) != 1 || items[0].Id != "databases-degraded" || items[0].Count != 1 ||
		!strings.Contains(items[0].Detail, "Databases (MariaDB): 2 van 3 nodes Synced; db3: Donor/Desynced") {
		t.Fatalf("%+v", items)
	}
}

// Backlog 161: databases in Prometheus.
func TestPromDatabases(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cl string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'Databases', 'generic', 'prod') RETURNING id::text`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	galera := func(state string, code int) string {
		return `{"galera":{"cluster_status":"Primary","cluster_size":3,"state":"` + state + `","state_code":` + string(rune('0'+code)) + `,"ready":true},"connections":12,"max_connections":151}`
	}
	for i, st := range []string{galera("Synced", 4), galera("Synced", 4), galera("Donor/Desynced", 2)} {
		var id string
		if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id::text`, "db"+string(rune('1'+i)), cl).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO db_servers (node_id, engine, unit, active, running, version, status, synced_at, ok_at)
			VALUES ($1, 'mariadb', 'mariadb', 'active', true, '11.8.3', $2, now(), now())`, id, st); err != nil {
			t.Fatal(err)
		}
	}
	m := &promWriter{}
	e.api.promDatabases(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_database_health{database="db",engine="mariadb",health="warning"} 1`,
		`clusterforge_database_health{database="db",engine="mariadb",health="ok"} 0`,
		`clusterforge_database_server_ok{database="db",engine="mariadb",node="db1",role=""} 1`,
		`clusterforge_database_server_ok{database="db",engine="mariadb",node="db3",role=""} 0`,
		`clusterforge_database_server_connections{database="db",engine="mariadb",kind="max",node="db1"} 151`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}
