package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/backups"
	"github.com/Jonasz1996/clusterforge/internal/failover"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
)

// Wekelijks rapport (backlog 2): uptime, updates, back-ups
// en schijven van één week (maandag tot maandag) op één afdrukbare pagina.
// "Deze week" op de startpagina is een werklijst van wat openstaat; dit
// rapport zegt in cijfers hoe de week verliep. Alleen lezen.

type weekUptime struct {
	ClusterID uuid.UUID `json:"cluster_id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Env       string    `json:"env"`
	// Percent is de tijd dat het cluster niet plat lag, in procent.
	Percent         float64 `json:"percent"`
	DownSeconds     int64   `json:"down_seconds"`
	DegradedSeconds int64   `json:"degraded_seconds"`
	Outages         int     `json:"outages"`
	Status          string  `json:"status"`
}

type weekUpdatesOut struct {
	Succeeded int        `json:"succeeded"`
	Failed    []weekLine `json:"failed"`
	// Nu nog klaar om te installeren.
	PendingNodes    int      `json:"pending_nodes"`
	PendingTotal    int      `json:"pending_total"`
	PendingSecurity int      `json:"pending_security"`
	Reboot          []string `json:"reboot"`
	// Snapshots (backlog 154): update-snapshots die nu nog bestaan, en
	// hoeveel daarvan ouder zijn dan de grens van Wat moet ik doen.
	Snapshots    int `json:"snapshots"`
	SnapshotsOld int `json:"snapshots_old"`
}

type weekBackupsOut struct {
	// Made is het aantal back-ups in Proxmox met een tijd in de week.
	Made      int   `json:"made"`
	MadeBytes int64 `json:"made_bytes"`
	// Controles en herstelrepetities in de week.
	VerifyPass    int        `json:"verify_pass"`
	VerifyWarning int        `json:"verify_warning"`
	VerifyFailed  int        `json:"verify_failed"`
	Fresh         int        `json:"fresh"`
	Problems      []weekLine `json:"problems"`
	// Clusters (backlog 180): per cluster de laatste back-upcontrole, ook
	// van voor de week; Old als ze ouder is dan weekVerifyOld.
	Clusters []weekVerifyCluster `json:"clusters"`
}

type weekVerifyCluster struct {
	ClusterID uuid.UUID `json:"cluster_id"`
	Name      string    `json:"name"`
	Result    string    `json:"result"`
	At        time.Time `json:"at"`
	Old       bool      `json:"old"`
}

// weekVerifyOld is vanaf wanneer de laatste back-upcontrole van een cluster
// te oud is: vijf weken.
const weekVerifyOld = 35 * 24 * time.Hour

type weekDisk struct {
	Kind    string  `json:"kind"` // node, storage, ssd
	Name    string  `json:"name"`
	Where   string  `json:"where,omitempty"`
	Percent float64 `json:"percent"`
	Detail  string  `json:"detail,omitempty"`
	Href    string  `json:"href,omitempty"`
}

type weekReportOut struct {
	From        time.Time      `json:"from"`
	To          time.Time      `json:"to"`
	Complete    bool           `json:"complete"`
	GeneratedAt time.Time      `json:"generated_at"`
	Uptime      []weekUptime   `json:"uptime"`
	Updates     weekUpdatesOut `json:"updates"`
	Backups     weekBackupsOut `json:"backups"`
	Disks       []weekDisk     `json:"disks"`
	// Capacity (backlog 33): wat volgens de trend binnen de drempel vol
	// zit (schijven en geheugen), de stand van nu.
	Capacity      []weekCapacity `json:"capacity"`
	CapacityWeeks int            `json:"capacity_weeks"`
	// Security (backlog 33): bevindingen die in de week opdoken of
	// opgelost werden.
	Security weekSecurityOut `json:"security"`
	// Weeks zijn de maandagen van de laatste 12 weken, nieuwste eerst.
	Weeks []string `json:"weeks"`
	// Compare (backlog 47): de kerncijfers naast die van de week ervoor.
	Compare *weekCompare `json:"compare,omitempty"`
	// Attention (backlog 73): wat in Wat moet ik doen weggezet werd en
	// waarvoor een herinnering ging.
	Attention weekAttentionOut `json:"attention"`
	// Chain (backlog 80): de kop van de hashketen over het logboek nu.
	Chain weekChain `json:"chain"`
	// API (backlog 98): gebruik per API-token in de week.
	API []weekAPIToken `json:"api"`
	// Logins (backlog 144): per gebruiker de logins van de week, mislukte
	// pogingen op zijn naam en logins vanaf een nieuw adres.
	Logins []weekLogin `json:"logins"`
	// LoginBlocks (backlog 179): blokkades van inloggen in de week, per
	// gebruikersnaam of IP, de meeste eerst (max. 10).
	LoginBlocks weekLoginBlocks `json:"login_blocks"`
	// Zabbix (backlog 187): problemen op nodes van ClusterForge die in de
	// week begonnen, per ernst, en de langste die opgelost werden.
	Zabbix weekZabbix `json:"zabbix"`
	// FailoverTests (backlog 188): per cluster de laatste failovertest,
	// zoals Backups.Clusters.
	FailoverTests []weekVerifyCluster `json:"failover_tests"`
	// Rollouts (backlog 298): de keren Toepassen in de week, met de
	// snapshots vooraf en de mislukte snapshots.
	Rollouts weekRollouts `json:"rollouts"`
	// AdminsNo2FA (backlog 309): actieve beheerders zonder 2FA, de stand nu.
	AdminsNo2FA []string `json:"admins_no_2fa"`
	// BreakGlass (backlog 331): elke login met een break-glass-account in
	// de week, de nieuwste eerst.
	BreakGlass []weekLine `json:"break_glass"`
	// BreakGlassUntested (backlog 350): actieve break-glass-accounts zonder
	// login in de laatste 90 dagen, de stand nu.
	BreakGlassUntested []string `json:"break_glass_untested"`
	// Accounts (backlog 337): wat er in de week aan accounts veranderde
	// (aangemaakt, rol, herstel, uit en aan, break-glass), de nieuwste
	// eerst, met wie het deed.
	Accounts []weekLine `json:"accounts"`
	// DBStuck (backlog 361): per cluster hoe vaak een MariaDB vastzat en wat
	// het zelfherstel deed in de week, de meeste eerst.
	DBStuck []weekDBStuck `json:"db_stuck"`
}

type weekDBStuck struct {
	Cluster        string `json:"cluster"`
	Detected       int    `json:"detected"`
	Killed         int    `json:"killed"`
	Restarted      int    `json:"restarted"`
	Alarms         int    `json:"alarms"`
	UpgradesFailed int    `json:"upgrades_failed"`
}

type weekRollouts struct {
	Total          int `json:"total"`
	Succeeded      int `json:"succeeded"`
	Failed         int `json:"failed"`
	Clusters       int `json:"clusters"`
	Snapshots      int `json:"snapshots"`
	SnapshotFailed int `json:"snapshot_failed"`
	// Lines: de mislukte Toepassen, de nieuwste eerst (max. 10).
	Lines []weekLine `json:"lines"`
	// FailedByCluster (backlog 323): de clusters met de meeste mislukte
	// Toepassen in de week (top 5).
	FailedByCluster []weekRolloutCluster `json:"failed_by_cluster"`
	// Durations (backlog 353): per cluster de gemiddelde en langste duur
	// van de geslaagde Toepassen in de week, de langste eerst (top 5).
	Durations []weekRolloutDuration `json:"durations"`
}

type weekRolloutDuration struct {
	Cluster    string  `json:"cluster"`
	Count      int     `json:"count"`
	AvgSeconds float64 `json:"avg_seconds"`
	MaxSeconds float64 `json:"max_seconds"`
}

type weekRolloutCluster struct {
	Cluster string `json:"cluster"`
	Failed  int    `json:"failed"`
	Total   int    `json:"total"`
}

type weekZabbix struct {
	// Started per ernst: disaster, high, average, warning, info,
	// not_classified; elk probleem één keer, ook op meer nodes.
	Started  map[string]int `json:"started"`
	Resolved int            `json:"resolved"`
	// Longest: de vijf langste opgeloste, met hun duur in Detail.
	Longest []weekLine `json:"longest"`
}

type weekLoginBlocks struct {
	Total  int              `json:"total"`
	ByUser int              `json:"by_user"`
	ByIP   int              `json:"by_ip"`
	Top    []weekBlockedKey `json:"top"`
}

type weekBlockedKey struct {
	Kind  string `json:"kind"` // user of ip
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type weekLogin struct {
	Username string `json:"username"`
	Logins   int    `json:"logins"`
	Failed   int    `json:"failed"`
	// NewIPs: logins vanaf een nog onbekend adres, de eerste niet meegeteld.
	NewIPs int `json:"new_ips"`
	// IPs zijn die nieuwe adressen, hoogstens 5.
	IPs []string `json:"ips"`
}

type weekAPIToken struct {
	Name string `json:"name"`
	// Kind: "api" of "import" (importsleutel, backlog 119).
	Kind     string `json:"kind"`
	Requests int64  `json:"requests"`
	// NewIPs: keren dat het token vanaf een nieuw adres kwam (backlog 95).
	NewIPs int `json:"new_ips"`
	// LimitedHours: uren waarin het token geremd werd (backlog 74).
	LimitedHours int  `json:"limited_hours"`
	Revoked      bool `json:"revoked"`
}

type weekChain struct {
	Head string `json:"head"`
	Seq  int64  `json:"seq"`
}

type weekAttentionOut struct {
	Snoozed  int `json:"snoozed"`
	Reminded int `json:"reminded"`
	// Lines: de wegzettingen met hun reden, de nieuwste eerst (max. 10).
	Lines []weekLine `json:"lines"`
}

// weekTotals zijn de kerncijfers van één week om te vergelijken.
type weekTotals struct {
	// UptimeAvg is het gemiddelde van de clusters; -1 zonder clusters.
	UptimeAvg        float64 `json:"uptime_avg"`
	Outages          int     `json:"outages"`
	DownSeconds      int64   `json:"down_seconds"`
	UpdatesOK        int     `json:"updates_ok"`
	UpdatesFailed    int     `json:"updates_failed"`
	BackupsMade      int     `json:"backups_made"`
	VerifyFailed     int     `json:"verify_failed"`
	SecurityNew      int     `json:"security_new"`
	SecurityResolved int     `json:"security_resolved"`
}

type weekCompare struct {
	This     weekTotals `json:"this"`
	Previous weekTotals `json:"previous"`
}

func weekTotalsOf(r *weekReportOut) weekTotals {
	t := weekTotals{UptimeAvg: -1, UpdatesOK: r.Updates.Succeeded, UpdatesFailed: len(r.Updates.Failed),
		BackupsMade: r.Backups.Made, VerifyFailed: r.Backups.VerifyFailed,
		SecurityNew: r.Security.New, SecurityResolved: r.Security.Resolved}
	if len(r.Uptime) > 0 {
		sum := 0.0
		for _, u := range r.Uptime {
			sum += u.Percent
			t.Outages += u.Outages
			t.DownSeconds += u.DownSeconds
		}
		t.UptimeAvg = sum / float64(len(r.Uptime))
	}
	return t
}

type weekCapacity struct {
	Kind     string  `json:"kind"`
	Label    string  `json:"label"`
	Location string  `json:"location"`
	Href     string  `json:"href"`
	Percent  float64 `json:"percent"`
	DaysLeft float64 `json:"days_left"`
}

type weekSecurityOut struct {
	New      int `json:"new"`
	Critical int `json:"critical"`
	High     int `json:"high"`
	Resolved int `json:"resolved"`
	// Open: hoeveel er nu nog open staan (stand van nu).
	Open int `json:"open"`
	// Top: de ernstigste nieuwe, hoogstens tien.
	Top []weekLine `json:"top"`
}

// weekDiskShow is vanaf welke bezetting een schijf in het rapport komt.
const weekDiskShow = 0.75

// weekBounds geeft de week (maandag 0:00 tot maandag 0:00, lokale tijd)
// waarin day valt. Leeg: de vorige volledige week.
func weekBounds(day string, now time.Time, loc *time.Location) (time.Time, time.Time, error) {
	t := now.In(loc).AddDate(0, 0, -7)
	if day != "" {
		var err error
		if t, err = time.ParseInLocation("2006-01-02", day, loc); err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	off := (int(t.Weekday()) + 6) % 7 // maandag = 0
	from := time.Date(t.Year(), t.Month(), t.Day()-off, 0, 0, 0, 0, loc)
	return from, from.AddDate(0, 0, 7), nil
}

// statusChange is een cluster.status_changed uit het logboek.
type statusChange struct {
	At       time.Time
	From, To string
}

// clusterUptime telt hoe lang een cluster plat en verminderd was tussen
// from en to. start is de status bij from; changes staan op tijd.
func clusterUptime(from, to time.Time, start string, changes []statusChange) (down, degraded time.Duration, outages int) {
	cur, at := start, from
	if cur == "down" {
		outages++
	}
	flush := func(until time.Time) {
		if !until.After(at) {
			return
		}
		switch cur {
		case "down":
			down += until.Sub(at)
		case "degraded", "split_brain":
			degraded += until.Sub(at)
		}
		at = until
	}
	for _, c := range changes {
		if c.At.Before(from) || !c.At.Before(to) {
			continue
		}
		flush(c.At)
		if c.To == "down" && cur != "down" {
			outages++
		}
		cur = c.To
	}
	flush(to)
	return down, degraded, outages
}

func (s *Server) GetWeekReport(w http.ResponseWriter, r *http.Request, params gen.GetWeekReportParams) {
	day := ""
	if params.Week != nil {
		day = params.Week.Format("2006-01-02")
	}
	from, to, err := weekBounds(day, time.Now(), time.Local)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "week is een datum als 2026-11-23")
		return
	}
	rep, err := s.weekReport(r.Context(), from, to, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !isAdmin(r) {
		rep.withoutAccounts()
	}
	if params.Format != nil && *params.Format == gen.GetWeekReportParamsFormatCsv {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="weekrapport-`+from.Format("2006-01-02")+`.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(weekReportCSV(rep, time.Local))
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) weekReport(ctx context.Context, from, to, now time.Time) (weekReportOut, error) {
	end := to
	if now.Before(end) {
		end = now
	}
	out := weekReportOut{From: from, To: to, Complete: !now.Before(to), GeneratedAt: now,
		Uptime: []weekUptime{}, Disks: []weekDisk{}, Weeks: []string{}, Capacity: []weekCapacity{}}
	out.Security.Top = []weekLine{}
	out.Attention.Lines = []weekLine{}
	out.API = []weekAPIToken{}
	out.Logins = []weekLogin{}
	out.LoginBlocks.Top = []weekBlockedKey{}
	out.Backups.Clusters = []weekVerifyCluster{}
	out.Zabbix = weekZabbix{Started: map[string]int{}, Longest: []weekLine{}}
	out.FailoverTests = []weekVerifyCluster{}
	out.Rollouts.Lines = []weekLine{}
	out.Rollouts.FailedByCluster = []weekRolloutCluster{}
	out.Rollouts.Durations = []weekRolloutDuration{}
	out.AdminsNo2FA = []string{}
	out.BreakGlass = []weekLine{}
	out.BreakGlassUntested = []string{}
	out.Accounts = []weekLine{}
	out.DBStuck = []weekDBStuck{}
	out.Updates.Failed, out.Updates.Reboot, out.Backups.Problems = []weekLine{}, []string{}, []weekLine{}
	cur, _, _ := weekBounds(now.In(from.Location()).Format("2006-01-02"), now, from.Location())
	for i := 0; i < 12; i++ {
		out.Weeks = append(out.Weeks, cur.AddDate(0, 0, -7*i).Format("2006-01-02"))
	}
	if !end.After(from) {
		return out, nil
	}
	if err := s.weekReportUptime(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportUpdates(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportBackups(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportDisks(ctx, &out); err != nil {
		return out, err
	}
	if err := s.weekReportCapacity(ctx, &out); err != nil {
		return out, err
	}
	if err := s.weekReportSecurity(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportAttention(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportAPI(ctx, from, end, &out); err != nil {
		return out, err
	}
	ft, err := s.weekLastTests(ctx, failover.KindTest, end)
	if err != nil {
		return out, err
	}
	out.FailoverTests = append(out.FailoverTests, ft...)
	if err := s.weekReportZabbix(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportLoginBlocks(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportLogins(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportRollouts(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportAdmins2FA(ctx, &out); err != nil {
		return out, err
	}
	if err := s.weekReportBreakGlass(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportAccounts(ctx, from, end, &out); err != nil {
		return out, err
	}
	if err := s.weekReportDBStuck(ctx, from, end, &out); err != nil {
		return out, err
	}
	// Zonder zegels (nog niet gestart) blijft de kop leeg.
	_ = s.pool.QueryRow(ctx, `SELECT seq, encode(hash, 'hex') FROM event_seals ORDER BY seq DESC LIMIT 1`).Scan(&out.Chain.Seq, &out.Chain.Head)
	// Backlog 47: dezelfde cijfers van de week ervoor. Loopt de week nog,
	// dan is het een vergelijking van een halve week met een hele; de
	// pagina zegt dat.
	prev := weekReportOut{Security: weekSecurityOut{Top: []weekLine{}}}
	pfrom := from.AddDate(0, 0, -7)
	if err := s.weekReportUptime(ctx, pfrom, from, &prev); err != nil {
		return out, err
	}
	if err := s.weekReportUpdates(ctx, pfrom, from, &prev); err != nil {
		return out, err
	}
	if err := s.weekReportBackups(ctx, pfrom, from, &prev); err != nil {
		return out, err
	}
	if err := s.weekReportSecurity(ctx, pfrom, from, &prev); err != nil {
		return out, err
	}
	out.Compare = &weekCompare{This: weekTotalsOf(&out), Previous: weekTotalsOf(&prev)}
	return out, nil
}

func (s *Server) weekReportUptime(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.name, c.slug, c.environment::text, c.status,
		(SELECT e.payload->>'to' FROM events e WHERE e.action = 'cluster.status_changed' AND e.cluster_id = c.id AND e.ts < $1 ORDER BY e.ts DESC LIMIT 1)
		FROM clusters c WHERE c.created_at < $2 ORDER BY c.name`, from, end)
	if err != nil {
		return err
	}
	type cl struct {
		weekUptime
		before *string
	}
	var cls []cl
	for rows.Next() {
		var c cl
		if err := rows.Scan(&c.ClusterID, &c.Name, &c.Slug, &c.Env, &c.Status, &c.before); err != nil {
			rows.Close()
			return err
		}
		cls = append(cls, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ev, err := s.pool.Query(ctx, `SELECT cluster_id, ts, coalesce(payload->>'from', ''), coalesce(payload->>'to', '')
		FROM events WHERE action = 'cluster.status_changed' AND cluster_id IS NOT NULL AND ts >= $1 AND ts < $2 ORDER BY ts`, from, end)
	if err != nil {
		return err
	}
	changes := map[uuid.UUID][]statusChange{}
	for ev.Next() {
		var id uuid.UUID
		var c statusChange
		if err := ev.Scan(&id, &c.At, &c.From, &c.To); err != nil {
			ev.Close()
			return err
		}
		changes[id] = append(changes[id], c)
	}
	ev.Close()
	if err := ev.Err(); err != nil {
		return err
	}
	span := end.Sub(from)
	for _, c := range cls {
		ch := changes[c.ClusterID]
		// De status bij het begin: de laatste wissel ervoor, anders waar de
		// eerste wissel in de week van vertrok, anders de status van nu.
		start := c.Status
		switch {
		case c.before != nil:
			start = *c.before
		case len(ch) > 0:
			start = ch[0].From
		}
		down, degraded, n := clusterUptime(from, end, start, ch)
		u := c.weekUptime
		u.DownSeconds, u.DegradedSeconds, u.Outages = int64(down.Seconds()), int64(degraded.Seconds()), n
		u.Percent = 100 * (1 - down.Seconds()/span.Seconds())
		out.Uptime = append(out.Uptime, u)
	}
	// Het slechtste eerst, dan op naam.
	slices.SortStableFunc(out.Uptime, func(a, b weekUptime) int {
		switch {
		case a.Percent < b.Percent:
			return -1
		case a.Percent > b.Percent:
			return 1
		}
		return int(b.DegradedSeconds - a.DegradedSeconds)
	})
	return nil
}

func (s *Server) weekReportUpdates(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	jobs, err := s.weekJobs(ctx, from, weekUpdateKinds, false)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if !j.At.Before(end) {
			continue
		}
		if j.Status == "failed" {
			at := j.At
			out.Updates.Failed = append(out.Updates.Failed, weekLine{Tone: "red", Title: j.Title,
				Detail: strings.Trim(j.where()+" · "+firstLine(j.Error), " ·"), Href: j.href(), At: &at})
			continue
		}
		out.Updates.Succeeded++
	}
	snaps, err := s.q.ListUpdateSnapshots(ctx)
	if err != nil {
		return err
	}
	for _, x := range snaps {
		out.Updates.Snapshots++
		if time.Since(x.TakenAt) >= updateSnapshotOld {
			out.Updates.SnapshotsOld++
		}
	}
	if s.updates == nil {
		return nil
	}
	nodes, err := s.updates.Overview(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if u := n.Upgrades; u != nil && u.Total > 0 {
			out.Updates.PendingNodes++
			out.Updates.PendingTotal += u.Total
			out.Updates.PendingSecurity += u.Security
		}
		if n.RebootRequired {
			out.Updates.Reboot = append(out.Updates.Reboot, n.Hostname)
		}
	}
	slices.Sort(out.Updates.Reboot)
	return nil
}

func (s *Server) weekReportBackups(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	if err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(size_bytes), 0)::bigint FROM proxmox_backups WHERE ctime >= $1 AND ctime < $2`,
		from, end).Scan(&out.Backups.Made, &out.Backups.MadeBytes); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(r.result, ''), r.summary, coalesce(nullif(r.hostname, ''), c.name, ''), r.kind, coalesce(r.finished_at, r.created_at)
		FROM test_runs r LEFT JOIN clusters c ON c.id = r.cluster_id
		WHERE r.kind IN ('backup.verify', 'dr.rehearsal') AND r.result IS NOT NULL AND r.result NOT IN ('canceled', 'skipped')
		AND coalesce(r.finished_at, r.created_at) >= $1 AND coalesce(r.finished_at, r.created_at) < $2
		ORDER BY coalesce(r.finished_at, r.created_at) DESC LIMIT 500`, from, end)
	if err != nil {
		return err
	}
	for rows.Next() {
		var result, summary, host, kind string
		var at time.Time
		if err := rows.Scan(&result, &summary, &host, &kind, &at); err != nil {
			rows.Close()
			return err
		}
		what := "Back-upcontrole"
		if kind == "dr.rehearsal" {
			what = "Herstelrepetitie"
		}
		switch result {
		case "pass":
			out.Backups.VerifyPass++
		case "warning":
			out.Backups.VerifyWarning++
		default:
			out.Backups.VerifyFailed++
			out.Backups.Problems = append(out.Backups.Problems, weekLine{Tone: "red", Title: what + " mislukt: " + host, Detail: firstLine(summary), Href: "/back-ups", At: &at})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.weekVerifyClusters(ctx, end, out); err != nil {
		return err
	}
	if s.backups == nil {
		return nil
	}
	ov, err := s.backups.Overview(ctx)
	if err != nil {
		return err
	}
	for _, it := range ov.Items {
		name := it.Name
		if it.Node != nil {
			name = it.Node.Name
		} else if it.Label != "" {
			name = it.Label
		}
		if name == "" {
			name = fmt.Sprintf("VM %d", it.VMID)
		}
		switch it.Freshness {
		case backups.OK:
			out.Backups.Fresh++
		case backups.Missing:
			out.Backups.Problems = append(out.Backups.Problems, weekLine{Tone: "red", Title: name + ": geen back-up", Detail: it.Reason, Href: "/back-ups"})
		case backups.Stale:
			out.Backups.Problems = append(out.Backups.Problems, weekLine{Tone: "red", Title: name + ": back-up te oud", Detail: it.Reason, Href: "/back-ups"})
		}
	}
	return nil
}

func (s *Server) weekReportDisks(ctx context.Context, out *weekReportOut) error {
	// Nodes: het volste bestandssysteem dat de agent meldt.
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, coalesce(c.name, ''), st.disk_used_ratio, st.disk_used_mount
		FROM node_status st JOIN nodes n ON n.id = st.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
		WHERE st.disk_used_ratio >= $1 ORDER BY st.disk_used_ratio DESC LIMIT 50`, weekDiskShow)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var host, cluster, mount string
		var ratio float64
		if err := rows.Scan(&id, &host, &cluster, &ratio, &mount); err != nil {
			rows.Close()
			return err
		}
		out.Disks = append(out.Disks, weekDisk{Kind: "node", Name: host, Where: cluster, Percent: 100 * ratio, Detail: mount, Href: "/nodes/detail?id=" + id.String()})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Proxmox-storages uit de laatste sync.
	rows, err = s.pool.Query(ctx, `SELECT r.name, r.pve_node, (r.data->>'disk')::float8, (r.data->>'maxdisk')::float8
		FROM proxmox_resources r
		WHERE r.type = 'storage' AND coalesce(r.data->>'maxdisk', '0')::float8 > 0
		AND (r.data->>'disk')::float8 / (r.data->>'maxdisk')::float8 >= $1
		ORDER BY (r.data->>'disk')::float8 / (r.data->>'maxdisk')::float8 DESC LIMIT 50`, weekDiskShow)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name, node string
		var used, total float64
		if err := rows.Scan(&name, &node, &used, &total); err != nil {
			rows.Close()
			return err
		}
		out.Disks = append(out.Disks, weekDisk{Kind: "storage", Name: name, Where: node, Percent: 100 * used / total,
			Detail: fmt.Sprintf("%.0f van %.0f GiB", used/(1<<30), total/(1<<30)), Href: "/proxmox"})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// SSD's met slijtage vanaf 50 % of een SMART-fout.
	rows, err = s.pool.Query(ctx, `SELECT n.hostname, w.devpath, w.model, coalesce(w.used_pct, 0), w.health
		FROM disk_wear w JOIN nodes n ON n.id = w.node_id
		WHERE coalesce(w.used_pct, 0) >= 50 OR w.health <> ''
		ORDER BY coalesce(w.used_pct, 0) DESC LIMIT 50`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var node, dev, model, health string
		var used int
		if err := rows.Scan(&node, &dev, &model, &used, &health); err != nil {
			rows.Close()
			return err
		}
		if used < 50 && pvehost.DiskHealthy(health) {
			continue
		}
		detail := strings.TrimSpace(model + " · SMART " + health)
		out.Disks = append(out.Disks, weekDisk{Kind: "ssd", Name: dev, Where: node, Percent: float64(used), Detail: detail, Href: "/proxmox/slijtage"})
	}
	rows.Close()
	return rows.Err()
}

// weekReportCapacity: wat volgens de capaciteitsplanning binnen de drempel
// vol zit (backlog 33).
func (s *Server) weekReportCapacity(ctx context.Context, out *weekReportOut) error {
	if s.capacity == nil {
		return nil
	}
	items, weeks, err := s.capacity.List(ctx)
	if err != nil {
		return err
	}
	out.CapacityWeeks = weeks
	for _, it := range items {
		if !it.Soon || it.DaysLeft == nil {
			continue
		}
		out.Capacity = append(out.Capacity, weekCapacity{Kind: it.Kind, Label: it.Label, Location: it.Location, Href: it.Href,
			Percent: it.Percent, DaysLeft: *it.DaysLeft})
	}
	return nil
}

// weekReportSecurity: beveiligingsbevindingen van de week (backlog 33).
func (s *Server) weekReportSecurity(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	sec := &out.Security
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE first_seen >= $1 AND first_seen < $2),
		count(*) FILTER (WHERE first_seen >= $1 AND first_seen < $2 AND severity = 'kritiek'),
		count(*) FILTER (WHERE first_seen >= $1 AND first_seen < $2 AND severity = 'hoog'),
		count(*) FILTER (WHERE resolved_at >= $1 AND resolved_at < $2),
		count(*) FILTER (WHERE status = 'open')
		FROM security_findings`, from, end).Scan(&sec.New, &sec.Critical, &sec.High, &sec.Resolved, &sec.Open); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT f.severity, f.title, coalesce(n.hostname, replace(f.subject, 'ip:', '')), f.first_seen
		FROM security_findings f LEFT JOIN nodes n ON n.id = f.node_id
		WHERE f.first_seen >= $1 AND f.first_seen < $2 AND f.status <> 'opgelost'
		ORDER BY CASE f.severity WHEN 'kritiek' THEN 0 WHEN 'hoog' THEN 1 WHEN 'middel' THEN 2 ELSE 3 END, f.first_seen
		LIMIT 10`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sev, title, where string
		var at time.Time
		if err := rows.Scan(&sev, &title, &where, &at); err != nil {
			return err
		}
		tone := "amber"
		switch sev {
		case "kritiek", "hoog":
			tone = "red"
		case "laag", "info":
			tone = "grey"
		}
		t := at
		sec.Top = append(sec.Top, weekLine{Tone: tone, Title: title, Detail: where + " · " + sev, Href: "/kwetsbaarheden", At: &t})
	}
	return rows.Err()
}

// weekReportAttention telt de wegzettingen en herinneringen van de week
// (backlog 73), uit het logboek: een regel die intussen opgelost is, telt
// zo ook mee.
func (s *Server) weekReportAttention(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	a := &out.Attention
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE action = 'attention.snoozed'),
		coalesce(sum(CASE WHEN action = 'attention.reminded' THEN coalesce((payload->>'count')::int, 1) END), 0)::int
		FROM events WHERE action IN ('attention.snoozed', 'attention.reminded') AND ts >= $1 AND ts < $2`, from, end).Scan(&a.Snoozed, &a.Reminded); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(payload->>'title', subject_id), coalesce(payload->>'reason', ''), ts
		FROM events WHERE action = 'attention.snoozed' AND ts >= $1 AND ts < $2 ORDER BY ts DESC LIMIT 10`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var title, reason string
		var at time.Time
		if err := rows.Scan(&title, &reason, &at); err != nil {
			return err
		}
		a.Lines = append(a.Lines, weekLine{Tone: "snoozed", Title: title, Detail: reason, At: &at})
	}
	return rows.Err()
}

// weekReportAPI: per API-token en importsleutel (backlog 119) de aanvragen
// in de week, nieuwe adressen en uren met remming (backlog 98). Hoogstens
// 20, drukste eerst.
func (s *Server) weekReportAPI(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	loc := from.Location()
	rows, err := s.pool.Query(ctx, `WITH use AS (
			SELECT token_id, sum(requests)::bigint AS requests FROM api_token_usage
			WHERE day >= $1::date AND day <= $2::date GROUP BY token_id),
		ev AS (
			SELECT subject_id::uuid AS token_id,
				count(*) FILTER (WHERE action IN ('api_token.new_ip', 'security.import_token_new_ip'))::int AS new_ips,
				count(*) FILTER (WHERE action = 'api_token.rate_limited')::int AS limited
			FROM events WHERE subject_type IN ('api_token', 'import_token')
				AND action IN ('api_token.new_ip', 'security.import_token_new_ip', 'api_token.rate_limited')
				AND ts >= $3 AND ts < $4 GROUP BY subject_id)
		SELECT coalesce(t.name, i.name, ''), t.id IS NULL AND i.id IS NULL, CASE WHEN i.id IS NOT NULL THEN 'import' ELSE 'api' END,
			coalesce(u.requests, 0), coalesce(e.new_ips, 0), coalesce(e.limited, 0)
		FROM use u FULL JOIN ev e ON e.token_id = u.token_id
		LEFT JOIN api_tokens t ON t.id = coalesce(u.token_id, e.token_id)
		LEFT JOIN security_import_tokens i ON i.id = coalesce(u.token_id, e.token_id)
		ORDER BY 4 DESC, 1 LIMIT 20`,
		from.In(loc).Format("2006-01-02"), end.In(loc).Format("2006-01-02"), from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a weekAPIToken
		if err := rows.Scan(&a.Name, &a.Revoked, &a.Kind, &a.Requests, &a.NewIPs, &a.LimitedHours); err != nil {
			return err
		}
		if a.Revoked {
			a.Name = "ingetrokken token"
		}
		out.API = append(out.API, a)
	}
	return rows.Err()
}

// weekReportLogins telt per gebruiker de logins van de week (backlog 144).
// Een mislukte poging op een naam die niet bestaat, telt niet: die staat
// al bij de inbraakpogingen.
func (s *Server) weekReportLogins(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT u.username,
			count(*) FILTER (WHERE e.action = 'auth.login')::int,
			count(*) FILTER (WHERE e.action = 'auth.login_failed')::int,
			count(*) FILTER (WHERE e.action = 'auth.login_new_ip' AND coalesce(e.payload->>'first', '') <> 'true')::int,
			coalesce((array_agg(DISTINCT e.payload->>'ip') FILTER (WHERE e.action = 'auth.login_new_ip' AND coalesce(e.payload->>'first', '') <> 'true'))[1:5], '{}')
		FROM events e JOIN users u ON u.id::text = e.subject_id
		WHERE e.subject_type = 'user' AND e.action IN ('auth.login', 'auth.login_failed', 'auth.login_new_ip') AND e.ts >= $1 AND e.ts < $2
		GROUP BY u.username ORDER BY 4 DESC, 3 DESC, 1`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l weekLogin
		if err := rows.Scan(&l.Username, &l.Logins, &l.Failed, &l.NewIPs, &l.IPs); err != nil {
			return err
		}
		out.Logins = append(out.Logins, l)
	}
	return rows.Err()
}

// weekReportLoginBlocks telt de blokkades van inloggen in de week
// (backlog 179), uit de regels auth.login_blocked van het logboek.
func (s *Server) weekReportLoginBlocks(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(payload->>'kind', 'user'), coalesce(payload->>'key', ''), count(*)::int
		FROM events WHERE action = 'auth.login_blocked' AND ts >= $1 AND ts < $2
		GROUP BY 1, 2 ORDER BY 3 DESC, 2`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k weekBlockedKey
		if err := rows.Scan(&k.Kind, &k.Key, &k.Count); err != nil {
			return err
		}
		out.LoginBlocks.Total += k.Count
		if k.Kind == "ip" {
			out.LoginBlocks.ByIP += k.Count
		} else {
			out.LoginBlocks.ByUser += k.Count
		}
		if len(out.LoginBlocks.Top) < 10 {
			out.LoginBlocks.Top = append(out.LoginBlocks.Top, k)
		}
	}
	return rows.Err()
}

// weekVerifyClusters (backlog 180): per cluster de laatste afgeronde
// back-upcontrole tot het einde van de week, de oudste eerst.
func (s *Server) weekVerifyClusters(ctx context.Context, end time.Time, out *weekReportOut) error {
	list, err := s.weekLastTests(ctx, backups.KindVerify, end)
	out.Backups.Clusters = append(out.Backups.Clusters, list...)
	return err
}

// weekLastTests geeft per cluster de laatste afgeronde test van een soort
// (back-upcontrole, failovertest) tot end, de oudste eerst; Old als ze
// ouder is dan weekVerifyOld.
func (s *Server) weekLastTests(ctx context.Context, kind string, end time.Time) ([]weekVerifyCluster, error) {
	rows, err := s.pool.Query(ctx, `SELECT * FROM (SELECT DISTINCT ON (r.cluster_id) r.cluster_id, c.name, r.result, r.finished_at
		FROM test_runs r JOIN clusters c ON c.id = r.cluster_id
		WHERE r.kind = $2 AND r.finished_at IS NOT NULL AND r.finished_at < $1 AND r.result IN ('pass', 'warning', 'fail', 'error')
		ORDER BY r.cluster_id, r.finished_at DESC) x ORDER BY finished_at, name`, end, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []weekVerifyCluster
	for rows.Next() {
		var v weekVerifyCluster
		if err := rows.Scan(&v.ClusterID, &v.Name, &v.Result, &v.At); err != nil {
			return nil, err
		}
		v.Old = end.Sub(v.At) > weekVerifyOld
		out = append(out, v)
	}
	return out, rows.Err()
}

var zabbixSeverityKeys = [...]string{"not_classified", "info", "warning", "average", "high", "disaster"}

// weekReportZabbix (backlog 187) telt uit het logboek de Zabbix-problemen
// die in de week begonnen (zabbix.problem_started, één keer per probleem)
// en de opgeloste, met de vijf langste.
func (s *Server) weekReportZabbix(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT coalesce((payload->>'severity')::int, 0), count(DISTINCT payload->>'eventid')::int
		FROM events WHERE action = 'zabbix.problem_started' AND ts >= $1 AND ts < $2 GROUP BY 1`, from, end)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sev, n int
		if err := rows.Scan(&sev, &n); err != nil {
			rows.Close()
			return err
		}
		out.Zabbix.Started[zabbixSeverityKeys[min(max(sev, 0), 5)]] += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.pool.Query(ctx, `SELECT DISTINCT ON (payload->>'eventid') coalesce(payload->>'name', ''), coalesce(payload->>'host', ''),
			coalesce((payload->>'duration_s')::bigint, 0), ts
		FROM events WHERE action = 'zabbix.problem_resolved' AND ts >= $1 AND ts < $2
		ORDER BY payload->>'eventid', ts`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	type res struct {
		name, host string
		dur        int64
		at         time.Time
	}
	var all []res
	for rows.Next() {
		var r res
		if err := rows.Scan(&r.name, &r.host, &r.dur, &r.at); err != nil {
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out.Zabbix.Resolved = len(all)
	slices.SortFunc(all, func(a, b res) int { return int(b.dur - a.dur) })
	for _, r := range all[:min(len(all), 5)] {
		at := r.at
		out.Zabbix.Longest = append(out.Zabbix.Longest, weekLine{Tone: "grey", Title: r.name + " op " + r.host,
			Detail: "duurde " + dailyDuration(time.Duration(r.dur)*time.Second), Href: "/monitoring", At: &at})
	}
	return nil
}

// weekReportRollouts (backlog 298): hoe vaak Toepassen liep in de week, hoe
// het afliep, de snapshots vooraf en de snapshots die mislukten.
func (s *Server) weekReportRollouts(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	ro := &out.Rollouts
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int,
			count(*) FILTER (WHERE status = 'succeeded')::int,
			count(*) FILTER (WHERE status = 'failed')::int,
			count(DISTINCT cluster_id)::int,
			(SELECT count(*) FROM update_snapshots WHERE taken_at >= $1 AND taken_at < $2)::int,
			(SELECT count(*) FROM events WHERE action = 'cluster.apply_snapshot_failed' AND ts >= $1 AND ts < $2)::int
		FROM jobs WHERE kind = 'cluster.apply' AND created_at >= $1 AND created_at < $2`, from, end).Scan(
		&ro.Total, &ro.Succeeded, &ro.Failed, &ro.Clusters, &ro.Snapshots, &ro.SnapshotFailed); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(c.name, j.params->>'cluster', j.title), left(coalesce(j.error, ''), 160), coalesce(j.finished_at, j.created_at), j.id::text
		FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id
		WHERE j.kind = 'cluster.apply' AND j.status = 'failed' AND j.created_at >= $1 AND j.created_at < $2
		ORDER BY j.created_at DESC LIMIT 10`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var title, detail, id string
		var at time.Time
		if err := rows.Scan(&title, &detail, &at, &id); err != nil {
			return err
		}
		ro.Lines = append(ro.Lines, weekLine{Tone: "red", Title: "Toepassen op " + title + " mislukte", Detail: detail, Href: "/taken/detail?id=" + id, At: &at})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	cl, err := s.pool.Query(ctx, `SELECT coalesce(c.name, j.params->>'cluster', '?') AS name,
			count(*) FILTER (WHERE j.status = 'failed')::int AS failed, count(*)::int
		FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id
		WHERE j.kind = 'cluster.apply' AND j.created_at >= $1 AND j.created_at < $2
		GROUP BY 1 HAVING count(*) FILTER (WHERE j.status = 'failed') > 0
		ORDER BY 2 DESC, 1 LIMIT 5`, from, end)
	if err != nil {
		return err
	}
	defer cl.Close()
	for cl.Next() {
		var r weekRolloutCluster
		if err := cl.Scan(&r.Cluster, &r.Failed, &r.Total); err != nil {
			return err
		}
		ro.FailedByCluster = append(ro.FailedByCluster, r)
	}
	if err := cl.Err(); err != nil {
		return err
	}
	cl.Close()
	// Backlog 353: hoe lang Toepassen duurde, om uitrollen te zien die
	// steeds langer duren.
	du, err := s.pool.Query(ctx, `SELECT coalesce(c.name, j.params->>'cluster', '?') AS name, count(*)::int,
			avg(extract(epoch FROM j.finished_at - j.started_at))::float8, max(extract(epoch FROM j.finished_at - j.started_at))::float8
		FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id
		WHERE j.kind = 'cluster.apply' AND j.status = 'succeeded' AND j.started_at IS NOT NULL AND j.finished_at IS NOT NULL
			AND j.created_at >= $1 AND j.created_at < $2
		GROUP BY 1 ORDER BY 4 DESC, 1 LIMIT 5`, from, end)
	if err != nil {
		return err
	}
	defer du.Close()
	for du.Next() {
		var r weekRolloutDuration
		if err := du.Scan(&r.Cluster, &r.Count, &r.AvgSeconds, &r.MaxSeconds); err != nil {
			return err
		}
		ro.Durations = append(ro.Durations, r)
	}
	return du.Err()
}

// weekReportAdmins2FA (backlog 309): de actieve beheerders zonder 2FA nu.
func (s *Server) weekReportAdmins2FA(ctx context.Context, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT username FROM users
		WHERE disabled_at IS NULL AND role = 'admin' AND totp_enabled_at IS NULL ORDER BY lower(username)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		out.AdminsNo2FA = append(out.AdminsNo2FA, name)
	}
	return rows.Err()
}

// weekReportBreakGlass (backlog 331): de logins met een break-glass-account
// in de week. Elke login is opvallend: gepland (test, Authentik plat) of niet.
func (s *Server) weekReportBreakGlass(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT ts, coalesce(payload->>'username', ''), coalesce(payload->>'ip', '')
		FROM events WHERE action = 'auth.break_glass_login' AND ts >= $1 AND ts < $2 ORDER BY ts DESC LIMIT 20`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at time.Time
		var user, ip string
		if err := rows.Scan(&at, &user, &ip); err != nil {
			return err
		}
		out.BreakGlass = append(out.BreakGlass, weekLine{Tone: "red", Title: "Break-glass gebruikt: " + user, Detail: "vanaf " + ip,
			Href: "/logboek?category=security", At: &at})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Backlog 350: de noodweg die al 90 dagen niet getest is (zoals Wat moet
	// ik doen).
	untested, err := s.pool.Query(ctx, `SELECT u.username FROM users u
		LEFT JOIN LATERAL (SELECT max(e.ts) AS ts FROM events e
			WHERE e.action = 'auth.break_glass_login' AND e.subject_type = 'user' AND e.subject_id = u.id::text) l ON true
		WHERE u.break_glass AND u.disabled_at IS NULL AND coalesce(l.ts, u.created_at) < now() - interval '90 days'
		ORDER BY lower(u.username)`)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(untested, pgx.RowTo[string])
	if err != nil {
		return err
	}
	out.BreakGlassUntested = append(out.BreakGlassUntested, names...)
	return nil
}

// accountActions zijn de wijzigingen aan accounts in het weekrapport.
var accountActions = []string{"user.created", "user.role_changed", "user.reset", "user.disabled", "user.enabled", "user.break_glass_changed", "user.totp_reset"}

// weekReportAccounts (backlog 337): de wijzigingen aan accounts in de week,
// met de zin uit het logboek en wie het deed.
func (s *Server) weekReportAccounts(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	if s.audit == nil {
		return nil
	}
	items, _, err := s.audit.List(ctx, audit.Filter{From: &from, To: &end, Actions: accountActions, Limit: 30})
	if err != nil {
		return err
	}
	for _, e := range items {
		at := e.Ts
		detail := ""
		if e.Actor.Name != "" {
			detail = "door " + e.Actor.Name
		}
		out.Accounts = append(out.Accounts, weekLine{Tone: "grey", Title: e.Summary, Detail: detail, Href: "/logboek?category=security", At: &at})
	}
	return nil
}

// weekReportDBStuck (backlog 361): het zelfherstel van MariaDB per cluster
// in de week.
func (s *Server) weekReportDBStuck(ctx context.Context, from, end time.Time, out *weekReportOut) error {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(c.name, ''),
			count(*) FILTER (WHERE e.action = 'cluster.database_stuck')::int,
			count(*) FILTER (WHERE e.action = 'cluster.database_stuck_killed')::int,
			count(*) FILTER (WHERE e.action = 'cluster.database_stuck_restarted')::int,
			count(*) FILTER (WHERE e.action = 'cluster.database_stuck_alarm')::int,
			count(*) FILTER (WHERE e.action = 'cluster.database_upgrade_failed')::int
		FROM events e LEFT JOIN clusters c ON c.id = e.cluster_id
		WHERE e.action IN ('cluster.database_stuck', 'cluster.database_stuck_killed', 'cluster.database_stuck_restarted',
			'cluster.database_stuck_alarm', 'cluster.database_upgrade_failed') AND e.ts >= $1 AND e.ts < $2
		GROUP BY 1 ORDER BY 2 DESC, 5 DESC, 1`, from, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d weekDBStuck
		if err := rows.Scan(&d.Cluster, &d.Detected, &d.Killed, &d.Restarted, &d.Alarms, &d.UpgradesFailed); err != nil {
			return err
		}
		out.DBStuck = append(out.DBStuck, d)
	}
	return rows.Err()
}
