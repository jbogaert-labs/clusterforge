package monitor

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Problem mapping for the switchover: Zabbix and ClusterForge name the
// same problem differently ("Linux: High CPU utilization" against "CPU
// hoog"), so a name match leaves almost every problem on one side. A rule
// says which ClusterForge problems stand for a Zabbix problem, or that a
// Zabbix problem does not need one. Zabbix problems of severity
// information or not classified never hold a host back.

// Problem map events.
const (
	EventProblemMapSaved   = "monitor.problem_map_saved"
	EventProblemMapDeleted = "monitor.problem_map_deleted"
)

// infoSeverity is the highest Zabbix severity that does not block a host
// (0 not classified, 1 information).
const infoSeverity = 1

// ProblemMap is one rule.
type ProblemMap struct {
	ID uuid.UUID `json:"id"`
	// Zabbix and CF are name patterns: * stands for any text, case and
	// repeated spaces do not count. CF is empty when Ignore is set.
	Zabbix    string    `json:"zabbix"`
	CF        string    `json:"cf"`
	Ignore    bool      `json:"ignore"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// ProblemMapInput creates or changes a rule.
type ProblemMapInput struct {
	Zabbix string `json:"zabbix"`
	CF     string `json:"cf"`
	Ignore bool   `json:"ignore"`
	Note   string `json:"note"`
}

func (in *ProblemMapInput) normalize() error {
	in.Zabbix = strings.Join(strings.Fields(in.Zabbix), " ")
	in.CF = strings.Join(strings.Fields(in.CF), " ")
	in.Note = strings.TrimSpace(in.Note)
	switch {
	case in.Zabbix == "" || len(in.Zabbix) > 255:
		return invalid("geef het Zabbix-probleem (hoogstens 255 tekens)")
	case in.Zabbix == "*":
		return invalid("een regel voor alle Zabbix-problemen kan niet")
	case in.Ignore:
		in.CF = ""
	case in.CF == "" || len(in.CF) > 255:
		return invalid("geef het ClusterForge-probleem (hoogstens 255 tekens) of kies negeren")
	}
	if len(in.Note) > 500 {
		return invalid("notitie te lang")
	}
	return nil
}

// ProblemMaps lists the rules.
func (s *Service) ProblemMaps(ctx context.Context) ([]ProblemMap, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, zabbix, cf, ignore, note, created_at FROM mon_problem_map ORDER BY lower(zabbix)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProblemMap{}
	for rows.Next() {
		var m ProblemMap
		if err := rows.Scan(&m.ID, &m.Zabbix, &m.CF, &m.Ignore, &m.Note, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveProblemMap creates a rule (id nil) or changes one.
func (s *Service) SaveProblemMap(ctx context.Context, actor events.Actor, id *uuid.UUID, in ProblemMapInput) (ProblemMap, error) {
	if err := in.normalize(); err != nil {
		return ProblemMap{}, err
	}
	var m ProblemMap
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_problem_map (zabbix, cf, ignore, note) VALUES ($1, $2, $3, $4)
			RETURNING id, zabbix, cf, ignore, note, created_at`, in.Zabbix, in.CF, in.Ignore, in.Note).
			Scan(&m.ID, &m.Zabbix, &m.CF, &m.Ignore, &m.Note, &m.CreatedAt)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE mon_problem_map SET zabbix = $2, cf = $3, ignore = $4, note = $5 WHERE id = $1
			RETURNING id, zabbix, cf, ignore, note, created_at`, *id, in.Zabbix, in.CF, in.Ignore, in.Note).
			Scan(&m.ID, &m.Zabbix, &m.CF, &m.Ignore, &m.Note, &m.CreatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, dbErr(err)
	}
	s.audit(ctx, actor, "mon_problem_map", m.ID, EventProblemMapSaved, map[string]any{"zabbix": m.Zabbix, "cf": m.CF, "ignore": m.Ignore})
	return m, nil
}

// DeleteProblemMap removes a rule.
func (s *Service) DeleteProblemMap(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var zbx string
	err := s.pool.QueryRow(ctx, `DELETE FROM mon_problem_map WHERE id = $1 RETURNING zabbix`, id).Scan(&zbx)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_problem_map", id, EventProblemMapDeleted, map[string]any{"zabbix": zbx})
	return nil
}

// namePattern turns a rule pattern into a matcher on comparable names.
func namePattern(p string) *regexp.Regexp {
	parts := strings.Split(comparableName(p), "*")
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	return regexp.MustCompile(`^` + strings.Join(parts, `.*`) + `$`)
}

// problemMapper matches problems with the rules.
type problemMapper struct {
	rules []compiledMap
}

type compiledMap struct {
	ProblemMap
	zbx, cf *regexp.Regexp
}

func newProblemMapper(rules []ProblemMap) *problemMapper {
	m := &problemMapper{}
	for _, r := range rules {
		c := compiledMap{ProblemMap: r, zbx: namePattern(r.Zabbix)}
		if !r.Ignore {
			c.cf = namePattern(r.CF)
		}
		m.rules = append(m.rules, c)
	}
	return m
}

// forZabbix gives the rules for a Zabbix problem name, the most specific
// (longest pattern) first.
func (m *problemMapper) forZabbix(name string) []compiledMap {
	n := comparableName(name)
	var out []compiledMap
	for _, r := range m.rules {
		if r.zbx.MatchString(n) {
			out = append(out, r)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j].Zabbix) > len(out[j-1].Zabbix); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// SuggestZabbixPattern makes a rule pattern from a Zabbix problem name on
// a host: the host name and numbers become *, so the rule also covers the
// same problem on other hosts and with other values.
func SuggestZabbixPattern(name, host string) string {
	p := name
	if host != "" {
		p = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(host)).ReplaceAllString(p, "*")
	}
	p = regexp.MustCompile(`[0-9]+([.,][0-9]+)?`).ReplaceAllString(p, "*")
	p = regexp.MustCompile(`\*(\s*\*)+`).ReplaceAllString(p, "*")
	return strings.Join(strings.Fields(p), " ")
}
