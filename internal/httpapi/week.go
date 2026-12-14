package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/backups"
)

// "Deze week" (fase 50): voor de maandagronde op één plek wat de laatste
// zeven dagen gebeurde en wat nog openstaat: updates, back-ups, drift en
// alarmen. Alleen lezen, uit gegevens die ClusterForge al heeft; elke regel
// verwijst naar de pagina waar je het oplost.

const weekDays = 7

// weekLine is één regel in een blok van "Deze week".
type weekLine struct {
	// Tone: red (moet je doen), amber (bekijken), green (gelukt), grey (ter info),
	// snoozed (weggezet, alleen in het weekrapport).
	Tone   string     `json:"tone"`
	Title  string     `json:"title"`
	Detail string     `json:"detail,omitempty"`
	Href   string     `json:"href,omitempty"`
	At     *time.Time `json:"at,omitempty"`
}

type weekSection struct {
	Key   string     `json:"key"`
	Title string     `json:"title"`
	Items []weekLine `json:"items"`
	// Open telt de rode en oranje regels: wat nog iets van je vraagt.
	Open int `json:"open"`
}

type weekReport struct {
	Since       time.Time     `json:"since"`
	GeneratedAt time.Time     `json:"generated_at"`
	Sections    []weekSection `json:"sections"`
}

// weekSectionOf bepaalt in welk blok een aandachtsregel hoort. Leeg: de
// regel valt weg, omdat het blok hem zelf al beter toont.
func weekSectionOf(id string) string {
	switch {
	case id == "drift", id == "incidents", id == "jobs-failed":
		return ""
	case strings.HasPrefix(id, "agents-upgrade"), id == "agents-outdated":
		return "updates"
	case strings.HasPrefix(id, "pbs-"), strings.HasPrefix(id, "backup"):
		return "backups"
	}
	return "alarms"
}

func (s *Server) GetWeek(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	rep, err := s.week(r.Context(), p, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) week(ctx context.Context, p auth.Principal, now time.Time) (weekReport, error) {
	since := now.Add(-weekDays * 24 * time.Hour)
	sec := map[string]*weekSection{
		"updates": {Key: "updates", Title: "Updates"},
		"backups": {Key: "backups", Title: "Back-ups"},
		"drift":   {Key: "drift", Title: "Drift"},
		"alarms":  {Key: "alarms", Title: "Alarmen"},
	}
	add := func(key string, l weekLine) { sec[key].Items = append(sec[key].Items, l) }

	// Wat nu aandacht vraagt, verdeeld over de blokken.
	att, err := s.attention(ctx, p)
	if err != nil {
		return weekReport{}, err
	}
	for _, it := range att.Items {
		key := weekSectionOf(it.Id)
		if key == "" {
			continue
		}
		add(key, weekLine{Tone: string(it.Tone), Title: it.Title, Detail: it.Detail, Href: it.Href})
	}

	if err := s.weekUpdates(ctx, since, add); err != nil {
		return weekReport{}, err
	}
	if err := s.weekBackups(ctx, since, add); err != nil {
		return weekReport{}, err
	}
	if err := s.weekDrift(ctx, since, add); err != nil {
		return weekReport{}, err
	}
	if err := s.weekAlarms(ctx, since, add); err != nil {
		return weekReport{}, err
	}

	out := weekReport{Since: since, GeneratedAt: now}
	rank := map[string]int{"red": 0, "amber": 1, "grey": 2, "green": 3}
	for _, key := range []string{"updates", "backups", "drift", "alarms"} {
		s := sec[key]
		if s.Items == nil {
			s.Items = []weekLine{}
		}
		slices.SortStableFunc(s.Items, func(a, b weekLine) int { return rank[a.Tone] - rank[b.Tone] })
		for _, l := range s.Items {
			if l.Tone == "red" || l.Tone == "amber" {
				s.Open++
			}
		}
		out.Sections = append(out.Sections, *s)
	}
	return out, nil
}

// weekJobs geeft de afgeronde taken van de soorten sinds since.
func (s *Server) weekJobs(ctx context.Context, since time.Time, kinds []string, exclude bool) ([]weekJob, error) {
	cond := "j.kind = ANY($2)"
	if exclude {
		cond = "NOT (j.kind = ANY($2))"
	}
	rows, err := s.pool.Query(ctx, `SELECT j.id, j.kind, j.title, j.status::text, coalesce(j.finished_at, j.created_at), j.error,
		coalesce(c.name, ''), coalesce(n.hostname, '')
		FROM jobs j
		LEFT JOIN nodes n ON n.id = j.node_id
		LEFT JOIN clusters c ON c.id = coalesce(j.cluster_id, n.cluster_id)
		WHERE coalesce(j.finished_at, j.created_at) >= $1 AND `+cond+`
		AND j.status IN ('succeeded', 'failed')
		ORDER BY coalesce(j.finished_at, j.created_at) DESC LIMIT 500`, since, kinds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []weekJob
	for rows.Next() {
		var j weekJob
		if err := rows.Scan(&j.ID, &j.Kind, &j.Title, &j.Status, &j.At, &j.Error, &j.Cluster, &j.Host); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

type weekJob struct {
	ID                                        uuid.UUID
	Kind, Title, Status, Error, Cluster, Host string
	At                                        time.Time
}

func (j weekJob) where() string {
	switch {
	case j.Cluster != "" && j.Host != "":
		return j.Cluster + " · " + j.Host
	case j.Cluster != "":
		return j.Cluster
	}
	return j.Host
}

func (j weekJob) href() string { return "/taken/detail?id=" + j.ID.String() }

// firstLine knipt een foutmelding af op de eerste regel.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

var weekUpdateKinds = []string{"updates.run", "updates.queue", "agents.upgrade"}

func (s *Server) weekUpdates(ctx context.Context, since time.Time, add func(string, weekLine)) error {
	// Wat er nog klaarstaat, per cluster.
	if s.updates != nil {
		nodes, err := s.updates.Overview(ctx)
		if err != nil {
			return err
		}
		type agg struct {
			nodes, total, security int
			reboot                 []string
		}
		byCluster := map[string]*agg{}
		var order []string
		for _, n := range nodes {
			name := n.ClusterName
			if name == "" {
				name = "Zonder cluster"
			}
			a, ok := byCluster[name]
			if !ok {
				a = &agg{}
				byCluster[name] = a
				order = append(order, name)
			}
			if u := n.Upgrades; u != nil && u.Total > 0 {
				a.nodes++
				a.total += u.Total
				a.security += u.Security
			}
			if n.RebootRequired {
				a.reboot = append(a.reboot, n.Hostname)
			}
		}
		slices.Sort(order)
		for _, name := range order {
			a := byCluster[name]
			if a.total > 0 {
				tone, detail := "grey", plural(a.nodes, "node", "nodes")
				if a.security > 0 {
					tone, detail = "amber", detail+", waarvan "+plural(a.security, "beveiligingsupdate", "beveiligingsupdates")
				}
				add("updates", weekLine{Tone: tone, Title: name + ": " + plural(a.total, "update klaar", "updates klaar"), Detail: detail, Href: "/updates"})
			}
			if len(a.reboot) > 0 {
				add("updates", weekLine{Tone: "amber", Title: name + ": " + plural(len(a.reboot), "node vraagt", "nodes vragen") + " een herstart",
					Detail: names(a.reboot), Href: "/updates"})
			}
		}
	}

	// Wat deze week bijgewerkt is, of mislukte.
	jobs, err := s.weekJobs(ctx, since, weekUpdateKinds, false)
	if err != nil {
		return err
	}
	var ok []string
	var lastOK time.Time
	for _, j := range jobs {
		at := j.At
		if j.Status == "failed" {
			add("updates", weekLine{Tone: "red", Title: "Mislukt: " + j.Title, Detail: strings.Trim(j.where()+" · "+firstLine(j.Error), " ·"), Href: j.href(), At: &at})
			continue
		}
		ok = append(ok, j.Title)
		if at.After(lastOK) {
			lastOK = at
		}
	}
	if len(ok) > 0 {
		add("updates", weekLine{Tone: "green", Title: plural(len(ok), "update-taak gelukt", "update-taken gelukt"), Detail: names(ok), Href: "/taken", At: &lastOK})
	}
	return nil
}

func (s *Server) weekBackups(ctx context.Context, since time.Time, add func(string, weekLine)) error {
	if s.backups != nil {
		ov, err := s.backups.Overview(ctx)
		if err != nil {
			return err
		}
		var fresh int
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
			href := "/back-ups"
			switch it.Freshness {
			case backups.OK:
				fresh++
			case backups.Missing:
				add("backups", weekLine{Tone: "red", Title: name + ": geen back-up", Detail: it.Reason, Href: href, At: it.Since})
			case backups.Stale:
				add("backups", weekLine{Tone: "red", Title: name + ": back-up te oud", Detail: it.Reason, Href: href, At: it.Since})
			default:
				add("backups", weekLine{Tone: "amber", Title: name + ": back-upstand onbekend", Detail: it.Reason, Href: href, At: it.Since})
			}
		}
		for _, c := range ov.Connections {
			if n := len(c.NotBackedUp); n > 0 {
				var vms []string
				for _, u := range c.NotBackedUp {
					label := u.Name
					if label == "" {
						label = fmt.Sprintf("%d", u.VMID)
					}
					vms = append(vms, label)
				}
				add("backups", weekLine{Tone: "amber", Title: c.Name + ": " + plural(n, "VM of container zit", "VM's of containers zitten") + " in geen back-upjob",
					Detail: names(vms), Href: "/back-ups"})
			}
		}
		if fresh > 0 {
			add("backups", weekLine{Tone: "green", Title: plural(fresh, "VM heeft", "VM's hebben") + " een verse back-up", Href: "/back-ups"})
		}
	}

	// Back-upcontroles en herstelrepetities van deze week.
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.kind, coalesce(r.result, ''), r.summary, coalesce(nullif(r.hostname, ''), c.name, ''), coalesce(r.finished_at, r.created_at)
		FROM test_runs r LEFT JOIN clusters c ON c.id = r.cluster_id
		WHERE r.kind IN ('backup.verify', 'dr.rehearsal') AND r.result IS NOT NULL AND r.result NOT IN ('canceled', 'skipped')
		AND coalesce(r.finished_at, r.created_at) >= $1
		ORDER BY coalesce(r.finished_at, r.created_at) DESC LIMIT 200`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	var passed []string
	var lastPass time.Time
	for rows.Next() {
		var id uuid.UUID
		var kind, result, summary, host string
		var at time.Time
		if err := rows.Scan(&id, &kind, &result, &summary, &host, &at); err != nil {
			return err
		}
		what := "Back-upcontrole"
		href := "/back-ups"
		if kind == "dr.rehearsal" {
			what, href = "Herstelrepetitie", "/tests"
		}
		switch result {
		case "pass":
			passed = append(passed, host)
			if at.After(lastPass) {
				lastPass = at
			}
		case "warning":
			add("backups", weekLine{Tone: "amber", Title: what + " met waarschuwing: " + host, Detail: firstLine(summary), Href: href, At: &at})
		default:
			add("backups", weekLine{Tone: "red", Title: what + " mislukt: " + host, Detail: firstLine(summary), Href: href, At: &at})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(passed) > 0 {
		add("backups", weekLine{Tone: "green", Title: plural(len(passed), "back-upcontrole geslaagd", "back-upcontroles geslaagd"), Detail: names(passed), Href: "/back-ups", At: &lastPass})
	}
	return nil
}

func (s *Server) weekDrift(ctx context.Context, since time.Time, add func(string, weekLine)) error {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, coalesce(c.id::text, ''), coalesce(c.name, ''), d.status, d.drift_since,
		jsonb_array_length(d.findings), d.error
		FROM drift_checks d JOIN nodes n ON n.id = d.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
		WHERE n.lifecycle = 'active' AND d.status IN ('drift', 'error')
		ORDER BY c.name, n.hostname`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var host, cid, cname, status, errText string
		var driftSince *time.Time
		var findings int
		if err := rows.Scan(&id, &host, &cid, &cname, &status, &driftSince, &findings, &errText); err != nil {
			return err
		}
		href := "/nodes/detail?id=" + id.String()
		if cid != "" {
			href = "/clusters/detail?id=" + cid + "#drift"
		}
		title := host
		if cname != "" {
			title = cname + " · " + host
		}
		if status == "error" {
			add("drift", weekLine{Tone: "grey", Title: title + ": driftcontrole lukt niet", Detail: firstLine(errText), Href: href})
			continue
		}
		detail := plural(findings, "afwijking", "afwijkingen")
		if driftSince != nil && driftSince.Before(since) {
			detail += ", al langer dan een week"
		}
		add("drift", weekLine{Tone: "amber", Title: title + ": wijkt af van de gewenste staat", Detail: detail, Href: href, At: driftSince})
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// Drift die deze week rechtgezet is.
	var resolved int
	var last *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT count(*), max(ts) FROM events WHERE action = 'drift.resolved' AND ts >= $1`, since).Scan(&resolved, &last); err != nil {
		return err
	}
	if resolved > 0 {
		add("drift", weekLine{Tone: "green", Title: plural(resolved, "keer drift rechtgezet", "keer drift rechtgezet"), Href: "/logboek", At: last})
	}
	return nil
}

func (s *Server) weekAlarms(ctx context.Context, since time.Time, add func(string, weekLine)) error {
	// Incidenten van deze week, en oudere die nog open staan.
	rows, err := s.pool.Query(ctx, `SELECT id, number, title, severity, status, started_at, resolved_at FROM incidents
		WHERE NOT caused_by_test AND (status = 'open' OR started_at >= $1 OR resolved_at >= $1)
		ORDER BY started_at DESC LIMIT 200`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	var resolved []string
	var lastResolved time.Time
	for rows.Next() {
		var id uuid.UUID
		var number int
		var title, severity, status string
		var started time.Time
		var resolvedAt *time.Time
		if err := rows.Scan(&id, &number, &title, &severity, &status, &started, &resolvedAt); err != nil {
			return err
		}
		label := fmt.Sprintf("#%d %s", number, title)
		if status == "open" {
			tone := "amber"
			if severity != "low" {
				tone = "red"
			}
			add("alarms", weekLine{Tone: tone, Title: "Open incident " + label, Href: "/incidenten/detail?id=" + id.String(), At: &started})
			continue
		}
		resolved = append(resolved, label)
		if resolvedAt != nil && resolvedAt.After(lastResolved) {
			lastResolved = *resolvedAt
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(resolved) > 0 {
		add("alarms", weekLine{Tone: "green", Title: plural(len(resolved), "incident opgelost", "incidenten opgelost"), Detail: names(resolved), Href: "/incidenten", At: &lastResolved})
	}

	// Andere taken die deze week mislukten (updates staan bij Updates).
	jobs, err := s.weekJobs(ctx, since, weekUpdateKinds, true)
	if err != nil {
		return err
	}
	var failed []string
	var lastFailed time.Time
	for _, j := range jobs {
		if j.Status != "failed" {
			continue
		}
		failed = append(failed, j.Title)
		if j.At.After(lastFailed) {
			lastFailed = j.At
		}
	}
	if len(failed) > 0 {
		add("alarms", weekLine{Tone: "amber", Title: plural(len(failed), "taak mislukt", "taken mislukt") + " deze week", Detail: names(failed), Href: "/taken", At: &lastFailed})
	}
	return nil
}
