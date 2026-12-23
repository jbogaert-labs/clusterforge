package monitor

import (
	"context"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

// Data analysis: look through the stored values for what a fixed
// threshold misses.
//
//   - Anomalies: points far from what the same item usually does at that
//     hour (or that hour of the week), in robust standard deviations.
//   - Forecasts: a straight line through the range; for percentages and
//     shrinking byte counts, when the line reaches the limit.
//   - Correlation: which other items change together with one item,
//     possibly a few steps later, and which problems tend to open together.
//
// Everything is read-only and computed on request from the values in
// VictoriaMetrics, within the hosts the user may see.

// AnalysisRanges are the ranges analysis works on, with the step between
// points.
var AnalysisRanges = map[string]time.Duration{
	"1d": 5 * time.Minute, "7d": time.Hour, "30d": time.Hour, "90d": 3 * time.Hour,
}

var analysisSpans = map[string]time.Duration{
	"1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour,
}

const (
	maxAnalysisSeries   = 5000
	maxAnalysisResults  = 200
	analysisHostChunk   = 25
	defaultSensitivity  = 4.0
	defaultHorizonDays  = 30
	minAnalysisPoints   = 24
	maxCorrelationLag   = 3
	maxCorrelationShown = 30
)

// AnalysisInput picks the hosts, items and range to analyse.
type AnalysisInput struct {
	Range string `json:"range"`
	// HostIDs limits the hosts; empty means every host the user sees.
	HostIDs []uuid.UUID `json:"host_ids"`
	// Tag limits the hosts to those with this tag (and value, if given).
	Tag   string `json:"tag"`
	Value string `json:"value"`
	// Key is a key pattern with * as wildcard; empty means all items.
	Key string `json:"key"`
	// Sensitivity is how many robust standard deviations make an anomaly
	// (2 to 20, default 4).
	Sensitivity float64 `json:"sensitivity"`
	// HorizonDays is how far ahead a forecast must reach its limit to be
	// listed (1 to 365, default 30).
	HorizonDays int `json:"horizon_days"`
}

// Anomaly is the strongest point of a run of unusual values.
type Anomaly struct {
	HostID   uuid.UUID `json:"host_id"`
	Host     string    `json:"host"`
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Units    string    `json:"units"`
	At       time.Time `json:"at"`
	Value    float64   `json:"value"`
	Expected float64   `json:"expected"`
	Score    float64   `json:"score"`
	// Seasonal is daily, weekly or none: what "usual" was compared with.
	Seasonal string `json:"seasonal"`
}

// Forecast is where an item is heading.
type Forecast struct {
	HostID      uuid.UUID `json:"host_id"`
	Host        string    `json:"host"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Units       string    `json:"units"`
	Current     float64   `json:"current"`
	SlopePerDay float64   `json:"slope_per_day"`
	R2          float64   `json:"r2"`
	// Predicted is the value at the horizon.
	Predicted float64 `json:"predicted"`
	// Limit and DaysLeft are set when the item has a natural limit (100%
	// or 0) and the line reaches it within the horizon.
	Limit    *float64 `json:"limit,omitempty"`
	DaysLeft *float64 `json:"days_left,omitempty"`
}

// AnalysisResult is what one analysis found.
type AnalysisResult struct {
	From      time.Time  `json:"from"`
	To        time.Time  `json:"to"`
	Step      int64      `json:"step"`
	Source    string     `json:"source"`
	Series    int        `json:"series"`
	Truncated bool       `json:"truncated"`
	Anomalies []Anomaly  `json:"anomalies"`
	Forecasts []Forecast `json:"forecasts"`
}

// analysisSeries is one item of one host with its points.
type analysisSeries struct {
	host   Host
	item   *engItem
	points []metrics.Point
}

func (in *AnalysisInput) normalize() error {
	if in.Range == "" {
		in.Range = "7d"
	}
	if _, ok := AnalysisRanges[in.Range]; !ok {
		return invalid("onbekend bereik (1d, 7d, 30d, 90d)")
	}
	if in.Sensitivity == 0 {
		in.Sensitivity = defaultSensitivity
	}
	if in.Sensitivity < 2 || in.Sensitivity > 20 {
		return invalid("gevoeligheid tussen 2 en 20")
	}
	if in.HorizonDays == 0 {
		in.HorizonDays = defaultHorizonDays
	}
	if in.HorizonDays < 1 || in.HorizonDays > 365 {
		return invalid("horizon tussen 1 en 365 dagen")
	}
	in.Key = strings.TrimSpace(in.Key)
	if len(in.Key) > 255 {
		return invalid("sleutelpatroon te lang")
	}
	in.Tag, in.Value = strings.TrimSpace(in.Tag), strings.TrimSpace(in.Value)
	return nil
}

// analysisWindow gives the time range, step, source and client for a
// range name.
func (s *Service) analysisWindow(rng string, end time.Time) (from time.Time, step time.Duration, src string, client *metrics.Client) {
	span := analysisSpans[rng]
	step = AnalysisRanges[rng]
	src, client = "raw", s.metrics
	if span > rawGraphMax && s.trendsOn() {
		src, client = "trends", s.trends
	}
	// Align to the step so the seasonal phase is stable between calls.
	end = end.Truncate(step)
	return end.Add(-span), step, src, client
}

// analysisSeries reads the numeric items of the picked hosts that match
// the key pattern, one VictoriaMetrics query per group of hosts.
func (s *Service) loadAnalysisSeries(ctx context.Context, sc *Scope, hostIDs []uuid.UUID, tag, value, key, rng string, end time.Time) ([]analysisSeries, time.Time, time.Time, time.Duration, string, bool, error) {
	from, step, src, client := s.analysisWindow(rng, end)
	to := from.Add(analysisSpans[rng])
	if client == nil || !client.Enabled() {
		return nil, from, to, step, src, false, &ValidationError{Msg: "VictoriaMetrics is niet ingesteld"}
	}
	visible, err := s.HostsIn(ctx, sc)
	if err != nil {
		return nil, from, to, step, src, false, err
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, from, to, step, src, false, err
	}
	engHosts := map[uuid.UUID]*engHost{}
	for _, h := range cfg.hosts {
		if !h.isCluster {
			engHosts[h.id] = h
		}
	}
	match := func(string) bool { return true }
	if key != "" {
		match = keyMatcher(key)
	}
	var hosts []Host
	for _, h := range visible {
		if len(hostIDs) > 0 && !slices.Contains(hostIDs, h.ID) {
			continue
		}
		if tag != "" && !hostHasTag(h, tag, value, value != "") {
			continue
		}
		if engHosts[h.ID] != nil {
			hosts = append(hosts, h)
		}
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })

	var out []analysisSeries
	truncated := false
	win := "[" + strconv.FormatInt(int64(step/time.Second), 10) + "s]"
	for start := 0; start < len(hosts) && !truncated; start += analysisHostChunk {
		chunk := hosts[start:min(start+analysisHostChunk, len(hosts))]
		items := map[itemRef]*engItem{}
		ids := make([]string, 0, len(chunk))
		for _, h := range chunk {
			ids = append(ids, h.ID.String())
			for k, it := range cfg.hostItems(engHosts[h.ID]).byKey {
				if (it.valueType == "float" || it.valueType == "unsigned") && match(k) {
					items[itemRef{h.ID, k}] = it
				}
			}
		}
		if len(items) == 0 {
			continue
		}
		sel := `{host_id=~` + strconv.Quote(strings.Join(ids, "|"))
		if key != "" && !strings.Contains(key, "*") {
			sel += `,key=` + strconv.Quote(key)
		}
		metric := valueMetric
		if src == "trends" {
			metric = trendMetric
			sel += `,agg="avg"`
		}
		qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		series, err := client.Range(qctx, `avg_over_time(`+metric+sel+`}`+win+`)`, from, to, step)
		cancel()
		if err != nil {
			return nil, from, to, step, src, false, err
		}
		byID := map[uuid.UUID]Host{}
		for _, h := range chunk {
			byID[h.ID] = h
		}
		sort.Slice(series, func(i, j int) bool {
			if series[i].Labels["host_id"] != series[j].Labels["host_id"] {
				return series[i].Labels["host_id"] < series[j].Labels["host_id"]
			}
			return series[i].Labels["key"] < series[j].Labels["key"]
		})
		for _, sr := range series {
			id, err := uuid.Parse(sr.Labels["host_id"])
			if err != nil {
				continue
			}
			it := items[itemRef{id, sr.Labels["key"]}]
			if it == nil || len(sr.Points) == 0 {
				continue
			}
			if len(out) >= maxAnalysisSeries {
				truncated = true
				break
			}
			out = append(out, analysisSeries{host: byID[id], item: it, points: sr.Points})
		}
	}
	return out, from, to, step, src, truncated, nil
}

// Analyze looks for anomalies and forecasts in the picked items.
func (s *Service) Analyze(ctx context.Context, sc *Scope, in AnalysisInput) (AnalysisResult, error) {
	release, err := heavyRead(ctx)
	if err != nil {
		return AnalysisResult{}, err
	}
	defer release()
	if err := in.normalize(); err != nil {
		return AnalysisResult{}, err
	}
	series, from, to, step, src, truncated, err := s.loadAnalysisSeries(ctx, sc, in.HostIDs, in.Tag, in.Value, in.Key, in.Range, time.Now())
	res := AnalysisResult{From: from, To: to, Step: int64(step / time.Second), Source: src, Truncated: truncated,
		Anomalies: []Anomaly{}, Forecasts: []Forecast{}}
	if err != nil {
		return res, err
	}
	res.Series = len(series)
	stepS := int64(step / time.Second)
	for _, sr := range series {
		if len(sr.points) < minAnalysisPoints {
			continue
		}
		name := sr.item.name
		if name == "" {
			name = sr.item.key
		}
		res.Anomalies = append(res.Anomalies, seriesAnomalies(sr, name, stepS, in.Sensitivity)...)
		if f, ok := seriesForecast(sr, name, float64(to.Unix()), in.HorizonDays); ok {
			res.Forecasts = append(res.Forecasts, f)
		}
	}
	// Newest and strongest first.
	sort.SliceStable(res.Anomalies, func(i, j int) bool {
		a, b := res.Anomalies[i], res.Anomalies[j]
		if !a.At.Equal(b.At) {
			return a.At.After(b.At)
		}
		return math.Abs(a.Score) > math.Abs(b.Score)
	})
	if len(res.Anomalies) > maxAnalysisResults {
		res.Anomalies, res.Truncated = res.Anomalies[:maxAnalysisResults], true
	}
	// Soonest limit first, then the steepest relative trends.
	sort.SliceStable(res.Forecasts, func(i, j int) bool {
		a, b := res.Forecasts[i], res.Forecasts[j]
		if (a.DaysLeft != nil) != (b.DaysLeft != nil) {
			return a.DaysLeft != nil
		}
		if a.DaysLeft != nil && *a.DaysLeft != *b.DaysLeft {
			return *a.DaysLeft < *b.DaysLeft
		}
		return relChange(a) > relChange(b)
	})
	if len(res.Forecasts) > maxAnalysisResults {
		res.Forecasts, res.Truncated = res.Forecasts[:maxAnalysisResults], true
	}
	return res, nil
}

func seriesAnomalies(sr analysisSeries, name string, step int64, threshold float64) []Anomaly {
	expected, scores := seasonalScores(sr.points, step)
	seasonal := "none"
	switch p := seasonPeriod(len(sr.points), step); {
	case p == 0:
	case int64(p)*step == 7*86400:
		seasonal = "weekly"
	default:
		seasonal = "daily"
	}
	var out []Anomaly
	for _, a := range anomalyWindows(scores, expected, threshold) {
		p := sr.points[a.idx]
		out = append(out, Anomaly{HostID: sr.host.ID, Host: sr.host.Name, Key: sr.item.key, Name: name, Units: sr.item.units,
			At: time.Unix(p.T, 0).UTC(), Value: p.V, Expected: a.expected, Score: round2(a.score), Seasonal: seasonal})
	}
	return out
}

// seriesForecast fits a line and keeps it when it fits well and either
// reaches a natural limit within the horizon or moves a lot.
func seriesForecast(sr analysisSeries, name string, now float64, horizonDays int) (Forecast, bool) {
	ts := make([]float64, len(sr.points))
	vs := make([]float64, len(sr.points))
	for i, p := range sr.points {
		ts[i], vs[i] = float64(p.T), p.V
	}
	a, b, r2, ok := linearFit(ts, vs)
	if !ok || r2 < 0.6 || b == 0 {
		return Forecast{}, false
	}
	horizon := float64(horizonDays) * 86400
	cur := a + b*now
	f := Forecast{HostID: sr.host.ID, Host: sr.host.Name, Key: sr.item.key, Name: name, Units: sr.item.units,
		Current: cur, SlopePerDay: b * 86400, R2: round2(r2), Predicted: a + b*(now+horizon)}
	if limit, ok := naturalLimit(sr.item.units, b, cur); ok {
		if left := timeLeft(a, b, now, limit); left >= 0 && left <= horizon {
			days := math.Round(left/86400*10) / 10
			f.Limit, f.DaysLeft = &limit, &days
			return f, true
		}
	}
	// No limit in sight: only a clear trend of at least 20% over the
	// horizon is worth showing.
	return f, relChange(f) >= 0.2
}

// naturalLimit is 100 for a rising percentage, 0 for a falling percentage
// or byte count that is still above it.
func naturalLimit(units string, slope, cur float64) (float64, bool) {
	switch {
	case units == "%" && slope > 0 && cur < 100:
		return 100, true
	case (units == "%" || units == "B") && slope < 0 && cur > 0:
		return 0, true
	}
	return 0, false
}

// relChange is how much the forecast moves over the horizon compared with
// its current level.
func relChange(f Forecast) float64 {
	d := math.Abs(f.Predicted - f.Current)
	base := math.Abs(f.Current)
	if base < 1e-9 {
		if d == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return d / base
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// CorrelationInput picks the item to find relations for.
type CorrelationInput struct {
	HostID uuid.UUID `json:"host_id"`
	Key    string    `json:"key"`
	Range  string    `json:"range"`
	// Within is host (only the same host) or all (every host the user
	// sees); default all.
	Within string `json:"within"`
	// Min is the smallest absolute correlation to list (0.3 to 1, default
	// 0.6).
	Min float64 `json:"min"`
}

// Correlation is another item that changes together with the chosen one.
type Correlation struct {
	HostID uuid.UUID `json:"host_id"`
	Host   string    `json:"host"`
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Units  string    `json:"units"`
	R      float64   `json:"r"`
	// Lag in seconds: positive when this item follows the chosen one.
	Lag    int64 `json:"lag"`
	Points int   `json:"points"`
}

// CorrelationResult lists the related items, strongest first.
type CorrelationResult struct {
	From      time.Time     `json:"from"`
	To        time.Time     `json:"to"`
	Step      int64         `json:"step"`
	Compared  int           `json:"compared"`
	Truncated bool          `json:"truncated"`
	Items     []Correlation `json:"items"`
}

// Correlate compares the changes of one item with those of the other
// items, with a lag of up to three steps either way.
func (s *Service) Correlate(ctx context.Context, sc *Scope, in CorrelationInput) (CorrelationResult, error) {
	release, err := heavyRead(ctx)
	if err != nil {
		return CorrelationResult{}, err
	}
	defer release()
	in.Key = strings.TrimSpace(in.Key)
	if in.Range == "" {
		in.Range = "7d"
	}
	if _, ok := AnalysisRanges[in.Range]; !ok {
		return CorrelationResult{}, invalid("onbekend bereik (1d, 7d, 30d, 90d)")
	}
	if in.Key == "" || strings.Contains(in.Key, "*") {
		return CorrelationResult{}, invalid("kies één item")
	}
	if in.Within == "" {
		in.Within = "all"
	}
	if in.Within != "all" && in.Within != "host" {
		return CorrelationResult{}, invalid("binnen: host of all")
	}
	if in.Min == 0 {
		in.Min = 0.6
	}
	if in.Min < 0.3 || in.Min > 1 {
		return CorrelationResult{}, invalid("minimum tussen 0,3 en 1")
	}
	var hosts []uuid.UUID
	if in.Within == "host" {
		hosts = []uuid.UUID{in.HostID}
	}
	series, from, to, step, _, truncated, err := s.loadAnalysisSeries(ctx, sc, hosts, "", "", "", in.Range, time.Now())
	res := CorrelationResult{From: from, To: to, Step: int64(step / time.Second), Truncated: truncated, Items: []Correlation{}}
	if err != nil {
		return res, err
	}
	var target *analysisSeries
	for i := range series {
		if series[i].host.ID == in.HostID && series[i].item.key == in.Key {
			target = &series[i]
			break
		}
	}
	if target == nil {
		return res, ErrNotFound
	}
	stepS := int64(step / time.Second)
	td := diffs(target.points)
	for i := range series {
		sr := &series[i]
		if sr == target || len(sr.points) < minAnalysisPoints {
			continue
		}
		res.Compared++
		r, lag, n, ok := lagCorrelation(td, diffs(sr.points), stepS, maxCorrelationLag, minAnalysisPoints)
		if !ok || math.Abs(r) < in.Min {
			continue
		}
		name := sr.item.name
		if name == "" {
			name = sr.item.key
		}
		res.Items = append(res.Items, Correlation{HostID: sr.host.ID, Host: sr.host.Name, Key: sr.item.key, Name: name,
			Units: sr.item.units, R: round2(r), Lag: int64(lag) * stepS, Points: n})
	}
	sort.SliceStable(res.Items, func(i, j int) bool { return math.Abs(res.Items[i].R) > math.Abs(res.Items[j].R) })
	if len(res.Items) > maxCorrelationShown {
		res.Items = res.Items[:maxCorrelationShown]
	}
	return res, nil
}

// ProblemPair is two problems that often open within a few minutes of
// each other: a sign that one causes the other, or both share a cause.
type ProblemPair struct {
	First       string  `json:"first"`
	FirstHost   string  `json:"first_host"`
	Second      string  `json:"second"`
	SecondHost  string  `json:"second_host"`
	Together    int     `json:"together"`
	FirstCount  int     `json:"first_count"`
	SecondCount int     `json:"second_count"`
	Confidence  float64 `json:"confidence"`
}

var problemPairDays = map[string]int{"7d": 7, "30d": 30, "90d": 90}

// numberRe finds the numbers in a problem name, so "CPU 91%" and "CPU 95%"
// count as the same problem.
var numberRe = regexp.MustCompile(`[0-9]+([.,][0-9]+)?`)

// RelatedProblems lists pairs of problems that opened within window
// minutes of each other at least three times in the range, when at least
// half of the openings of the first came with the second.
func (s *Service) RelatedProblems(ctx context.Context, sc *Scope, rng string, windowMin int) ([]ProblemPair, error) {
	release, err := heavyRead(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if rng == "" {
		rng = "30d"
	}
	days, ok := problemPairDays[rng]
	if !ok {
		return nil, invalid("onbekend bereik (7d, 30d, 90d)")
	}
	if windowMin == 0 {
		windowMin = 5
	}
	if windowMin < 1 || windowMin > 60 {
		return nil, invalid("venster tussen 1 en 60 minuten")
	}
	rows, err := s.pool.Query(ctx, `SELECT p.host_id, coalesce(h.name, c.name, ''), p.name, p.opened_at
		FROM mon_problems p LEFT JOIN mon_hosts h ON h.id = p.host_id LEFT JOIN clusters c ON c.id = p.cluster_id
		WHERE p.opened_at > now() - make_interval(days => $1) ORDER BY p.opened_at LIMIT 50000`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	allowed := map[uuid.UUID]bool{}
	if sc.Restricted() {
		hs, err := s.HostsIn(ctx, sc)
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			allowed[h.ID] = true
		}
	}
	type event struct {
		id string
		at time.Time
	}
	type label struct{ name, host string }
	var evs []event
	labels := map[string]label{}
	counts := map[string]int{}
	for rows.Next() {
		var host *uuid.UUID
		var hname, name string
		var at time.Time
		if err := rows.Scan(&host, &hname, &name, &at); err != nil {
			return nil, err
		}
		if sc.Restricted() && (host == nil || !allowed[*host]) {
			continue
		}
		id := hname + "\x00" + numberRe.ReplaceAllString(name, "#")
		if _, ok := labels[id]; !ok {
			labels[id] = label{name, hname}
		}
		counts[id]++
		evs = append(evs, event{id, at})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	win := time.Duration(windowMin) * time.Minute
	together := map[[2]string]int{}
	for i, a := range evs {
		seen := map[string]bool{}
		for j := i + 1; j < len(evs) && evs[j].at.Sub(a.at) <= win; j++ {
			b := evs[j]
			if b.id == a.id || seen[b.id] {
				continue
			}
			seen[b.id] = true
			together[[2]string{a.id, b.id}]++
		}
	}
	out := []ProblemPair{}
	for k, n := range together {
		if n < 3 {
			continue
		}
		conf := float64(n) / float64(counts[k[0]])
		if conf < 0.5 {
			continue
		}
		a, b := labels[k[0]], labels[k[1]]
		out = append(out, ProblemPair{First: a.name, FirstHost: a.host, Second: b.name, SecondHost: b.host,
			Together: n, FirstCount: counts[k[0]], SecondCount: counts[k[1]], Confidence: round2(math.Min(conf, 1))})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Together != out[j].Together {
			return out[i].Together > out[j].Together
		}
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].First+out[i].Second < out[j].First+out[j].Second
	})
	if len(out) > 50 {
		out = out[:50]
	}
	return out, nil
}
