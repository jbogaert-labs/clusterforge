package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/migrations"
)

// TestMigrationsRoundTrip (backlog 57): alle migraties terug tot niets en
// daarna weer op. Een Down die niet werkt, faalt hier en niet pas bij een
// terugdraai in nood.
func TestMigrationsRoundTrip(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatalf("alles terug: %v", err)
	}
	if v, err := p.GetDBVersion(ctx); err != nil || v != 0 {
		t.Fatalf("na terug: versie %d %v", v, err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("weer op: %v", err)
	}
}
