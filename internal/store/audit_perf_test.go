package store_test

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestAuditPerformance fills the database with a million events and a
// hundred thousand jobs and checks that the first page of the audit log
// stays under 50 ms. It takes a minute to seed, so it only runs with
// CF_AUDIT_PERF=1.
func TestAuditPerformance(t *testing.T) {
	if os.Getenv("CF_AUDIT_PERF") == "" {
		t.Skip("CF_AUDIT_PERF not set")
	}
	pool := storetest.DB(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, role) VALUES (gen_random_uuid(), 'perf', 'x', 'admin')`,
		`INSERT INTO jobs (kind, title, status, created_at, finished_at)
		 SELECT 'perf.kind' || (g % 20), 'job ' || g, (CASE WHEN g % 50 = 0 THEN 'failed' ELSE 'succeeded' END)::job_status,
		        now() - (g || ' seconds')::interval, now() - (g || ' seconds')::interval
		 FROM generate_series(1, 100000) g`,
		`INSERT INTO events (ts, actor_type, actor_id, subject_type, subject_id, action, payload)
		 SELECT now() - ((1000000 - g) || ' seconds')::interval, 'system', '', 'job', js.a[1 + g % 100000]::text,
		        'perf.action' || (g % 40), jsonb_build_object('n', g)
		 FROM generate_series(1, 1000000) g, (SELECT array_agg(id) AS a FROM jobs) js`,
		`ANALYZE`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	queries := store.New(pool)
	var took []time.Duration
	for range 7 {
		start := time.Now()
		rows, err := queries.ListAudit(ctx, store.ListAuditParams{Lim: 20})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 20 || rows[0].JobTitle == nil {
			t.Fatalf("rows: %d %+v", len(rows), rows[0])
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	t.Logf("audit page: %v (median of %d)", took[len(took)/2], len(took))
	if took[len(took)/2] > 50*time.Millisecond {
		t.Fatalf("audit page took %v, want under 50 ms", took[len(took)/2])
	}
}
