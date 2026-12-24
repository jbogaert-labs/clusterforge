package meldcontext

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/journal"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

const (
	testLink    = "https://cf.example.com"
	webRunbook  = "Draaiboek: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek"
	nothingSeen = "Geen wijziging gezien in het half uur voor het probleem."
	heading     = "Kort voor het probleem veranderd:"
)

// world is a real database with the cluster Web (web-01 and web-02), the
// cluster Db (db-01) and the loose node solo. The alert of a test is at
// w.at, a minute before w.now, so something can happen after the alert.
type world struct {
	t                     *testing.T
	ctx                   context.Context
	pool                  *pgxpool.Pool
	q                     *store.Queries
	s                     *Service
	web, db               uuid.UUID
	web1, web2, db1, solo uuid.UUID
	now, at               time.Time
}

func newWorld(t *testing.T) *world {
	pool := storetest.DB(t)
	now := time.Now().UTC().Truncate(time.Second)
	w := &world{t: t, ctx: context.Background(), pool: pool, q: store.New(pool), now: now, at: now.Add(-time.Minute)}
	w.scan(&w.web, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'nginx', 'prod') RETURNING id`)
	w.scan(&w.db, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'Db', 'mariadb', 'prod') RETURNING id`)
	for _, n := range []struct {
		dst     *uuid.UUID
		host    string
		cluster *uuid.UUID
	}{{&w.web1, "web-01", &w.web}, {&w.web2, "web-02", &w.web}, {&w.db1, "db-01", &w.db}, {&w.solo, "solo", nil}} {
		w.scan(n.dst, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id`, n.host, n.cluster)
	}
	w.s = New(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.s.On = func() bool { return true }
	w.s.Now = func() time.Time { return w.now }
	w.s.Loc = time.UTC
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) scan(dst any, sql string, args ...any) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.ctx, sql, args...).Scan(dst); err != nil {
		w.t.Fatal(err)
	}
}

// event writes a line of the logbook at a moment in the past.
func (w *world) event(ts time.Time, subjectType, subjectID string, cluster *uuid.UUID, action string, payload map[string]any) {
	w.t.Helper()
	p, _ := json.Marshal(payload)
	w.exec(`INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		VALUES ($1, 'system', $2, $3, $4, $5, $6)`, ts, subjectType, subjectID, cluster, action, p)
}

// change writes a line of the journal of the agent of a node.
func (w *world) change(node uuid.UUID, cluster *uuid.UUID, ts time.Time, e journal.Entry) {
	w.t.Helper()
	e.NodeID, e.ClusterID, e.TS, e.Source = node, cluster, ts, journal.SourceAgent
	if err := journal.Record(w.ctx, w.q, e); err != nil {
		w.t.Fatal(err)
	}
}

func upgrade(pkg string) journal.Entry {
	return journal.Entry{Kind: journal.KindPackage, Subject: pkg, Action: "upgrade", From: "1.0", To: "1.1"}
}

// clock is a moment as a line shows it.
func clock(ts time.Time) string { return ts.UTC().Format("15:04") }

// unitAlert is the alert of a unit that keeps failing on a node.
func (w *world) unitAlert(node uuid.UUID, cluster *uuid.UUID) notify.Message {
	m := notify.Message{Key: "unit:" + node.String() + ":nginx.service", Event: "node.service_failed_long", Level: "warning",
		Title: "nginx.service", Node: node.String(), At: w.at}
	if cluster != nil {
		m.Cluster = cluster.String()
	}
	return m
}

func (w *world) lines(m notify.Message) []string {
	w.t.Helper()
	return w.s.Lines(w.ctx, m, testLink)
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

func TestLinesOfANode(t *testing.T) {
	w := newWorld(t)
	equal(t, "nothing changed", w.lines(w.unitAlert(w.web1, &w.web)), []string{nothingSeen, webRunbook})

	// Two packages of one update on the node itself, two files that changed
	// together on the other node of its cluster, and what does not count: a
	// change long before, one after the alert, and one on a node that has
	// nothing to do with it.
	w.change(w.web1, &w.web, w.at.Add(-10*time.Minute), upgrade("nginx"))
	w.change(w.web1, &w.web, w.at.Add(-10*time.Minute+20*time.Second), upgrade("libssl3"))
	w.change(w.web2, &w.web, w.at.Add(-8*time.Minute-30*time.Second), journal.Entry{Kind: journal.KindFile, Subject: "/etc/nginx/conf.d/web.conf", Action: "modified"})
	w.change(w.web2, &w.web, w.at.Add(-8*time.Minute), journal.Entry{Kind: journal.KindFile, Subject: "/etc/nginx/nginx.conf", Action: "modified"})
	w.change(w.web1, &w.web, w.at.Add(-50*time.Minute), upgrade("curl"))
	w.change(w.web1, &w.web, w.at.Add(20*time.Second), journal.Entry{Kind: journal.KindService, Subject: "nginx.service", Action: "restarted"})
	w.change(w.solo, nil, w.at.Add(-3*time.Minute), upgrade("bash"))
	equal(t, "the changes before the alert", w.lines(w.unitAlert(w.web1, &w.web)), []string{
		heading,
		clock(w.at.Add(-10*time.Minute+20*time.Second)) + " web-01: libssl3 bijgewerkt van 1.0 naar 1.1 (en 1 ander pakket)",
		clock(w.at.Add(-8*time.Minute)) + " web-02: /etc/nginx/nginx.conf aangepast (en 1 ander bestand)",
		webRunbook,
	})
	// The alert names the node; the cluster, and so the runbook, follow from it.
	bare := w.unitAlert(w.web1, nil)
	if got := w.lines(bare); len(got) != 4 || got[3] != webRunbook {
		t.Errorf("an alert that names only the node: %q", got)
	}

	// A node without a cluster has no runbook, and without the address of
	// ClusterForge there is no line with the runbook either.
	equal(t, "a node without a cluster", w.lines(w.unitAlert(w.solo, nil)),
		[]string{heading, clock(w.at.Add(-3*time.Minute)) + " solo: bash bijgewerkt van 1.0 naar 1.1"})
	got := w.s.Lines(w.ctx, w.unitAlert(w.web1, &w.web), "")
	if len(got) != 3 || got[0] != heading {
		t.Errorf("without an address: the changes without the runbook, got %q", got)
	}
}

// What changed between an earlier symptom on the same cluster and the alert
// still counts: the earlier symptom is another problem.
func TestLinesAfterAnEarlierSymptom(t *testing.T) {
	w := newWorld(t)
	w.event(w.at.Add(-10*time.Minute), "cluster", w.web.String(), &w.web, "cluster.status_changed",
		map[string]any{"name": "Web", "from": "healthy", "to": "degraded", "reason": "web-02 antwoordt traag"})
	w.change(w.web1, &w.web, w.at.Add(-5*time.Minute), journal.Entry{Kind: journal.KindService, Subject: "nginx.service", Action: "restarted"})
	equal(t, "a change after an earlier symptom", w.lines(w.unitAlert(w.web1, &w.web)),
		[]string{heading, clock(w.at.Add(-5*time.Minute)) + " web-01: nginx.service herstart", webRunbook})
}

// An alert of the monitoring names the cluster of its host and its problem;
// the node comes from the host of the problem.
func TestLinesOfAMonitoringProblem(t *testing.T) {
	w := newWorld(t)
	var host, problem uuid.UUID
	w.scan(&host, `INSERT INTO mon_hosts (node_id, name, kind) VALUES ($1, 'web-02', 'node') RETURNING id`, w.web2)
	w.scan(&problem, `INSERT INTO mon_problems (host_id, cluster_id, name, severity, opened_at) VALUES ($1, $2, 'nginx antwoordt niet', 4, $3) RETURNING id`,
		host, w.web, w.at)
	// The same change at the same moment on both nodes, the other node
	// first: only the node of the problem can put its own change on top.
	w.change(w.web1, &w.web, w.at.Add(-2*time.Minute), upgrade("nginx"))
	w.change(w.web2, &w.web, w.at.Add(-2*time.Minute), upgrade("nginx"))
	m := notify.Message{Key: "monitor:" + problem.String(), Event: "monitor.problem_opened", Level: "critical", Ref: problem.String(),
		Cluster: w.web.String(), At: w.at}
	when := clock(w.at.Add(-2 * time.Minute))
	equal(t, "a monitoring problem", w.lines(m), []string{heading,
		when + " web-02: nginx bijgewerkt van 1.0 naar 1.1", when + " web-01: nginx bijgewerkt van 1.0 naar 1.1", webRunbook})

	// A reminder stays short: the runbook only.
	m.Event, m.Again, m.Reminder = "monitor.problem_escalated", true, true
	equal(t, "a reminder", w.lines(m), []string{webRunbook})
	if got := w.s.Lines(w.ctx, m, ""); got != nil {
		t.Errorf("a reminder without an address has nothing to add, got %q", got)
	}

	// A problem of the cluster itself, without a host.
	var whole uuid.UUID
	w.scan(&whole, `INSERT INTO mon_problems (cluster_id, name, severity, opened_at) VALUES ($1, 'Web: te weinig nodes', 5, $2) RETURNING id`, w.web, w.at)
	m = notify.Message{Key: "monitor:" + whole.String(), Event: "monitor.problem_opened", Level: "critical", Ref: whole.String(),
		Cluster: w.web.String(), At: w.at}
	got := w.lines(m)
	if len(got) != 4 || got[0] != heading || got[3] != webRunbook {
		t.Errorf("a problem of a cluster names the changes on its nodes, got %q", got)
	}
}

// A next step of an alert action can be the first that someone hears of a
// problem, long after it opened: it names what changed before the problem
// opened, not what changed before the step.
func TestLinesOfALaterStep(t *testing.T) {
	w := newWorld(t)
	opened := w.at.Add(-40 * time.Minute)
	var host, problem uuid.UUID
	w.scan(&host, `INSERT INTO mon_hosts (node_id, name, kind) VALUES ($1, 'web-01', 'node') RETURNING id`, w.web1)
	w.scan(&problem, `INSERT INTO mon_problems (host_id, cluster_id, name, severity, opened_at) VALUES ($1, $2, 'nginx antwoordt niet', 4, $3) RETURNING id`,
		host, w.web, opened)
	w.change(w.web1, &w.web, opened.Add(-3*time.Minute), upgrade("nginx"))
	// A repair after the problem opened is an answer to it, not a cause.
	w.change(w.web1, &w.web, opened.Add(10*time.Minute), journal.Entry{Kind: journal.KindService, Subject: "nginx.service", Action: "restarted"})
	step := notify.Message{Key: "monitor:" + problem.String(), Event: "monitor.problem_escalated", Level: "critical", Ref: problem.String(),
		Cluster: w.web.String(), At: w.at, Again: true}
	want := []string{heading, clock(opened.Add(-3*time.Minute)) + " web-01: nginx bijgewerkt van 1.0 naar 1.1", webRunbook}
	equal(t, "a later step", w.lines(step), want)

	// A problem that was held back first alerts later than it opened.
	late := step
	late.Event, late.Again = "monitor.problem_opened", false
	equal(t, "a problem that alerts later than it opened", w.lines(late), want)

	// The same for a problem of the cluster itself, which has no host.
	var whole uuid.UUID
	w.scan(&whole, `INSERT INTO mon_problems (cluster_id, name, severity, opened_at) VALUES ($1, 'Web: te weinig nodes', 5, $2) RETURNING id`, w.web, opened)
	step.Key, step.Ref = "monitor:"+whole.String(), whole.String()
	equal(t, "a later step for a problem of a cluster", w.lines(step), want)
}

// An alert that says since when its problem lasts: the half hour is counted
// back from that start.
func TestLinesSince(t *testing.T) {
	w := newWorld(t)
	failed := w.at.Add(-time.Hour)
	w.change(w.web1, &w.web, failed.Add(-2*time.Minute), upgrade("nginx"))
	w.change(w.web1, &w.web, w.at.Add(-10*time.Minute), journal.Entry{Kind: journal.KindService, Subject: "nginx.service", Action: "restarted"})
	m := w.unitAlert(w.web1, &w.web)
	equal(t, "counted from the alert", w.lines(m),
		[]string{heading, clock(w.at.Add(-10*time.Minute)) + " web-01: nginx.service herstart", webRunbook})
	m.Since = failed
	equal(t, "counted from the start of the problem", w.lines(m),
		[]string{heading, clock(failed.Add(-2*time.Minute)) + " web-01: nginx bijgewerkt van 1.0 naar 1.1", webRunbook})
	// A start after the alert is no start.
	m.Since = w.at.Add(time.Hour)
	if got := w.lines(m); len(got) != 3 || !strings.Contains(got[1], "herstart") {
		t.Errorf("a start after the alert: %q", got)
	}
}

func TestLinesOfAnIncident(t *testing.T) {
	w := newWorld(t)
	incident := func(subjects ...store.UpsertIncidentSubjectParams) notify.Message {
		t.Helper()
		inc, err := w.q.CreateIncident(w.ctx, store.CreateIncidentParams{Title: "test", Severity: "high", StartedAt: w.at, DetectedAt: w.at.Add(5 * time.Second)})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range subjects {
			s.IncidentID, s.FirstStatus, s.WorstStatus, s.LastStatus, s.Since = inc.ID, "down", "down", "down", w.at
			if err := w.q.UpsertIncidentSubject(w.ctx, s); err != nil {
				t.Fatal(err)
			}
		}
		return notify.Message{Key: "incident:" + inc.ID.String(), Event: "incident.opened", Level: "critical", At: w.at.Add(5 * time.Second)}
	}
	w.change(w.web1, &w.web, w.at.Add(-6*time.Minute), upgrade("nginx"))
	line := clock(w.at.Add(-6*time.Minute)) + " web-01: nginx bijgewerkt van 1.0 naar 1.1"

	one := incident(store.UpsertIncidentSubjectParams{SubjectType: "cluster", SubjectID: w.web, Name: "Web"})
	equal(t, "an incident about one cluster", w.lines(one), []string{heading, line, webRunbook})

	// Worse later: with the notifications set to the worst incidents only,
	// this can be the first alert about it, so it names the changes too.
	one.Event, one.At = "incident.escalated", w.at.Add(45*time.Second)
	equal(t, "an incident that got worse", w.lines(one), []string{heading, line, webRunbook})

	// Two clusters: there is no single runbook to name.
	two := incident(store.UpsertIncidentSubjectParams{SubjectType: "node", SubjectID: w.web1, Name: "web-01", ClusterID: &w.web},
		store.UpsertIncidentSubjectParams{SubjectType: "cluster", SubjectID: w.db, Name: "Db"})
	equal(t, "an incident about two clusters", w.lines(two), []string{heading, line})

	// An incident that is gone says nothing.
	if got := w.lines(notify.Message{Key: "incident:" + uuid.NewString(), Event: "incident.opened", Level: "critical", At: w.at}); got != nil {
		t.Errorf("an unknown incident: %q", got)
	}
}

func TestLinesSaysNothing(t *testing.T) {
	w := newWorld(t)
	w.change(w.web1, &w.web, w.at.Add(-5*time.Minute), upgrade("nginx"))
	base := w.unitAlert(w.web1, &w.web)
	if got := w.lines(base); len(got) != 3 {
		t.Fatalf("the alert itself gets its lines, got %q", got)
	}
	for name, change := range map[string]func(m *notify.Message){
		"the end of a problem":             func(m *notify.Message) { m.Resolve = true },
		"an acknowledgement":               func(m *notify.Message) { m.Level = "info" },
		"a message without a key":          func(m *notify.Message) { m.Key = "" },
		"no node and no cluster":           func(m *notify.Message) { m.Node, m.Cluster = "", "" },
		"a node and cluster that are gone": func(m *notify.Message) { m.Node, m.Cluster = uuid.NewString(), uuid.NewString() },
	} {
		m := base
		change(&m)
		if got := w.lines(m); got != nil {
			t.Errorf("%s: %q", name, got)
		}
	}
	w.s.On = func() bool { return false }
	if got := w.lines(base); got != nil {
		t.Errorf("with the plugin off: %q", got)
	}
	w.s.On = nil
	if got := w.lines(base); got != nil {
		t.Errorf("without the plugin: %q", got)
	}

	// A node that is gone leaves its cluster.
	w.s.On = func() bool { return true }
	m := base
	m.Node = uuid.NewString()
	if got := w.lines(m); len(got) != 3 || !strings.Contains(got[1], "web-01: nginx") {
		t.Errorf("a node that is gone: the changes in its cluster, got %q", got)
	}
}

// In a storm of alerts only the first of a minute get their changes looked
// up; the rest still names the runbook.
func TestLinesInAStorm(t *testing.T) {
	w := newWorld(t)
	w.change(w.web1, &w.web, w.at.Add(-5*time.Minute), upgrade("nginx"))
	m := w.unitAlert(w.web1, &w.web)
	for i := range perMinute {
		if got := w.lines(m); len(got) != 3 {
			t.Fatalf("alert %d of the minute: %q", i+1, got)
		}
	}
	equal(t, "one more in the same minute", w.lines(m), []string{webRunbook})
	// A reminder costs no lookup, so it does not use up the minute either.
	w.now = w.now.Add(61 * time.Second)
	again := m
	again.Again, again.Reminder = true, true
	for range perMinute + 1 {
		w.lines(again)
	}
	if got := w.lines(m); len(got) != 3 {
		t.Errorf("a minute later: %q", got)
	}
}

// A lookup that runs out of time leaves the alert as it is, and the alerts
// of the next minute are not held up by the same slow database.
func TestLinesOutOfTime(t *testing.T) {
	w := newWorld(t)
	w.change(w.web1, &w.web, w.at.Add(-5*time.Minute), upgrade("nginx"))
	m := w.unitAlert(w.web1, &w.web)
	w.s.Timeout = time.Nanosecond
	if got := w.lines(m); got != nil {
		t.Fatalf("out of time: %q", got)
	}
	w.s.Timeout = 0
	if got := w.lines(m); got != nil {
		t.Errorf("in the minute after: %q", got)
	}
	w.now = w.now.Add(pause)
	if got := w.lines(m); len(got) != 3 {
		t.Errorf("a minute later: %q", got)
	}
}
