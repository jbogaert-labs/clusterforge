package incidents

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestCronJobIncidents: een beheerde job is per node in de fout zolang de
// laatste run daar mislukte. Een run die overslaat omdat de vorige nog liep
// (zonder exitcode) verandert daar niets aan; een sync waarvan de
// voorbereiding zei dat deze node niet stuurt (overgeslagen, exitcode 0) wel:
// die node doet dan niet mee, ook niet met een oude mislukte run van vóór
// de update van de agent of van vóór een failover.
func TestCronJobIncidents(t *testing.T) {
	ctx := context.Background()
	pool := storetest.DB(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var cluster, job, nodeA, nodeB uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('mp', 'Media', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	for _, n := range []struct {
		id   *uuid.UUID
		name string
	}{{&nodeA, "mp1"}, {&nodeB, "mp2"}} {
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id`, n.name, cluster).Scan(n.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO cron_jobs (cluster_id, name, kind, schedule, run_on, command, alert)
		VALUES ($1, 'platform-sleutels', 'sync', '* * * * *', 'vip', '', true) RETURNING id`, cluster).Scan(&job); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour)
	at := 0
	run := func(node uuid.UUID, result string, exit *int) {
		t.Helper()
		at++
		start := t0.Add(time.Duration(at) * time.Minute)
		exec(`INSERT INTO cron_runs (id, job_id, node_id, revision, reason, result, started_at, ended_at, exit_code)
			VALUES ($1, $2, $3, 1, 'schedule', $4, $5, $5, $6)`, uuid.New(), job, node, result, start, exit)
	}
	code := func(c int) *int { return &c }
	failing := func() []string {
		t.Helper()
		w, err := (&Detector{Rules: DefaultRules}).world(ctx, store.New(pool), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		k := Key{SubjectCronJob, job}
		if w.Status[k] != "fail" {
			return nil
		}
		return w.Hosts[k]
	}

	// Vóór de update van de agent: de node met alleen het VIP van de
	// database faalde met 3, de node met het VIP stuurde.
	run(nodeA, "ok", code(0))
	run(nodeB, "failed", code(3))
	if got := failing(); len(got) != 1 || got[0] != "mp2" {
		t.Fatalf("vóór de update: %v", got)
	}
	// Na de update slaat mp2 over: deze node stuurt niet. Dan is de job
	// daar niet meer in de fout.
	run(nodeB, "skipped", code(0))
	if got := failing(); got != nil {
		t.Fatalf("na de update, mp2 stuurt niet: %v", got)
	}

	// Een echte fout op mp1, daarna liep de vorige run nog (overgeslagen
	// zonder exitcode): de fout blijft.
	run(nodeA, "failed", code(1))
	run(nodeA, "skipped", nil)
	if got := failing(); len(got) != 1 || got[0] != "mp1" {
		t.Fatalf("vorige run liep nog: %v", got)
	}
	// Failover: mp1 stuurt niet meer. De oude fout telt daar niet meer.
	run(nodeA, "skipped", code(0))
	if got := failing(); got != nil {
		t.Fatalf("na de failover: %v", got)
	}
	// mp2 heeft nu het VIP en faalt echt: weer in de fout.
	run(nodeB, "failed", code(1))
	if got := failing(); len(got) != 1 || got[0] != "mp2" {
		t.Fatalf("echte fout op mp2: %v", got)
	}
}

// TestMissedRunIncidents: a scheduled task of which a run did not happen
// opens an incident like one that failed, with its own title. It does not
// while the task is off, the node is in maintenance or the managed job has
// its alerts off, and it ends when the run is no longer missed.
func TestMissedRunIncidents(t *testing.T) {
	ctx := context.Background()
	pool := storetest.DB(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	loc := time.FixedZone("test", 3600)
	now := time.Date(2026, 12, 25, 3, 30, 0, 0, loc)
	due := time.Date(2026, 12, 25, 3, 0, 0, 0, loc)
	var cluster, node, job uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('mp', 'Media', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ('mp1', $1) RETURNING id`, cluster).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO cron_jobs (cluster_id, name, schedule, run_on, command, alert)
		VALUES ($1, 'nachtwerk', '0 3 * * *', 'vip', '/bin/true', true) RETURNING id`, cluster).Scan(&job); err != nil {
		t.Fatal(err)
	}
	timer, line := uuid.New(), uuid.New()
	for _, r := range []struct {
		key, source, file, command string
		subject                    uuid.UUID
	}{
		{"t", "timer", "backup.timer", "/usr/local/bin/backup.sh", timer},
		{"l", "cron.d", "/etc/cron.d/sync", "/usr/local/bin/sync.sh", line},
	} {
		exec(`INSERT INTO node_crons (node_id, key, source, file, schedule, command, enabled, first_seen, subject_id)
			VALUES ($1, $2, $3, $4, 'x', $5, true, now(), $6)`, node, r.key, r.source, r.file, r.command, r.subject)
	}
	d := &Detector{Rules: DefaultRules, Location: loc}
	world := func() World {
		t.Helper()
		w, err := d.world(ctx, store.New(pool), now)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	problem := func(w World, k Key) *Problem {
		for _, p := range w.Problems {
			if p.Key == k {
				return &p
			}
		}
		return nil
	}
	tk, lk, jk := Key{SubjectCron, timer}, Key{SubjectCron, line}, Key{SubjectCronJob, job}

	// Nothing is missed: no problem, and every task is healthy.
	w := world()
	if len(w.Problems) != 0 || w.Status[tk] != "healthy" || w.Status[lk] != "healthy" || w.Status[jk] != "healthy" {
		t.Fatalf("nothing missed: %+v %v", w.Problems, w.Status)
	}

	// The timer did not run at 03:00.
	exec(`UPDATE node_crons SET missed_at = $2 WHERE node_id = $1 AND key = 't'`, node, due)
	w = world()
	p := problem(w, tk)
	if p == nil || !p.Missed || p.Status != "fail" || !p.Primary || !p.Since.Equal(due) ||
		p.Reason != "de run van 25/12 03:00 bleef uit (backup.timer)" || p.Name != "/usr/local/bin/backup.sh op mp1" {
		t.Fatalf("a missed timer: %+v", p)
	}
	if got := Title(*p); got != "Cronjob /usr/local/bin/backup.sh op mp1 liep niet op tijd" {
		t.Errorf("title %q", got)
	}
	if w.Status[tk] != "fail" || problem(w, lk) != nil {
		t.Errorf("only the timer: %v", w.Status)
	}

	// The line failed an hour ago and then did not run: one problem, that
	// began with the failure and keeps the title of a failed task.
	failed := due.Add(-time.Hour)
	exec(`UPDATE node_crons SET missed_at = $2, last_result = 'failed', last_exit = 3, last_run_at = $3 WHERE node_id = $1 AND key = 'l'`, node, due, failed)
	p = problem(world(), lk)
	if p == nil || p.Missed || !p.Since.Equal(failed) ||
		p.Reason != "de laatste run mislukte met exitcode 3; de run van 25/12 03:00 bleef uit (/etc/cron.d/sync)" {
		t.Fatalf("failed and then missed: %+v", p)
	}
	if got := Title(*p); got != "Cronjob /usr/local/bin/sync.sh op mp1 mislukt" {
		t.Errorf("title %q", got)
	}

	// The managed job: no node started it.
	exec(`UPDATE cron_jobs SET missed_run_at = $2 WHERE id = $1`, job, due)
	p = problem(world(), jk)
	if p == nil || !p.Missed || !p.Since.Equal(due) || p.Reason != "de run van 25/12 03:00 bleef uit" || p.Name != "nachtwerk" || p.Env != "prod" {
		t.Fatalf("a missed managed job: %+v", p)
	}
	if got := Title(*p); got != "Cronjob nachtwerk liep niet op tijd" {
		t.Errorf("title %q", got)
	}
	// Its last run on the node failed as well: both reasons, one problem.
	exec(`INSERT INTO cron_runs (id, job_id, node_id, revision, reason, result, started_at, ended_at, exit_code)
		VALUES (gen_random_uuid(), $1, $2, 1, 'schedule', 'failed', $3, $3, 1)`, job, node, failed)
	w = world()
	if p = problem(w, jk); p == nil || p.Missed || p.Reason != "mp1: de laatste run mislukte met exitcode 1; de run van 25/12 03:00 bleef uit" {
		t.Fatalf("failed and missed managed job: %+v", p)
	}
	n := 0
	for _, q := range w.Problems {
		if q.Key == jk {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d problems for the managed job, want 1", n)
	}

	// The detector opens the incident with the title of a missed run.
	exec(`DELETE FROM cron_runs`)
	exec(`UPDATE node_crons SET missed_at = NULL, last_result = '' WHERE key = 'l'`)
	det := NewDetector(pool, events.NewWriter(store.New(pool), slog.New(slog.DiscardHandler)), slog.New(slog.DiscardHandler))
	det.Now, det.Location = func() time.Time { return now }, loc
	if err := det.Detect(ctx); err != nil {
		t.Fatal(err)
	}
	var titles []string
	rows, err := pool.Query(ctx, `SELECT title FROM incidents WHERE status = 'open' ORDER BY title`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, s)
	}
	rows.Close()
	// The timer and the job are in the same cluster and began together:
	// one incident, named after the first.
	if len(titles) != 1 || titles[0] != "Cronjob /usr/local/bin/backup.sh op mp1 liep niet op tijd" {
		t.Fatalf("open incidents: %q", titles)
	}
	var subjects int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM incident_subjects WHERE until IS NULL`).Scan(&subjects); err != nil || subjects != 2 {
		t.Fatalf("%d open subjects, want the timer and the job: %v", subjects, err)
	}

	// No alarm for a job with its alerts off, a task that is off, or a
	// node in maintenance.
	exec(`UPDATE cron_jobs SET alert = false WHERE id = $1`, job)
	exec(`UPDATE node_crons SET enabled = false WHERE key = 't'`)
	exec(`UPDATE node_crons SET missed_at = $1 WHERE key = 'l'`, due)
	exec(`UPDATE nodes SET lifecycle = 'maintenance' WHERE id = $1`, node)
	if w = world(); len(w.Problems) != 0 {
		t.Fatalf("alerts off, task off, node in maintenance: %+v", w.Problems)
	}
}
