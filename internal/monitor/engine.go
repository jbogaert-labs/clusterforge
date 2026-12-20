package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// The engine is the heart of the plugin. Every Round it
//  1. loads the configuration (hosts, linked templates, items, triggers),
//  2. asks the proxies for the items that are due (simple checks),
//  3. keeps the values in memory and the last one in mon_item_values,
//  4. evaluates every trigger for every host it applies to, and
//  5. opens and resolves problems, which write events that the
//     notification system sends out.
//
// Only one server evaluates: the loop holds a PostgreSQL advisory lock.

// Round is how often the engine runs.
const Round = 10 * time.Second

// Problem events. They carry notify=false when no alert should go out
// (low severity, a dependency, or a Zabbix template on a host Zabbix still
// watches).
const (
	EventProblemOpened   = "monitor.problem_opened"
	EventProblemResolved = "monitor.problem_resolved"
	EventProblemAcked    = "monitor.problem_acked"
)

// historyKeep bounds the values kept in memory per item.
const (
	historyKeep    = 24 * time.Hour
	historyMaxRows = 2000
)

// engineState is what the engine keeps between rounds.
type engineState struct {
	mu      sync.Mutex
	started time.Time
	// history per host and key, newest first.
	history map[uuid.UUID]map[string][]Sample
	// due is when an item should be read next.
	due map[itemRef]time.Time
	// closed are problems closed by hand while the trigger was still in
	// problem: they open again only after the trigger was OK once.
	closed map[problemKey]bool
	// groups are the open group alerts per trigger; groupsLoaded says they
	// were read back after a start.
	groups       map[uuid.UUID]groupState
	groupsLoaded bool
}

type itemRef struct {
	host uuid.UUID
	key  string
}

type problemKey struct {
	trigger uuid.UUID
	host    uuid.UUID
}

// --- configuration ---------------------------------------------------------------

type engHost struct {
	id        uuid.UUID
	name      string
	address   string
	mode      string
	proxy     string
	nodeID    *uuid.UUID
	clusterID *uuid.UUID
	role      string
	macros    []Macro
	templates []uuid.UUID
}

type engTemplate struct {
	id     uuid.UUID
	name   string
	source string
	macros []Macro
}

type engItem struct {
	templateID *uuid.UUID
	hostID     *uuid.UUID
	key        string
	typ        string
	delay      string
}

type engTrigger struct {
	id          uuid.UUID
	templateID  *uuid.UUID
	hostID      *uuid.UUID
	name        string
	expr        *Expr
	recovery    *Expr
	severity    int
	scope       string
	dependsOn   []string
	manualClose bool
}

type engConfig struct {
	hosts     []*engHost
	templates map[uuid.UUID]*engTemplate
	items     []engItem
	triggers  []*engTrigger
}

func (s *Service) loadConfig(ctx context.Context) (*engConfig, error) {
	cfg := &engConfig{templates: map[uuid.UUID]*engTemplate{}}
	rows, err := s.pool.Query(ctx, `SELECT h.id, h.name, h.address, h.mode, coalesce(h.proxy, ''), h.node_id, n.cluster_id, coalesce(n.role, ''), h.macros
		FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id WHERE h.enabled`)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]*engHost{}
	for rows.Next() {
		h := &engHost{}
		var macros []byte
		if err := rows.Scan(&h.id, &h.name, &h.address, &h.mode, &h.proxy, &h.nodeID, &h.clusterID, &h.role, &macros); err != nil {
			rows.Close()
			return nil, err
		}
		unjs(macros, &h.macros)
		cfg.hosts = append(cfg.hosts, h)
		byID[h.id] = h
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT id, name, source, macros FROM mon_templates`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t := &engTemplate{}
		var macros []byte
		if err := rows.Scan(&t.id, &t.name, &t.source, &macros); err != nil {
			rows.Close()
			return nil, err
		}
		unjs(macros, &t.macros)
		cfg.templates[t.id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT template_id, host_id, cluster_id, role FROM mon_template_links`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var tpl uuid.UUID
		var host, cluster *uuid.UUID
		var role *string
		if err := rows.Scan(&tpl, &host, &cluster, &role); err != nil {
			rows.Close()
			return nil, err
		}
		for _, h := range cfg.hosts {
			if (host != nil && *host == h.id) ||
				(cluster != nil && h.clusterID != nil && *cluster == *h.clusterID) ||
				(role != nil && *role != "" && *role == h.role) {
				h.templates = appendUnique(h.templates, tpl)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT template_id, host_id, key, type, delay FROM mon_items WHERE enabled`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it engItem
		if err := rows.Scan(&it.templateID, &it.hostID, &it.key, &it.typ, &it.delay); err != nil {
			rows.Close()
			return nil, err
		}
		cfg.items = append(cfg.items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT id, template_id, host_id, name, expression, recovery_expression, severity, scope, depends_on, manual_close
		FROM mon_triggers WHERE enabled`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t := &engTrigger{}
		var expr, rec string
		var sev int16
		var deps []byte
		if err := rows.Scan(&t.id, &t.templateID, &t.hostID, &t.name, &expr, &rec, &sev, &t.scope, &deps, &t.manualClose); err != nil {
			rows.Close()
			return nil, err
		}
		t.severity = int(sev)
		unjs(deps, &t.dependsOn)
		if t.expr, err = ParseExpression(expr); err != nil {
			s.log.Warn("monitoring: trigger overgeslagen", "trigger", t.name, "err", err)
			continue
		}
		if strings.TrimSpace(rec) != "" {
			if t.recovery, err = ParseExpression(rec); err != nil {
				s.log.Warn("monitoring: herstelexpressie overgeslagen", "trigger", t.name, "err", err)
			}
		}
		cfg.triggers = append(cfg.triggers, t)
	}
	rows.Close()
	return cfg, rows.Err()
}

func appendUnique(l []uuid.UUID, id uuid.UUID) []uuid.UUID {
	for _, x := range l {
		if x == id {
			return l
		}
	}
	return append(l, id)
}

// macro resolves a user macro for a host: the host first, then its
// templates in link order. A context macro ({$X:"ctx"}) falls back to the
// macro without context.
func (cfg *engConfig) macro(h *engHost, name, context string) (string, bool) {
	look := func(want string) (string, bool) {
		for _, m := range h.macros {
			if m.Macro == want {
				return m.Value, true
			}
		}
		for _, id := range h.templates {
			if t := cfg.templates[id]; t != nil {
				for _, m := range t.macros {
					if m.Macro == want {
						return m.Value, true
					}
				}
			}
		}
		return "", false
	}
	if context != "" {
		base := strings.TrimSuffix(name, "}")
		if v, ok := look(base + `:"` + context + `"}`); ok {
			return v, true
		}
		if v, ok := look(base + ":" + context + "}"); ok {
			return v, true
		}
	}
	return look(name)
}

// applies reports whether something of a template or host applies to h.
func applies(h *engHost, templateID, hostID *uuid.UUID) bool {
	if hostID != nil {
		return *hostID == h.id
	}
	if templateID == nil {
		return false
	}
	for _, t := range h.templates {
		if t == *templateID {
			return true
		}
	}
	return false
}

// --- the loop ----------------------------------------------------------------

// RunEngine evaluates the triggers while it holds the lock of the engine.
func (s *Service) RunEngine(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := s.pool.Acquire(ctx)
		if err != nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var locked bool
		err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('cf-monitor-engine'))`).Scan(&locked)
		if err != nil || !locked {
			conn.Release()
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		s.log.Info("monitoring: engine gestart")
		if err := s.EnsureShipped(ctx); err != nil {
			s.log.Warn("monitoring: meegeleverde templates", "err", err)
		}
		s.eng.mu.Lock()
		s.eng.started = time.Now()
		s.eng.mu.Unlock()
		t := time.NewTicker(Round)
		for ctx.Err() == nil {
			if err := s.Tick(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: ronde mislukt", "err", err)
			}
			if err := s.maybeNoiseReport(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: ruisrapport mislukt", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		t.Stop()
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('cf-monitor-engine'))`)
		conn.Release()
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Tick runs one round at now.
func (s *Service) Tick(ctx context.Context, now time.Time) error {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}
	s.eng.mu.Lock()
	loaded := s.eng.groupsLoaded
	s.eng.groupsLoaded = true
	s.eng.mu.Unlock()
	if !loaded {
		if err := s.loadGroups(ctx); err != nil {
			return err
		}
	}
	s.collectBuiltin(ctx, cfg, now)
	s.collect(ctx, cfg, now)
	return s.evaluate(ctx, cfg, now)
}

// --- collecting --------------------------------------------------------------------

// proxyTypes are the item types a proxy reads itself.
var proxyTypes = map[string]bool{"simple": true}

// collectBuiltin answers the built-in items that are due (builtin.go).
// Agent keys are answered for hosts that ClusterForge checks itself; on a
// host in mode zabbix the Zabbix agent still reads them.
func (s *Service) collectBuiltin(ctx context.Context, cfg *engConfig, now time.Time) {
	type job struct {
		h   *engHost
		key string
	}
	var jobs []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		for _, it := range cfg.items {
			if !isBuiltin(it.typ, it.key) || (it.typ == "agent" && h.mode == "zabbix") || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			jobs = append(jobs, job{h, expandHostMacros(it.key, h)})
		}
	}
	s.eng.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	run := s.newBuiltinRun(ctx, now)
	for _, j := range jobs {
		v, err := run.value(j.h, j.key)
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		s.Record(ctx, j.h.id, j.key, now, v, errText)
	}
}

// collect asks the proxies for the items that are due.
func (s *Service) collect(ctx context.Context, cfg *engConfig, now time.Time) {
	nc := s.conn()
	if nc == nil {
		return
	}
	type job struct {
		h   *engHost
		key string
	}
	var jobs []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		if h.proxy == "" {
			continue
		}
		for _, it := range cfg.items {
			if !proxyTypes[it.typ] || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			jobs = append(jobs, job{h, expandHostMacros(it.key, h)})
		}
	}
	s.eng.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(j job) {
			defer wg.Done()
			defer func() { <-sem }()
			res, err := s.checkVia(ctx, nc, j.h.proxy, j.key, j.h.address)
			if err != nil {
				res = CheckResult{Error: err.Error()}
			}
			s.Record(ctx, j.h.id, j.key, now, res.Value, res.Error)
		}(j)
	}
	wg.Wait()
}

var hostMacro = regexp.MustCompile(`\{HOST\.(CONN|IP|DNS|HOST|NAME)\}`)

// expandHostMacros fills {HOST.CONN} and friends in an item key.
func expandHostMacros(s string, h *engHost) string {
	return hostMacro.ReplaceAllStringFunc(s, func(m string) string {
		if m == "{HOST.HOST}" || m == "{HOST.NAME}" {
			return h.name
		}
		return h.address
	})
}

// delay gives the update interval of an item on a host; a macro is
// resolved, a bad value becomes a minute.
func (cfg *engConfig) delay(h *engHost, d string) time.Duration {
	if m := macroRe.FindStringSubmatch(d); m != nil {
		if v, ok := cfg.macro(h, "{$"+m[1]+"}", m[2]); ok {
			d = v
		}
	}
	f, ok := parseNumber(d)
	if !ok || f < 1 {
		return time.Minute
	}
	return time.Duration(f * float64(time.Second))
}

func (s *Service) checkVia(ctx context.Context, nc *nats.Conn, proxy, key, address string) (CheckResult, error) {
	data, _ := json.Marshal(CheckRequest{Key: key, Address: address, Timeout: 5})
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msg, err := nc.RequestWithContext(c, SubjectCheck(proxy), data)
	if err != nil {
		return CheckResult{}, errors.New("proxy " + proxy + " antwoordt niet")
	}
	var res CheckResult
	err = json.Unmarshal(msg.Data, &res)
	return res, err
}

// Record keeps a value of an item (or the error reading it). Other parts
// of ClusterForge (agent data, PR 7) record through here too.
func (s *Service) Record(ctx context.Context, host uuid.UUID, key string, at time.Time, value, errText string) {
	if errText == "" {
		s.eng.mu.Lock()
		m := s.eng.history[host]
		if m == nil {
			m = map[string][]Sample{}
			s.eng.history[host] = m
		}
		h := append([]Sample{{At: at, Value: value}}, m[key]...)
		cut := len(h)
		for cut > 0 && (at.Sub(h[cut-1].At) > historyKeep || cut > historyMaxRows) {
			cut--
		}
		m[key] = h[:cut]
		s.eng.mu.Unlock()
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value, clock, error) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (host_id, key) DO UPDATE SET
			value = CASE WHEN EXCLUDED.error = '' THEN EXCLUDED.value ELSE mon_item_values.value END,
			clock = CASE WHEN EXCLUDED.error = '' THEN EXCLUDED.clock ELSE mon_item_values.clock END,
			error = EXCLUDED.error, checked_at = now()`,
		host, key, value, at, errText); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: waarde bewaren mislukt", "key", key, "err", err)
	}
}

func (s *Service) historyOf(host uuid.UUID) History {
	s.eng.mu.Lock()
	m := s.eng.history[host]
	s.eng.mu.Unlock()
	return func(key string) ([]Sample, bool) {
		s.eng.mu.Lock()
		defer s.eng.mu.Unlock()
		v, ok := m[key]
		return v, ok
	}
}

// --- evaluating ----------------------------------------------------------------------

type openProblem struct {
	id           uuid.UUID
	triggerID    *uuid.UUID
	hostID       *uuid.UUID
	name         string
	severity     int
	suppressed   string
	valueChanged time.Time
}

func (s *Service) openProblems(ctx context.Context) (map[problemKey]openProblem, []openProblem, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, trigger_id, host_id, name, severity, suppressed, value_changed_at FROM mon_problems WHERE resolved_at IS NULL AND host_id IS NOT NULL`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[problemKey]openProblem{}
	var orphans []openProblem
	for rows.Next() {
		var p openProblem
		var sev int16
		if err := rows.Scan(&p.id, &p.triggerID, &p.hostID, &p.name, &sev, &p.suppressed, &p.valueChanged); err != nil {
			return nil, nil, err
		}
		p.severity = int(sev)
		if p.triggerID == nil {
			orphans = append(orphans, p)
			continue
		}
		out[problemKey{*p.triggerID, *p.hostID}] = p
	}
	return out, orphans, rows.Err()
}

func (s *Service) evaluate(ctx context.Context, cfg *engConfig, now time.Time) error {
	open, orphans, err := s.openProblems(ctx)
	if err != nil {
		return err
	}
	s.eng.mu.Lock()
	started := s.eng.started
	s.eng.mu.Unlock()
	if started.IsZero() {
		started = now
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	mutes, err := s.activeMutes(ctx, now)
	if err != nil {
		return err
	}
	var pending []pendingOpen
	seen := map[problemKey]bool{}
	for _, h := range cfg.hosts {
		hist := s.historyOf(h.id)
		macros := func(name, c string) (string, bool) { return cfg.macro(h, name, c) }
		// State per trigger name for dependencies, within this host.
		state := map[string]bool{}
		var mine []*engTrigger
		for _, t := range cfg.triggers {
			if t.scope == "host" && applies(h, t.templateID, t.hostID) {
				mine = append(mine, t)
			}
		}
		// Triggers without dependencies first, so a dependency is known.
		sort.SliceStable(mine, func(i, j int) bool { return len(mine[i].dependsOn) < len(mine[j].dependsOn) })
		for _, t := range mine {
			k := problemKey{t.id, h.id}
			seen[k] = true
			p, isOpen := open[k]
			fired, last, known := t.expr.Eval(now, started, hist, macros)
			if !known {
				state[t.name] = isOpen
				continue
			}
			if !isOpen {
				s.eng.mu.Lock()
				wasClosed := s.eng.closed[k]
				if !fired {
					delete(s.eng.closed, k)
				}
				s.eng.mu.Unlock()
				state[t.name] = false
				if !fired || wasClosed {
					continue
				}
				suppressed := ""
				for _, d := range t.dependsOn {
					if state[d] {
						suppressed = "afhankelijk van " + d
						break
					}
				}
				if suppressed == "" {
					suppressed = mutes.reason(t.id, h)
				}
				if suppressed == "" && t.templateID != nil && h.mode == "zabbix" {
					if tpl := cfg.templates[*t.templateID]; tpl != nil && tpl.source == "zabbix" {
						suppressed = "hoststand Zabbix"
					}
				}
				pending = append(pending, pendingOpen{h: h, t: t, last: last, suppressed: suppressed})
				state[t.name] = true
				continue
			}
			// Open: does it recover?
			recovered := !fired
			if t.recovery != nil {
				r, _, ok := t.recovery.Eval(now, started, hist, macros)
				recovered = ok && r
			}
			if recovered {
				if err := s.resolveProblem(ctx, p, h, "hersteld"); err != nil {
					return err
				}
				state[t.name] = false
				continue
			}
			state[t.name] = true
			// Open and unchanged for too long: close it, with the reason.
			if set.AutocloseDays > 0 && now.Sub(p.valueChanged) > time.Duration(set.AutocloseDays)*24*time.Hour {
				if err := s.closeProblem(ctx, p, h, fmt.Sprintf("vanzelf gesloten na %d dagen zonder verandering", set.AutocloseDays)); err != nil {
					return err
				}
				s.eng.mu.Lock()
				s.eng.closed[k] = true
				s.eng.mu.Unlock()
				continue
			}
			if last != "" {
				_, _ = s.pool.Exec(ctx, `UPDATE mon_problems SET value_changed_at = CASE WHEN last_value <> $2 THEN $3 ELSE value_changed_at END, last_value = $2 WHERE id = $1`,
					p.id, last, now)
			}
		}
	}
	if err := s.openPending(ctx, cfg, open, pending, set, now); err != nil {
		return err
	}
	// A problem whose trigger or host no longer applies is over.
	hosts := map[uuid.UUID]*engHost{}
	for _, h := range cfg.hosts {
		hosts[h.id] = h
	}
	for k, p := range open {
		if !seen[k] {
			if err := s.resolveProblem(ctx, p, hosts[k.host], "trigger geldt niet meer"); err != nil {
				return err
			}
		}
	}
	for _, p := range orphans {
		if err := s.resolveProblem(ctx, p, hosts[*p.hostID], "trigger verwijderd"); err != nil {
			return err
		}
	}
	return s.endGroups(ctx)
}

var triggerHostMacro = regexp.MustCompile(`\{HOST\.(NAME|HOST|CONN|IP)\}`)

func problemName(cfg *engConfig, h *engHost, t *engTrigger) string {
	n := triggerHostMacro.ReplaceAllStringFunc(t.name, func(m string) string {
		if m == "{HOST.NAME}" || m == "{HOST.HOST}" {
			return h.name
		}
		return h.address
	})
	return userMacro.ReplaceAllStringFunc(n, func(m string) string {
		sm := macroRe.FindStringSubmatch(m)
		if sm == nil {
			return m
		}
		if v, ok := cfg.macro(h, "{$"+sm[1]+"}", sm[2]); ok {
			return v
		}
		return m
	})
}

var userMacro = regexp.MustCompile(`\{\$[A-Z0-9_.]+(?::[^}]*)?\}`)

// notifies says whether a problem alerts: from severity warning (2) on,
// and not when suppressed.
func notifies(severity int, suppressed string) bool { return severity >= 2 && suppressed == "" }

func (s *Service) openProblem(ctx context.Context, cfg *engConfig, h *engHost, t *engTrigger, last, suppressed string, now time.Time) error {
	name := problemName(cfg, h, t)
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_problems (trigger_id, host_id, cluster_id, name, severity, suppressed, last_value, value_changed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT DO NOTHING RETURNING id`, t.id, h.id, h.clusterID, name, t.severity, suppressed, last, now).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.problemEvent(ctx, EventProblemOpened, id, h, name, t.severity, last, suppressed, "")
	return nil
}

func (s *Service) resolveProblem(ctx context.Context, p openProblem, h *engHost, why string) error {
	return s.endProblem(ctx, p, h, why, "")
}

// closeProblem ends a problem that did not recover, such as autoclose.
func (s *Service) closeProblem(ctx context.Context, p openProblem, h *engHost, why string) error {
	return s.endProblem(ctx, p, h, why, why)
}

func (s *Service) endProblem(ctx context.Context, p openProblem, h *engHost, why, closedReason string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE mon_problems SET resolved_at = now(), closed_reason = $2 WHERE id = $1 AND resolved_at IS NULL`, p.id, closedReason)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	var supp string
	_ = s.pool.QueryRow(ctx, `SELECT suppressed FROM mon_problems WHERE id = $1`, p.id).Scan(&supp)
	if h == nil {
		h = &engHost{}
		if p.hostID != nil {
			h.id = *p.hostID
		}
	}
	s.problemEvent(ctx, EventProblemResolved, p.id, h, p.name, p.severity, "", supp, why)
	return nil
}

func (s *Service) problemEvent(ctx context.Context, action string, id uuid.UUID, h *engHost, name string, severity int, last, suppressed, why string) {
	if s.ev == nil {
		return
	}
	payload := map[string]any{
		"problem_id": id.String(), "name": name, "severity": severity, "host": h.name,
		"host_id": h.id.String(), "notify": notifies(severity, suppressed),
	}
	if last != "" {
		payload["value"] = last
	}
	if suppressed != "" {
		payload["suppressed"] = suppressed
	}
	if why != "" {
		payload["reason"] = why
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_problem", SubjectID: id.String(),
		ClusterID: h.clusterID, Action: action, Payload: payload}); err != nil {
		s.log.Warn("monitoring: event schrijven mislukt", "action", action, "err", err)
	}
}

// AckProblem acknowledges a problem with an optional message, and closes
// it when close is set and its trigger allows closing by hand.
func (s *Service) AckProblem(ctx context.Context, actor events.Actor, userID *uuid.UUID, userName string, id uuid.UUID, message string, close bool) (Problem, error) {
	var trig *uuid.UUID
	var host *uuid.UUID
	var manual bool
	var resolved *time.Time
	err := s.pool.QueryRow(ctx, `SELECT p.trigger_id, p.host_id, coalesce(t.manual_close, false), p.resolved_at
		FROM mon_problems p LEFT JOIN mon_triggers t ON t.id = p.trigger_id WHERE p.id = $1`, id).Scan(&trig, &host, &manual, &resolved)
	if err != nil {
		return Problem{}, dbErr(err)
	}
	if close && !manual {
		return Problem{}, invalid("deze trigger mag je niet met de hand sluiten")
	}
	if close && resolved != nil {
		close = false
	}
	message = strings.TrimSpace(message)
	if len(message) > 2000 {
		return Problem{}, invalid("bericht te lang (hoogstens 2000 tekens)")
	}
	comment := ProblemComment{At: time.Now().UTC(), User: userName, Message: message, Closed: close}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET acknowledged_at = coalesce(acknowledged_at, now()), acknowledged_by = coalesce(acknowledged_by, $2),
		comments = comments || jsonb_build_array($3::jsonb),
		resolved_at = CASE WHEN $4 THEN now() ELSE resolved_at END WHERE id = $1`, id, userID, js(comment), close); err != nil {
		return Problem{}, err
	}
	if close && trig != nil && host != nil {
		s.eng.mu.Lock()
		s.eng.closed[problemKey{*trig, *host}] = true
		s.eng.mu.Unlock()
	}
	s.audit(ctx, actor, "mon_problem", id, EventProblemAcked, map[string]any{"message": message, "closed": close})
	return s.problem(ctx, id)
}

func (s *Service) problem(ctx context.Context, id uuid.UUID) (Problem, error) {
	list, err := s.listProblems(ctx, `p.id = $1`, id)
	if err != nil {
		return Problem{}, err
	}
	if len(list) == 0 {
		return Problem{}, ErrNotFound
	}
	return list[0], nil
}

// LatestValues gives the last value of every item of a host.
func (s *Service) LatestValues(ctx context.Context, host uuid.UUID) ([]ItemValue, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, value, clock, error, checked_at FROM mon_item_values WHERE host_id = $1 ORDER BY key`, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ItemValue{}
	for rows.Next() {
		var v ItemValue
		if err := rows.Scan(&v.Key, &v.Value, &v.Clock, &v.Error, &v.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ItemValue is the last value of an item on a host.
type ItemValue struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	Clock     time.Time `json:"clock"`
	Error     string    `json:"error"`
	CheckedAt time.Time `json:"checked_at"`
}
