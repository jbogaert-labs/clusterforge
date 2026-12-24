package monitor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Stored logs (step 12, plugin monitoring-logs): rules say which logs of
// which nodes ClusterForge keeps. Every minute the server asks the agents
// for the new lines of each rule (the same read the log viewer uses, with
// secrets masked by the agent) and hands them to a monitoring proxy, which
// writes them to VictoriaLogs. The lines carry node, cluster and role, so
// a search, a log item or the logs around a problem can pick them out.

// PluginLogs is the key of the plugin in the catalog.
const PluginLogs = "monitoring-logs"

// Events of the plugin.
const (
	EventLogRuleSaved   = "monitor.logrule_saved"
	EventLogRuleDeleted = "monitor.logrule_deleted"
)

// LogCollectEvery is how often the rules are collected.
const LogCollectEvery = time.Minute

// logCatchUp is how far back the first collection of a rule on a node
// reaches.
const logCatchUp = 10 * time.Minute

// logParallel is how many nodes are read at the same time.
const logParallel = 8

// LogReader reads log lines on a node (internal/agentbus via main).
type LogReader func(ctx context.Context, node uuid.UUID, src protocol.LogSource, f protocol.LogFilter) ([]protocol.LogEntry, error)

// SetLogReader gives the reader of the node logs.
func (s *Service) SetLogReader(f LogReader) { s.logReader = f }

// LogRule is one collection rule.
type LogRule struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Enabled     bool       `json:"enabled"`
	ClusterID   *uuid.UUID `json:"cluster_id,omitempty"`
	ClusterName string     `json:"cluster_name,omitempty"`
	Role        string     `json:"role"`
	NodeID      *uuid.UUID `json:"node_id,omitempty"`
	NodeName    string     `json:"node_name,omitempty"`
	Kind        string     `json:"kind"`
	Source      string     `json:"source"`
	Levels      []string   `json:"levels"`
	Pattern     string     `json:"pattern"`
	// Nodes is how many nodes the rule covers now; Lines how many lines it
	// stored; Errors the nodes where the last read failed.
	Nodes  int               `json:"nodes"`
	Lines  int64             `json:"lines"`
	Errors map[string]string `json:"errors"`
	// Last is the newest line stored.
	Last *time.Time `json:"last,omitempty"`
}

// LogRuleInput creates or changes a rule.
type LogRuleInput struct {
	Name      string     `json:"name"`
	Enabled   *bool      `json:"enabled"`
	ClusterID *uuid.UUID `json:"cluster_id"`
	Role      string     `json:"role"`
	NodeID    *uuid.UUID `json:"node_id"`
	Kind      string     `json:"kind"`
	Source    string     `json:"source"`
	Levels    []string   `json:"levels"`
	Pattern   string     `json:"pattern"`
}

func (in *LogRuleInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Role = strings.TrimSpace(in.Role)
	in.Source = strings.TrimSpace(in.Source)
	if in.Name == "" || len(in.Name) > 120 {
		return invalid("geef de regel een naam (hoogstens 120 tekens)")
	}
	// An empty journal source is the whole journal.
	if msg := protocol.ValidLogSource(protocol.LogSource{Kind: in.Kind, Name: in.Source}); msg != "" {
		return invalid("%s", msg)
	}
	if len(in.Pattern) > protocol.MaxLogPattern {
		return invalid("zoekterm te lang")
	}
	lv := []string{}
	for _, l := range in.Levels {
		switch l {
		case protocol.LevelError, protocol.LevelWarn, protocol.LevelInfo, protocol.LevelDebug:
			if !slices.Contains(lv, l) {
				lv = append(lv, l)
			}
		default:
			return invalid("onbekend niveau: %s", l)
		}
	}
	sort.Strings(lv)
	in.Levels = lv
	return nil
}

// LogRules lists the rules with how far they got.
func (s *Service) LogRules(ctx context.Context) ([]LogRule, error) {
	return s.logRules(ctx, "")
}

func (s *Service) logRules(ctx context.Context, where string, args ...any) ([]LogRule, error) {
	q := `SELECT r.id, r.name, r.enabled, r.cluster_id, coalesce(c.name, ''), r.role, r.node_id, coalesce(n.hostname, ''),
		r.kind, r.source, r.levels, r.pattern,
		coalesce((SELECT sum(k.lines) FROM mon_log_cursors k WHERE k.rule_id = r.id), 0)::bigint,
		(SELECT max(k.last_ts) FROM mon_log_cursors k WHERE k.rule_id = r.id),
		coalesce((SELECT jsonb_object_agg(kn.hostname, k.error) FROM mon_log_cursors k JOIN nodes kn ON kn.id = k.node_id
			WHERE k.rule_id = r.id AND k.error <> ''), '{}')
		FROM mon_log_rules r
		LEFT JOIN clusters c ON c.id = r.cluster_id
		LEFT JOIN nodes n ON n.id = r.node_id`
	if where != "" {
		q += " WHERE " + where
	}
	q += " ORDER BY lower(r.name)"
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var out []LogRule
	for rows.Next() {
		var r LogRule
		var errs []byte
		if err := rows.Scan(&r.ID, &r.Name, &r.Enabled, &r.ClusterID, &r.ClusterName, &r.Role, &r.NodeID, &r.NodeName,
			&r.Kind, &r.Source, &r.Levels, &r.Pattern, &r.Lines, &r.Last, &errs); err != nil {
			rows.Close()
			return nil, err
		}
		r.Errors = map[string]string{}
		unjs(errs, &r.Errors)
		if r.Levels == nil {
			r.Levels = []string{}
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []LogRule{}
	}
	for i := range out {
		ns, err := s.ruleNodes(ctx, out[i])
		if err != nil {
			return nil, err
		}
		out[i].Nodes = len(ns)
	}
	return out, nil
}

// SaveLogRule creates (id nil) or changes a rule.
func (s *Service) SaveLogRule(ctx context.Context, actor events.Actor, id *uuid.UUID, in LogRuleInput) (LogRule, error) {
	if err := in.normalize(); err != nil {
		return LogRule{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	var rid uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_log_rules (name, enabled, cluster_id, role, node_id, kind, source, levels, pattern)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
			in.Name, enabled, in.ClusterID, in.Role, in.NodeID, in.Kind, in.Source, in.Levels, in.Pattern).Scan(&rid)
	} else {
		rid = *id
		var tag pgconn.CommandTag
		tag, err = s.pool.Exec(ctx, `UPDATE mon_log_rules SET name = $2, enabled = $3, cluster_id = $4, role = $5, node_id = $6,
			kind = $7, source = $8, levels = $9, pattern = $10, updated_at = now() WHERE id = $1`,
			rid, in.Name, enabled, in.ClusterID, in.Role, in.NodeID, in.Kind, in.Source, in.Levels, in.Pattern)
		if err == nil && tag.RowsAffected() == 0 {
			return LogRule{}, ErrNotFound
		}
	}
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) {
			switch pe.Code {
			case "23505":
				return LogRule{}, ErrConflict
			case "23503":
				return LogRule{}, invalid("onbekend cluster of onbekende node")
			}
		}
		return LogRule{}, err
	}
	rs, err := s.logRules(ctx, "r.id = $1", rid)
	if err != nil || len(rs) == 0 {
		return LogRule{}, cmp.Or(err, ErrNotFound)
	}
	s.audit(ctx, actor, "mon_log_rule", rid, EventLogRuleSaved, map[string]any{"name": in.Name, "kind": in.Kind, "source": in.Source})
	return rs[0], nil
}

// DeleteLogRule removes a rule; what it stored stays until VictoriaLogs
// drops it (30 days).
func (s *Service) DeleteLogRule(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	err := s.pool.QueryRow(ctx, `DELETE FROM mon_log_rules WHERE id = $1 RETURNING name`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_log_rule", id, EventLogRuleDeleted, map[string]any{"name": name})
	return nil
}

// logNode is a node a rule reads from.
type logNode struct {
	id       uuid.UUID
	hostname string
	cluster  *uuid.UUID
	clName   string
	role     string
	online   bool
	ok       bool
}

// ruleNodes are the active nodes the rule covers.
func (s *Service) ruleNodes(ctx context.Context, r LogRule) ([]logNode, error) {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(c.name, ''), n.role,
			coalesce(a.protocol_version, 0), st.heartbeat_at
		FROM nodes n
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN node_status st ON st.node_id = n.id
		WHERE n.lifecycle <> 'decommissioned'
		  AND ($1::uuid IS NULL OR n.cluster_id = $1)
		  AND ($2 = '' OR n.role = $2)
		  AND ($3::uuid IS NULL OR n.id = $3)`, r.ClusterID, r.Role, r.NodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	var out []logNode
	for rows.Next() {
		var n logNode
		var proto int
		var hb *time.Time
		if err := rows.Scan(&n.id, &n.hostname, &n.cluster, &n.clName, &n.role, &proto, &hb); err != nil {
			return nil, err
		}
		n.online = hb != nil && now.Sub(*hb) <= status.HeartbeatLate
		n.ok = proto >= protocol.LogsSince
		out = append(out, n)
	}
	return out, rows.Err()
}

// RunLogCollector collects every LogCollectEvery while it holds the lock
// (one server of a cluster).
func (s *Service) RunLogCollector(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := s.pool.Acquire(ctx)
		if err != nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var locked bool
		err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('cf-monitor-logs'))`).Scan(&locked)
		if err != nil || !locked {
			conn.Release()
			sleepCtx(ctx, time.Minute)
			continue
		}
		t := time.NewTicker(LogCollectEvery)
		for ctx.Err() == nil {
			if _, err := s.CollectLogs(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("collecting logs failed", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		t.Stop()
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('cf-monitor-logs'))`)
		conn.Release()
	}
}

// CollectResult says what one round stored.
type CollectResult struct {
	Rules  int `json:"rules"`
	Nodes  int `json:"nodes"`
	Lines  int `json:"lines"`
	Errors int `json:"errors"`
}

var collectMu sync.Mutex

// CollectLogs reads the new lines of every enabled rule once.
func (s *Service) CollectLogs(ctx context.Context, now time.Time) (CollectResult, error) {
	collectMu.Lock()
	defer collectMu.Unlock()
	var res CollectResult
	if s.logReader == nil {
		return res, errors.New("geen lezer voor de logs")
	}
	rules, err := s.logRules(ctx, "r.enabled")
	if err != nil {
		return res, err
	}
	type job struct {
		r LogRule
		n logNode
	}
	var jobs []job
	for _, r := range rules {
		res.Rules++
		ns, err := s.ruleNodes(ctx, r)
		if err != nil {
			return res, err
		}
		for _, n := range ns {
			if n.online && n.ok {
				jobs = append(jobs, job{r, n})
			}
		}
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, logParallel)
	)
	for _, j := range jobs {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			n, err := s.collectOne(ctx, j.r, j.n, now)
			mu.Lock()
			defer mu.Unlock()
			res.Nodes++
			res.Lines += n
			if err != nil {
				res.Errors++
			}
		})
	}
	wg.Wait()
	return res, nil
}

// collectOne reads one rule on one node from its cursor and stores the
// lines. The cursor only moves when the lines are stored.
func (s *Service) collectOne(ctx context.Context, r LogRule, n logNode, now time.Time) (int, error) {
	var last *time.Time
	err := s.pool.QueryRow(ctx, `SELECT last_ts FROM mon_log_cursors WHERE rule_id = $1 AND node_id = $2`, r.ID, n.id).Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	since := now.Add(-logCatchUp)
	if last != nil && last.After(since) {
		since = *last
	}
	c, cancel := context.WithTimeout(ctx, protocol.LogsRequestTimeout)
	defer cancel()
	entries, err := s.logReader(c, n.id, protocol.LogSource{Kind: r.Kind, Name: r.Source},
		protocol.LogFilter{Since: since, Levels: r.Levels, Pattern: r.Pattern, IgnoreCase: true, Limit: protocol.MaxLogLimit})
	if err == nil {
		var batch []map[string]string
		newest := since
		for _, e := range entries {
			// Lines without a time cannot be placed; the cursor needs one.
			// PostgreSQL keeps microseconds, so compare at that precision.
			ts := e.TS.Truncate(time.Microsecond)
			if e.TS.IsZero() || !ts.After(since) {
				continue
			}
			if ts.After(newest) {
				newest = ts
			}
			batch = append(batch, logLine(r, n, e))
		}
		if err = s.ingest(ctx, batch); err == nil {
			_, err = s.pool.Exec(ctx, `INSERT INTO mon_log_cursors (rule_id, node_id, last_ts, lines, error, checked_at)
				VALUES ($1, $2, $3, $4, '', now())
				ON CONFLICT (rule_id, node_id) DO UPDATE SET last_ts = EXCLUDED.last_ts,
					lines = mon_log_cursors.lines + EXCLUDED.lines, error = '', checked_at = now()`,
				r.ID, n.id, newest, len(batch))
			return len(batch), err
		}
	}
	_, _ = s.pool.Exec(ctx, `INSERT INTO mon_log_cursors (rule_id, node_id, error, checked_at) VALUES ($1, $2, $3, now())
		ON CONFLICT (rule_id, node_id) DO UPDATE SET error = EXCLUDED.error, checked_at = now()`, r.ID, n.id, trimErr(err))
	return 0, err
}

func trimErr(err error) string { return textcut.At(err.Error(), 300) }

// logLine is one line as VictoriaLogs gets it.
func logLine(r LogRule, n logNode, e protocol.LogEntry) map[string]string {
	m := map[string]string{
		"_time": e.TS.UTC().Format(time.RFC3339Nano), "_msg": cmp.Or(e.Msg, "-"),
		"host": n.hostname, "app": cmp.Or(e.Proc, r.Source, r.Kind), "node_id": n.id.String(),
		"kind": "node", "source": protocol.LogSource{Kind: r.Kind, Name: r.Source}.String(), "rule": r.Name,
	}
	if e.Level != "" {
		m["level"] = e.Level
	}
	if n.cluster != nil {
		m["cluster_id"] = n.cluster.String()
		m["cluster"] = n.clName
	}
	if n.role != "" {
		m["role"] = n.role
	}
	return m
}

// ingest hands the lines to a proxy in batches.
func (s *Service) ingest(ctx context.Context, lines []map[string]string) error {
	if len(lines) == 0 {
		return nil
	}
	nc := s.conn()
	if nc == nil {
		return errors.New("geen proxy bereikbaar")
	}
	for start := 0; start < len(lines); start += MaxIngestLines {
		end := min(start+MaxIngestLines, len(lines))
		data, _ := json.Marshal(LogIngest{Entries: lines[start:end]})
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		msg, err := nc.RequestWithContext(c, s.anyProxy(c, SubjectProxyIngest, SubjectLogsIngest), data)
		cancel()
		if err != nil {
			return fmt.Errorf("geen proxy bereikbaar: %w", err)
		}
		var r LogIngestResult
		if err := json.Unmarshal(msg.Data, &r); err != nil {
			return err
		}
		if r.Error != "" {
			return fmt.Errorf("%s: %s", r.Proxy, r.Error)
		}
	}
	return nil
}

// --- search ----------------------------------------------------------------

// LogSearch is a search in the stored logs.
type LogSearch struct {
	// Query is LogsQL; empty is all lines.
	Query     string
	Window    string
	NodeID    *uuid.UUID
	ClusterID *uuid.UUID
	Level     string
	Limit     int
	// Around: instead of Window, from 10 minutes before to 5 after.
	Around *time.Time
}

// LogLines is the answer to a search, newest first.
type LogLines struct {
	From   time.Time           `json:"from"`
	To     time.Time           `json:"to"`
	Query  string              `json:"query"`
	Lines  []map[string]string `json:"lines"`
	Errors []string            `json:"errors"`
	// NoStore: no proxy with log storage is reachable; the list is empty.
	NoStore bool `json:"no_store,omitempty"`
}

// SearchLogs searches the stored logs of the nodes (not the firewall lines).
func (s *Service) SearchLogs(ctx context.Context, q LogSearch) (LogLines, error) {
	now := time.Now().UTC()
	out := LogLines{To: now, Lines: []map[string]string{}, Errors: []string{}}
	if q.Around != nil {
		out.From, out.To = q.Around.Add(-10*time.Minute), q.Around.Add(5*time.Minute)
	} else {
		win, ok := windows[cmp.Or(q.Window, "1h")]
		if !ok {
			return out, invalid("onbekend venster: %s", q.Window)
		}
		out.From = now.Add(-win)
	}
	query := strings.TrimSpace(q.Query)
	if len(query) > 2000 {
		return out, invalid("zoekvraag te lang")
	}
	if strings.Contains(query, "|") {
		// Pipes (stats, delete ...) belong to the items, not the search.
		return out, invalid("geen pipes (|) in een zoekvraag")
	}
	parts := []string{"kind:=node"}
	if q.NodeID != nil {
		parts = append(parts, "node_id:="+strconv.Quote(q.NodeID.String()))
	}
	if q.ClusterID != nil {
		parts = append(parts, "cluster_id:="+strconv.Quote(q.ClusterID.String()))
	}
	if q.Level != "" {
		switch q.Level {
		case protocol.LevelError, protocol.LevelWarn, protocol.LevelInfo, protocol.LevelDebug:
			parts = append(parts, "level:="+q.Level)
		default:
			return out, invalid("onbekend niveau: %s", q.Level)
		}
	}
	if query != "" {
		parts = append(parts, "("+query+")")
	}
	limit := q.Limit
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	out.Query = strings.Join(parts, " ")
	rows, errs, err := s.QueryLogs(ctx, LogQuery{Query: out.Query + " | sort by (_time desc) | limit " + strconv.Itoa(limit),
		Start: out.From, End: out.To, Limit: limit})
	if errors.Is(err, ErrNoLogStore) {
		out.NoStore = true
		return out, nil
	}
	if err != nil {
		return out, err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["_time"] > rows[j]["_time"] })
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out.Lines, out.Errors = rows, append(out.Errors, errs...)
	return out, nil
}

// ProblemLogs are the logs around the moment a problem opened: of its node,
// or of every node of its cluster for a cluster problem.
func (s *Service) ProblemLogs(ctx context.Context, id uuid.UUID) (LogLines, error) {
	var opened time.Time
	var node, cluster *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT p.opened_at, h.node_id, p.cluster_id FROM mon_problems p
		LEFT JOIN mon_hosts h ON h.id = p.host_id WHERE p.id = $1`, id).Scan(&opened, &node, &cluster)
	if errors.Is(err, pgx.ErrNoRows) {
		return LogLines{}, ErrNotFound
	}
	if err != nil {
		return LogLines{}, err
	}
	if node == nil && cluster == nil {
		return LogLines{}, invalid("dit probleem hoort niet bij een node of cluster: er zijn geen logs")
	}
	q := LogSearch{Around: &opened, Limit: 500}
	if node != nil {
		q.NodeID = node
	} else {
		q.ClusterID = cluster
	}
	return s.SearchLogs(ctx, q)
}

// --- built-in items ----------------------------------------------------------

// logSubject is the filter for the lines of h: its node, or its cluster for
// a cluster trigger.
func logSubject(h *engHost) (string, error) {
	switch {
	case h.isCluster:
		return "cluster_id:=" + strconv.Quote(h.id.String()), nil
	case h.nodeID != nil:
		return "node_id:=" + strconv.Quote(h.nodeID.String()), nil
	}
	return "", errors.New("alleen voor nodes en clusters: deze host stuurt geen logs")
}

// logParams reads [<LogsQL>,<seconds>]: the query (no pipes) and the
// window, default 300 seconds.
func logParams(params []string) (string, time.Duration, error) {
	q := ""
	if len(params) > 0 {
		q = strings.TrimSpace(params[0])
	}
	if strings.Contains(q, "|") {
		return "", 0, errors.New("geen pipes (|) in de zoekvraag van een item")
	}
	d := 300 * time.Second
	if len(params) > 1 && params[1] != "" {
		n, err := strconv.Atoi(params[1])
		if err != nil || n < 60 || n > 86400 {
			return "", 0, errors.New("venster moet tussen 60 en 86400 seconden liggen")
		}
		d = time.Duration(n) * time.Second
	}
	return q, d, nil
}

// logCount: stored lines of this node (or cluster) that match the query in
// the window.
func logCount(r *builtinRun, h *engHost, params []string) (string, error) {
	q, d, err := logParams(params)
	if err != nil {
		return "", err
	}
	subj, err := logSubject(h)
	if err != nil {
		return "", err
	}
	full := "kind:=node " + subj
	if q != "" {
		full += " (" + q + ")"
	}
	rows, err := r.logRows(full+" | stats count() hits", d)
	if err != nil {
		return "", err
	}
	var n int64
	for _, row := range rows {
		c, _ := strconv.ParseInt(row["hits"], 10, 64)
		n += c
	}
	return strconv.FormatInt(n, 10), nil
}

// logLast: the newest matching line in the window, or empty.
func logLast(r *builtinRun, h *engHost, params []string) (string, error) {
	q, d, err := logParams(params)
	if err != nil {
		return "", err
	}
	subj, err := logSubject(h)
	if err != nil {
		return "", err
	}
	full := "kind:=node " + subj
	if q != "" {
		full += " (" + q + ")"
	}
	rows, err := r.logRows(full+" | sort by (_time desc) | limit 1", d)
	if err != nil {
		return "", err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["_time"] > rows[j]["_time"] })
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0]["host"] + ": " + rows[0]["_msg"], nil
}

func init() {
	const g = "monitoring-logs"
	addBuiltin("log.count", "log.count[<LogsQL>,<seconden>]", g, "Bewaarde logregels van deze node (of van het hele cluster bij een clustertrigger) die passen bij de zoekvraag, in het venster (standaard 300 s); bijvoorbeeld log.count[level:=error] of log.count[\"out of memory\",600]", "", "unsigned", logCount)
	addBuiltin("log.last", "log.last[<LogsQL>,<seconden>]", g, "De nieuwste passende logregel in het venster, met de node ervoor; leeg als er geen is", "", "text", logLast)
}
