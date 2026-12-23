package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/migrations"
)

func downTo(t *testing.T, pool *pgxpool.Pool, version int64) {
	t.Helper()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
}

// Two servers that start together on an empty database both come up.
func TestMigrateTogether(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 3)
	for range cap(errs) {
		go func() { errs <- store.Migrate(ctx, pool) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if inDB, known, err := store.SchemaAhead(ctx, pool); err != nil || inDB != known {
		t.Fatalf("schema %d, want %d (%v)", inDB, known, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d advisory locks left (%v)", n, err)
	}
}

// A migration that needs a table in use steps aside, so other queries on
// that table go on, and it finishes once the table is free.
func TestMigrateStepsAside(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	defer store.SetMigrateLockTimes(200*time.Millisecond, 200*time.Millisecond)()
	downTo(t, pool, 302) // 00303 alters mon_action_runs

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT count(*) FROM mon_action_runs`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- store.Migrate(ctx, pool) }()
	time.Sleep(300 * time.Millisecond)
	for range 5 {
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := pool.Exec(qctx, `SELECT count(*) FROM mon_action_runs`)
		cancel()
		if err != nil {
			t.Fatalf("a query waits for the migration: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("finished while the table was in use: %v", err)
	default:
	}
	_ = tx.Rollback(ctx)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var timeout string
	if err := pool.QueryRow(ctx, `SHOW lock_timeout`).Scan(&timeout); err != nil || timeout != "0" {
		t.Fatalf("lock_timeout of the pool is %s (%v)", timeout, err)
	}
}

// An invalid index of an interrupted build is built again.
func TestMigrateInvalidIndex(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	downTo(t, pool, 310)
	if _, err := pool.Exec(ctx, `UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'events_action_ts_idx'::regclass`); err != nil {
		t.Skip("needs a superuser:", err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var valid bool
	if err := pool.QueryRow(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid = 'events_action_ts_idx'::regclass`).Scan(&valid); err != nil || !valid {
		t.Fatalf("index still invalid (%v)", err)
	}
}

// Removing old tasks looks up every reference to them: a table that keeps
// growing needs an index for that. Tables with a row per cluster, node or
// deployment stay small.
func TestJobReferencesIndexed(t *testing.T) {
	pool := storetest.DB(t)
	small := []string{"agent_upgrade_prod_queue", "cluster_components", "db_migrations", "deploy_databases", "zabbix_pack_nodes"}
	rows, err := pool.Query(context.Background(), `SELECT DISTINCT c.conrelid::regclass::text FROM pg_constraint c
		WHERE c.contype = 'f' AND c.confrelid = 'jobs'::regclass AND NOT EXISTS (
			SELECT 1 FROM pg_index i WHERE i.indrelid = c.conrelid AND i.indkey[0] = c.conkey[1] AND i.indisvalid)`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range tables {
		if !slices.Contains(small, name) {
			t.Errorf("%s refers to jobs without an index", name)
		}
	}
}
