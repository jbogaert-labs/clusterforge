package jobs

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// History older than the setting goes, with what belongs to it. What is
// open, running or not undone stays, and so does the last row of its kind.
func TestHistoryRetention(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	r := NewRetention(pool, events.NewWriter(store.New(pool), log), log)
	now := time.Now()
	r.now = func() time.Time { return now }
	old, recent := now.AddDate(0, 0, -400), now.AddDate(0, 0, -100)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(from string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+from).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	exec(`INSERT INTO mon_problems (name, severity, opened_at, resolved_at) VALUES
		('old', 3, $1, $1), ('recent', 3, $1, $2), ('open', 3, $1, NULL)`, old, recent)
	exec(`INSERT INTO mon_remedy_runs (problem_id, status, finished_at) SELECT id, 'ok', $1 FROM mon_problems WHERE name = 'old'`, recent)
	exec(`INSERT INTO incidents (title, severity, status, started_at, detected_at, resolved_at) VALUES
		('old', 'low', 'resolved', $1, $1, $1), ('recent', 'low', 'resolved', $1, $1, $2), ('open', 'low', 'open', $1, $1, NULL)`, old, recent)
	exec(`INSERT INTO incident_subjects (incident_id, subject_type, subject_id, name, first_status, worst_status, last_status, since)
		SELECT id, 'node', gen_random_uuid(), title, 'down', 'down', 'up', started_at FROM incidents`)
	exec(`INSERT INTO security_findings (kind, subject, key, severity, title, status, resolved_at) VALUES
		('cve', 's', 'old', 'laag', 'old', 'opgelost', $1), ('cve', 's', 'open', 'laag', 'open', 'open', NULL)`, old)
	exec(`INSERT INTO import_findings (run_id, received_at) VALUES (gen_random_uuid(), $1), (gen_random_uuid(), $2)`, old, recent)
	// One failover test, never run again: its last result stays.
	exec(`INSERT INTO test_runs (kind, definition, summary, result, restored, finished_at) VALUES
		('failover', '{}', 'older', 'pass', true, $1::timestamptz - interval '1 day'), ('failover', '{}', 'last', 'pass', true, $1),
		('failover', '{}', 'last failure', 'fail', true, $1::timestamptz - interval '2 days'),
		('failover', '{}', 'not undone', 'pass', false, $1::timestamptz - interval '3 days'),
		('failover', '{}', 'no end', NULL, NULL, NULL)`, old)
	exec(`INSERT INTO publish_changes (npm_host_id, domain, action, changed_at) VALUES
		(1, 'a', 'x', $1::timestamptz - interval '1 day'), (1, 'a', 'x', $1), (2, 'b', 'x', $1)`, old)
	exec(`INSERT INTO security_scan_runs (trigger, status, started_at, finished_at) VALUES
		('hand', 'klaar', $1, $1), ('hand', 'klaar', $2, $2), ('hand', 'mislukt', $1, $1), ('hand', 'bezig', $1, NULL)`, old, recent)
	const due = 7 // problem, incident, finding, import, test, change, scan

	exec(`UPDATE job_retention_settings SET history_start_after = $1`, now.Add(time.Hour))
	if n, err := r.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("before the start: %d %v", n, err)
	}
	st, err := r.Storage(ctx)
	if err != nil || st.History.KeepDays != 365 || st.History.Due != due {
		t.Fatalf("storage: %+v %v", st.History, err)
	}
	exec(`UPDATE job_retention_settings SET history_start_after = $1`, now.Add(-time.Hour))
	if n, err := r.Tick(ctx); err != nil || n != due {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	for from, want := range map[string]int{
		"mon_problems": 2, "mon_remedy_runs WHERE problem_id IS NULL": 1,
		"incidents": 2, "incident_subjects": 2, "incidents WHERE title = 'old'": 0,
		"security_findings WHERE key = 'open'": 1, "security_findings": 1, "import_findings": 1,
		"test_runs WHERE summary = 'older'": 0, "test_runs": 4,
		"publish_changes": 2, "security_scan_runs": 3,
		"events WHERE action = 'history.cleaned'": 1,
	} {
		if n := count(from); n != want {
			t.Errorf("%s: %d, want %d", from, n, want)
		}
	}
	if st, err := r.Storage(ctx); err != nil || st.History.Due != 0 || st.History.LastRemoved != due || st.History.LastRunAt == nil {
		t.Fatalf("after: %+v %v", st.History, err)
	}

	// 0 keeps everything; too short for the overviews is refused.
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('ret', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHistoryDays(ctx, user, 30); !errors.Is(err, ErrHistoryDays) {
		t.Fatalf("30 days: %v", err)
	}
	if err := r.SetHistoryDays(ctx, user, 0); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO mon_problems (name, severity, opened_at, resolved_at) VALUES ('old', 3, $1, $1)`, old)
	if n, err := r.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("keep all: %d %v", n, err)
	}
	if n := count("events WHERE action = 'history.retention_changed'"); n != 1 {
		t.Fatalf("%d events of the change", n)
	}
}
