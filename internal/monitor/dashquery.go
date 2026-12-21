package monitor

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

// The data of dashboard panels: one call reads every query of a panel over
// the dashboard's time range. A query picks hosts (by id, cluster or tag,
// always within what the user may see) and an item key, where * in the key
// matches several items, such as vfs.fs.size[*,pused] for every file
// system. Dashboard variables are filled in by the web interface before it
// asks, so the server only sees concrete hosts.

// PanelQuery is one query of a panel.
type PanelQuery struct {
	// Ref names the query within its panel (A, B, ...).
	Ref       string      `json:"ref"`
	HostIDs   []uuid.UUID `json:"host_ids,omitempty"`
	ClusterID *uuid.UUID  `json:"cluster_id,omitempty"`
	Tag       string      `json:"tag,omitempty"`
	// HostVar names a dashboard variable that picks the hosts; the web
	// interface replaces it by HostIDs, ClusterID or Tag.
	HostVar string `json:"host_var,omitempty"`
	Key     string `json:"key"`
	// Label of each series: free text with {host}, {key} and {name}.
	Label string `json:"label,omitempty"`
	// Agg folds the values within one step: avg (default), min or max.
	Agg    string `json:"agg,omitempty"`
	Color  string `json:"color,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

// DashQueryInput asks for the series of some queries over a range.
type DashQueryInput struct {
	Queries []PanelQuery `json:"queries"`
	From    time.Time    `json:"from"`
	To      time.Time    `json:"to"`
	// Points is about how many points a series gets (default 300).
	Points int `json:"points"`
	// Annotations adds the problems and ClusterForge changes of the hosts.
	Annotations bool `json:"annotations"`
}

// DashSeries is one line: one item of one host.
type DashSeries struct {
	Ref    string          `json:"ref"`
	HostID uuid.UUID       `json:"host_id"`
	Host   string          `json:"host"`
	Key    string          `json:"key"`
	Name   string          `json:"name"`
	Units  string          `json:"units"`
	Points []metrics.Point `json:"points"`
}

// DashAnnotation is something that happened in the range.
type DashAnnotation struct {
	At       time.Time  `json:"at"`
	End      *time.Time `json:"end,omitempty"`
	Kind     string     `json:"kind"` // problem or change
	Label    string     `json:"label"`
	Severity int16      `json:"severity,omitempty"`
	Host     string     `json:"host,omitempty"`
}

// DashQueryResult holds the series of every query.
type DashQueryResult struct {
	From        time.Time        `json:"from"`
	To          time.Time        `json:"to"`
	Step        int64            `json:"step"`
	Source      string           `json:"source"`
	Series      []DashSeries     `json:"series"`
	Annotations []DashAnnotation `json:"annotations"`
	// Truncated says some series were left out (more than the limit).
	Truncated bool `json:"truncated"`
}

const (
	maxPanelQueries   = 10
	maxQuerySeries    = 50
	maxPanelSeries    = 200
	maxDashPoints     = 1000
	maxDashRange      = 2 * 366 * 24 * time.Hour
	maxDashAnnotation = 300
)

var queryRef = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

func (q *PanelQuery) normalize(i int) error {
	q.Key = strings.TrimSpace(q.Key)
	if q.Ref == "" {
		q.Ref = string(rune('A' + i%26))
	}
	if !queryRef.MatchString(q.Ref) {
		return invalid("query %d: ongeldige naam %q", i+1, q.Ref)
	}
	if q.Key == "" {
		return invalid("query %s: kies een item-sleutel", q.Ref)
	}
	if strings.Count(q.Key, "*") > 3 {
		return invalid("query %s: hoogstens drie * in de sleutel", q.Ref)
	}
	if err := validKey(strings.ReplaceAll(q.Key, "*", "x")); err != nil {
		return err
	}
	if q.Agg == "" {
		q.Agg = "avg"
	}
	if err := oneOf("aggregatie", q.Agg, []string{"avg", "min", "max"}); err != nil {
		return err
	}
	if len(q.Label) > 128 {
		return invalid("query %s: label te lang", q.Ref)
	}
	if q.Color != "" && !colorRe.MatchString(q.Color) {
		return invalid("query %s: kleur als #rrggbb", q.Ref)
	}
	if q.HostVar != "" && !varName.MatchString(q.HostVar) {
		return invalid("query %s: ongeldige variabele %q", q.Ref, q.HostVar)
	}
	if len(q.HostIDs) > maxQuerySeries {
		return invalid("query %s: hoogstens %d hosts", q.Ref, maxQuerySeries)
	}
	return nil
}

// keyMatcher turns a key with * into a test; without * it is equality.
func keyMatcher(pattern string) func(string) bool {
	if !strings.Contains(pattern, "*") {
		return func(k string) bool { return k == pattern }
	}
	// path.Match treats [ and ] as classes: escape everything but *.
	var b strings.Builder
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString("*")
		case '/':
			b.WriteRune(0)
		case '[', ']', '?', '\\':
			b.WriteRune('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	pat := b.String()
	return func(k string) bool {
		ok, err := path.Match(pat, strings.ReplaceAll(k, "/", "\x00"))
		return err == nil && ok
	}
}

// selectHosts gives the hosts of a query that the scope allows.
func selectHosts(q PanelQuery, hosts []Host) []Host {
	var out []Host
	want := map[uuid.UUID]bool{}
	for _, id := range q.HostIDs {
		want[id] = true
	}
	tagName, tagValue, hasValue := strings.Cut(q.Tag, "=")
	for _, h := range hosts {
		switch {
		case len(want) > 0 && !want[h.ID]:
			continue
		case q.ClusterID != nil && (h.ClusterID == nil || *h.ClusterID != *q.ClusterID):
			continue
		case q.Tag != "" && !hostHasTag(h, tagName, tagValue, hasValue):
			continue
		}
		out = append(out, h)
	}
	return out
}

func hostHasTag(h Host, name, value string, hasValue bool) bool {
	for _, t := range h.Tags {
		if strings.EqualFold(t.Tag, name) && (!hasValue || t.Value == value) {
			return true
		}
	}
	return false
}

// DashboardQuery reads the series of the queries within the scope.
func (s *Service) DashboardQuery(ctx context.Context, sc *Scope, in DashQueryInput) (DashQueryResult, error) {
	if len(in.Queries) == 0 || len(in.Queries) > maxPanelQueries {
		return DashQueryResult{}, invalid("geef 1 tot %d queries", maxPanelQueries)
	}
	now := time.Now()
	if in.To.IsZero() {
		in.To = now
	}
	if in.From.IsZero() {
		in.From = in.To.Add(-6 * time.Hour)
	}
	if in.To.After(now.Add(time.Minute)) {
		in.To = now
	}
	d := in.To.Sub(in.From)
	if d < time.Minute || d > maxDashRange {
		return DashQueryResult{}, invalid("het tijdvak moet tussen 1 minuut en 2 jaar liggen")
	}
	if in.Points <= 0 {
		in.Points = graphPoints
	}
	in.Points = min(in.Points, maxDashPoints)
	for i := range in.Queries {
		if err := in.Queries[i].normalize(i); err != nil {
			return DashQueryResult{}, err
		}
	}
	src, client := "raw", s.metrics
	if d > rawGraphMax && s.trendsOn() {
		src, client = "trends", s.trends
	}
	step := d / time.Duration(in.Points)
	if src == "trends" && step < time.Hour {
		step = time.Hour
	}
	if step < 30*time.Second {
		step = 30 * time.Second
	}
	res := DashQueryResult{From: in.From, To: in.To, Step: int64(step / time.Second), Source: src,
		Series: []DashSeries{}, Annotations: []DashAnnotation{}}
	if client == nil || !client.Enabled() {
		return res, &ValidationError{Msg: "VictoriaMetrics is niet ingesteld"}
	}
	visible, err := s.HostsIn(ctx, sc)
	if err != nil {
		return res, err
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return res, err
	}
	engHosts := map[uuid.UUID]*engHost{}
	for _, h := range cfg.hosts {
		if !h.isCluster {
			engHosts[h.id] = h
		}
	}
	picked := map[uuid.UUID]Host{}
	win := "[" + strconv.FormatInt(res.Step, 10) + "s]"
	for _, q := range in.Queries {
		if q.Hidden {
			continue
		}
		match := keyMatcher(q.Key)
		type ref struct {
			host Host
			item *engItem
		}
		var refs []ref
		for _, h := range selectHosts(q, visible) {
			eh := engHosts[h.ID]
			if eh == nil {
				continue
			}
			hi := cfg.hostItems(eh)
			keys := make([]string, 0, len(hi.byKey))
			for k := range hi.byKey {
				if match(k) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				refs = append(refs, ref{h, hi.byKey[k]})
			}
		}
		if len(refs) > maxQuerySeries {
			refs, res.Truncated = refs[:maxQuerySeries], true
		}
		if len(res.Series)+len(refs) > maxPanelSeries {
			refs, res.Truncated = refs[:max(0, maxPanelSeries-len(res.Series))], true
		}
		if len(refs) == 0 {
			continue
		}
		hostRe := map[string]bool{}
		keyRe := map[string]bool{}
		for _, r := range refs {
			hostRe[r.host.ID.String()] = true
			keyRe[regexp.QuoteMeta(r.item.key)] = true
			picked[r.host.ID] = r.host
		}
		sel := `{host_id=~` + strconv.Quote(strings.Join(mapKeys(hostRe), "|")) + `,key=~` + strconv.Quote(strings.Join(mapKeys(keyRe), "|"))
		metric := valueMetric
		if src == "trends" {
			metric = trendMetric
			sel += `,agg="` + q.Agg + `"`
		}
		expr := q.Agg + `_over_time(` + metric + sel + `}` + win + `)`
		qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		series, err := client.Range(qctx, expr, in.From, in.To, step)
		cancel()
		if err != nil {
			return res, err
		}
		got := map[itemRef][]metrics.Point{}
		for _, sr := range series {
			id, err := uuid.Parse(sr.Labels["host_id"])
			if err != nil {
				continue
			}
			got[itemRef{id, sr.Labels["key"]}] = sr.Points
		}
		for _, r := range refs {
			pts := got[itemRef{r.host.ID, r.item.key}]
			if pts == nil {
				pts = []metrics.Point{}
			}
			name := r.item.name
			if name == "" {
				name = r.item.key
			}
			res.Series = append(res.Series, DashSeries{Ref: q.Ref, HostID: r.host.ID, Host: r.host.Name, Key: r.item.key,
				Name: name, Units: r.item.units, Points: pts})
		}
	}
	if in.Annotations && len(picked) > 0 {
		if res.Annotations, err = s.dashAnnotations(ctx, picked, in.From, in.To); err != nil {
			return res, err
		}
	}
	return res, nil
}

// dashAnnotations lists the problems of the hosts and the changes
// ClusterForge made to their nodes and clusters in the range.
func (s *Service) dashAnnotations(ctx context.Context, hosts map[uuid.UUID]Host, from, to time.Time) ([]DashAnnotation, error) {
	out := []DashAnnotation{}
	ids := make([]uuid.UUID, 0, len(hosts))
	var nodes []string
	var clusters []uuid.UUID
	for id, h := range hosts {
		ids = append(ids, id)
		if h.NodeID != nil {
			nodes = append(nodes, h.NodeID.String())
		}
		if h.ClusterID != nil {
			clusters = append(clusters, *h.ClusterID)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT p.opened_at, p.resolved_at, p.name, p.severity, coalesce(h.name, '')
		FROM mon_problems p LEFT JOIN mon_hosts h ON h.id = p.host_id
		WHERE p.host_id = ANY($1) AND p.opened_at <= $3 AND coalesce(p.resolved_at, now()) >= $2
		ORDER BY p.opened_at DESC LIMIT $4`, ids, from, to, maxDashAnnotation)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		a := DashAnnotation{Kind: "problem"}
		if err := rows.Scan(&a.At, &a.End, &a.Label, &a.Severity, &a.Host); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(nodes) == 0 && len(clusters) == 0 {
		return out, nil
	}
	rows, err = s.pool.Query(ctx, `SELECT ts, action, payload FROM events
		WHERE ts >= $1 AND ts <= $2
		  AND ((subject_type = 'node' AND subject_id = ANY($3)) OR cluster_id = ANY($4))
		ORDER BY ts DESC LIMIT 2000`, from, to, nodes, clusters)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := 0
	for rows.Next() && changes < maxDashAnnotation {
		var a DashAnnotation
		var payload map[string]any
		if err := rows.Scan(&a.At, &a.Label, &payload); err != nil {
			return nil, err
		}
		if events.ClassOf(a.Label, payload) != events.ClassChange {
			continue
		}
		a.Kind, a.Label = "change", events.Lookup(a.Label).Label
		out = append(out, a)
		changes++
	}
	return out, rows.Err()
}
