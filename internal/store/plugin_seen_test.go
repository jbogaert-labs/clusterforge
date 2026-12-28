package store_test

import (
	"context"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/migrations"
)

// The migration that starts to keep track of new plugins: an installation
// that already has a user knows the plugins of the release before it, so
// what the update brings on top of them shows as new; a new installation
// starts empty and the server notes every plugin as known.
func TestPluginSeenMigration(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	// The number of the migration is chosen just before it is merged.
	files, err := fs.Glob(migrations.FS, "*_plugin_seen.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("the migration plugin_seen: %v %v", files, err)
	}
	number, _, _ := strings.Cut(files[0], "_")
	version, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n, initial int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE initial) FROM plugin_seen`).Scan(&n, &initial); err != nil {
			t.Fatal(err)
		}
		return n, initial
	}

	downTo(t, pool, version-1)
	if _, err := pool.Exec(ctx, `DELETE FROM users`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if n, _ := count(); n != 0 {
		t.Fatalf("a new installation starts with %d known plugins, want none", n)
	}

	downTo(t, pool, version-1)
	if _, err := pool.Exec(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('plugin-seen', 'x', 'admin')`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if n, initial := count(); n != 49 || initial != n {
		t.Fatalf("an existing installation knows %d plugins (%d from the start), want the 49 of release 0.23.1", n, initial)
	}
	for _, key := range []string{"opnsense", "clusterforge-monitoring", "meldoefening"} {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM plugin_seen WHERE key = $1 AND initial AND acked_at IS NULL)`, key).Scan(&ok); err != nil || !ok {
			t.Errorf("%s is not known from the start: %v", key, err)
		}
	}
}
