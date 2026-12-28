package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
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
	// round is the time of the current round: when an alert went out.
	round time.Time
	// history per host and key, newest first.
	history map[uuid.UUID]map[string][]Sample
	// reach is from when the history of an item is complete, for the items
	// whose values were read back after the start (history.go). readBack
	// says that this is done, readTries how often it was tried.
	reach     map[itemRef]time.Time
	readBack  bool
	readTries int
	// silent is since when an item without any value gives errors.
	silent map[itemRef]time.Time
	// trapCfg is the configuration sent values are checked against, and
	// when it was loaded (trap.go).
	trapCfg   *engConfig
	trapCfgAt time.Time
	// noData are the hosts in a maintenance window without data collection:
	// their values are dropped.
	noData map[uuid.UUID]bool
	// collectFrom is, per host, the last round in such a window: for the
	// host, windows and nodata() count from then on, as after a start.
	collectFrom map[uuid.UUID]time.Time
	// itemSince is when the engine first saw an item on a host; na are the
	// items that do not apply to their host.
	itemSince map[itemRef]time.Time
	na        map[itemRef]bool
	// due is when an item should be read next.
	due map[itemRef]time.Time
	// prunedAt is when pruneValues last ran.
	prunedAt time.Time
	// pp is what the change and throttling preprocessing steps remember.
	pp map[ppKey]*ppState
	// lldSent are the discovery values the monitoring agent sent, per host
	// and "lld:<rule id>" (monagent.go).
	lldSent map[itemRef]sentValue
	// trendHour is the last hour folded into trends.
	trendHour time.Time
	// lastRound, roundTook and healthAt are for the self-monitoring.
	lastRound, healthAt time.Time
	roundTook           time.Duration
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
	id      uuid.UUID
	name    string
	address string
	mode    string
	proxy   string
	// proxyFixed is a proxy chosen by hand, proxyNetwork the network that
	// decided the proxy ("" when none did).
	proxyFixed   bool
	proxyNetwork string
	nodeID       *uuid.UUID
	clusterID    *uuid.UUID
	// vip is the main VIP of the cluster of the host, for {CLUSTER.VIP};
	// empty outside a cluster and in a cluster without one.
	vip       string
	role      string
	macros    []Macro
	templates []uuid.UUID
	// Context for suppression and weight (step 8).
	lifecycle   string
	clusterName string
	env         string
	vipHolder   bool
	tags        []Tag
	// isCluster marks the stand-in for a cluster in cluster triggers; id
	// is then the cluster id.
	isCluster bool
	// monAgent: the host has a key for the monitoring agent (monagent.go),
	// which reads its agent items and sends them in.
	monAgent bool
	// senderTLSOnly: sent values only with the host's own certificate.
	senderTLSOnly bool
}

type engTemplate struct {
	id        uuid.UUID
	name      string
	source    string
	macros    []Macro
	valueMaps []ValueMap
	linked    []string
}

type engItem struct {
	id         uuid.UUID
	name       string
	units      string
	valueType  string
	templateID *uuid.UUID
	hostID     *uuid.UUID
	key        string
	typ        string
	delay      string
	params     map[string]any
	pre        []Step
	masterKey  string
	valueMap   string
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
	// exprSrc and recoverySrc are the expressions as written.
	exprSrc, recoverySrc string
}

type engConfig struct {
	hosts     []*engHost
	templates map[uuid.UUID]*engTemplate
	items     []engItem
	triggers  []*engTrigger
	rules     []*engRule
	// infra are the templates that check the machine rather than what runs
	// on it: the ones linked to a kind of node, and what those link.
	infra map[uuid.UUID]bool
	// index is the items of each host by key, built on first use.
	indexMu sync.Mutex
	index   map[uuid.UUID]*hostItems
}

func (s *Service) loadConfig(ctx context.Context) (*engConfig, error) {
	cfg := &engConfig{templates: map[uuid.UUID]*engTemplate{}, infra: map[uuid.UUID]bool{}}
	rows, err := s.pool.Query(ctx, `SELECT h.id, h.name, h.address, h.mode, coalesce(h.proxy, ''), h.proxy_fixed, h.proxy_network, h.node_id, n.cluster_id, coalesce(n.role, ''), h.macros,
		coalesce(n.lifecycle::text, ''), coalesce(c.name, ''), coalesce(c.environment::text, ''),
		EXISTS (SELECT 1 FROM vips v WHERE v.owner_node_id = n.id), h.tags,
		EXISTS (SELECT 1 FROM mon_agent_keys k WHERE k.host_id = h.id), h.sender_tls_only,
		coalesce(c.spec->'params'->>'vip', ''),
		coalesce((SELECT array_agg(host(v.address) ORDER BY v.address) FROM vips v WHERE v.cluster_id = c.id), '{}')
		FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id LEFT JOIN clusters c ON c.id = n.cluster_id WHERE h.enabled`)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]*engHost{}
	for rows.Next() {
		h := &engHost{}
		var macros, tags []byte
		var vipParam string
		var vips []string
		if err := rows.Scan(&h.id, &h.name, &h.address, &h.mode, &h.proxy, &h.proxyFixed, &h.proxyNetwork, &h.nodeID, &h.clusterID, &h.role, &macros,
			&h.lifecycle, &h.clusterName, &h.env, &h.vipHolder, &tags, &h.monAgent, &h.senderTLSOnly, &vipParam, &vips); err != nil {
			rows.Close()
			return nil, err
		}
		unjsMacros(macros, &h.macros)
		unjs(tags, &h.tags)
		h.vip = mainVIP(vipParam, vips)
		// A node that is decommissioned drops out everywhere.
		if h.lifecycle == "decommissioned" {
			continue
		}
		cfg.hosts = append(cfg.hosts, h)
		byID[h.id] = h
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT id, name, source, macros, valuemaps, linked FROM mon_templates`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t := &engTemplate{}
		var macros, vms []byte
		if err := rows.Scan(&t.id, &t.name, &t.source, &macros, &vms, &t.linked); err != nil {
			rows.Close()
			return nil, err
		}
		unjsMacros(macros, &t.macros)
		unjs(vms, &t.valueMaps)
		cfg.templates[t.id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `SELECT template_id, host_id, cluster_id, role, node_kind FROM mon_template_links`)
	if err != nil {
		return nil, err
	}
	type kindLink struct {
		tpl  uuid.UUID
		kind string
	}
	var byKind []kindLink
	for rows.Next() {
		var tpl uuid.UUID
		var host, cluster *uuid.UUID
		var role, kind *string
		if err := rows.Scan(&tpl, &host, &cluster, &role, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		if kind != nil {
			byKind = append(byKind, kindLink{tpl, *kind})
			continue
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
	if len(byKind) > 0 {
		// Links by kind come after the others, so a template linked to
		// the host itself keeps its place in the order of the macros.
		kinds, err := s.hostKinds(ctx)
		if err != nil {
			return nil, err
		}
		for _, l := range byKind {
			cfg.infra[l.tpl] = true
			for _, h := range cfg.hosts {
				if slices.Contains(kinds[h.id], l.kind) {
					h.templates = appendUnique(h.templates, l.tpl)
				}
			}
		}
	}
	cfg.addLinked()
	cfg.markInfra()

	rows, err = s.pool.Query(ctx, `SELECT id, name, units, value_type, template_id, host_id, key, type, delay, params, preprocessing, master_key, valuemap FROM mon_items WHERE enabled`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it engItem
		var params, pre []byte
		if err := rows.Scan(&it.id, &it.name, &it.units, &it.valueType, &it.templateID, &it.hostID, &it.key, &it.typ, &it.delay, &params, &pre, &it.masterKey, &it.valueMap); err != nil {
			rows.Close()
			return nil, err
		}
		unjsParams(params, &it.params)
		unjs(pre, &it.pre)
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
		t.exprSrc, t.recoverySrc = expr, rec
		unjs(deps, &t.dependsOn)
		if t.expr, err = ParseExpression(expr); err != nil {
			s.log.Warn("monitoring: trigger skipped", "trigger", t.name, "err", err)
			continue
		}
		if strings.TrimSpace(rec) != "" {
			if t.recovery, err = ParseExpression(rec); err != nil {
				s.log.Warn("monitoring: recovery expression skipped", "trigger", t.name, "err", err)
			}
		}
		cfg.triggers = append(cfg.triggers, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cfg, s.loadRules(ctx, cfg)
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
		s.log.Info("monitoring: engine started")
		if err := s.EnsureShipped(ctx); err != nil {
			s.log.Warn("monitoring: meegeleverde templates", "err", err)
		}
		s.eng.mu.Lock()
		s.eng.started = time.Now()
		// Whatever was read back before is from another run of the engine:
		// since then other values came and went unseen.
		s.eng.reach, s.eng.readBack, s.eng.readTries = nil, false, 0
		s.eng.mu.Unlock()
		t := time.NewTicker(Round)
		for ctx.Err() == nil {
			// The lock lives on one connection. When that connection is gone
			// (a restart of PostgreSQL, a failover, a killed backend) the
			// lock is gone too, and another node may run the engine: stop
			// and take the lock again before the next round.
			if !lockHeld(ctx, conn) {
				if ctx.Err() == nil {
					s.log.Warn("monitoring: engine lock lost; taking it again")
				}
				break
			}
			start := time.Now()
			if err := s.Tick(ctx, start); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: round failed", "err", err)
			} else if err == nil {
				// Only a round that worked keeps the dead man's switch quiet.
				s.roundDone(ctx, start, time.Now())
			}
			s.maybeSyncWatch(ctx, time.Now())
			if err := s.maybeNoiseReport(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: noise report failed", "err", err)
			}
			if err := s.maybeReports(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: sending the report failed", "err", err)
			}
			if err := s.AutoRemedies(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: automatic remedy failed", "err", err)
			}
			if err := s.CoreRound(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: following the alerts of ClusterForge failed", "err", err)
			}
			if err := s.maybeTrends(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: updating trends failed", "err", err)
			}
			if err := s.maybeBIExports(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: scheduling BI exports failed", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		t.Stop()
		if s.enabled != nil && !s.enabled() {
			// The plugin was turned off: no alarm for a stop on purpose.
			bg, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			s.stopHeartbeat(bg)
			s.stopWatch(bg)
			cancel()
		}
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('cf-monitor-engine'))`)
		conn.Release()
	}
}

// lockHeld says whether conn still holds the advisory lock of the engine.
func lockHeld(ctx context.Context, conn interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) bool {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var held bool
	err := conn.QueryRow(c, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND granted
		AND pid = pg_backend_pid() AND objid = hashtext('cf-monitor-engine')::oid)`).Scan(&held)
	return err == nil && held
}

// roundTime is the time of the current round, or now outside a round.
func (s *Service) roundTime() time.Time {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	if s.eng.round.IsZero() {
		return time.Now()
	}
	return s.eng.round
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Tick runs one round at now.
func (s *Service) Tick(ctx context.Context, now time.Time) error {
	// Before the configuration is read: a cluster that is linked now is
	// checked in this round.
	if err := s.autolinkStep(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: linking templates to clusters failed", "err", err)
	}
	// The same for the website check of a new publication.
	if err := s.publicationStep(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: keeping the website checks of the publications failed", "err", err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}
	s.eng.mu.Lock()
	s.eng.round = now
	s.eng.mu.Unlock()
	// Before anything is calculated or evaluated: what the triggers look
	// back on, from before this start.
	s.readBackHistory(ctx, cfg, now)
	for _, collect := range []func(context.Context, *engConfig, time.Time){
		s.collectBuiltin, s.collectAgent, s.collect, s.collectProxmoxAPI, s.collectCalculated,
	} {
		bctx, save := s.batchValues(ctx)
		collect(bctx, cfg, now)
		save()
	}
	s.collectDiscovery(ctx, cfg, now)
	if err := s.evaluate(ctx, cfg, now); err != nil {
		return err
	}
	// Before the reminders: a problem that hangs below its cause from this
	// round on gets none.
	if err := s.causeStep(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: grouping problems below their cause failed", "err", err)
	}
	// Before the reminders too: a drill that ends in this round gets none.
	if err := s.drillStep(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: following the drill of the alert chain failed", "err", err)
	}
	if err := s.escalate(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: escalation failed", "err", err)
	}
	if err := s.pruneValues(ctx, cfg, now); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: cleaning up old values failed", "err", err)
	}
	return nil
}

// valuesKeep is how long the last value of an item that is gone stays.
const valuesKeep = 24 * time.Hour

// pruneValues removes, once an hour, the last values of items a host no
// longer has: its template was unlinked or changed, or a disk is gone.
// They would stay in the latest data for good, often with an error.
func (s *Service) pruneValues(ctx context.Context, cfg *engConfig, now time.Time) error {
	s.eng.mu.Lock()
	due := now.Sub(s.eng.prunedAt) >= time.Hour
	if due {
		s.eng.prunedAt = now
	}
	s.eng.mu.Unlock()
	if !due {
		return nil
	}
	for _, h := range cfg.hosts {
		if h.isCluster {
			continue
		}
		keys := []string{}
		for _, it := range cfg.items {
			if applies(h, it.templateID, it.hostID) {
				keys = append(keys, it.key)
			}
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM mon_item_values WHERE host_id = $1 AND checked_at < $2 AND NOT key = ANY($3)`,
			h.id, now.Add(-valuesKeep), keys); err != nil {
			return err
		}
	}
	return nil
}

// --- collecting --------------------------------------------------------------------

// proxyTypes are the item types a proxy reads itself.
var proxyTypes = map[string]bool{"simple": true, "http": true, "snmp": true, "ssh": true, "telnet": true, "odbc": true, "ipmi": true, "jmx": true}

// collectBuiltin answers the built-in items that are due (builtin.go).
// Agent keys are answered for hosts that ClusterForge checks itself; on a
// host in mode zabbix the Zabbix agent still reads them.
func (s *Service) collectBuiltin(ctx context.Context, cfg *engConfig, now time.Time) {
	type job struct {
		h     *engHost
		key   string // as in the item: the values are kept under it
		query string // with the macros filled in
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
			jobs = append(jobs, job{h, it.key, cfg.expandKey(h, it.key)})
		}
	}
	s.eng.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	run := s.newBuiltinRun(ctx, now)
	run.cfg = cfg
	for _, j := range jobs {
		v, err := run.value(j.h, j.query)
		if why := naReason(err); why != "" {
			s.ingestNA(ctx, cfg, j.h, j.key, why, now, 0)
			continue
		}
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		var down logsDown
		if errors.Is(err, errNoSample) || errors.As(err, &down) {
			s.retrySoon(itemRef{j.h.id, j.key}, now)
		}
		s.ingestValue(ctx, cfg, j.h, j.key, v, errText, now)
	}
}

// retrySoon reads an item again after a minute instead of after its own
// delay. An item read once an hour would otherwise keep its error for an
// hour when the agent had not sent its first measurements yet, or when
// nothing answered while ClusterForge itself was updated.
func (s *Service) retrySoon(ref itemRef, now time.Time) { s.retryWithin(ref, now, time.Minute) }

func (s *Service) retryWithin(ref itemRef, now time.Time, wait time.Duration) {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	if t := now.Add(wait); s.eng.due[ref].After(t) {
		s.eng.due[ref] = t
	}
}

// collect asks the proxies for the items that are due.
func (s *Service) collect(ctx context.Context, cfg *engConfig, now time.Time) {
	nc := s.conn()
	if nc == nil {
		return
	}
	type job struct {
		h      *engHost
		key    string // as in the item: the values are kept under it
		query  string // with the macros filled in
		params map[string]any
	}
	var jobs []job
	var idle []job // no proxy to run them: say so instead of staying silent
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		for _, it := range cfg.items {
			if !proxyTypes[it.typ] || s.pveAPIItem(it.typ, it.key) || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			if h.proxy == "" {
				// Again in a minute: a proxy may be back before the delay is over.
				s.eng.due[ref] = now.Add(min(time.Minute, cfg.delay(h, it.delay)))
				idle = append(idle, job{h: h, key: it.key})
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			var params map[string]any
			if len(it.params) > 0 {
				params, _ = cfg.expandParams(h, it.params).(map[string]any)
			}
			switch it.typ {
			case "snmp":
				params = cfg.withSNMP(h, params)
			case "ipmi":
				params = cfg.withIPMI(h, params)
			case "jmx":
				params = cfg.withJMX(h, params)
			case "simple":
				if strings.HasPrefix(it.key, "vmware.") {
					params = cfg.withVMware(h, params)
				}
			}
			jobs = append(jobs, job{h, it.key, cfg.expandKey(h, it.key), params})
		}
	}
	s.eng.mu.Unlock()
	jobs = slices.DeleteFunc(jobs, func(j job) bool {
		if needsClusterVIP(j.query) {
			s.ingestNA(ctx, cfg, j.h, j.key, noClusterVIP, now, 0)
			return true
		}
		name, params := ParseKey(j.query)
		if name != "tls.cert.days" || !strings.HasPrefix(param(params, 0), "http://") {
			return false
		}
		s.ingestNA(ctx, cfg, j.h, j.key, "deze site gebruikt geen https", now, 0)
		return true
	})
	for _, j := range idle {
		s.ingestValue(ctx, cfg, j.h, j.key, "", "geen monitoringproxy bereikbaar om dit te controleren", now)
	}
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
			req := CheckRequest{Key: j.query, Address: j.h.address, Timeout: checkTimeout(j.query, j.params), Params: j.params}
			res, err := s.checkWith(ctx, nc, j.h.proxy, req)
			if err != nil {
				// The proxy of the host did not answer (stopped, or not yet
				// moved by the assignment): one more try on another proxy
				// that may do it, so a host does not go without values because of the proxy.
				if other := s.otherProxy(ctx, j.h); other != "" {
					res, err = s.checkWith(ctx, nc, other, req)
				}
			}
			if err != nil {
				res = CheckResult{Error: err.Error()}
				// No proxy answered, for instance while ClusterForge updates:
				// an item read once an hour would keep this error for an hour.
				s.retrySoon(itemRef{j.h.id, j.key}, now)
			}
			if name, _ := ParseKey(j.key); name == ScenarioKeyName {
				s.recordScenario(ctx, j.h, j.query, res.Value, res.Error, now)
			}
			s.ingestValue(ctx, cfg, j.h, j.key, res.Value, res.Error, now)
		}(j)
	}
	wg.Wait()
}

var hostMacro = regexp.MustCompile(`\{HOST\.(CONN|IP|DNS|HOST|NAME)\}`)

// ClusterVIPMacro stands in an item key for the main VIP of the cluster
// of the host: cf.http.vip[{CLUSTER.VIP},80,/health]. It stays as it is
// on a host outside a cluster and in a cluster without a main VIP; such an
// item does not apply there (needsClusterVIP).
const ClusterVIPMacro = "{CLUSTER.VIP}"

// needsClusterVIP says whether a key with its macros filled in still asks
// for a VIP the cluster of the host does not have.
func needsClusterVIP(query string) bool { return strings.Contains(query, ClusterVIPMacro) }

// noClusterVIP is why such an item does not apply.
const noClusterVIP = "het cluster van deze host heeft geen hoofd-VIP"

// expandKey fills the host and user macros in an item key, as Zabbix
// does: http.status[{$WEB.URL}].
func (cfg *engConfig) expandKey(h *engHost, key string) string {
	key = userMacro.ReplaceAllStringFunc(key, func(m string) string {
		sm := macroRe.FindStringSubmatch(m)
		if sm == nil {
			return m
		}
		if v, ok := cfg.macro(h, "{$"+sm[1]+"}", sm[2]); ok {
			return v
		}
		return m
	})
	// After the user macros: their value may hold {HOST.CONN}.
	return expandHostMacros(key, h)
}

// expandHostMacros fills {HOST.CONN} and friends in an item key, and
// {CLUSTER.VIP} when the cluster of the host has a main VIP.
func expandHostMacros(s string, h *engHost) string {
	if h.vip != "" {
		s = strings.ReplaceAll(s, ClusterVIPMacro, h.vip)
	}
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
	return s.checkWith(ctx, nc, proxy, CheckRequest{Key: key, Address: address, Timeout: 5})
}

// checkWith asks a proxy for one check and waits a little longer than the
// check may take.
func (s *Service) checkWith(ctx context.Context, nc *nats.Conn, proxy string, req CheckRequest) (CheckResult, error) {
	target := sshTarget(req)
	req = s.withKnownHostKey(ctx, req, target)
	data, _ := json.Marshal(req)
	c, cancel := context.WithTimeout(ctx, time.Duration(max(req.Timeout, 5)+5)*time.Second)
	defer cancel()
	msg, err := nc.RequestWithContext(c, SubjectCheck(proxy), data)
	if err != nil {
		return CheckResult{}, proxySilent(proxy)
	}
	var res CheckResult
	err = json.Unmarshal(msg.Data, &res)
	if err == nil && res.HostKey != "" {
		s.noteHostKey(ctx, target, res.HostKey, res.Proxy)
	}
	return res, err
}

// Record keeps a value of an item (or the error reading it). Other parts
// of ClusterForge (agent data, PR 7) record through here too.
func (s *Service) Record(ctx context.Context, host uuid.UUID, key string, at time.Time, value, errText string) {
	s.eng.mu.Lock()
	drop := s.eng.noData[host]
	s.eng.mu.Unlock()
	if drop {
		return
	}
	s.eng.mu.Lock()
	delete(s.eng.na, itemRef{host, key})
	s.eng.mu.Unlock()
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
		delete(s.eng.silent, itemRef{host, key})
		s.eng.mu.Unlock()
		s.writeValue(host, key, at, value)
	} else {
		s.eng.mu.Lock()
		if _, ok := s.eng.silent[itemRef{host, key}]; !ok && len(s.eng.history[host][key]) == 0 {
			s.eng.silent[itemRef{host, key}] = at
		}
		s.eng.mu.Unlock()
	}
	s.keepValue(ctx, itemValue{ref: itemRef{host, key}, value: value, at: at, err: errText})
}

// recordNA keeps that an item does not apply to a host: no value, no error.
func (s *Service) recordNA(ctx context.Context, host uuid.UUID, key string, at time.Time, why string) {
	s.eng.mu.Lock()
	delete(s.eng.silent, itemRef{host, key})
	s.eng.na[itemRef{host, key}] = true
	s.eng.mu.Unlock()
	s.keepValue(ctx, itemValue{ref: itemRef{host, key}, at: at, na: why})
}

func (s *Service) historyOf(host uuid.UUID) History {
	s.eng.mu.Lock()
	m := s.eng.history[host]
	s.eng.mu.Unlock()
	return func(key string) ([]Sample, bool) {
		s.eng.mu.Lock()
		defer s.eng.mu.Unlock()
		v, ok := m[key]
		if len(v) == 0 {
			if at, failed := s.eng.silent[itemRef{host, key}]; failed {
				return []Sample{{At: at, Value: silentValue}}, true
			}
		}
		return v, ok
	}
}

// itemHistory gives the history of the items of h for trigger evaluation.
// An item that exists on the host but never had a value counts as silent
// since the engine first saw it there, so nodata() also fires for a target
// that was already down when the server started, and not at once for a new
// host or item. Only a key that is not an item of the host is not found.
func (s *Service) itemHistory(cfg *engConfig, h *engHost) History {
	base, items := s.historyOf(h.id), cfg.hostItems(h)
	return func(key string) ([]Sample, bool) {
		v, ok := base(key)
		if _, known := items.byKey[key]; !known || len(v) > 0 && !v[0].silent() {
			return v, ok
		}
		s.eng.mu.Lock()
		defer s.eng.mu.Unlock()
		return []Sample{{At: s.eng.itemSince[itemRef{h.id, key}], Value: silentValue}}, true
	}
}

// noteItems remembers since when each host has each item. What is there in
// the first round counts from the start of the engine.
func (s *Service) noteItems(cfg *engConfig, now, started time.Time) {
	s.eng.mu.Lock()
	old := s.eng.itemSince
	s.eng.mu.Unlock()
	if old == nil {
		now = started
	}
	since, hosts := map[itemRef]time.Time{}, map[uuid.UUID]bool{}
	for _, h := range cfg.hosts {
		hosts[h.id] = true
		for key := range cfg.hostItems(h).byKey {
			ref := itemRef{h.id, key}
			since[ref] = now
			if t, ok := old[ref]; ok {
				since[ref] = t
			}
		}
	}
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	s.eng.itemSince = since
	for ref := range old {
		if _, ok := since[ref]; !ok {
			delete(s.eng.na, ref)
		}
		// A host that is turned off starts over when it comes back.
		if !hosts[ref.host] {
			delete(s.eng.history, ref.host)
		}
	}
}

// markClosed remembers that the problem of k was closed while its trigger
// still fired: it opens again only after the trigger was OK once.
func markClosed(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, k problemKey) error {
	_, err := db.Exec(ctx, `INSERT INTO mon_closed_triggers (trigger_id, subject_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, k.trigger, k.host)
	return err
}

// clearClosed forgets k once its trigger was OK.
func (s *Service) clearClosed(ctx context.Context, k problemKey) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_closed_triggers WHERE trigger_id = $1 AND subject_id = $2`, k.trigger, k.host); err != nil && ctx.Err() == nil {
		s.log.Warn("monitoring: forgetting a closed problem failed", "err", err)
	}
}

// closedTriggers reads the closed problems. Every round, because a problem
// can be closed through a server that does not run the engine.
func (s *Service) closedTriggers(ctx context.Context) (map[problemKey]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT trigger_id, subject_id FROM mon_closed_triggers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[problemKey]bool{}
	for rows.Next() {
		var k problemKey
		if err := rows.Scan(&k.trigger, &k.host); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// --- evaluating ----------------------------------------------------------------------

type openProblem struct {
	id        uuid.UUID
	triggerID *uuid.UUID
	hostID    *uuid.UUID
	// subject is the host, or the cluster of a cluster trigger.
	subject      uuid.UUID
	name         string
	severity     int
	suppressed   string
	valueChanged time.Time
}

func (s *Service) openProblems(ctx context.Context) (map[problemKey]openProblem, []openProblem, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, trigger_id, host_id, coalesce(host_id, cluster_id), name, severity, suppressed, value_changed_at
		FROM mon_problems WHERE resolved_at IS NULL AND (host_id IS NOT NULL OR cluster_id IS NOT NULL) AND source = ''`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[problemKey]openProblem{}
	var orphans []openProblem
	for rows.Next() {
		var p openProblem
		var sev int16
		if err := rows.Scan(&p.id, &p.triggerID, &p.hostID, &p.subject, &p.name, &sev, &p.suppressed, &p.valueChanged); err != nil {
			return nil, nil, err
		}
		p.severity = int(sev)
		if p.triggerID == nil {
			orphans = append(orphans, p)
			continue
		}
		out[problemKey{*p.triggerID, p.subject}] = p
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
	s.noteItems(cfg, now, started)
	// After the open problems: closing one and remembering that is one
	// transaction, so a problem that is no longer open is known here.
	closed, err := s.closedTriggers(ctx)
	if err != nil {
		return err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	mutes, err := s.activeMutes(ctx, now)
	if err != nil {
		return err
	}
	jobs, err := s.runningJobs(ctx)
	if err != nil {
		return err
	}
	maint, err := s.activeMaintenances(ctx, now)
	if err != nil {
		return err
	}
	noData := noDataHosts(maint, cfg.hosts)
	s.eng.mu.Lock()
	s.eng.noData = noData
	if s.eng.collectFrom == nil {
		s.eng.collectFrom = map[uuid.UUID]time.Time{}
	}
	for id := range noData {
		s.eng.collectFrom[id] = now
	}
	s.eng.mu.Unlock()
	cause, causeUnknown := s.causeNow(ctx, cfg, now, started)
	r := &evalRound{s: s, ctx: ctx, cfg: cfg, now: now, started: started, set: set, mutes: mutes, open: open, closed: closed,
		seen: map[problemKey]bool{}, jobs: jobs, maint: maint, clusterOpen: map[uuid.UUID]map[uuid.UUID]clusterProblem{}, quiet: map[string]*Expr{},
		cause: cause, causeUnknown: causeUnknown}
	// Cluster triggers first: an open cluster problem stands in for the
	// node problems of the same template below it.
	for _, c := range r.clusterSubjects() {
		if err := r.subject(c.h, c.triggers); err != nil {
			return err
		}
	}
	for _, h := range cfg.hosts {
		var mine []subjectTrigger
		for _, t := range cfg.triggers {
			if t.scope == "host" && applies(h, t.templateID, t.hostID) {
				mine = append(mine, subjectTrigger{t: t})
			}
		}
		if err := r.subject(h, mine); err != nil {
			return err
		}
	}
	pending, seen := r.pending, r.seen
	if err := s.openPending(ctx, cfg, open, pending, set, now); err != nil {
		return err
	}
	// A problem whose trigger or host no longer applies is over.
	hosts := map[uuid.UUID]*engHost{}
	for _, h := range cfg.hosts {
		hosts[h.id] = h
	}
	for _, c := range r.clusterSubjects() {
		hosts[c.h.id] = c.h
	}
	for k, p := range open {
		if !seen[k] {
			if err := s.resolveProblem(ctx, p, hosts[k.host], "trigger geldt niet meer"); err != nil {
				return err
			}
		}
	}
	for _, p := range orphans {
		if err := s.resolveProblem(ctx, p, hosts[p.subject], "trigger verwijderd"); err != nil {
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

// openProblem opens a problem and gives its id (uuid.Nil when it was
// already open).
func (s *Service) openProblem(ctx context.Context, cfg *engConfig, h *engHost, t *engTrigger, severity int, last, suppressed string, now time.Time) (uuid.UUID, error) {
	name := problemName(cfg, h, t)
	var id uuid.UUID
	var host *uuid.UUID
	if !h.isCluster {
		host = &h.id
	}
	// The problem and its event are saved together: a problem without an
	// event would stay open without ever giving an alert.
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO mon_problems (trigger_id, host_id, cluster_id, name, severity, suppressed, last_value, value_changed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT DO NOTHING RETURNING id`, t.id, host, h.clusterID, name, severity, suppressed, last, now).Scan(&id); err != nil {
			return err
		}
		return s.problemEvent(ctx, tx, EventProblemOpened, id, h, name, severity, last, suppressed, "")
	})
	// The trigger or the host can be gone since this round read its
	// configuration: the discovery removed what was lost for too long, or
	// someone deleted it. Nothing is left to raise a problem about, and the
	// rest of the round goes on.
	var gone *pgconn.PgError
	if errors.As(err, &gone) && gone.Code == "23503" {
		s.log.Debug("monitoring: no problem opened, its trigger or host is gone", "trigger", t.name, "host", h.name)
		return uuid.Nil, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func (s *Service) resolveProblem(ctx context.Context, p openProblem, h *engHost, why string) error {
	return s.endProblem(ctx, p, h, why, "")
}

// closeProblem ends a problem that did not recover, such as autoclose.
func (s *Service) closeProblem(ctx context.Context, p openProblem, h *engHost, why string) error {
	return s.endProblem(ctx, p, h, why, why)
}

func (s *Service) endProblem(ctx context.Context, p openProblem, h *engHost, why, closedReason string) error {
	if h == nil {
		h = &engHost{id: p.subject}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var supp string
		err := tx.QueryRow(ctx, `UPDATE mon_problems SET resolved_at = now(), closed_reason = $2 WHERE id = $1 AND resolved_at IS NULL
			RETURNING suppressed`, p.id, closedReason).Scan(&supp)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.problemEvent(ctx, tx, EventProblemResolved, p.id, h, p.name, p.severity, "", supp, why)
	})
}

// problemEvent writes the event of a change to a problem in the
// transaction of that change.
func (s *Service) problemEvent(ctx context.Context, tx pgx.Tx, action string, id uuid.UUID, h *engHost, name string, severity int, last, suppressed, why string) error {
	if s.ev == nil {
		return nil
	}
	payload := map[string]any{
		"problem_id": id.String(), "name": name, "severity": severity, "host": h.name,
		"host_id": h.id.String(),
	}
	// The alert actions decide whether and where the alert goes.
	if notifies(severity, suppressed) {
		var r route
		switch action {
		case EventProblemOpened:
			sub := alertSubject{clusterID: h.clusterID, tags: h.allTags(), name: name, severity: severity}
			if !h.isCluster {
				sub.host = &h.id
			}
			r = s.routeOpened(ctx, tx, id, sub)
		default:
			r = s.routeFollowUp(ctx, tx, id, false)
		}
		r.apply(payload)
	} else {
		payload["notify"] = false
	}
	if h.isCluster {
		payload["cluster"] = true
	}
	if tags := h.allTags(); len(tags) > 0 {
		payload["tags"] = tags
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
	return s.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "mon_problem", SubjectID: id.String(),
		ClusterID: h.clusterID, Action: action, Payload: payload})
}

// AckProblem acknowledges a problem with an optional message, and closes
// it when close is set and its trigger allows closing by hand.
func (s *Service) AckProblem(ctx context.Context, actor events.Actor, userID *uuid.UUID, userName string, id uuid.UUID, message string, close bool) (Problem, error) {
	var trig *uuid.UUID
	var host *uuid.UUID
	var manual bool
	var resolved *time.Time
	// A problem from outside the engine can always be closed by hand: the
	// list mirrors its source, and an end that never came must not keep
	// it open for good. Not the problem of an outage: the engine sees for
	// itself when that is over, and would open it again at once.
	err := s.pool.QueryRow(ctx, `SELECT p.trigger_id, coalesce(p.host_id, p.cluster_id), coalesce(t.manual_close, p.source NOT IN ('', $2)), p.resolved_at
		FROM mon_problems p LEFT JOIN mon_triggers t ON t.id = p.trigger_id WHERE p.id = $1`, id, SourceCause).Scan(&trig, &host, &manual, &resolved)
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
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mon_problems SET acknowledged_at = coalesce(acknowledged_at, now()), acknowledged_by = coalesce(acknowledged_by, $2),
		comments = comments || jsonb_build_array($3::jsonb),
		resolved_at = CASE WHEN $4 THEN now() ELSE resolved_at END WHERE id = $1`, id, userID, js(comment), close); err != nil {
			return err
		}
		if close && trig != nil && host != nil {
			return markClosed(ctx, tx, problemKey{*trig, *host})
		}
		return nil
	}); err != nil {
		return Problem{}, err
	}
	p, err := s.problem(ctx, id)
	if err != nil {
		return p, err
	}
	// problem_id ties the message to the alert it follows: without it the
	// notifications cannot tell which problem was acknowledged.
	payload := map[string]any{"problem_id": id.String(), "message": message, "closed": close, "name": p.Name, "severity": p.Severity,
		"host": p.HostName, "by": userName}
	if p.HostName == "" {
		payload["host"] = p.ClusterName
	}
	if payload["host"] == "" {
		payload["host"] = ownName
	}
	joinAlert(payload, p.Source, p.sourceKey)
	if p.Suppressed == "" && notifies(p.Severity, "") {
		s.routeFollowUp(ctx, s.pool, id, true).apply(payload)
	}
	s.audit(ctx, actor, "mon_problem", id, EventProblemAcked, payload)
	// The acknowledgement of the drill is what the drill waits for.
	if p.Source == SourceDrill {
		s.drillAcknowledged(ctx, id, userName)
	}
	return p, nil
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
	rows, err := s.pool.Query(ctx, `SELECT key, value, clock, error, not_applicable, checked_at FROM mon_item_values WHERE host_id = $1 ORDER BY key`, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ItemValue{}
	for rows.Next() {
		var v ItemValue
		if err := rows.Scan(&v.Key, &v.Value, &v.Clock, &v.Error, &v.NotApplicable, &v.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.mapValues(ctx, host, out)
	return out, nil
}

// ItemValue is the last value of an item on a host.
type ItemValue struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	Clock     time.Time `json:"clock"`
	Error     string    `json:"error"`
	CheckedAt time.Time `json:"checked_at"`
	// NotApplicable is why the item has no meaning on this host; it then
	// has no value and no error.
	NotApplicable string `json:"not_applicable,omitempty"`
	// Mapped is the value through the value map of the item, if any.
	Mapped string `json:"mapped,omitempty"`
}
