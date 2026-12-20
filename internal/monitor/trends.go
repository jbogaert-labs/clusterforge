package monitor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

// Graphs and trends (step 13 of the monitoring plan). Every numeric item
// value goes to VictoriaMetrics as cfmon_value{host_id, key}, which keeps
// it as long as the other metrics (90 days by default). Once an hour the
// engine folds the past hour into min, avg and max per item and writes
// those as cfmon_trend{host_id, key, agg} to a second VictoriaMetrics that
// keeps two years. A graph reads the raw values up to 7 days back and the
// trends beyond that; without a trends store it reads the raw values as
// far as they go.

const (
	valueMetric = "cfmon_value"
	trendMetric = "cfmon_trend"
	// rawGraphMax is the longest range a graph reads from the raw values
	// when trends are there.
	rawGraphMax = 7 * 24 * time.Hour
	graphPoints = 300
	maxMarkers  = 200
)

// SetValueWriter gives where numeric item values go (the VictoriaMetrics
// ingester, via main); nil keeps them only in the database.
func (s *Service) SetValueWriter(f func([]byte)) { s.values = f }

// SetTrends gives the trends store: a writer and a client for the second
// VictoriaMetrics. Either nil turns trends off.
func (s *Service) SetTrends(write func([]byte), c *metrics.Client) {
	s.trendWrite, s.trends = write, c
}

func (s *Service) trendsOn() bool {
	return s.trendWrite != nil && s.trends != nil && s.trends.Enabled()
}

// writeValue sends one numeric value to VictoriaMetrics; text values are
// skipped.
func (s *Service) writeValue(host uuid.UUID, key string, at time.Time, value string) {
	if s.values == nil {
		return
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return
	}
	s.values(metrics.Line(valueMetric, [][2]string{{"host_id", host.String()}, {"key", key}}, v, at))
}

// maybeTrends folds the last full hour into trends, once per hour.
func (s *Service) maybeTrends(ctx context.Context, now time.Time) error {
	if !s.trendsOn() || s.metrics == nil || !s.metrics.Enabled() {
		return nil
	}
	hour := now.Truncate(time.Hour)
	s.eng.mu.Lock()
	done := !s.eng.trendHour.Before(hour)
	s.eng.mu.Unlock()
	// A few minutes after the hour, so the last values are in.
	if done || now.Sub(hour) < 2*time.Minute {
		return nil
	}
	if err := s.FoldTrends(ctx, hour); err != nil {
		return err
	}
	s.eng.mu.Lock()
	s.eng.trendHour = hour
	s.eng.mu.Unlock()
	return nil
}

// FoldTrends writes min, avg and max of every item over the hour before
// end, stamped at the start of that hour.
func (s *Service) FoldTrends(ctx context.Context, end time.Time) error {
	start := end.Add(-time.Hour)
	var lines []byte
	for _, agg := range []string{"min", "avg", "max"} {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		// The window ends just before end: a value at end belongs to the
		// next hour.
		res, err := s.metrics.Instant(ctx, agg+`_over_time(`+valueMetric+`[1h])`, end.Add(-time.Millisecond))
		cancel()
		if err != nil {
			return fmt.Errorf("trends %s: %w", agg, err)
		}
		for _, r := range res {
			lines = append(lines, metrics.Line(trendMetric, [][2]string{
				{"host_id", r.Labels["host_id"]}, {"key", r.Labels["key"]}, {"agg", agg},
			}, r.Value, start)...)
		}
	}
	if len(lines) > 0 {
		s.trendWrite(lines)
	}
	return nil
}

// GraphRanges are the ranges a graph can show.
var GraphRanges = map[string]time.Duration{
	"1h": time.Hour, "6h": 6 * time.Hour, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour, "1y": 365 * 24 * time.Hour, "2y": 2 * 365 * 24 * time.Hour,
}

// Graph is one item of one host over a range.
type Graph struct {
	Key   string `json:"key"`
	Range string `json:"range"`
	// Source is raw (the values themselves) or trends (hourly min, avg
	// and max).
	Source  string          `json:"source"`
	Step    int64           `json:"step"`
	Start   time.Time       `json:"start"`
	End     time.Time       `json:"end"`
	Points  []metrics.Point `json:"points"`
	Min     []metrics.Point `json:"min"`
	Max     []metrics.Point `json:"max"`
	Markers []GraphMarker   `json:"markers"`
}

// GraphMarker is something that happened in the range: a change by
// ClusterForge (a deploy, an update, a failover) or a problem.
type GraphMarker struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Action   string    `json:"action"`
	Label    string    `json:"label"`
	Severity int16     `json:"severity,omitempty"`
}

var errUnknownRange = &ValidationError{Msg: "onbekend bereik (1h, 6h, 1d, 7d, 30d, 90d, 1y, 2y)"}

// HostGraph reads one item of a host over the range ending at end.
func (s *Service) HostGraph(ctx context.Context, host uuid.UUID, key, rng string, end time.Time) (Graph, error) {
	d, ok := GraphRanges[rng]
	if !ok {
		return Graph{}, errUnknownRange
	}
	if strings.TrimSpace(key) == "" {
		return Graph{}, &ValidationError{Msg: "geen sleutel"}
	}
	var node *uuid.UUID
	var cluster *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT h.node_id, n.cluster_id FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id WHERE h.id = $1`, host).Scan(&node, &cluster)
	if errors.Is(err, pgx.ErrNoRows) {
		return Graph{}, ErrNotFound
	}
	if err != nil {
		return Graph{}, err
	}
	g := Graph{Key: key, Range: rng, Start: end.Add(-d), End: end, Points: []metrics.Point{}, Min: []metrics.Point{}, Max: []metrics.Point{}}
	if err := s.graphSeries(ctx, &g, host, d); err != nil {
		return Graph{}, err
	}
	g.Markers, err = s.graphMarkers(ctx, host, node, cluster, g.Start, end)
	return g, err
}

func (s *Service) graphSeries(ctx context.Context, g *Graph, host uuid.UUID, d time.Duration) error {
	step := d / graphPoints
	sel := `{host_id="` + host.String() + `",key=` + strconv.Quote(g.Key)
	src, client := "raw", s.metrics
	if d > rawGraphMax && s.trendsOn() {
		src, client = "trends", s.trends
	}
	if src == "trends" && step < time.Hour {
		step = time.Hour
	}
	if step < 30*time.Second {
		step = 30 * time.Second
	}
	g.Source, g.Step = src, int64(step/time.Second)
	if client == nil || !client.Enabled() {
		return &ValidationError{Msg: "VictoriaMetrics is niet ingesteld"}
	}
	win := "[" + strconv.FormatInt(g.Step, 10) + "s]"
	queries := map[string]string{
		"avg": `avg_over_time(` + valueMetric + sel + `}` + win + `)`,
		"min": `min_over_time(` + valueMetric + sel + `}` + win + `)`,
		"max": `max_over_time(` + valueMetric + sel + `}` + win + `)`,
	}
	if src == "trends" {
		queries = map[string]string{
			"avg": `avg_over_time(` + trendMetric + sel + `,agg="avg"}` + win + `)`,
			"min": `min_over_time(` + trendMetric + sel + `,agg="min"}` + win + `)`,
			"max": `max_over_time(` + trendMetric + sel + `,agg="max"}` + win + `)`,
		}
	}
	for agg, q := range queries {
		// Short ranges show only the values: a band adds nothing there.
		if agg != "avg" && src == "raw" && d <= 6*time.Hour {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := client.Range(ctx, q, g.Start, g.End, step)
		cancel()
		if err != nil {
			return err
		}
		var pts []metrics.Point
		if len(res) > 0 {
			pts = res[0].Points
		}
		if pts == nil {
			pts = []metrics.Point{}
		}
		switch agg {
		case "avg":
			g.Points = pts
		case "min":
			g.Min = pts
		case "max":
			g.Max = pts
		}
	}
	return nil
}

// graphMarkers lists the changes ClusterForge made to the node or its
// cluster, and the problems of the host, in the range.
func (s *Service) graphMarkers(ctx context.Context, host uuid.UUID, node, cluster *uuid.UUID, start, end time.Time) ([]GraphMarker, error) {
	out := []GraphMarker{}
	if node != nil {
		rows, err := s.pool.Query(ctx, `SELECT ts, action, payload FROM events
			WHERE ts >= $1 AND ts <= $2
			  AND ((subject_type = 'node' AND subject_id = $3) OR ($4::uuid IS NOT NULL AND cluster_id = $4))
			ORDER BY ts DESC LIMIT 2000`, start, end, node.String(), cluster)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var m GraphMarker
			var payload map[string]any
			if err := rows.Scan(&m.At, &m.Action, &payload); err != nil {
				rows.Close()
				return nil, err
			}
			if events.ClassOf(m.Action, payload) != events.ClassChange {
				continue
			}
			m.Kind, m.Label = "change", events.Lookup(m.Action).Label
			out = append(out, m)
			if len(out) >= maxMarkers {
				break
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT opened_at, name, severity FROM mon_problems
		WHERE host_id = $1 AND opened_at >= $2 AND opened_at <= $3 ORDER BY opened_at DESC LIMIT $4`, host, start, end, maxMarkers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m := GraphMarker{Kind: "problem", Action: EventProblemOpened}
		if err := rows.Scan(&m.At, &m.Label, &m.Severity); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
