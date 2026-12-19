package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/capacity"
	"github.com/Jonasz1996/clusterforge/internal/certs"
	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/servicedown"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// dailyAttention is hoeveel regels van Wat moet ik doen in het
// dagoverzicht staan.
const dailyAttention = 5

// dailyOldest is hoeveel van de langst openstaande regels erin staan, en
// dailyOldAfter hoe lang een regel minstens open moet staan (backlog 49).
const (
	dailyOldest   = 3
	dailyOldAfter = 24 * time.Hour
)

// dailyDigest is de inhoud van het dagoverzicht (backlog 19): wat nu plat
// ligt, wat de voorbije 24 uur misging en de eerste regels van Wat moet ik
// doen (zoals iedereen ze ziet, zonder wat per gebruiker verschilt).
func (s *Server) dailyDigest(ctx context.Context) (notify.Daily, error) {
	var d notify.Daily
	now := time.Now()
	down, err := servicedown.List(ctx, s.q, now)
	if err != nil {
		return d, err
	}
	for _, it := range down {
		d.Down = append(d.Down, it.Title)
	}
	since := now.Add(-24 * time.Hour)
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'cluster.status_changed' AND ts >= $1
		AND payload ->> 'to' = 'down'`, since).Scan(&d.WentDown); err != nil {
		return d, err
	}
	failed, err := s.q.CountFailedJobsSince(ctx, since)
	if err != nil {
		return d, err
	}
	d.FailedJobs = int(failed)
	open, err := s.q.CountOpenIncidents(ctx)
	if err != nil {
		return d, err
	}
	d.Incidents = int(open)
	a, err := s.attention(ctx, auth.Principal{})
	if err != nil {
		return d, err
	}
	for _, it := range a.Items {
		if it.Id == "totp-off" {
			continue
		}
		d.AttentionTotal++
		if len(d.Attention) < dailyAttention {
			d.Attention = append(d.Attention, it.Title)
		}
	}
	d.Oldest = dailyOldestOf(a.Items, now)
	d.Week = s.dailyWeek(ctx, now)
	d.API = s.dailyAPI(ctx, now)
	d.Security = s.dailySecurity(ctx, now)
	d.Monitoring = s.dailyMonitoring(ctx, now)
	if s.zabbixMon != nil {
		if snap, _, ok := s.zabbixMon.Current(); ok {
			d.Monitoring = append(d.Monitoring, dailyZabbixFrom(snap, now)...)
		}
	}
	// Backlog 111: elke dag de kop van de logboekketen buiten ClusterForge.
	_ = s.pool.QueryRow(ctx, `SELECT seq, encode(hash, 'hex') FROM event_seals ORDER BY seq DESC LIMIT 1`).Scan(&d.ChainSeq, &d.ChainHead)
	return d, nil
}

// dailyWeek zegt wat binnen een week vol zit (schijven, geheugen, CPU) en
// welke certificaten binnen een week verlopen (backlog 56). Wat niet te
// lezen is, valt weg; het dagoverzicht gaat hoe dan ook.
func (s *Server) dailyWeek(ctx context.Context, now time.Time) []string {
	var out []string
	if s.capacity != nil {
		if items, _, err := s.capacity.List(ctx); err == nil {
			var full []string
			for _, it := range items {
				if it.DaysLeft != nil && *it.DaysLeft <= 7 {
					full = append(full, it.Label+" ("+capacity.DaysText(*it.DaysLeft)+")")
				}
			}
			if len(full) > 0 {
				out = append(out, "vol: "+names(full))
			}
		} else {
			s.log.WarnContext(ctx, "dagoverzicht: capaciteit", "err", err)
		}
	}
	if src, err := certs.Read(ctx, s.q, s.publish); err == nil {
		var soon []string
		for _, it := range certs.Build(src, now).Items {
			if it.Status == certs.StatusUrgent {
				soon = append(soon, it.Name+" ("+plural(max(it.Days, 0), "dag", "dagen")+")")
			}
		}
		if len(soon) > 0 {
			out = append(out, "certificaat verloopt: "+names(soon))
		}
	} else {
		s.log.WarnContext(ctx, "dagoverzicht: certificaten", "err", err)
	}
	// Backlog 105: API-tokens en importsleutels die binnen een week
	// verlopen (en nog niet verlopen zijn).
	if soon, err := s.tokensExpiringWithin(ctx, now, 7*24*time.Hour); err == nil {
		if len(soon) > 0 {
			out = append(out, "sleutel verloopt: "+names(soon))
		}
	} else {
		s.log.WarnContext(ctx, "dagoverzicht: sleutels", "err", err)
	}
	return out
}

// dailyAPI (backlog 120): welke sleutels de voorbije 24 uur geremd werden
// (uren met remming, uit het logboek) en welke routes nu veel 5xx geven,
// zoals de regel api-route-errors. Wat niet te lezen is, valt weg.
func (s *Server) dailyAPI(ctx context.Context, now time.Time) []string {
	var out []string
	rows, err := s.pool.Query(ctx, `SELECT payload->>'name', coalesce(payload->>'kind', 'api'), count(*)::int FROM events
		WHERE action = 'api_token.rate_limited' AND ts >= $1 GROUP BY 1, 2 ORDER BY 3 DESC, 1 LIMIT 5`, now.Add(-24*time.Hour))
	if err == nil {
		var limited []string
		for rows.Next() {
			var name, kind string
			var n int
			if rows.Scan(&name, &kind, &n) != nil {
				continue
			}
			if kind == "import" {
				name = "importsleutel " + name
			}
			limited = append(limited, name+" ("+plural(n, "uur", "uur")+")")
		}
		rows.Close()
		if len(limited) > 0 {
			out = append(out, "geremd: "+names(limited))
		}
	} else {
		s.log.WarnContext(ctx, "dagoverzicht: geremde sleutels", "err", err)
	}
	// Backlog 130: nieuwe adressen van sleutels en logins (zonder het
	// eerste gebruik).
	rows, err = s.pool.Query(ctx, `SELECT CASE action WHEN 'auth.login_new_ip' THEN 'login ' || coalesce(payload->>'username', '')
			WHEN 'security.import_token_new_ip' THEN 'importsleutel ' || coalesce(payload->>'name', '')
			ELSE 'token ' || coalesce(payload->>'name', '') END, count(*)::int
		FROM events WHERE action IN ('auth.login_new_ip', 'api_token.new_ip', 'security.import_token_new_ip') AND ts >= $1
			AND coalesce(payload->>'first', 'false') <> 'true'
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 5`, now.Add(-24*time.Hour))
	if err == nil {
		var fresh []string
		for rows.Next() {
			var who string
			var n int
			if rows.Scan(&who, &n) != nil {
				continue
			}
			fresh = append(fresh, fmt.Sprintf("%s (%d)", who, n))
		}
		rows.Close()
		if len(fresh) > 0 {
			out = append(out, "nieuwe adressen: "+names(fresh))
		}
	} else {
		s.log.WarnContext(ctx, "dagoverzicht: nieuwe adressen", "err", err)
	}
	// Backlog 145: mislukte logins van 24 uur, per naam; een naam die niet
	// bestaat telt samen als "onbekende naam".
	rows, err = s.pool.Query(ctx, `SELECT coalesce(u.username, 'onbekende naam'), count(*)::int
		FROM events e LEFT JOIN users u ON u.id::text = e.subject_id
		WHERE e.action = 'auth.login_failed' AND e.ts >= $1
		GROUP BY 1 ORDER BY 2 DESC, 1`, now.Add(-24*time.Hour))
	if err == nil {
		var who []string
		total := 0
		for rows.Next() {
			var name string
			var n int
			if rows.Scan(&name, &n) != nil {
				continue
			}
			total += n
			if len(who) < 5 {
				who = append(who, fmt.Sprintf("%s %d", name, n))
			}
		}
		rows.Close()
		if total > 0 {
			out = append(out, fmt.Sprintf("mislukte logins: %d (%s)", total, strings.Join(who, ", ")))
		}
	} else {
		s.log.WarnContext(ctx, "dagoverzicht: mislukte logins", "err", err)
	}
	if s.routes != nil {
		var failing []string
		for _, f := range s.routes.failing(now, routeErrMin, routeErrShare) {
			failing = append(failing, fmt.Sprintf("%s (%d van %d)", f.Route, f.Errors, f.Total))
		}
		if len(failing) > 0 {
			out = append(out, "veel 5xx in het laatste uur: "+names(failing))
		}
	}
	return out
}

// tokensExpiringWithin: API-tokens en importsleutels die tussen nu en
// now+d verlopen, als "naam (over 3 dagen)", eerst verlopend eerst.
func (s *Server) tokensExpiringWithin(ctx context.Context, now time.Time, d time.Duration) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, 'token', expires_at FROM api_tokens WHERE expires_at > $1 AND expires_at <= $2
		UNION ALL SELECT name, 'importsleutel', expires_at FROM security_import_tokens WHERE expires_at > $1 AND expires_at <= $2
		ORDER BY 3, 1`, now, now.Add(d))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, kind string
		var at time.Time
		if err := rows.Scan(&name, &kind, &at); err != nil {
			return nil, err
		}
		days := int(at.Sub(now).Hours() / 24)
		when := "binnen een dag"
		if days >= 1 {
			when = "over " + plural(days, "dag", "dagen")
		}
		out = append(out, kind+" "+name+" ("+when+")")
	}
	return out, rows.Err()
}

// dailyOldestOf kiest de regels die al minstens dailyOldAfter openstaan,
// oudste eerst, hoogstens dailyOldest.
func dailyOldestOf(items []gen.AttentionItem, now time.Time) []notify.DailyOld {
	var out []notify.DailyOld
	for _, it := range items {
		if it.Since == nil || it.Id == "totp-off" || now.Sub(*it.Since) < dailyOldAfter {
			continue
		}
		out = append(out, notify.DailyOld{Title: it.Title, Since: *it.Since})
	}
	slices.SortStableFunc(out, func(a, b notify.DailyOld) int { return a.Since.Compare(b.Since) })
	if len(out) > dailyOldest {
		out = out[:dailyOldest]
	}
	return out
}

// dailySecurity (backlog 166): bevindingen van ernst kritiek of hoog die de
// voorbije 24 uur voor het eerst gezien werden en nog open staan, de
// ernstigste eerst; hoogstens vijf regels en dan hoeveel er nog zijn.
func (s *Server) dailySecurity(ctx context.Context, now time.Time) []string {
	rows, err := s.pool.Query(ctx, `SELECT f.severity, f.title, coalesce(n.hostname, f.subject)
		FROM security_findings f LEFT JOIN nodes n ON n.id = f.node_id
		WHERE f.status = 'open' AND f.severity IN ('kritiek', 'hoog') AND f.first_seen >= $1
		ORDER BY f.severity = 'kritiek' DESC, f.first_seen, f.title`, now.Add(-24*time.Hour))
	if err != nil {
		s.log.WarnContext(ctx, "dagoverzicht: bevindingen", "err", err)
		return nil
	}
	defer rows.Close()
	var out []string
	n := 0
	for rows.Next() {
		var sev, title, where string
		if rows.Scan(&sev, &title, &where) != nil {
			continue
		}
		n++
		if len(out) < dailySecurityMax {
			line := sev + ": " + title
			if where != "" {
				line += " (" + where + ")"
			}
			out = append(out, line)
		}
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "dagoverzicht: bevindingen", "err", err)
		return nil
	}
	if n > len(out) {
		out = append(out, fmt.Sprintf("… en nog %d", n-len(out)))
	}
	return out
}

const dailySecurityMax = 5

// dailyMonitoring (backlog 178): het doorsturen naar syslog als dat faalt,
// en elke database die niet in orde is, zoals Databases ze toont. Wat niet
// te lezen is, valt weg.
func (s *Server) dailyMonitoring(ctx context.Context, now time.Time) []string {
	var out []string
	if s.syslog != nil {
		if st, err := s.syslog.Get(ctx); err == nil && st.Enabled && st.FailingSince != nil {
			line := "syslog: doorsturen naar " + st.Address + " faalt al " + dailyDuration(now.Sub(*st.FailingSince))
			if st.Behind > 0 {
				line += fmt.Sprintf(", %d regels wachten", st.Behind)
			}
			out = append(out, line)
		} else if err != nil {
			s.log.WarnContext(ctx, "dagoverzicht: syslog", "err", err)
		}
	}
	if s.databases != nil {
		groups, err := s.databases.Overview(ctx)
		if err != nil {
			s.log.WarnContext(ctx, "dagoverzicht: databases", "err", err)
			return out
		}
		for _, g := range groups {
			if g.Health == databases.HealthOK {
				continue
			}
			name := g.ClusterName
			if name == "" && len(g.Servers) > 0 {
				name = g.Servers[0].Hostname
			}
			line := "database " + name + ": " + dailyHealthWord(g.Health)
			if g.Summary != "" {
				line += " (" + g.Summary + ")"
			}
			out = append(out, line)
		}
	}
	return out
}

func dailyHealthWord(h string) string {
	switch h {
	case databases.HealthDown:
		return "plat"
	case databases.HealthWarning:
		return "waarschuwing"
	}
	return "onbekend"
}

// dailyDuration zegt een duur kort: 40 minuten, 3 uur, 2 dagen.
func dailyDuration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return plural(max(1, int(d.Minutes())), "minuut", "minuten")
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "uur", "uur")
	}
	return plural(int(d.Hours()/24), "dag", "dagen")
}

// dailyZabbixFrom (backlog 186): Zabbix-problemen van ernst hoog of ramp die
// de voorbije 24 uur begonnen en nog open staan, zonder onderdrukte; de
// ernstigste eerst, hoogstens vijf regels.
func dailyZabbixFrom(snap *zabbixmon.Snapshot, now time.Time) []string {
	if snap == nil {
		return nil
	}
	var ps []zabbixmon.Problem
	for _, p := range snap.Problems {
		if !p.Suppressed && p.Severity >= 4 && now.Sub(p.Since) < 24*time.Hour {
			ps = append(ps, p)
		}
	}
	slices.SortStableFunc(ps, func(a, b zabbixmon.Problem) int {
		if a.Severity != b.Severity {
			return b.Severity - a.Severity
		}
		return a.Since.Compare(b.Since)
	})
	var out []string
	for i, p := range ps {
		if i == dailySecurityMax {
			out = append(out, fmt.Sprintf("… en nog %d Zabbix-problemen", len(ps)-i))
			break
		}
		word := "hoog"
		if p.Severity >= 5 {
			word = "ramp"
		}
		line := "Zabbix " + word + ": " + p.Name
		var hosts []string
		for _, h := range p.Hosts {
			hosts = append(hosts, h.Name)
		}
		if len(hosts) > 0 {
			line += " (" + strings.Join(hosts, ", ") + ")"
		}
		if !p.Acknowledged {
			line += ", niet bevestigd"
		}
		out = append(out, line)
	}
	return out
}
