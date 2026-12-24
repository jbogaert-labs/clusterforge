package monitor

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Services and SLA: a tree of business services above the hosts. A service
// is in problem when an open problem carries its tags (host tags, role,
// cluster and environment, as on the problems page) at or above its
// minimum severity, or through its children: with algorithm "worst" when
// any child is, with "all" only when every child is (redundant parts).
// The SLA is the share of a period the service was not in problem;
// problems held back by a maintenance window do not count.

// Events of the services.
const (
	EventServiceSaved   = "monitor.service_saved"
	EventServiceDeleted = "monitor.service_deleted"
)

// ServiceAlgorithms say how children make a service go down.
var ServiceAlgorithms = []string{"worst", "all"}

// maxSLADays is the longest SLA period.
const maxSLADays = 365

// MonService is a business service.
type MonService struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	ParentID    *uuid.UUID `json:"parent_id"`
	// ProblemTags must all be on a problem (an empty value matches any).
	ProblemTags []Tag     `json:"problem_tags"`
	MinSeverity int       `json:"min_severity"`
	Algorithm   string    `json:"algorithm"`
	SLATarget   float64   `json:"sla_target"`
	CreatedAt   time.Time `json:"created_at"`
	// Down says the service is in problem now; Severity is the worst open
	// problem behind it (-1 when fine); Problems counts them.
	Down     bool `json:"down"`
	Severity int  `json:"severity"`
	Problems int  `json:"problems"`
	// SLA7 and SLA30 are the uptime in percent over 7 and 30 days.
	SLA7  float64 `json:"sla_7d"`
	SLA30 float64 `json:"sla_30d"`
}

// MonServiceInput creates or changes a service.
type MonServiceInput struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	ParentID    *uuid.UUID `json:"parent_id"`
	ProblemTags []Tag      `json:"problem_tags"`
	MinSeverity int        `json:"min_severity"`
	Algorithm   string     `json:"algorithm"`
	SLATarget   float64    `json:"sla_target"`
}

func (in *MonServiceInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("een naam van 1 tot 128 tekens is nodig")
	}
	if in.Algorithm == "" {
		in.Algorithm = "worst"
	}
	if err := oneOf("algorithm", in.Algorithm, ServiceAlgorithms); err != nil {
		return err
	}
	if in.MinSeverity < 0 || in.MinSeverity > 5 {
		return invalid("de minimale ernst ligt tussen 0 en 5")
	}
	if in.SLATarget == 0 {
		in.SLATarget = 99.9
	}
	if in.SLATarget < 0 || in.SLATarget > 100 {
		return invalid("het SLA-doel ligt tussen 0 en 100 procent")
	}
	tags := []Tag{}
	for _, t := range in.ProblemTags {
		t.Tag, t.Value = strings.TrimSpace(t.Tag), strings.TrimSpace(t.Value)
		if t.Tag != "" {
			tags = append(tags, t)
		}
	}
	in.ProblemTags = tags
	return nil
}

// SLAPeriod is a time the service was in problem.
type SLAPeriod struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Problems are the names of the problems behind it.
	Problems []string `json:"problems"`
}

// SLAReport is the SLA of a service over a period.
type SLAReport struct {
	ServiceID       uuid.UUID   `json:"service_id"`
	From            time.Time   `json:"from"`
	To              time.Time   `json:"to"`
	Uptime          float64     `json:"uptime"`
	DowntimeSeconds int64       `json:"downtime_seconds"`
	Target          float64     `json:"target"`
	Met             bool        `json:"met"`
	Periods         []SLAPeriod `json:"periods"`
}

const serviceSelect = `SELECT id, name, description, parent_id, problem_tags, min_severity, algorithm, sla_target, created_at FROM mon_services`

func scanService(row pgx.Row) (MonService, error) {
	var sv MonService
	var tags []byte
	if err := row.Scan(&sv.ID, &sv.Name, &sv.Description, &sv.ParentID, &tags, &sv.MinSeverity, &sv.Algorithm, &sv.SLATarget, &sv.CreatedAt); err != nil {
		return sv, err
	}
	sv.ProblemTags = []Tag{}
	unjs(tags, &sv.ProblemTags)
	sv.Severity = -1
	return sv, nil
}

func (s *Service) loadServices(ctx context.Context) ([]MonService, error) {
	rows, err := s.pool.Query(ctx, serviceSelect+` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonService{}
	for rows.Next() {
		sv, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sv)
	}
	return out, rows.Err()
}

// interval is a span of problem time, with the problem names.
type interval struct {
	start, end time.Time
	names      []string
}

// slaProblem is a problem with its span in a period.
type slaProblem struct {
	p          Problem
	start, end time.Time
}

// serviceEval works out services over one period.
type serviceEval struct {
	from, to time.Time
	byID     map[uuid.UUID]*MonService
	children map[uuid.UUID][]uuid.UUID
	problems []slaProblem
	memo     map[uuid.UUID][]interval
}

func (e *serviceEval) matches(sv *MonService, p Problem) bool {
	if len(sv.ProblemTags) == 0 || p.Severity < sv.MinSeverity || strings.HasPrefix(p.Suppressed, suppressMaint) {
		return false
	}
	for _, want := range sv.ProblemTags {
		if !slices.ContainsFunc(p.Tags, func(t Tag) bool {
			return strings.EqualFold(t.Tag, want.Tag) && (want.Value == "" || t.Value == want.Value)
		}) {
			return false
		}
	}
	return true
}

// down gives the merged problem spans of a service in the period.
func (e *serviceEval) down(id uuid.UUID, depth int) []interval {
	if v, ok := e.memo[id]; ok {
		return v
	}
	sv := e.byID[id]
	var own []interval
	for _, sp := range e.problems {
		if e.matches(sv, sp.p) {
			own = append(own, interval{sp.start, sp.end, []string{sp.p.HostName + ": " + sp.p.Name}})
		}
	}
	out := mergeIntervals(own)
	if kids := e.children[id]; len(kids) > 0 && depth < 20 {
		var lists [][]interval
		for _, k := range kids {
			lists = append(lists, e.down(k, depth+1))
		}
		var fromKids []interval
		if sv.Algorithm == "all" {
			fromKids = intersectAll(lists)
		} else {
			for _, l := range lists {
				fromKids = append(fromKids, l...)
			}
		}
		out = mergeIntervals(append(out, fromKids...))
	}
	e.memo[id] = out
	return out
}

func mergeIntervals(in []interval) []interval {
	if len(in) == 0 {
		return nil
	}
	s := slices.Clone(in)
	slices.SortFunc(s, func(a, b interval) int { return a.start.Compare(b.start) })
	out := []interval{s[0]}
	out[0].names = slices.Clone(s[0].names)
	for _, iv := range s[1:] {
		last := &out[len(out)-1]
		if !iv.start.After(last.end) {
			if iv.end.After(last.end) {
				last.end = iv.end
			}
			for _, n := range iv.names {
				if !slices.Contains(last.names, n) {
					last.names = append(last.names, n)
				}
			}
			continue
		}
		iv.names = slices.Clone(iv.names)
		out = append(out, iv)
	}
	return out
}

// intersectAll gives the spans where every list is down.
func intersectAll(lists [][]interval) []interval {
	if len(lists) == 0 {
		return nil
	}
	cur := lists[0]
	for _, l := range lists[1:] {
		var next []interval
		for _, a := range cur {
			for _, b := range l {
				st, en := a.start, a.end
				if b.start.After(st) {
					st = b.start
				}
				if b.end.Before(en) {
					en = b.end
				}
				if en.After(st) {
					names := slices.Clone(a.names)
					for _, n := range b.names {
						if !slices.Contains(names, n) {
							names = append(names, n)
						}
					}
					next = append(next, interval{st, en, names})
				}
			}
		}
		cur = mergeIntervals(next)
	}
	return cur
}

func downSeconds(ivs []interval) float64 {
	var d time.Duration
	for _, iv := range ivs {
		d += iv.end.Sub(iv.start)
	}
	return d.Seconds()
}

func uptime(ivs []interval, from, to time.Time) float64 {
	total := to.Sub(from).Seconds()
	if total <= 0 {
		return 100
	}
	return math.Round(10000*(100-100*downSeconds(ivs)/total)) / 10000
}

// newServiceEval loads the problems that touch the period.
func (s *Service) newServiceEval(ctx context.Context, list []MonService, from, to time.Time) (*serviceEval, error) {
	e := &serviceEval{from: from, to: to, byID: map[uuid.UUID]*MonService{}, children: map[uuid.UUID][]uuid.UUID{}, memo: map[uuid.UUID][]interval{}}
	for i := range list {
		e.byID[list[i].ID] = &list[i]
	}
	for i := range list {
		if p := list[i].ParentID; p != nil && e.byID[*p] != nil {
			e.children[*p] = append(e.children[*p], list[i].ID)
		}
	}
	probs, err := s.listProblems(ctx, `p.opened_at < $1 AND (p.resolved_at IS NULL OR p.resolved_at > $2)`, to, from)
	if err != nil {
		return nil, err
	}
	for _, p := range probs {
		// An alarm of ClusterForge itself that nothing ends (a disk fault,
		// a VIP that moved too often) says that something happened, not
		// for how long: it stays open until a person closes it, and that
		// time is no downtime.
		if p.noEnd {
			continue
		}
		// The problem of an outage stands for the problems below it, which
		// count themselves.
		if p.Source == SourceCause {
			continue
		}
		st, en := p.OpenedAt, to
		if p.ResolvedAt != nil && p.ResolvedAt.Before(en) {
			en = *p.ResolvedAt
		}
		if st.Before(from) {
			st = from
		}
		if en.After(st) {
			e.problems = append(e.problems, slaProblem{p, st, en})
		}
	}
	return e, nil
}

// Services gives every service with its state and SLA over 7 and 30 days.
func (s *Service) Services(ctx context.Context) ([]MonService, error) {
	list, err := s.loadServices(ctx)
	if err != nil || len(list) == 0 {
		return list, err
	}
	now := time.Now()
	e30, err := s.newServiceEval(ctx, list, now.Add(-30*24*time.Hour), now)
	if err != nil {
		return nil, err
	}
	e7 := &serviceEval{from: now.Add(-7 * 24 * time.Hour), to: now, byID: e30.byID, children: e30.children, memo: map[uuid.UUID][]interval{}}
	for _, sp := range e30.problems {
		if sp.end.After(e7.from) {
			if sp.start.Before(e7.from) {
				sp.start = e7.from
			}
			e7.problems = append(e7.problems, sp)
		}
	}
	// The state now: the open problems, through the same tree.
	eNow := &serviceEval{from: now, to: now.Add(time.Second), byID: e30.byID, children: e30.children, memo: map[uuid.UUID][]interval{}}
	for _, sp := range e30.problems {
		if sp.p.ResolvedAt == nil {
			eNow.problems = append(eNow.problems, slaProblem{sp.p, now, now.Add(time.Second)})
		}
	}
	for i := range list {
		sv := &list[i]
		sv.SLA30 = uptime(e30.down(sv.ID, 0), e30.from, e30.to)
		sv.SLA7 = uptime(e7.down(sv.ID, 0), e7.from, e7.to)
		cur := eNow.down(sv.ID, 0)
		sv.Down = len(cur) > 0
		if sv.Down {
			for _, sp := range eNow.problems {
				for _, n := range cur[0].names {
					if n == sp.p.HostName+": "+sp.p.Name {
						sv.Problems++
						sv.Severity = max(sv.Severity, sp.p.Severity)
						break
					}
				}
			}
		}
	}
	return list, nil
}

// MonServiceByID gives one service with its state.
func (s *Service) MonServiceByID(ctx context.Context, id uuid.UUID) (MonService, error) {
	list, err := s.Services(ctx)
	if err != nil {
		return MonService{}, err
	}
	for _, sv := range list {
		if sv.ID == id {
			return sv, nil
		}
	}
	return MonService{}, ErrNotFound
}

// ServiceSLA gives the SLA of a service over the last days.
func (s *Service) ServiceSLA(ctx context.Context, id uuid.UUID, days int) (SLAReport, error) {
	if days < 1 || days > maxSLADays {
		return SLAReport{}, invalid("kies 1 tot %d dagen", maxSLADays)
	}
	list, err := s.loadServices(ctx)
	if err != nil {
		return SLAReport{}, err
	}
	if !slices.ContainsFunc(list, func(sv MonService) bool { return sv.ID == id }) {
		return SLAReport{}, ErrNotFound
	}
	now := time.Now().UTC().Truncate(time.Second)
	from := now.Add(-time.Duration(days) * 24 * time.Hour)
	e, err := s.newServiceEval(ctx, list, from, now)
	if err != nil {
		return SLAReport{}, err
	}
	ivs := e.down(id, 0)
	sv := e.byID[id]
	rep := SLAReport{ServiceID: id, From: from, To: now, Uptime: uptime(ivs, from, now), DowntimeSeconds: int64(downSeconds(ivs)),
		Target: sv.SLATarget, Periods: []SLAPeriod{}}
	rep.Met = rep.Uptime >= rep.Target
	for _, iv := range ivs {
		names := slices.Clone(iv.names)
		slices.Sort(names)
		rep.Periods = append(rep.Periods, SLAPeriod{Start: iv.start, End: iv.end, Problems: names})
	}
	return rep, nil
}

// SaveMonService adds a service, or changes the one with id.
func (s *Service) SaveMonService(ctx context.Context, actor events.Actor, id *uuid.UUID, in MonServiceInput) (MonService, error) {
	if err := in.normalize(); err != nil {
		return MonService{}, err
	}
	if in.ParentID != nil {
		list, err := s.loadServices(ctx)
		if err != nil {
			return MonService{}, err
		}
		parent := map[uuid.UUID]*uuid.UUID{}
		found := false
		for _, sv := range list {
			parent[sv.ID] = sv.ParentID
			found = found || sv.ID == *in.ParentID
		}
		if !found {
			return MonService{}, invalid("de bovenliggende dienst bestaat niet")
		}
		if id != nil {
			for p, n := in.ParentID, 0; p != nil && n < 100; p, n = parent[*p], n+1 {
				if *p == *id {
					return MonService{}, invalid("een dienst kan niet onder zichzelf hangen")
				}
			}
		}
	}
	args := []any{in.Name, in.Description, in.ParentID, js(in.ProblemTags), in.MinSeverity, in.Algorithm, in.SLATarget}
	var sid uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_services (name, description, parent_id, problem_tags, min_severity, algorithm, sla_target)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, args...).Scan(&sid)
	} else {
		sid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_services SET name = $2, description = $3, parent_id = $4, problem_tags = $5, min_severity = $6,
			algorithm = $7, sla_target = $8, updated_at = now() WHERE id = $1`, append([]any{sid}, args...)...)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return MonService{}, ErrNotFound
		}
	}
	if err != nil {
		return MonService{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_service", sid, EventServiceSaved, map[string]any{"name": in.Name})
	return s.MonServiceByID(ctx, sid)
}

// DeleteMonService removes a service; its children move up to its parent.
func (s *Service) DeleteMonService(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	var parent *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT name, parent_id FROM mon_services WHERE id = $1`, id).Scan(&name, &parent)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mon_services SET parent_id = $2 WHERE parent_id = $1`, id, parent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM mon_services WHERE id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_service", id, EventServiceDeleted, map[string]any{"name": name})
	return nil
}
