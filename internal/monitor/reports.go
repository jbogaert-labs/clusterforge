package monitor

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Reports: availability per host and the problems that came most often
// over a period, on request in the web interface or on a schedule through
// the notification channels (as a summary), next to the SLA of services.
// Problems held back by a maintenance window do not count.

// Report events.
const (
	EventReportSaved   = "monitor.report_saved"
	EventReportDeleted = "monitor.report_deleted"
	// EventReport carries a scheduled report to the notification channels.
	EventReport = "monitor.report"
)

// ReportKinds and ReportPeriods are the kinds and periods of a scheduled
// report.
var (
	ReportKinds   = []string{"availability", "top", "services"}
	ReportPeriods = []string{"week", "month"}
)

// ReportFilter limits a report.
type ReportFilter struct {
	From, To    time.Time
	MinSeverity int
	HostTags    []Tag
	Limit       int
}

// AvailabilityRow is the availability of one host over the period.
type AvailabilityRow struct {
	HostID         uuid.UUID `json:"host_id"`
	Host           string    `json:"host"`
	ClusterName    string    `json:"cluster_name"`
	Availability   float64   `json:"availability"`
	ProblemSeconds float64   `json:"problem_seconds"`
	Problems       int       `json:"problems"`
	WorstSeverity  int       `json:"worst_severity"`
}

// TopRow is one problem name with how often it came over the period.
type TopRow struct {
	Name          string  `json:"name"`
	Count         int     `json:"count"`
	Hosts         int     `json:"hosts"`
	TotalSeconds  float64 `json:"total_seconds"`
	WorstSeverity int     `json:"worst_severity"`
	Acked         int     `json:"acked"`
}

// reportProblems loads the problems that touch the period and pass the
// filter and the scope, clipped to the period.
func (s *Service) reportProblems(ctx context.Context, f ReportFilter, sc *Scope) ([]slaProblem, map[uuid.UUID]Host, error) {
	hosts, err := s.HostsIn(ctx, sc)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[uuid.UUID]Host, len(hosts))
	for _, h := range hosts {
		if len(f.HostTags) == 0 || (&Scope{HostTags: f.HostTags, restricted: true}).AllowsHost(h) {
			byID[h.ID] = h
		}
	}
	probs, err := s.listProblems(ctx, `p.opened_at < $1 AND (p.resolved_at IS NULL OR p.resolved_at > $2) AND p.severity >= $3 AND p.host_id IS NOT NULL`,
		f.To, f.From, f.MinSeverity)
	if err != nil {
		return nil, nil, err
	}
	var out []slaProblem
	for _, p := range probs {
		if _, ok := byID[*p.HostID]; !ok || strings.HasPrefix(p.Suppressed, suppressMaint) {
			continue
		}
		st, en := p.OpenedAt, f.To
		if p.ResolvedAt != nil && p.ResolvedAt.Before(en) {
			en = *p.ResolvedAt
		}
		if st.Before(f.From) {
			st = f.From
		}
		if en.After(st) {
			out = append(out, slaProblem{p, st, en})
		}
	}
	return out, byID, nil
}

// AvailabilityReport gives per host the share of the period without an
// open problem from the minimum severity, worst first.
func (s *Service) AvailabilityReport(ctx context.Context, f ReportFilter, sc *Scope) ([]AvailabilityRow, error) {
	probs, hosts, err := s.reportProblems(ctx, f, sc)
	if err != nil {
		return nil, err
	}
	per := map[uuid.UUID][]interval{}
	rows := map[uuid.UUID]*AvailabilityRow{}
	for id, h := range hosts {
		rows[id] = &AvailabilityRow{HostID: id, Host: h.Name, ClusterName: h.ClusterName, WorstSeverity: -1}
	}
	for _, p := range probs {
		id := *p.p.HostID
		per[id] = append(per[id], interval{p.start, p.end, []string{p.p.Name}})
		r := rows[id]
		r.Problems++
		r.WorstSeverity = max(r.WorstSeverity, p.p.Severity)
	}
	out := make([]AvailabilityRow, 0, len(rows))
	for id, r := range rows {
		m := mergeIntervals(per[id])
		r.ProblemSeconds = math.Round(downSeconds(m))
		r.Availability = uptime(m, f.From, f.To)
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Availability != out[j].Availability {
			return out[i].Availability < out[j].Availability
		}
		return strings.ToLower(out[i].Host) < strings.ToLower(out[j].Host)
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// TopReport gives the problem names that came most often, with how long
// they lasted together.
func (s *Service) TopReport(ctx context.Context, f ReportFilter, sc *Scope) ([]TopRow, error) {
	probs, _, err := s.reportProblems(ctx, f, sc)
	if err != nil {
		return nil, err
	}
	byName := map[string]*TopRow{}
	hosts := map[string]map[uuid.UUID]bool{}
	for _, p := range probs {
		r := byName[p.p.Name]
		if r == nil {
			r = &TopRow{Name: p.p.Name, WorstSeverity: -1}
			byName[p.p.Name] = r
			hosts[p.p.Name] = map[uuid.UUID]bool{}
		}
		// Count a problem only where it opened in the period.
		if !p.p.OpenedAt.Before(f.From) {
			r.Count++
			if p.p.AcknowledgedAt != nil {
				r.Acked++
			}
		}
		hosts[p.p.Name][*p.p.HostID] = true
		r.TotalSeconds += math.Round(p.end.Sub(p.start).Seconds())
		r.WorstSeverity = max(r.WorstSeverity, p.p.Severity)
	}
	out := make([]TopRow, 0, len(byName))
	for name, r := range byName {
		r.Hosts = len(hosts[name])
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].TotalSeconds != out[j].TotalSeconds {
			return out[i].TotalSeconds > out[j].TotalSeconds
		}
		return out[i].Name < out[j].Name
	})
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- scheduled reports ---

// MonReport is a scheduled report.
type MonReport struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Period      string     `json:"period"`
	Weekday     int        `json:"weekday"`
	Hour        int        `json:"hour"`
	MinSeverity int        `json:"min_severity"`
	HostTags    []Tag      `json:"host_tags"`
	Channels    []string   `json:"channels"`
	Enabled     bool       `json:"enabled"`
	LastSentAt  *time.Time `json:"last_sent_at"`
}

// MonReportInput is a scheduled report as a user saves it.
type MonReportInput struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Period      string   `json:"period"`
	Weekday     int      `json:"weekday"`
	Hour        int      `json:"hour"`
	MinSeverity int      `json:"min_severity"`
	HostTags    []Tag    `json:"host_tags"`
	Channels    []string `json:"channels"`
	Enabled     *bool    `json:"enabled"`
}

func (in *MonReportInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("geef het rapport een naam (hoogstens 128 tekens)")
	}
	if err := oneOf("soort rapport", in.Kind, ReportKinds); err != nil {
		return err
	}
	if in.Period == "" {
		in.Period = "week"
	}
	if err := oneOf("periode", in.Period, ReportPeriods); err != nil {
		return err
	}
	if in.Weekday < 0 || in.Weekday > 6 || in.Hour < 0 || in.Hour > 23 {
		return invalid("dag moet tussen 0 en 6 en uur tussen 0 en 23 liggen")
	}
	if in.MinSeverity < 0 || in.MinSeverity > 5 {
		return invalid("ernst moet tussen 0 en 5 liggen")
	}
	tags := []Tag{}
	for _, t := range in.HostTags {
		t.Tag, t.Value = strings.TrimSpace(t.Tag), strings.TrimSpace(t.Value)
		if t.Tag != "" {
			tags = append(tags, t)
		}
	}
	in.HostTags = tags
	ch := []string{}
	for _, c := range in.Channels {
		if c = strings.TrimSpace(c); c != "" {
			ch = append(ch, c)
		}
	}
	in.Channels = ch
	if in.Enabled == nil {
		t := true
		in.Enabled = &t
	}
	return nil
}

const reportSelect = `SELECT id, name, kind, period, weekday, hour, min_severity, host_tags, channels, enabled, last_sent_at FROM mon_reports`

func scanReport(row pgx.Row) (MonReport, error) {
	var r MonReport
	var tags []byte
	if err := row.Scan(&r.ID, &r.Name, &r.Kind, &r.Period, &r.Weekday, &r.Hour, &r.MinSeverity, &tags, &r.Channels, &r.Enabled, &r.LastSentAt); err != nil {
		return r, err
	}
	r.HostTags = []Tag{}
	unjs(tags, &r.HostTags)
	if r.Channels == nil {
		r.Channels = []string{}
	}
	return r, nil
}

// Reports lists the scheduled reports.
func (s *Service) Reports(ctx context.Context) ([]MonReport, error) {
	rows, err := s.pool.Query(ctx, reportSelect+` ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonReport{}
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) reportByID(ctx context.Context, id uuid.UUID) (MonReport, error) {
	r, err := scanReport(s.pool.QueryRow(ctx, reportSelect+` WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// SaveReport adds a scheduled report, or changes the one with id.
func (s *Service) SaveReport(ctx context.Context, actor events.Actor, id *uuid.UUID, in MonReportInput) (MonReport, error) {
	if err := in.normalize(); err != nil {
		return MonReport{}, err
	}
	var rid uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_reports (name, kind, period, weekday, hour, min_severity, host_tags, channels, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
			in.Name, in.Kind, in.Period, in.Weekday, in.Hour, in.MinSeverity, js(in.HostTags), in.Channels, *in.Enabled).Scan(&rid)
	} else {
		rid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_reports SET name = $2, kind = $3, period = $4, weekday = $5, hour = $6, min_severity = $7,
			host_tags = $8, channels = $9, enabled = $10, updated_at = now() WHERE id = $1`,
			rid, in.Name, in.Kind, in.Period, in.Weekday, in.Hour, in.MinSeverity, js(in.HostTags), in.Channels, *in.Enabled)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return MonReport{}, ErrNotFound
		}
	}
	if err != nil {
		return MonReport{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_report", rid, EventReportSaved, map[string]any{"name": in.Name, "kind": in.Kind, "period": in.Period})
	return s.reportByID(ctx, rid)
}

// DeleteReport removes a scheduled report.
func (s *Service) DeleteReport(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.reportByID(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_reports WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_report", id, EventReportDeleted, map[string]any{"name": old.Name})
	return nil
}

// reportDue says whether a report should go out at now (local time of the
// server), and the period it covers.
func reportDue(r MonReport, now time.Time) (from, to time.Time, due bool) {
	if !r.Enabled || now.Hour() < r.Hour {
		return
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), r.Hour, 0, 0, 0, now.Location())
	switch r.Period {
	case "month":
		if now.Day() != 1 {
			return
		}
		to = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		from = to.AddDate(0, -1, 0)
	default:
		if int(now.Weekday()) != r.Weekday {
			return
		}
		to = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		from = to.AddDate(0, 0, -7)
	}
	if r.LastSentAt != nil && !r.LastSentAt.Before(day) {
		return
	}
	return from, to, true
}

// SendReport builds a report over a period and writes it as an event for
// the notification channels.
func (s *Service) SendReport(ctx context.Context, r MonReport, from, to time.Time) error {
	f := ReportFilter{From: from, To: to, MinSeverity: r.MinSeverity, HostTags: r.HostTags, Limit: 10}
	payload := map[string]any{"name": r.Name, "kind": r.Kind, "period": r.Period, "from": from, "to": to, "notify": true}
	if len(r.Channels) > 0 {
		payload["channels"] = r.Channels
	}
	var lines []map[string]any
	switch r.Kind {
	case "availability":
		rows, err := s.AvailabilityReport(ctx, f, nil)
		if err != nil {
			return err
		}
		total, n := 0.0, 0
		for _, x := range rows {
			total += x.Availability
			n++
		}
		if n > 0 {
			payload["average"] = math.Round(100*total/float64(n)) / 100
		}
		payload["hosts"] = n
		for _, x := range rows {
			if x.Problems == 0 {
				break
			}
			lines = append(lines, map[string]any{"name": x.Host, "value": x.Availability, "count": x.Problems})
		}
	case "top":
		rows, err := s.TopReport(ctx, f, nil)
		if err != nil {
			return err
		}
		for _, x := range rows {
			lines = append(lines, map[string]any{"name": x.Name, "value": x.TotalSeconds, "count": x.Count, "hosts": x.Hosts})
		}
	case "services":
		list, err := s.loadServices(ctx)
		if err != nil {
			return err
		}
		e, err := s.newServiceEval(ctx, list, from, to)
		if err != nil {
			return err
		}
		for _, sv := range list {
			up := uptime(e.down(sv.ID, 0), from, to)
			lines = append(lines, map[string]any{"name": sv.Name, "value": up, "target": sv.SLATarget, "met": up >= sv.SLATarget})
		}
	}
	if len(lines) > 10 {
		lines = lines[:10]
	}
	payload["lines"] = lines
	if _, err := s.pool.Exec(ctx, `UPDATE mon_reports SET last_sent_at = now() WHERE id = $1`, r.ID); err != nil {
		return err
	}
	if s.ev == nil {
		return nil
	}
	return s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_report", SubjectID: r.ID.String(),
		Action: EventReport, Payload: payload})
}

// maybeReports sends the scheduled reports that are due.
func (s *Service) maybeReports(ctx context.Context, now time.Time) error {
	list, err := s.Reports(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if from, to, due := reportDue(r, now); due {
			if err := s.SendReport(ctx, r, from, to); err != nil {
				return err
			}
		}
	}
	return nil
}

// SendReportNow sends a scheduled report at once, over the period that
// ended at the start of today (week) or this month (month).
func (s *Service) SendReportNow(ctx context.Context, id uuid.UUID) error {
	r, err := s.reportByID(ctx, id)
	if err != nil {
		return err
	}
	now := time.Now()
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	from := to.AddDate(0, 0, -7)
	if r.Period == "month" {
		to = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		from = to.AddDate(0, -1, 0)
	}
	return s.SendReport(ctx, r, from, to)
}
