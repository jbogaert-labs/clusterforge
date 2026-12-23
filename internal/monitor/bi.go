package monitor

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/odata"
	"github.com/google/uuid"
)

// The BI feed gives the monitoring data as read-only tables for Power BI,
// Excel and other BI tools (OData, see internal/odata), and the scheduled
// exports write the same tables as files. To keep the flow small the
// history is offered only as hourly and daily aggregates (min, avg, max),
// read per host, and every table has a row limit.

// BIFeed describes the tables of the BI feed.
var BIFeed = odata.Service{
	Namespace: "ClusterForge.Monitoring",
	Container: "Monitoring",
	Sets: []odata.EntitySet{
		{Name: "Hosts", Type: "Host", Key: []string{"Id"}, Props: []odata.Property{
			{Name: "Id", Kind: odata.Guid},
			{Name: "Name", Kind: odata.String},
			{Name: "Address", Kind: odata.String},
			{Name: "Kind", Kind: odata.String},
			{Name: "Mode", Kind: odata.String},
			{Name: "Enabled", Kind: odata.Bool},
			{Name: "ClusterId", Kind: odata.Guid, Nullable: true},
			{Name: "Cluster", Kind: odata.String},
			{Name: "Tags", Kind: odata.String},
			{Name: "Templates", Kind: odata.String},
			{Name: "Proxy", Kind: odata.String},
			{Name: "CreatedAt", Kind: odata.Time},
		}},
		{Name: "Items", Type: "Item", Key: []string{"HostId", "Key"}, Props: []odata.Property{
			{Name: "HostId", Kind: odata.Guid},
			{Name: "Key", Kind: odata.String},
			{Name: "Host", Kind: odata.String},
			{Name: "Name", Kind: odata.String},
			{Name: "Units", Kind: odata.String},
			{Name: "ValueType", Kind: odata.String},
			{Name: "Value", Kind: odata.String},
			{Name: "NumericValue", Kind: odata.Double, Nullable: true},
			{Name: "LastClock", Kind: odata.Time, Nullable: true},
			{Name: "Error", Kind: odata.String},
		}},
		{Name: "Problems", Type: "Problem", Key: []string{"Id"}, Props: []odata.Property{
			{Name: "Id", Kind: odata.Guid},
			{Name: "HostId", Kind: odata.Guid, Nullable: true},
			{Name: "Host", Kind: odata.String},
			{Name: "ClusterId", Kind: odata.Guid, Nullable: true},
			{Name: "Cluster", Kind: odata.String},
			{Name: "Name", Kind: odata.String},
			{Name: "Severity", Kind: odata.Int},
			{Name: "SeverityName", Kind: odata.String},
			{Name: "OpenedAt", Kind: odata.Time},
			{Name: "ResolvedAt", Kind: odata.Time, Nullable: true},
			{Name: "DurationSeconds", Kind: odata.Double},
			{Name: "Open", Kind: odata.Bool},
			{Name: "Acknowledged", Kind: odata.Bool},
			{Name: "AcknowledgedAt", Kind: odata.Time, Nullable: true},
			{Name: "AcknowledgedBy", Kind: odata.String},
			{Name: "Suppressed", Kind: odata.String},
			{Name: "Tags", Kind: odata.String},
		}},
		trendSet("HourlyTrends", "HourlyTrend"),
		trendSet("DailyTrends", "DailyTrend"),
	},
}

func trendSet(name, typ string) odata.EntitySet {
	return odata.EntitySet{Name: name, Type: typ, Key: []string{"HostId", "Key", "Time"}, Props: []odata.Property{
		{Name: "HostId", Kind: odata.Guid},
		{Name: "Key", Kind: odata.String},
		{Name: "Time", Kind: odata.Time},
		{Name: "Host", Kind: odata.String},
		{Name: "Name", Kind: odata.String},
		{Name: "Units", Kind: odata.String},
		{Name: "Min", Kind: odata.Double, Nullable: true},
		{Name: "Avg", Kind: odata.Double, Nullable: true},
		{Name: "Max", Kind: odata.Double, Nullable: true},
	}}
}

// biSeverity names the severities in the feed.
var biSeverity = []string{"Not classified", "Information", "Warning", "Average", "High", "Disaster"}

// Limits of the feed.
const (
	biMaxRows      = 1_000_000
	biProblemsDays = 90
	biCacheTTL     = 2 * time.Minute
	biCacheEntries = 8
)

// trendWindow is the default and longest range of a trend table, and its
// step.
type trendWindow struct {
	step, def, max time.Duration
}

var trendWindows = map[string]trendWindow{
	"HourlyTrends": {time.Hour, 7 * 24 * time.Hour, 93 * 24 * time.Hour},
	"DailyTrends":  {24 * time.Hour, 90 * 24 * time.Hour, 731 * 24 * time.Hour},
}

// BIError is a request the feed cannot answer (too many rows, a range too
// long); it becomes a 400.
type BIError struct{ Msg string }

func (e *BIError) Error() string { return e.Msg }

type biCache struct {
	mu      sync.Mutex
	entries []biCacheEntry
}

type biCacheEntry struct {
	key  string
	at   time.Time
	rows []odata.Row
}

func (c *biCache) get(key string, now time.Time) ([]odata.Row, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.key == key && now.Sub(e.at) < biCacheTTL {
			return e.rows, true
		}
	}
	return nil, false
}

func (c *biCache) put(key string, rows []odata.Row, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := c.entries[:0]
	for _, e := range c.entries {
		if e.key != key && now.Sub(e.at) < biCacheTTL {
			keep = append(keep, e)
		}
	}
	c.entries = append(keep, biCacheEntry{key, now, rows})
	if len(c.entries) > biCacheEntries {
		c.entries = c.entries[len(c.entries)-biCacheEntries:]
	}
}

// BIQuery gives the rows of a table for a query, filtered and sorted.
// cacheKey names the caller (an API token): the next pages of the same
// query reuse the rows for two minutes instead of reading them again.
func (s *Service) BIQuery(ctx context.Context, set string, q *odata.Query, sc *Scope, cacheKey string) ([]odata.Row, error) {
	key := cacheKey + "|" + q.Key()
	if sc.Restricted() {
		key += "|" + fmt.Sprint(sc.ClusterIDs)
	}
	now := time.Now()
	if rows, ok := s.bi.get(key, now); ok {
		return rows, nil
	}
	release, err := heavy.acquire(ctx, "bi:"+cacheKey)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := s.BIRows(ctx, set, q, sc, now)
	if err != nil {
		return nil, err
	}
	rows = q.Apply(rows)
	s.bi.put(key, rows, now)
	return rows, nil
}

// BIRows reads a table; q (may be nil) narrows what is read where the
// filter allows it: host ids, item keys and the time range. sc limits the
// rows to the hosts the caller may see.
func (s *Service) BIRows(ctx context.Context, set string, q *odata.Query, sc *Scope, now time.Time) ([]odata.Row, error) {
	switch set {
	case "Hosts":
		return s.biHosts(ctx, sc)
	case "Items":
		return s.biItems(ctx, q, sc)
	case "Problems":
		return s.biProblems(ctx, q, sc, now)
	case "HourlyTrends", "DailyTrends":
		return s.biTrends(ctx, set, q, sc, now)
	}
	return nil, &BIError{Msg: "unknown table " + set}
}

func tagText(tags []Tag) string {
	parts := make([]string, 0, len(tags))
	for _, t := range tags {
		if t.Value == "" {
			parts = append(parts, t.Tag)
		} else {
			parts = append(parts, t.Tag+"="+t.Value)
		}
	}
	return strings.Join(parts, "; ")
}

func uuidOrNil(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func timeOrNil(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return *t
}

func (s *Service) biHosts(ctx context.Context, sc *Scope) ([]odata.Row, error) {
	hosts, err := s.HostsIn(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := make([]odata.Row, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, odata.Row{h.ID.String(), h.Name, h.Address, h.Kind, h.Mode, h.Enabled, uuidOrNil(h.ClusterID),
			h.ClusterName, tagText(h.Tags), strings.Join(h.Templates, "; "), h.Proxy, h.CreatedAt})
	}
	return out, nil
}

// wantedHosts gives the host ids the filter asks for, or nil for all.
func wantedHosts(q *odata.Query) map[uuid.UUID]bool {
	if q == nil {
		return nil
	}
	vals := q.Equals("HostId")
	if vals == nil {
		return nil
	}
	out := map[uuid.UUID]bool{}
	for _, v := range vals {
		if s, ok := v.(string); ok {
			if id, err := uuid.Parse(s); err == nil {
				out[id] = true
			}
		}
	}
	return out
}

func wantedKeys(q *odata.Query) map[string]bool {
	if q == nil {
		return nil
	}
	vals := q.Equals("Key")
	if vals == nil {
		return nil
	}
	out := map[string]bool{}
	for _, v := range vals {
		if s, ok := v.(string); ok {
			out[s] = true
		}
	}
	return out
}

type biHost struct {
	id    uuid.UUID
	name  string
	items *hostItems
}

// biHostItems gives the (non-cluster) hosts with their items, sorted by
// name, limited to the hosts the filter asks for.
func (s *Service) biHostItems(ctx context.Context, q *odata.Query, sc *Scope) ([]biHost, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	want := wantedHosts(q)
	var out []biHost
	for _, h := range cfg.hosts {
		if h.isCluster || !sc.allowsEngine(h) || (want != nil && !want[h.id]) {
			continue
		}
		out = append(out, biHost{h.id, h.name, cfg.hostItems(h)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func itemName(it *engItem) string {
	if it.name != "" {
		return it.name
	}
	return it.key
}

func (s *Service) biItems(ctx context.Context, q *odata.Query, sc *Scope) ([]odata.Row, error) {
	hosts, err := s.biHostItems(ctx, q, sc)
	if err != nil {
		return nil, err
	}
	type last struct {
		value, errText string
		clock          time.Time
	}
	values := map[itemRef]last{}
	rows, err := s.pool.Query(ctx, `SELECT host_id, key, value, clock, error FROM mon_item_values`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r itemRef
		var l last
		if err := rows.Scan(&r.host, &r.key, &l.value, &l.clock, &l.errText); err != nil {
			rows.Close()
			return nil, err
		}
		values[r] = l
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys := wantedKeys(q)
	var out []odata.Row
	for _, h := range hosts {
		ks := make([]string, 0, len(h.items.byKey))
		for k := range h.items.byKey {
			if keys == nil || keys[k] {
				ks = append(ks, k)
			}
		}
		sort.Strings(ks)
		for _, k := range ks {
			it := h.items.byKey[k]
			l, ok := values[itemRef{h.id, k}]
			var num, clock any
			if ok {
				if f, err := strconv.ParseFloat(strings.TrimSpace(l.value), 64); err == nil {
					num = f
				}
				if !l.clock.IsZero() {
					clock = l.clock
				}
			}
			out = append(out, odata.Row{h.id.String(), k, h.name, itemName(it), it.units, it.valueType, l.value, num, clock, l.errText})
			if len(out) > biMaxRows {
				return nil, tooMany()
			}
		}
	}
	return out, nil
}

func tooMany() error {
	return &BIError{Msg: "more than 1,000,000 rows: narrow the query with $filter (on HostId, Key or the time)"}
}

func (s *Service) biProblems(ctx context.Context, q *odata.Query, sc *Scope, now time.Time) ([]odata.Row, error) {
	from, to := time.Time{}, now.Add(time.Minute)
	if q != nil {
		f, t := q.TimeBounds("OpenedAt")
		from = f
		if !t.IsZero() && t.Before(to) {
			to = t
		}
	}
	if from.IsZero() {
		from = now.Add(-biProblemsDays * 24 * time.Hour)
	}
	if to.Sub(from) > 731*24*time.Hour {
		return nil, &BIError{Msg: "the range of OpenedAt is at most two years"}
	}
	where, args := `(p.opened_at >= $1 OR p.resolved_at IS NULL) AND p.opened_at < $2`, []any{from, to, biMaxRows + 1}
	if sc.Restricted() {
		where += problemsOfClusters(4)
		args = append(args, sc.ClusterIDs)
	}
	list, err := s.listProblems(ctx, where+` ORDER BY p.opened_at LIMIT $3`, args...)
	if err != nil {
		return nil, err
	}
	if len(list) > biMaxRows {
		return nil, tooMany()
	}
	out := make([]odata.Row, 0, len(list))
	for _, p := range list {
		end := now
		if p.ResolvedAt != nil {
			end = *p.ResolvedAt
		}
		sev := ""
		if p.Severity >= 0 && p.Severity < len(biSeverity) {
			sev = biSeverity[p.Severity]
		}
		out = append(out, odata.Row{p.ID.String(), uuidOrNil(p.HostID), p.HostName, uuidOrNil(p.ClusterID), p.ClusterName, p.Name,
			int64(p.Severity), sev, p.OpenedAt, timeOrNil(p.ResolvedAt), end.Sub(p.OpenedAt).Seconds(), p.ResolvedAt == nil,
			p.AcknowledgedAt != nil, timeOrNil(p.AcknowledgedAt), p.AcknowledgedBy, p.Suppressed, tagText(p.Tags)})
	}
	return out, nil
}

// biTrends reads min, avg and max per hour or day, one host at a time.
// Within the raw retention it reads the raw values; beyond seven days the
// hourly trends when they are kept.
func (s *Service) biTrends(ctx context.Context, set string, q *odata.Query, sc *Scope, now time.Time) ([]odata.Row, error) {
	w := trendWindows[set]
	from, to := time.Time{}, now
	if q != nil {
		from, to = q.TimeBounds("Time")
		if to.IsZero() || to.After(now) {
			to = now
		}
	}
	if from.IsZero() {
		from = to.Add(-w.def)
	}
	from, to = from.UTC().Truncate(w.step), to.UTC().Truncate(w.step)
	if !to.After(from) {
		return []odata.Row{}, nil
	}
	if to.Sub(from) > w.max {
		return nil, &BIError{Msg: "the range of Time is at most " + strconv.Itoa(int(w.max/(24*time.Hour))) + " days for " + set}
	}
	src, client := valueMetric, s.metrics
	if now.Sub(from) > rawGraphMax && s.trendsOn() {
		src, client = trendMetric, s.trends
	}
	if client == nil || !client.Enabled() {
		return nil, &BIError{Msg: "VictoriaMetrics is not configured"}
	}
	hosts, err := s.biHostItems(ctx, q, sc)
	if err != nil {
		return nil, err
	}
	keys := wantedKeys(q)
	win := "[" + strconv.FormatInt(int64(w.step/time.Second), 10) + "s]"
	var out []odata.Row
	for _, h := range hosts {
		sel := `{host_id="` + h.id.String() + `"`
		if len(keys) == 1 {
			for k := range keys {
				sel += `,key=` + strconv.Quote(k)
			}
		}
		aggs := map[string]map[string][]metrics.Point{}
		for _, agg := range []string{"min", "avg", "max"} {
			expr := agg + `_over_time(` + src + sel + `}` + win + `)`
			if src == trendMetric {
				expr = agg + `_over_time(` + trendMetric + sel + `,agg="` + agg + `"}` + win + `)`
			}
			// The value at t covers the step before t: shift it back so
			// Time is the start of the hour or day.
			qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			series, err := client.Range(qctx, expr, from.Add(w.step), to, w.step)
			cancel()
			if err != nil {
				return nil, err
			}
			for _, sr := range series {
				k := sr.Labels["key"]
				if aggs[k] == nil {
					aggs[k] = map[string][]metrics.Point{}
				}
				aggs[k][agg] = sr.Points
			}
		}
		ks := make([]string, 0, len(aggs))
		for k := range aggs {
			if (keys == nil || keys[k]) && h.items.byKey[k] != nil {
				ks = append(ks, k)
			}
		}
		sort.Strings(ks)
		for _, k := range ks {
			it := h.items.byKey[k]
			byT := map[int64]*[3]any{}
			var ts []int64
			for i, agg := range []string{"min", "avg", "max"} {
				for _, p := range aggs[k][agg] {
					v := byT[p.T]
					if v == nil {
						v = &[3]any{}
						byT[p.T] = v
						ts = append(ts, p.T)
					}
					v[i] = p.V
				}
			}
			sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
			for _, t := range ts {
				v := byT[t]
				at := time.Unix(t, 0).UTC().Add(-w.step)
				out = append(out, odata.Row{h.id.String(), k, at, h.name, itemName(it), it.units, v[0], v[1], v[2]})
			}
			if len(out) > biMaxRows {
				return nil, tooMany()
			}
		}
	}
	return out, nil
}
