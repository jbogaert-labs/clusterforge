package cronjobs

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeBus answers a read of the scheduled tasks of a node with what the
// test put there. Every node keeps the time zone of the test, unless its
// agent is an older one that does not tell.
type fakeBus struct {
	tasks map[uuid.UUID][]protocol.CronEntry
	now   func() time.Time
	zone  *time.Location
	// old are the nodes whose agent does not tell its time zone.
	old map[uuid.UUID]bool
}

func (b *fakeBus) Cron(_ context.Context, id uuid.UUID, _ protocol.CronRequest) (protocol.CronResponse, error) {
	res := protocol.CronResponse{Entries: b.tasks[id], Daemon: "cron", Logging: true, Journal: true}
	if !b.old[id] {
		_, ahead := b.now().In(b.zone).Zone()
		res.Zone, res.UTCOffset = b.zone.String(), &ahead
	}
	return res, nil
}

// missedWorld is a server with a clock the test sets, nodes that answer or
// not, and the plugin on.
type missedWorld struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	s    *Service
	bus  *fakeBus
	now  time.Time
	on   bool
	// silent are the nodes that do not answer.
	silent map[uuid.UUID]bool
	nodes  []uuid.UUID
}

func newMissedWorld(t *testing.T, start time.Time) *missedWorld {
	t.Helper()
	pool := storetest.DB(t)
	log := slog.New(slog.DiscardHandler)
	w := &missedWorld{t: t, ctx: context.Background(), pool: pool, now: start, on: true, silent: map[uuid.UUID]bool{}}
	w.bus = &fakeBus{tasks: map[uuid.UUID][]protocol.CronEntry{}, now: func() time.Time { return w.now }, zone: start.Location(),
		old: map[uuid.UUID]bool{}}
	w.s = NewService(pool, w.bus, events.NewWriter(store.New(pool), log), log)
	w.s.Now = func() time.Time { return w.now }
	w.s.Location = start.Location()
	w.s.Missed = func() bool { return w.on }
	return w
}

func (w *missedWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *missedWorld) cluster(slug string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO clusters (id, slug, name, type, environment) VALUES ($1, $2, $2, 'generic', 'lab')`, id, slug)
	return id
}

// node adds a node that has been in service for a day, on the clock of the
// test: the row would otherwise carry the real time of the test run.
func (w *missedWorld) node(host string, cluster *uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO nodes (id, hostname, cluster_id, updated_at) VALUES ($1, $2, $3, $4)`, id, host, cluster, w.now.Add(-24*time.Hour))
	w.exec(`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, $3)`, id, "U"+host, protocol.Version)
	w.exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, $2)`, id, w.now)
	w.nodes = append(w.nodes, id)
	return id
}

// at sets the clock; every node that answers has just sent a heartbeat.
func (w *missedWorld) at(now time.Time) {
	w.t.Helper()
	w.now = now
	for _, id := range w.nodes {
		if !w.silent[id] {
			w.exec(`UPDATE node_status SET heartbeat_at = $2 WHERE node_id = $1`, id, now)
		}
	}
}

// read reads every node, as the round does.
func (w *missedWorld) read() {
	w.t.Helper()
	if err := w.s.SyncAll(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	if err := w.s.MarkMissed(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// found is what the server kept of the task in file on a node.
func (w *missedWorld) found(node uuid.UUID, file string) carried {
	w.t.Helper()
	var c carried
	if err := w.pool.QueryRow(w.ctx, `SELECT seen_run_at, watched_since, due_at, missed_at FROM node_crons WHERE node_id = $1 AND file = $2`, node, file).
		Scan(&c.Seen, &c.Since, &c.Due, &c.Missed); err != nil {
		w.t.Fatalf("%s: %v", file, err)
	}
	return c
}

// TestMissedFound: what the server remembers of a found task survives the
// read that replaces its row, a timer and a line of cron are missed as the
// rules say, the times are those of the node's own clock, and turning the
// plugin off clears everything, also for a node that does not answer.
func TestMissedFound(t *testing.T) {
	w := newMissedWorld(t, at(t, 0, 12, 0, 0))
	nas := w.node("nas1", nil)
	t0, t1, t2 := at(t, 0, 3, 0, 0), at(t, 1, 3, 0, 0), at(t, 2, 3, 0, 0)
	timer := func(last, next *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceTimer, File: "backup.timer", Unit: "backup.service", User: "root",
			Schedule: "OnCalendar=*-*-* 03:00:00", Command: "/usr/local/bin/backup.sh", Enabled: true, LastRun: last, NextRun: next}
	}
	line := func(last *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceCronD, File: "/etc/cron.d/sync", Line: 1, User: "root", Schedule: "*/5 * * * *",
			Command: "/usr/local/bin/sync.sh", Enabled: true, LastRun: last}
	}
	lineRun := at(t, 0, 12, 0, 1)

	// The first read keeps the promise of the timer and the last runs, and
	// the watch of both tasks begins.
	start := w.now
	w.bus.tasks[nas] = []protocol.CronEntry{timer(ptr(t0), ptr(t1)), line(ptr(lineRun))}
	w.read()
	if c := w.found(nas, "backup.timer"); !same(c.Seen, ptr(t0)) || !same(c.Due, ptr(t1)) || c.Missed != nil || !same(c.Since, ptr(start)) {
		t.Fatalf("first read, timer: seen %s since %s due %s missed %s", show(c.Seen), show(c.Since), show(c.Due), show(c.Missed))
	}
	if c := w.found(nas, "/etc/cron.d/sync"); !same(c.Seen, ptr(lineRun)) || c.Due != nil || c.Missed != nil || !same(c.Since, ptr(start)) {
		t.Fatalf("first read, line: seen %s since %s due %s missed %s", show(c.Seen), show(c.Since), show(c.Due), show(c.Missed))
	}

	// Five minutes after the promised moment: no run, but nothing is
	// decided yet, and the promise survived the read.
	w.at(t1.Add(5 * time.Minute))
	w.bus.tasks[nas] = []protocol.CronEntry{timer(ptr(t0), ptr(t2)), line(ptr(t1.Add(5*time.Minute + time.Second)))}
	w.read()
	if c := w.found(nas, "backup.timer"); !same(c.Due, ptr(t1)) || c.Missed != nil {
		t.Fatalf("within the ten minutes: due %s missed %s", show(c.Due), show(c.Missed))
	}

	// Ten minutes after it the run is missed. The line of cron ran five
	// minutes ago and is fine.
	w.at(t1.Add(10 * time.Minute))
	w.read()
	if c := w.found(nas, "backup.timer"); !same(c.Missed, ptr(t1)) || !same(c.Due, ptr(t2)) || !same(c.Since, ptr(start)) {
		t.Fatalf("after the ten minutes: since %s due %s missed %s", show(c.Since), show(c.Due), show(c.Missed))
	}
	if c := w.found(nas, "/etc/cron.d/sync"); c.Missed != nil {
		t.Fatalf("the line that ran: missed %s", show(c.Missed))
	}
	// The screen shows it on that node.
	groups, err := w.s.Overview(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]*time.Time{}
	for _, g := range groups {
		for _, j := range g.Jobs {
			shown[j.File] = j.Nodes[0].MissedAt
		}
	}
	if !same(shown["backup.timer"], ptr(t1)) || shown["/etc/cron.d/sync"] != nil {
		t.Fatalf("overview: timer %s, line %s", show(shown["backup.timer"]), show(shown["/etc/cron.d/sync"]))
	}

	// cron stops: a quarter of an hour without a run of the line.
	w.at(t1.Add(21 * time.Minute))
	w.read()
	if c := w.found(nas, "/etc/cron.d/sync"); !same(c.Missed, ptr(t1.Add(10*time.Minute))) {
		t.Fatalf("the line that stopped: missed %s", show(c.Missed))
	}

	// Both run again: over.
	w.at(t1.Add(time.Hour))
	w.bus.tasks[nas] = []protocol.CronEntry{timer(ptr(t1.Add(50*time.Minute)), ptr(t2)), line(ptr(t1.Add(55*time.Minute + time.Second)))}
	w.read()
	if c := w.found(nas, "backup.timer"); c.Missed != nil || !same(c.Due, ptr(t2)) {
		t.Fatalf("the timer ran again: due %s missed %s", show(c.Due), show(c.Missed))
	}
	if c := w.found(nas, "/etc/cron.d/sync"); c.Missed != nil {
		t.Fatalf("the line ran again: missed %s", show(c.Missed))
	}

	// A node whose clock is twenty minutes behind: its timer fires twenty
	// minutes later by the server's clock, and that is on time.
	slow := w.node("slow1", nil)
	w.exec(`UPDATE node_status SET clock_offset_ms = $2 WHERE node_id = $1`, slow, -20*60*1000)
	w.bus.tasks[slow] = []protocol.CronEntry{timer(ptr(t1), ptr(t2))}
	w.read()
	w.at(t2.Add(15 * time.Minute)) // 02:55 on the node
	w.bus.tasks[nas] = []protocol.CronEntry{timer(ptr(t2), nil)}
	w.read()
	if c := w.found(slow, "backup.timer"); c.Missed != nil || !same(c.Due, ptr(t2)) {
		t.Fatalf("slow clock, before its own 03:00: due %s missed %s", show(c.Due), show(c.Missed))
	}
	w.at(t2.Add(31 * time.Minute)) // 03:11 on the node, and still no run
	w.read()
	if c := w.found(slow, "backup.timer"); !same(c.Missed, ptr(t2)) {
		t.Fatalf("slow clock, after its own 03:10: missed %s", show(c.Missed))
	}

	// The plugin off: nothing is missed and no promise is kept, also on a
	// node that does not answer; the last runs stay.
	w.silent[slow] = true
	w.at(t2.Add(2 * time.Hour))
	w.on = false
	w.read()
	for _, id := range []uuid.UUID{nas, slow} {
		if c := w.found(id, "backup.timer"); c.Missed != nil || c.Due != nil || c.Since != nil || c.Seen == nil {
			t.Fatalf("plugin off: seen %s since %s due %s missed %s", show(c.Seen), show(c.Since), show(c.Due), show(c.Missed))
		}
	}
}

// TestMissedWatch: only a run that was due while the server watched the task
// counts. A task that was off, work on the node and an agent that does not
// tell the time zone of its node raise no alarm.
func TestMissedWatch(t *testing.T) {
	w := newMissedWorld(t, at(t, 0, 12, 0, 0))
	nas := w.node("nas1", nil)
	run := at(t, 0, 3, 0, 1)
	d2, d3, d4 := at(t, 2, 3, 0, 0), at(t, 3, 3, 0, 0), at(t, 4, 3, 0, 0)
	const file = "/etc/cron.d/backup"
	line := func(on bool, last *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceCronD, File: file, Line: 1, User: "root", Schedule: "0 3 * * *",
			Command: "/usr/local/bin/backup.sh", Enabled: on, LastRun: last}
	}
	missed := func(what string, want *time.Time) {
		t.Helper()
		if c := w.found(nas, file); !same(c.Missed, want) {
			t.Fatalf("%s: missed %s, want %s", what, show(c.Missed), show(want))
		}
	}

	// The task is off for two days, and its runs of those days are not
	// missed runs when it is turned on again.
	w.bus.tasks[nas] = []protocol.CronEntry{line(false, ptr(run))}
	w.read()
	w.at(d2.Add(6 * time.Hour))
	w.bus.tasks[nas] = []protocol.CronEntry{line(true, ptr(run))}
	w.read()
	missed("turned on again", nil)
	w.at(d2.Add(12 * time.Hour))
	w.read()
	missed("a read later", nil)
	// Its first moment after that does count.
	w.at(d3.Add(12 * time.Minute))
	w.read()
	missed("the first moment since it is on", ptr(d3))
	w.at(d3.Add(time.Hour))
	w.bus.tasks[nas] = []protocol.CronEntry{line(true, ptr(d3.Add(50*time.Minute)))}
	w.read()
	missed("a run that is not on the schedule still ends it", nil)

	// The next day it runs on time, on this node and on a second one that
	// carries the same task from now on.
	plain := w.node("nas2", nil)
	w.at(d4.Add(12 * time.Minute))
	for _, id := range []uuid.UUID{nas, plain} {
		w.bus.tasks[id] = []protocol.CronEntry{line(true, ptr(d4.Add(time.Second)))}
	}
	w.read()
	missed("it ran on time", nil)

	// Work on the first node at the next moment of the schedule: while it
	// lasts nothing is judged, and afterwards that moment does not count.
	d5 := d4.Add(24 * time.Hour)
	w.at(d5.Add(-5 * time.Minute))
	w.exec(`UPDATE nodes SET lifecycle = 'maintenance', updated_at = $2 WHERE id = $1`, nas, w.now)
	w.at(d5.Add(15 * time.Minute))
	w.read()
	missed("during the work", nil)
	w.at(d5.Add(20 * time.Minute))
	w.exec(`UPDATE nodes SET lifecycle = 'active', updated_at = $2 WHERE id = $1`, nas, w.now)
	w.at(d5.Add(30 * time.Minute))
	w.read()
	missed("after the work", nil)
	if c := w.found(nas, file); !same(c.Since, ptr(d5.Add(20*time.Minute))) {
		t.Fatalf("after the work: watched since %s, want the moment the node was back in service", show(c.Since))
	}
	// On the second node nobody worked: there the same moment is a missed run.
	if c := w.found(plain, file); !same(c.Missed, ptr(d5)) {
		t.Fatalf("the same moment without the work: missed %s, want %s", show(c.Missed), show(ptr(d5)))
	}
	// The day after, the first node misses its run like any other.
	d6 := d5.Add(24 * time.Hour)
	w.at(d6.Add(10 * time.Minute))
	w.read()
	missed("the day after the work", ptr(d6))

	// An agent that does not tell the time zone of its node: its line of
	// cron is not judged, its timer is.
	oldAgent := w.node("oud1", nil)
	w.bus.old[oldAgent] = true
	d7 := d6.Add(24 * time.Hour)
	timer := func(last, next *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceTimer, File: "backup.timer", Unit: "backup.service", User: "root",
			Schedule: "OnCalendar=*-*-* 03:00:00", Command: "/usr/local/bin/backup.sh", Enabled: true, LastRun: last, NextRun: next}
	}
	w.bus.tasks[oldAgent] = []protocol.CronEntry{line(true, ptr(d6.Add(time.Second))), timer(ptr(d6), ptr(d7))}
	w.read()
	w.at(d7.Add(15 * time.Minute))
	w.read()
	if c := w.found(oldAgent, file); c.Missed != nil {
		t.Fatalf("an older agent, line of cron: missed %s", show(c.Missed))
	}
	if c := w.found(oldAgent, "backup.timer"); !same(c.Missed, ptr(d7)) {
		t.Fatalf("an older agent, timer: missed %s, want %s", show(c.Missed), show(ptr(d7)))
	}
	// The agent is updated and tells its zone: the line is judged from then.
	w.bus.old[oldAgent] = false
	w.read()
	if c := w.found(oldAgent, file); !same(c.Missed, ptr(d7)) {
		t.Fatalf("the agent tells its zone now: missed %s, want %s", show(c.Missed), show(ptr(d7)))
	}
}

// TestMissedManaged: a managed job is missed when no node started it at the
// scheduled moment. The server only says so while every node that can run it
// answers and keeps the time, and after two rounds; a run ends it.
func TestMissedManaged(t *testing.T) {
	due := at(t, 1, 3, 0, 0)
	w := newMissedWorld(t, at(t, 0, 12, 0, 0))
	cl := w.cluster("media")
	a, b := w.node("media1", &cl), w.node("media2", &cl)
	var job uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `INSERT INTO cron_jobs (cluster_id, name, schedule, run_on, command, alert, updated_at)
		VALUES ($1, 'back-up', '0 3 * * *', 'vip', '/usr/local/bin/backup.sh', true, $2) RETURNING id`, cl, w.now).Scan(&job); err != nil {
		t.Fatal(err)
	}
	missed := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := w.pool.QueryRow(w.ctx, `SELECT missed_run_at FROM cron_jobs WHERE id = $1`, job).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	round := func(now time.Time) *time.Time {
		t.Helper()
		w.at(now)
		if err := w.s.MarkMissed(w.ctx); err != nil {
			t.Fatal(err)
		}
		return missed()
	}

	if got := round(due.Add(5 * time.Minute)); got != nil {
		t.Fatalf("within the ten minutes: %s", show(got))
	}
	// One node does not answer: its runs wait there, so nothing is said,
	// however many rounds pass.
	w.silent[b] = true
	for i := range 3 {
		if got := round(due.Add(time.Duration(15+5*i) * time.Minute)); got != nil {
			t.Fatalf("a node does not answer, round %d: %s", i, show(got))
		}
	}
	// It is back. The first round only notes it, the second says it.
	w.silent[b] = false
	if got := round(due.Add(30 * time.Minute)); got != nil {
		t.Fatalf("first round with every node: %s", show(got))
	}
	if got := round(due.Add(35 * time.Minute)); !same(got, ptr(due)) {
		t.Fatalf("second round: %s, want %s", show(got), show(ptr(due)))
	}
	// It stays while the node is away again.
	w.silent[a] = true
	if got := round(due.Add(40 * time.Minute)); !same(got, ptr(due)) {
		t.Fatalf("a node went away after it was said: %s", show(got))
	}
	w.silent[a] = false
	// A run starts (by hand, or the node hands in the run it kept): over.
	w.exec(`INSERT INTO cron_runs (id, job_id, node_id, revision, reason, result, started_at, ended_at, exit_code)
		VALUES (gen_random_uuid(), $1, $2, 1, 'manual', 'ok', $3, $3, 0)`, job, a, due.Add(41*time.Minute))
	if got := round(due.Add(45 * time.Minute)); got != nil {
		t.Fatalf("after a run: %s", show(got))
	}

	// The next day nobody starts it, and a node has its clock five minutes
	// off: the runs cannot be laid next to the schedule, nothing is said.
	next := due.Add(24 * time.Hour)
	w.exec(`UPDATE node_status SET clock_offset_ms = $2 WHERE node_id = $1`, b, 5*60*1000)
	for i := range 3 {
		if got := round(next.Add(time.Duration(15+5*i) * time.Minute)); got != nil {
			t.Fatalf("a clock is off, round %d: %s", i, show(got))
		}
	}
	w.exec(`UPDATE node_status SET clock_offset_ms = 0 WHERE node_id = $1`, b)
	round(next.Add(30 * time.Minute))
	if got := round(next.Add(35 * time.Minute)); !same(got, ptr(next)) {
		t.Fatalf("the clock is right again: %s, want %s", show(got), show(ptr(next)))
	}
	// Saving the job starts it over.
	if _, err := w.pool.Exec(w.ctx, `UPDATE cron_jobs SET missed_run_at = NULL, updated_at = $2 WHERE id = $1`, job, w.now); err != nil {
		t.Fatal(err)
	}
	if got := round(next.Add(40 * time.Minute)); got != nil {
		t.Fatalf("after saving the job: %s", show(got))
	}

	// Missed again the day after, and the plugin goes off: cleared.
	third := next.Add(24 * time.Hour)
	round(third.Add(15 * time.Minute))
	if got := round(third.Add(20 * time.Minute)); !same(got, ptr(third)) {
		t.Fatalf("the third day: %s, want %s", show(got), show(ptr(third)))
	}
	w.on = false
	if got := round(third.Add(25 * time.Minute)); got != nil {
		t.Fatalf("plugin off: %s", show(got))
	}
	// On again: the two rounds start over.
	w.on = true
	if got := round(third.Add(30 * time.Minute)); got != nil {
		t.Fatalf("plugin on again, first round: %s", show(got))
	}
}

// TestMissedManagedClockGoesBack: the night the clock goes back, a managed
// job at 02:30 starts at one of the two 02:30's. Whichever it was, it ran.
func TestMissedManagedClockGoesBack(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2027, 10, 31, 0, 30, 0, 0, time.UTC).In(loc)  // 02:30 summer time
	second := time.Date(2027, 10, 31, 1, 30, 0, 0, time.UTC).In(loc) // 02:30 winter time
	w := newMissedWorld(t, first.Add(-12*time.Hour))
	cl := w.cluster("media")
	node := w.node("media1", &cl)
	var ran, idle uuid.UUID
	for name, id := range map[string]*uuid.UUID{"ran": &ran, "idle": &idle} {
		if err := w.pool.QueryRow(w.ctx, `INSERT INTO cron_jobs (cluster_id, name, schedule, run_on, command, alert, updated_at)
			VALUES ($1, $2, '30 2 * * *', 'all', '/bin/true', true, $3) RETURNING id`, cl, name, w.now).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	w.exec(`INSERT INTO cron_runs (id, job_id, node_id, revision, reason, result, started_at, ended_at, exit_code)
		VALUES (gen_random_uuid(), $1, $2, 1, 'schedule', 'ok', $3, $3, 0)`, ran, node, first.Add(time.Second))
	w.at(second.Add(30 * time.Minute))
	jobs, err := w.s.Jobs(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		switch {
		case j.ID == ran && j.MissedAt != nil:
			t.Errorf("the job that ran at the first 02:30: missed %s", show(j.MissedAt))
		case j.ID == idle && (j.MissedAt == nil || j.MissedAt.Format("15:04") != "02:30"):
			t.Errorf("the job that did not run: missed %s", show(j.MissedAt))
		}
	}
}
