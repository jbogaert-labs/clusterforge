package monitor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Maintenance windows: planned periods (once, daily, weekly or monthly) in
// which the hosts in scope do not alert. Their problems still open, marked
// as in maintenance, and alert when the window ends if they are still
// there. A window without data collection also drops the values of those
// hosts.

// Maintenance events.
const (
	EventMaintenanceSaved   = "monitor.maintenance_saved"
	EventMaintenanceDeleted = "monitor.maintenance_deleted"
)

// PeriodTypes are the kinds of period of a maintenance window.
var PeriodTypes = []string{"once", "daily", "weekly", "monthly"}

const (
	maxPeriods      = 20
	maxPeriodLength = 31 * 24 * time.Hour
)

// Period is one recurring (or one-time) slot of a maintenance window.
//   - once: from Start for Duration.
//   - daily: every Every days from the day the window became active, at StartTime.
//   - weekly: every Every weeks on Days (1 Monday .. 7 Sunday), at StartTime.
//   - monthly: in Months (1-12, empty = every month) on Day of the month, or
//     on Days of week Week (1-4, 5 = the last one), at StartTime.
type Period struct {
	Type      string     `json:"type"`
	Start     *time.Time `json:"start,omitempty"`
	StartTime string     `json:"start_time,omitempty"`
	Duration  string     `json:"duration"`
	Every     int        `json:"every,omitempty"`
	Days      []int      `json:"days,omitempty"`
	Day       int        `json:"day,omitempty"`
	Week      int        `json:"week,omitempty"`
	Months    []int      `json:"months,omitempty"`

	dur  time.Duration
	hour int
	min  int
}

// Maintenance is a saved maintenance window.
type Maintenance struct {
	ID          uuid.UUID   `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	ActiveSince time.Time   `json:"active_since"`
	ActiveTill  *time.Time  `json:"active_till"`
	Timezone    string      `json:"timezone"`
	Collect     bool        `json:"collect"`
	HostIDs     []uuid.UUID `json:"host_ids"`
	ClusterIDs  []uuid.UUID `json:"cluster_ids"`
	HostTags    []Tag       `json:"host_tags"`
	Periods     []Period    `json:"periods"`
	// Active says whether the window is on now; ActiveUntil is when the
	// current period ends.
	Active      bool       `json:"active"`
	ActiveUntil *time.Time `json:"active_until"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`

	loc *time.Location
}

// MaintenanceInput is a maintenance window as a user saves it.
type MaintenanceInput struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	ActiveSince *time.Time  `json:"active_since"`
	ActiveTill  *time.Time  `json:"active_till"`
	Timezone    string      `json:"timezone"`
	Collect     *bool       `json:"collect"`
	HostIDs     []uuid.UUID `json:"host_ids"`
	ClusterIDs  []uuid.UUID `json:"cluster_ids"`
	HostTags    []Tag       `json:"host_tags"`
	Periods     []Period    `json:"periods"`
}

var clockTime = regexp.MustCompile(`^([01]?[0-9]|2[0-3]):([0-5][0-9])$`)

func (p *Period) normalize(i int) error {
	if err := oneOf("periode", p.Type, PeriodTypes); err != nil {
		return err
	}
	d, err := zbxSeconds(strings.TrimSpace(p.Duration))
	if err != nil || d < time.Minute || d > maxPeriodLength {
		return invalid("periode %d: duur tussen 1m en 31d, bijvoorbeeld 2h", i+1)
	}
	p.dur = d
	if p.Type == "once" {
		if p.Start == nil {
			return invalid("periode %d: kies een begin", i+1)
		}
		p.StartTime, p.Every, p.Days, p.Day, p.Week, p.Months = "", 0, nil, 0, 0, nil
		return nil
	}
	p.Start = nil
	m := clockTime.FindStringSubmatch(strings.TrimSpace(p.StartTime))
	if m == nil {
		return invalid("periode %d: beginuur als UU:MM, bijvoorbeeld 02:00", i+1)
	}
	p.hour, p.min = atoiSmall(m[1]), atoiSmall(m[2])
	p.StartTime = m[0]
	if p.Every <= 0 {
		p.Every = 1
	}
	if p.Every > 365 {
		return invalid("periode %d: om de hoeveel hoogstens 365", i+1)
	}
	for _, d := range p.Days {
		if d < 1 || d > 7 {
			return invalid("periode %d: dagen van de week zijn 1 (maandag) tot 7 (zondag)", i+1)
		}
	}
	slices.Sort(p.Days)
	p.Days = slices.Compact(p.Days)
	switch p.Type {
	case "daily":
		p.Days, p.Day, p.Week, p.Months = nil, 0, 0, nil
	case "weekly":
		if len(p.Days) == 0 {
			return invalid("periode %d: kies minstens één dag van de week", i+1)
		}
		p.Day, p.Week, p.Months = 0, 0, nil
	case "monthly":
		p.Every = 1
		for _, mo := range p.Months {
			if mo < 1 || mo > 12 {
				return invalid("periode %d: maanden zijn 1 tot 12", i+1)
			}
		}
		slices.Sort(p.Months)
		p.Months = slices.Compact(p.Months)
		switch {
		case p.Day > 0:
			if p.Day > 31 {
				return invalid("periode %d: dag van de maand 1 tot 31", i+1)
			}
			p.Days, p.Week = nil, 0
		case p.Week >= 1 && p.Week <= 5 && len(p.Days) > 0:
		default:
			return invalid("periode %d: kies een dag van de maand, of een week (1-5) met dagen", i+1)
		}
	}
	return nil
}

func atoiSmall(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func (in *MaintenanceInput) normalize() (*time.Location, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return nil, invalid("geef het onderhoud een naam (hoogstens 128 tekens)")
	}
	if len(in.Description) > 2000 {
		return nil, invalid("beschrijving te lang (hoogstens 2000 tekens)")
	}
	in.Timezone = strings.TrimSpace(in.Timezone)
	loc, err := maintenanceZone(in.Timezone)
	if err != nil {
		return nil, invalid("onbekende tijdzone %s", in.Timezone)
	}
	if in.ActiveSince == nil {
		now := time.Now().Truncate(time.Minute)
		in.ActiveSince = &now
	}
	if in.ActiveTill != nil && !in.ActiveTill.After(*in.ActiveSince) {
		return nil, invalid("het einde moet na het begin liggen")
	}
	if in.Collect == nil {
		t := true
		in.Collect = &t
	}
	if in.HostIDs == nil {
		in.HostIDs = []uuid.UUID{}
	}
	if in.ClusterIDs == nil {
		in.ClusterIDs = []uuid.UUID{}
	}
	if in.HostTags == nil {
		in.HostTags = []Tag{}
	}
	for i := range in.HostTags {
		in.HostTags[i].Tag = strings.TrimSpace(in.HostTags[i].Tag)
		if in.HostTags[i].Tag == "" {
			return nil, invalid("hosttag %d: geef een naam", i+1)
		}
	}
	if len(in.HostIDs)+len(in.ClusterIDs)+len(in.HostTags) == 0 {
		return nil, invalid("kies minstens één host, cluster of hosttag")
	}
	if len(in.Periods) == 0 || len(in.Periods) > maxPeriods {
		return nil, invalid("geef 1 tot %d periodes", maxPeriods)
	}
	for i := range in.Periods {
		if err := in.Periods[i].normalize(i); err != nil {
			return nil, err
		}
	}
	return loc, nil
}

// serverZone is the time zone of the server; tests replace it.
var serverZone = func() *time.Location { return time.Local }

// maintenanceZone gives the time zone of a window. Empty is the time zone
// of the server, as the form says; time.LoadLocation("") would be UTC.
func maintenanceZone(name string) (*time.Location, error) {
	if name == "" {
		return serverZone(), nil
	}
	return time.LoadLocation(name)
}

// activeAt says whether the window is on at now, and until when.
func (m *Maintenance) activeAt(now time.Time) (bool, time.Time) {
	if now.Before(m.ActiveSince) || (m.ActiveTill != nil && !now.Before(*m.ActiveTill)) {
		return false, time.Time{}
	}
	loc := m.loc
	if loc == nil {
		loc = time.Local
	}
	var until time.Time
	for i := range m.Periods {
		p := &m.Periods[i]
		if p.dur == 0 {
			if p.normalize(i) != nil {
				continue
			}
		}
		for _, start := range p.startsAround(now, m.ActiveSince, loc) {
			end := start.Add(p.dur)
			if !now.Before(start) && now.Before(end) && end.After(until) {
				until = end
			}
		}
	}
	if until.IsZero() {
		return false, time.Time{}
	}
	if m.ActiveTill != nil && until.After(*m.ActiveTill) {
		until = *m.ActiveTill
	}
	return true, until
}

// startsAround gives the starts of the period that could cover now: on the
// days from now back over its duration.
func (p *Period) startsAround(now, since time.Time, loc *time.Location) []time.Time {
	if p.Type == "once" {
		return []time.Time{*p.Start}
	}
	var out []time.Time
	local := now.In(loc)
	day0 := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	back := int(p.dur/(24*time.Hour)) + 1
	sinceLocal := since.In(loc)
	sinceDay := time.Date(sinceLocal.Year(), sinceLocal.Month(), sinceLocal.Day(), 0, 0, 0, 0, loc)
	for i := 0; i <= back; i++ {
		d := day0.AddDate(0, 0, -i)
		if d.Before(sinceDay) {
			break
		}
		if !p.matchesDay(d, sinceDay) {
			continue
		}
		out = append(out, time.Date(d.Year(), d.Month(), d.Day(), p.hour, p.min, 0, 0, loc))
	}
	return out
}

// isoWeekday gives 1 for Monday to 7 for Sunday.
func isoWeekday(d time.Time) int {
	w := int(d.Weekday())
	if w == 0 {
		return 7
	}
	return w
}

// daysBetween counts calendar days from a to b (both at midnight, same zone).
func daysBetween(a, b time.Time) int {
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua) / (24 * time.Hour))
}

func (p *Period) matchesDay(d, sinceDay time.Time) bool {
	switch p.Type {
	case "daily":
		return daysBetween(sinceDay, d)%p.Every == 0
	case "weekly":
		if !slices.Contains(p.Days, isoWeekday(d)) {
			return false
		}
		// Weeks counted from the Monday of the week the window started.
		monday := sinceDay.AddDate(0, 0, 1-isoWeekday(sinceDay))
		return (daysBetween(monday, d)/7)%p.Every == 0
	case "monthly":
		if len(p.Months) > 0 && !slices.Contains(p.Months, int(d.Month())) {
			return false
		}
		if p.Day > 0 {
			return d.Day() == p.Day
		}
		if !slices.Contains(p.Days, isoWeekday(d)) {
			return false
		}
		if p.Week == 5 {
			return d.AddDate(0, 0, 7).Month() != d.Month()
		}
		return (d.Day()-1)/7+1 == p.Week
	}
	return false
}

// covers says whether the window applies to a host (or the stand-in of a
// cluster).
func (m *Maintenance) covers(h *engHost) bool {
	if h.isCluster {
		return slices.Contains(m.ClusterIDs, h.id)
	}
	if slices.Contains(m.HostIDs, h.id) || (h.clusterID != nil && slices.Contains(m.ClusterIDs, *h.clusterID)) {
		return true
	}
	if len(m.HostTags) == 0 {
		return false
	}
	tags := h.allTags()
	for _, want := range m.HostTags {
		ok := false
		for _, t := range tags {
			if t.Tag == want.Tag && (want.Value == "" || t.Value == want.Value) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

const maintenanceSelect = `SELECT id, name, description, active_since, active_till, timezone, collect, host_ids, cluster_ids, host_tags, periods, created_at, updated_at FROM mon_maintenances`

func scanMaintenance(row pgx.Row, now time.Time) (Maintenance, error) {
	var m Maintenance
	var tags, periods []byte
	if err := row.Scan(&m.ID, &m.Name, &m.Description, &m.ActiveSince, &m.ActiveTill, &m.Timezone, &m.Collect,
		&m.HostIDs, &m.ClusterIDs, &tags, &periods, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return m, err
	}
	unjs(tags, &m.HostTags)
	unjs(periods, &m.Periods)
	if m.HostTags == nil {
		m.HostTags = []Tag{}
	}
	if m.Periods == nil {
		m.Periods = []Period{}
	}
	if loc, err := maintenanceZone(m.Timezone); err == nil {
		m.loc = loc
	}
	if on, until := m.activeAt(now); on {
		m.Active, m.ActiveUntil = true, &until
	}
	return m, nil
}

// Maintenances lists the maintenance windows, the active ones first.
func (s *Service) Maintenances(ctx context.Context) ([]Maintenance, error) {
	rows, err := s.pool.Query(ctx, maintenanceSelect+` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	out := []Maintenance{}
	for rows.Next() {
		m, err := scanMaintenance(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b Maintenance) int {
		switch {
		case a.Active == b.Active:
			return 0
		case a.Active:
			return -1
		}
		return 1
	})
	return out, nil
}

// Maintenance gives one maintenance window.
func (s *Service) Maintenance(ctx context.Context, id uuid.UUID) (Maintenance, error) {
	m, err := scanMaintenance(s.pool.QueryRow(ctx, maintenanceSelect+` WHERE id = $1`, id), time.Now())
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// SaveMaintenance adds a maintenance window, or changes the one with id.
func (s *Service) SaveMaintenance(ctx context.Context, actor events.Actor, id *uuid.UUID, in MaintenanceInput) (Maintenance, error) {
	if _, err := in.normalize(); err != nil {
		return Maintenance{}, err
	}
	var mid uuid.UUID
	var err error
	args := []any{in.Name, in.Description, *in.ActiveSince, in.ActiveTill, in.Timezone, *in.Collect, in.HostIDs, in.ClusterIDs, js(in.HostTags), js(in.Periods)}
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_maintenances (name, description, active_since, active_till, timezone, collect, host_ids, cluster_ids, host_tags, periods)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, args...).Scan(&mid)
	} else {
		mid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_maintenances SET name = $2, description = $3, active_since = $4, active_till = $5, timezone = $6,
			collect = $7, host_ids = $8, cluster_ids = $9, host_tags = $10, periods = $11, updated_at = now() WHERE id = $1`, append([]any{mid}, args...)...)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return Maintenance{}, ErrNotFound
		}
	}
	if err != nil {
		return Maintenance{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_maintenance", mid, EventMaintenanceSaved, map[string]any{"name": in.Name, "periods": len(in.Periods)})
	return s.Maintenance(ctx, mid)
}

// DeleteMaintenance removes a maintenance window. Problems it held back
// alert in the next round if they are still there.
func (s *Service) DeleteMaintenance(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.Maintenance(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_maintenances WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_maintenance", id, EventMaintenanceDeleted, map[string]any{"name": old.Name})
	return nil
}

// activeMaintenances gives the windows that are on now.
func (s *Service) activeMaintenances(ctx context.Context, now time.Time) ([]Maintenance, error) {
	rows, err := s.pool.Query(ctx, maintenanceSelect+` WHERE active_since <= $1 AND (active_till IS NULL OR active_till > $1) ORDER BY name`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Maintenance
	for rows.Next() {
		m, err := scanMaintenance(rows, now)
		if err != nil {
			return nil, err
		}
		if m.Active {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

// maintenanceFor gives the name of the first active window that covers h.
func maintenanceFor(ms []Maintenance, h *engHost) (string, bool) {
	for i := range ms {
		if ms[i].covers(h) {
			return ms[i].Name, true
		}
	}
	return "", false
}

// noDataHosts are the hosts whose values a window without data collection
// drops.
func noDataHosts(ms []Maintenance, hosts []*engHost) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for i := range ms {
		if ms[i].Collect {
			continue
		}
		for _, h := range hosts {
			if ms[i].covers(h) {
				out[h.id] = true
			}
		}
	}
	return out
}
