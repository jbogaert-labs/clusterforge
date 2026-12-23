package jobs

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// Finished tasks older than the setting go; queued, running and recent ones
// stay; nothing goes before start_after or with 0 days.
func TestRetention(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := NewRetention(pool, events.NewWriter(store.New(pool), log), log)
	now := time.Now()
	r.now = func() time.Time { return now }
	add := func(status string, age time.Duration) {
		t.Helper()
		var fin *time.Time
		if status != "queued" && status != "running" {
			f := now.Add(-age)
			fin = &f
		}
		if _, err := pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, created_at, finished_at) VALUES ('t', 't', $1, $2, $3)`,
			status, now.Add(-age-time.Hour), fin); err != nil {
			t.Fatal(err)
		}
	}
	old := 100 * 24 * time.Hour
	add("succeeded", old)
	add("failed", old)
	add("canceled", old)
	add("succeeded", 10*24*time.Hour)
	add("running", old)
	add("queued", old)
	count := func() (n int) {
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&n)
		return n
	}

	// Announced but not started yet.
	if _, err := pool.Exec(ctx, `UPDATE job_retention_settings SET start_after = $1`, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Tick(ctx); err != nil || n != 0 || count() != 6 {
		t.Fatalf("before start: %d %v, %d left", n, err, count())
	}
	st, err := r.Storage(ctx)
	if err != nil || st.Jobs.KeepDays != 90 || st.Jobs.Due != 3 || st.DatabaseBytes <= 0 || len(st.Tables) == 0 {
		t.Fatalf("storage: %+v %v", st, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE job_retention_settings SET start_after = $1`, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Tick(ctx); err != nil || n != 3 || count() != 3 {
		t.Fatalf("cleanup: %d %v, %d left", n, err, count())
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE status IN ('running', 'queued')`).Scan(&left)
	if left != 2 {
		t.Fatalf("running or queued task removed: %d left", left)
	}

	// 0 keeps everything; an invalid value is refused.
	var user [16]byte
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('ret', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetKeepDays(ctx, user, 3); err != ErrKeepDays {
		t.Fatalf("3 days: %v", err)
	}
	if _, err := r.SetKeepDays(ctx, user, 0); err != nil {
		t.Fatal(err)
	}
	add("succeeded", old)
	if n, err := r.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("keep all: %d %v", n, err)
	}
}
