package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWeekBounds(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 30, 18, 0, 0, 0, loc) // maandag
	from, to, err := weekBounds("", now, loc)
	if err != nil || from != time.Date(2026, 11, 23, 0, 0, 0, 0, loc) || to != time.Date(2026, 11, 30, 0, 0, 0, 0, loc) {
		t.Fatalf("vorige week: %v %v %v", from, to, err)
	}
	from, _, _ = weekBounds("2026-11-29", now, loc) // zondag
	if from != time.Date(2026, 11, 23, 0, 0, 0, 0, loc) {
		t.Fatalf("zondag: %v", from)
	}
	if _, _, err := weekBounds("gisteren", now, loc); err == nil {
		t.Fatal("ongeldige datum aanvaard")
	}
}

func TestClusterUptime(t *testing.T) {
	from := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 7)
	h := func(n int) time.Time { return from.Add(time.Duration(n) * time.Hour) }
	down, degraded, n := clusterUptime(from, to, "healthy", []statusChange{
		{At: h(-5), From: "healthy", To: "down"}, // ervoor: telt niet
		{At: h(10), From: "healthy", To: "down"},
		{At: h(12), From: "down", To: "degraded"},
		{At: h(13), From: "degraded", To: "healthy"},
		{At: h(20), From: "healthy", To: "down"},
		{At: h(21), From: "down", To: "down"},
		{At: h(22), From: "down", To: "healthy"},
	})
	if down != 4*time.Hour || degraded != time.Hour || n != 2 {
		t.Fatalf("down %v degraded %v outages %d", down, degraded, n)
	}
	down, _, n = clusterUptime(from, to, "down", nil)
	if down != 7*24*time.Hour || n != 1 {
		t.Fatalf("de hele week plat: %v %d", down, n)
	}
}

func TestWeekReportEndpoint(t *testing.T) {
	e, c := adminClient(t)
	_, _, _, _, _ = deployWebPVE(t, e, c)
	if s, _, _ := c.get("/api/v1/week-report?week=nope"); s != http.StatusBadRequest {
		t.Fatalf("ongeldig: %d", s)
	}
	// Backlog 33: een nieuwe bevinding van deze week en een opgeloste.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO security_findings (kind, subject, key, severity, title, summary, fix, detail, first_seen, last_seen)
		VALUES ('netwerk', 'ip:10.0.0.9', 'a', 'hoog', 'Telnet staat open', '', '', '{}', now(), now()),
		       ('netwerk', 'ip:10.0.0.9', 'b', 'laag', 'Oud', '', '', '{}', now() - interval '30 days', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE security_findings SET status = 'opgelost', resolved_at = now() WHERE key = 'b'`); err != nil {
		t.Fatal(err)
	}
	// Backlog 73: een wegzetting en een herinnering voor twee regels.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('user', 'attention', 'drift', 'attention.snoozed', '{"title":"Afwijking op web1","reason":"bewust","days":1}'),
		('system', 'attention', 'remind', 'attention.reminded', '{"count":2,"hours":4}')`); err != nil {
		t.Fatal(err)
	}
	// Backlog 80: de kop van de logboekketen.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO event_seals (event_id, digest, hash) VALUES (1, '\x00', '\xabcd')`); err != nil {
		t.Fatal(err)
	}
	week := time.Now().Format("2006-01-02")
	s, _, body := c.get("/api/v1/week-report?week=" + week)
	if s != http.StatusOK {
		t.Fatalf("rapport: %d %s", s, body)
	}
	var out weekReportOut
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Complete || len(out.Weeks) != 12 || len(out.Uptime) != 1 || out.Uptime[0].Percent <= 0 {
		t.Fatalf("rapport: %+v", out)
	}
	if sec := out.Security; sec.New != 1 || sec.High != 1 || sec.Resolved != 1 || len(sec.Top) != 1 || sec.Top[0].Title != "Telnet staat open" || sec.Top[0].Detail != "10.0.0.9 · hoog" {
		t.Fatalf("beveiliging: %+v", sec)
	}
	// Backlog 47: de cluster bestond de week ervoor nog niet.
	if cmp := out.Compare; cmp == nil || cmp.This.SecurityNew != 1 || cmp.This.SecurityResolved != 1 || cmp.Previous.SecurityNew != 0 ||
		cmp.Previous.UptimeAvg != -1 || cmp.This.UptimeAvg <= 0 {
		t.Fatalf("vergelijking: %+v", out.Compare)
	}
	if out.Chain.Head != "abcd" || out.Chain.Seq == 0 {
		t.Fatalf("keten: %+v", out.Chain)
	}
	if a := out.Attention; a.Snoozed != 1 || a.Reminded != 2 || len(a.Lines) != 1 || a.Lines[0].Title != "Afwijking op web1" || a.Lines[0].Detail != "bewust" {
		t.Fatalf("aandacht: %+v", a)
	}
	if out.Capacity == nil || out.CapacityWeeks != 4 {
		t.Fatalf("capaciteit: %+v %d", out.Capacity, out.CapacityWeeks)
	}
	if s, _, _ := c.get("/api/v1/week-report"); s != http.StatusOK {
		t.Fatalf("vorige week: %d", s)
	}
	// Backlog 59: als CSV.
	s, h, csvBody := c.get("/api/v1/week-report?format=csv&week=" + week)
	if s != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.Contains(h.Get("Content-Disposition"), "weekrapport-") ||
		!strings.HasPrefix(csvBody, "\ufeffonderdeel;naam;waarde;eenheid;toelichting\n") || !strings.Contains(csvBody, "beveiliging;nieuw;1;;") || !strings.Contains(csvBody, "wat moet ik doen;herinneringen;2;;") {
		t.Fatalf("csv: %d %v\n%s", s, h, csvBody)
	}
}

func TestWeeklySummary(t *testing.T) {
	rep := weekReportOut{From: time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local),
		Uptime:  []weekUptime{{Name: "Web", Percent: 100}, {Name: "Media", Percent: 99.5, Outages: 1, DownSeconds: 3000}},
		Updates: weekUpdatesOut{Succeeded: 12, Failed: []weekLine{{Title: "x"}}, PendingNodes: 2, PendingTotal: 9, PendingSecurity: 3},
		Backups: weekBackupsOut{Made: 40, VerifyPass: 5},
	}
	w := weeklySummary(rep)
	want := []string{
		"Uptime: 1 van 2 clusters met uitval (Media 99.50 %).",
		"Updates: 12 gelukt, 1 mislukt; nu 2 nodes met 9 updates (3 beveiliging).",
		"Back-ups: 40 gemaakt; controles 5 goed, 0 waarschuwing, 0 mislukt.",
		"Schijven: geen boven 75 %.",
	}
	if w.Week != "2026-11-23" || !w.Problems || strings.Join(w.Lines, "|") != strings.Join(want, "|") {
		t.Fatalf("%+v", w)
	}
}

func TestWeeklySummaryCapacitySecurity(t *testing.T) {
	rep := weekReportOut{From: time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local), CapacityWeeks: 4,
		Capacity: []weekCapacity{{Label: "i9", Kind: "memory", DaysLeft: 9.6}},
		Security: weekSecurityOut{New: 3, High: 1, Resolved: 2, Open: 7}}
	w := weeklySummary(rep)
	if !w.Problems || len(w.Lines) != 6 || w.Lines[4] != "Capaciteit: vol binnen 4 weken: i9 over 10 dagen." ||
		w.Lines[5] != "Beveiliging: 3 nieuwe bevindingen (0 kritiek, 1 hoog), 2 opgelost; nu 7 open." {
		t.Fatalf("%q", w.Lines)
	}
}

func TestWeekTotalsOf(t *testing.T) {
	r := weekReportOut{Uptime: []weekUptime{{Percent: 100}, {Percent: 98, Outages: 2, DownSeconds: 600}}}
	r.Updates.Succeeded = 5
	r.Updates.Failed = []weekLine{{}}
	r.Backups.Made, r.Backups.VerifyFailed = 7, 1
	got := weekTotalsOf(&r)
	want := weekTotals{UptimeAvg: 99, Outages: 2, DownSeconds: 600, UpdatesOK: 5, UpdatesFailed: 1, BackupsMade: 7, VerifyFailed: 1}
	if got != want {
		t.Fatalf("%+v", got)
	}
	if weekTotalsOf(&weekReportOut{}).UptimeAvg != -1 {
		t.Fatal("zonder clusters: -1")
	}
}

func TestWeekReportCSVCells(t *testing.T) {
	r := weekReportOut{From: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
		Uptime: []weekUptime{{Name: "=Web", Percent: 99.5}}}
	got := string(weekReportCSV(r, time.UTC))
	for _, want := range []string{"week;van;2026-11-23;;", "week;tot;2026-11-29;;", "uptime;'=Web;99,500;%;"} {
		if !strings.Contains(got, want) {
			t.Errorf("mist %q in\n%s", want, got)
		}
	}
}

// Backlog 180: per cluster de laatste back-upcontrole, ook van voor de week.
func TestWeekVerifyClusters(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var a, b string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('a', 'Alfa', 'generic', 'prod') RETURNING id`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('b', 'Beta', 'generic', 'lab') RETURNING id`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_runs (kind, cluster_id, definition, result, created_at, finished_at) VALUES
		('backup.verify', $1, '{}', 'fail', now() - interval '60 days', now() - interval '60 days'),
		('backup.verify', $2, '{}', 'fail', now() - interval '9 days', now() - interval '9 days'),
		('backup.verify', $2, '{}', 'pass', now() - interval '2 days', now() - interval '2 days'),
		('dr.rehearsal', $2, '{}', 'fail', now() - interval '1 days', now() - interval '1 days')`, a, b); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	if err := e.api.weekVerifyClusters(ctx, time.Now(), &out); err != nil {
		t.Fatal(err)
	}
	c := out.Backups.Clusters
	if len(c) != 2 || c[0].Name != "Alfa" || !c[0].Old || c[0].Result != "fail" || c[1].Name != "Beta" || c[1].Old || c[1].Result != "pass" {
		t.Fatalf("%+v", c)
	}
}

// Backlog 187: Zabbix-problemen van de week.
func TestWeekReportZabbix(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'node', 'a', 'zabbix.problem_started', '{"eventid": "1", "severity": 4, "name": "Schijf vol", "host": "db1"}'),
		('system', 'node', 'b', 'zabbix.problem_started', '{"eventid": "1", "severity": 4, "name": "Schijf vol", "host": "db2"}'),
		('system', 'node', 'a', 'zabbix.problem_started', '{"eventid": "2", "severity": 5, "name": "Weg", "host": "web1"}'),
		('system', 'node', 'a', 'zabbix.problem_resolved', '{"eventid": "1", "name": "Schijf vol", "host": "db1", "duration_s": 600}'),
		('system', 'node', 'b', 'zabbix.problem_resolved', '{"eventid": "1", "name": "Schijf vol", "host": "db2", "duration_s": 600}'),
		('system', 'node', 'a', 'zabbix.problem_resolved', '{"eventid": "2", "name": "Weg", "host": "web1", "duration_s": 7200}')`); err != nil {
		t.Fatal(err)
	}
	out := weekReportOut{Zabbix: weekZabbix{Started: map[string]int{}}}
	now := time.Now()
	if err := e.api.weekReportZabbix(ctx, now.Add(-time.Hour), now.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	z := out.Zabbix
	if z.Started["high"] != 1 || z.Started["disaster"] != 1 || z.Resolved != 2 || len(z.Longest) != 2 ||
		z.Longest[0].Title != "Weg op web1" || z.Longest[0].Detail != "duurde 2 uur" {
		t.Fatalf("%+v", z)
	}
}

// Backlog 188: per cluster de laatste failovertest.
func TestWeekFailoverTests(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var a string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('a', 'Alfa', 'generic', 'prod') RETURNING id`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_runs (kind, cluster_id, definition, result, created_at, finished_at) VALUES
		('failover.test', $1, '{}', 'pass', now() - interval '50 days', now() - interval '50 days'),
		('backup.verify', $1, '{}', 'fail', now() - interval '1 day', now() - interval '1 day')`, a); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	from, to, err := weekBounds("", now, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := e.api.weekReport(ctx, from, to, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.FailoverTests) != 1 || rep.FailoverTests[0].Result != "pass" || !rep.FailoverTests[0].Old {
		t.Fatalf("%+v", rep.FailoverTests)
	}
}

// Backlog 298: Toepassen en mislukte snapshots in het weekrapport en de
// weekmelding.
func TestWeekReportRollouts(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'healthy') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, error, created_at, finished_at) VALUES
		('cluster.apply', 'Toepassen', 'succeeded', $1, '', now(), now()),
		('cluster.apply', 'Toepassen', 'failed', $1, 'node web02: stap faalde', now(), now()),
		('cluster.apply', 'Toepassen', 'succeeded', $1, '', now() - interval '20 days', now()),
		('command.run', 'Iets', 'failed', $1, 'x', now(), now())`, cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'cluster', $1, 'cluster.apply_snapshot_failed', '{}')`, cid); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	now := time.Now()
	if err := e.api.weekReportRollouts(ctx, now.Add(-7*24*time.Hour), now.Add(time.Minute), &out); err != nil {
		t.Fatal(err)
	}
	ro := out.Rollouts
	if ro.Total != 2 || ro.Succeeded != 1 || ro.Failed != 1 || ro.Clusters != 1 || ro.SnapshotFailed != 1 || len(ro.Lines) != 1 ||
		ro.Lines[0].Title != "Toepassen op Media mislukte" || ro.Lines[0].Detail != "node web02: stap faalde" {
		t.Fatalf("%+v", ro)
	}
	w := weeklySummary(out)
	if !w.Problems || !strings.Contains(strings.Join(w.Lines, "\n"), "Toepassen: 2 keer op 1 clusters, 1 gelukt, 1 mislukt; 0 snapshots vooraf, 1 mislukt.") {
		t.Fatalf("weekmelding: %+v", w)
	}
	// Backlog 323: per cluster de mislukte.
	if len(ro.FailedByCluster) != 1 || ro.FailedByCluster[0] != (weekRolloutCluster{Cluster: "Media", Failed: 1, Total: 2}) {
		t.Fatalf("per cluster: %+v", ro.FailedByCluster)
	}
	if csv := string(weekReportCSV(out, time.Local)); !strings.Contains(csv, "toepassen") || !strings.Contains(csv, "mislukt op Media") {
		t.Fatalf("csv: %s", csv)
	}
}

// Backlog 309: beheerders zonder 2FA in het weekrapport en de weekmelding.
func TestWeekReportAdmins2FA(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE users SET totp_enabled_at = now()`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('bea', 'x', 'admin'), ('kijk', 'x', 'viewer')`); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	if err := e.api.weekReportAdmins2FA(ctx, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.AdminsNo2FA) != 1 || out.AdminsNo2FA[0] != "bea" {
		t.Fatalf("%v", out.AdminsNo2FA)
	}
	w := weeklySummary(out)
	if !w.Problems || !strings.Contains(strings.Join(w.Lines, "\n"), "2FA: 1 beheerder zonder tweestapsverificatie (bea).") {
		t.Fatalf("%+v", w)
	}
}

// Backlog 331: logins met het break-glass-account in de week.
func TestWeekReportBreakGlass(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload) VALUES
		(now() - interval '1 hour', 'system', 'user', 'x', 'auth.break_glass_login', '{"username": "nood", "ip": "192.168.90.5"}'),
		(now() - interval '30 days', 'system', 'user', 'x', 'auth.break_glass_login', '{"username": "nood", "ip": "1.2.3.4"}')`); err != nil {
		t.Fatal(err)
	}
	out := weekReportOut{BreakGlass: []weekLine{}}
	if err := e.api.weekReportBreakGlass(ctx, time.Now().Add(-7*24*time.Hour), time.Now(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.BreakGlass) != 1 || out.BreakGlass[0].Title != "Break-glass gebruikt: nood" || out.BreakGlass[0].Detail != "vanaf 192.168.90.5" {
		t.Fatalf("%+v", out.BreakGlass)
	}
	w := weeklySummary(out)
	if !w.Problems || !strings.Contains(strings.Join(w.Lines, "\n"), "Break-glass: 1 login met het noodaccount.") {
		t.Fatalf("%+v", w)
	}
}

// Backlog 337: wijzigingen aan accounts in de week.
func TestWeekReportAccounts(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	if s := c.do("POST", "/api/v1/auth/accounts", map[string]any{"username": "nieuw", "role": "viewer", "password": "een-lang-wachtwoord"}, nil); s != 201 {
		t.Fatalf("aanmaken: %d", s)
	}
	out := weekReportOut{Accounts: []weekLine{}}
	now := time.Now()
	if err := e.api.weekReportAccounts(ctx, now.Add(-24*time.Hour), now.Add(time.Minute), &out); err != nil {
		t.Fatal(err)
	}
	// De nieuwste eerst; de beheerder van de test zelf staat er ook in.
	if len(out.Accounts) != 2 || out.Accounts[0].Title != "Gebruiker nieuw aangemaakt als kijker" || out.Accounts[0].Detail != "door admin" {
		t.Fatalf("%+v", out.Accounts)
	}
	w := weeklySummary(out)
	if !strings.Contains(strings.Join(w.Lines, "\n"), "Accounts: 2 wijzigingen") {
		t.Fatalf("%+v", w)
	}
}

// Backlog 350: een break-glass-account zonder login in 90 dagen staat in de
// weekmelding.
func TestWeekReportBreakGlassUntested(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE users SET break_glass = true, created_at = now() - interval '200 days' WHERE username = 'admin'`); err != nil {
		t.Fatal(err)
	}
	out := weekReportOut{BreakGlass: []weekLine{}, BreakGlassUntested: []string{}}
	if err := e.api.weekReportBreakGlass(ctx, time.Now().Add(-7*24*time.Hour), time.Now(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.BreakGlassUntested) != 1 || out.BreakGlassUntested[0] != "admin" {
		t.Fatalf("%+v", out.BreakGlassUntested)
	}
	w := weeklySummary(out)
	if !w.Problems || !strings.Contains(strings.Join(w.Lines, "\n"), "Break-glass: 1 account al 90 dagen niet getest (admin).") {
		t.Fatalf("%+v", w)
	}
	// Een recente login telt als test.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
		SELECT now() - interval '10 days', 'system', 'user', id::text, 'auth.break_glass_login', '{}' FROM users WHERE username = 'admin'`); err != nil {
		t.Fatal(err)
	}
	out = weekReportOut{BreakGlass: []weekLine{}, BreakGlassUntested: []string{}}
	if err := e.api.weekReportBreakGlass(ctx, time.Now().Add(-7*24*time.Hour), time.Now(), &out); err != nil || len(out.BreakGlassUntested) != 0 {
		t.Fatalf("%v %+v", err, out.BreakGlassUntested)
	}
}

// Backlog 353: gemiddelde en langste duur van Toepassen per cluster.
func TestWeekReportRolloutDurations(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('du', 'Du', 'generic', 'lab') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, error, created_at, started_at, finished_at) VALUES
		('cluster.apply', 'T', 'succeeded', $1, '', now() - interval '1 hour', now() - interval '1 hour', now() - interval '1 hour' + interval '60 seconds'),
		('cluster.apply', 'T', 'succeeded', $1, '', now() - interval '2 hours', now() - interval '2 hours', now() - interval '2 hours' + interval '180 seconds'),
		('cluster.apply', 'T', 'failed', $1, 'x', now() - interval '3 hours', now() - interval '3 hours', now() - interval '3 hours' + interval '900 seconds')`, cid); err != nil {
		t.Fatal(err)
	}
	out := weekReportOut{}
	out.Rollouts.Lines, out.Rollouts.FailedByCluster, out.Rollouts.Durations = []weekLine{}, []weekRolloutCluster{}, []weekRolloutDuration{}
	now := time.Now()
	if err := e.api.weekReportRollouts(ctx, now.Add(-7*24*time.Hour), now.Add(time.Minute), &out); err != nil {
		t.Fatal(err)
	}
	d := out.Rollouts.Durations
	if len(d) != 1 || d[0].Cluster != "Du" || d[0].Count != 2 || d[0].AvgSeconds != 120 || d[0].MaxSeconds != 180 {
		t.Fatalf("%+v", d)
	}
}

// Backlog 361: het zelfherstel van MariaDB per cluster in de week.
func TestWeekReportDBStuck(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('zw', 'Zabbix', 'generic', 'prod') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload) VALUES
		(now() - interval '2 hours', 'system', 'node', 'x', $1, 'cluster.database_stuck', '{}'),
		(now() - interval '2 hours', 'system', 'node', 'x', $1, 'cluster.database_stuck_killed', '{}'),
		(now() - interval '1 hour', 'system', 'node', 'x', $1, 'cluster.database_stuck', '{}'),
		(now() - interval '1 hour', 'system', 'node', 'x', $1, 'cluster.database_stuck_alarm', '{}'),
		(now() - interval '20 days', 'system', 'node', 'x', $1, 'cluster.database_stuck', '{}')`, cid); err != nil {
		t.Fatal(err)
	}
	out := weekReportOut{DBStuck: []weekDBStuck{}}
	now := time.Now()
	if err := e.api.weekReportDBStuck(ctx, now.Add(-7*24*time.Hour), now.Add(time.Minute), &out); err != nil {
		t.Fatal(err)
	}
	d := out.DBStuck
	if len(d) != 1 || d[0] != (weekDBStuck{Cluster: "Zabbix", Detected: 2, Killed: 1, Alarms: 1}) {
		t.Fatalf("%+v", d)
	}
}
