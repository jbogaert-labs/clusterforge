package monitor

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Step 8 of the monitoring plan: cluster triggers and suppression with the
// context ClusterForge has.
//
//   - A trigger with scope cluster is evaluated once per cluster, over the
//     nodes of that cluster that have its template, with the Zabbix
//     *_foreach functions: count(last_foreach(/*/agent.ping),"eq",0)>1.
//     While it is open, node problems of the same template in that cluster
//     are recorded but do not alert: one alarm, not three.
//   - No alarm during a ClusterForge job on the node or its cluster
//     (Toepassen, update, failover test, self-healing), for a node in
//     maintenance, or while the quiet expression of a host is true (a game
//     session on the gaming machine). When that ends and the problem is
//     still there, the alarm goes out after all.
//   - No alarm either for what follows from an outage elsewhere (cause.go):
//     the guests of a Proxmox host that is unreachable, what sits behind a
//     firewall that is, the app whose database is down. The outage gets one
//     problem and those hang below it. When the outage is over and the
//     problem is still there, the alarm goes out after all.
//   - Weight: test and lab clusters one severity lower, the VIP holder one
//     higher (settings). A decommissioned node drops out everywhere.
//   - Tags from role, cluster and environment come with every problem.

// Prefixes of a suppression that ends with its context.
const (
	suppressTask    = "taak bezig: "
	suppressMaint   = "onderhoud: "
	suppressQuiet   = "stil: "
	suppressCluster = "clusterprobleem: "
	// suppressCause: it follows from an outage elsewhere, which has a
	// problem of its own (cause.go).
	suppressCause = "gevolg van: "
)

// Prefixes of a suppression that suppression() decides again every round.
const (
	suppressDepends = "afhankelijk van "
	suppressMuted   = "gedempt tot "
	suppressZabbix  = "hoststand Zabbix"
)

// Host macros for the quiet window of a host.
const (
	QuietExprMacro   = "{$CF.QUIET.EXPR}"
	QuietReasonMacro = "{$CF.QUIET.REASON}"
)

func contextual(suppressed string) bool {
	for _, p := range []string{suppressTask, suppressMaint, suppressQuiet, suppressCluster, suppressCause} {
		if strings.HasPrefix(suppressed, p) {
			return true
		}
	}
	return false
}

type subjectTrigger struct {
	t    *engTrigger
	each Each
	// reach is how far back the history of the hosts of each reaches; nil
	// for a trigger of a host.
	reach Reach
}

type clusterSubject struct {
	h        *engHost
	triggers []subjectTrigger
}

// evalRound is one evaluation of all triggers.
type evalRound struct {
	s       *Service
	ctx     context.Context
	cfg     *engConfig
	now     time.Time
	started time.Time
	set     Settings
	mutes   muteSet
	open    map[problemKey]openProblem
	seen    map[problemKey]bool
	// closed: problems closed while their trigger still fired.
	closed  map[problemKey]bool
	pending []pendingOpen
	// jobs: running job title per node and per cluster.
	jobs map[uuid.UUID]string
	// maint: the maintenance windows that are on.
	maint []Maintenance
	// clusterOpen: per cluster, per template, the most severe open cluster
	// problem.
	clusterOpen map[uuid.UUID]map[uuid.UUID]clusterProblem
	quiet       map[string]*Expr
	clusters    []clusterSubject
	clustersSet bool
	// cause is what is out in this round and what follows from it; nil
	// when nothing is, or when the plugin is off. causeUnknown: the engine
	// cannot tell yet (it just started): what was held back stays so.
	cause        *causeRound
	causeUnknown bool
}

// runningJobs gives the title of a running job per node and per cluster.
func (s *Service) runningJobs(ctx context.Context) (map[uuid.UUID]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(nullif(title, ''), kind), node_id, cluster_id FROM jobs WHERE status = 'running' ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var title string
		var node, cluster *uuid.UUID
		if err := rows.Scan(&title, &node, &cluster); err != nil {
			return nil, err
		}
		if node != nil {
			out[*node] = title
		} else if cluster != nil {
			out[*cluster] = title
		}
	}
	return out, rows.Err()
}

// clusterSubjects gives a stand-in per cluster with the cluster triggers
// that apply to at least one of its nodes.
func (r *evalRound) clusterSubjects() []clusterSubject {
	if r.clustersSet {
		return r.clusters
	}
	r.clustersSet = true
	members := map[uuid.UUID][]*engHost{}
	var ids []uuid.UUID
	for _, h := range r.cfg.hosts {
		if h.clusterID == nil {
			continue
		}
		if _, ok := members[*h.clusterID]; !ok {
			ids = append(ids, *h.clusterID)
		}
		members[*h.clusterID] = append(members[*h.clusterID], h)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, cid := range ids {
		ms := members[cid]
		c := clusterSubject{h: &engHost{id: cid, name: ms[0].clusterName, clusterName: ms[0].clusterName,
			env: ms[0].env, mode: "cf", isCluster: true}}
		c.h.clusterID = &c.h.id
		tpls := map[uuid.UUID]bool{}
		for _, t := range r.cfg.triggers {
			if t.scope != "cluster" || t.templateID == nil {
				continue
			}
			var mine []*engHost
			for _, h := range ms {
				if applies(h, t.templateID, nil) {
					mine = append(mine, h)
				}
			}
			if len(mine) == 0 {
				continue
			}
			c.triggers = append(c.triggers, subjectTrigger{t: t, each: r.each(mine), reach: r.reachEach(mine)})
			if !tpls[*t.templateID] {
				tpls[*t.templateID] = true
				c.h.templates = append(c.h.templates, *t.templateID)
			}
		}
		if len(c.triggers) > 0 {
			r.clusters = append(r.clusters, c)
		}
	}
	return r.clusters
}

func (r *evalRound) each(hosts []*engHost) Each {
	return func(key string) [][]Sample {
		var out [][]Sample
		for _, h := range hosts {
			if v, ok := r.s.historyOf(h.id)(key); ok {
				out = append(out, v)
			}
		}
		return out
	}
}

// maintenanceReason says why a host (or cluster) is in planned maintenance
// now: a window of the monitoring that covers it, or its node in
// maintenance or being drained. Empty when it is not.
func maintenanceReason(ms []Maintenance, h *engHost) string {
	if name, ok := maintenanceFor(ms, h); ok {
		return suppressMaint + name
	}
	switch h.lifecycle {
	case "maintenance":
		return suppressMaint + "node in onderhoud"
	case "draining":
		return suppressMaint + "node wordt leeggemaakt"
	}
	return ""
}

// contextReason says why a host (or cluster) should not alert now, from
// what ClusterForge knows: a running job, maintenance, its quiet window.
func (r *evalRound) contextReason(h *engHost, hist History) string {
	if h.nodeID != nil {
		if j := r.jobs[*h.nodeID]; j != "" {
			return suppressTask + j
		}
	}
	if h.clusterID != nil {
		if j := r.jobs[*h.clusterID]; j != "" {
			return suppressTask + j
		}
	}
	if why := maintenanceReason(r.maint, h); why != "" {
		return why
	}
	if h.isCluster {
		return ""
	}
	src, ok := r.cfg.macro(h, QuietExprMacro, "")
	if !ok || strings.TrimSpace(src) == "" {
		return ""
	}
	e, ok := r.quiet[src]
	if !ok {
		e, _ = ParseExpression(src)
		r.quiet[src] = e
	}
	if e == nil {
		return ""
	}
	macros := func(name, c string) (string, bool) { return r.cfg.macro(h, name, c) }
	if quiet, _, known := e.Eval(r.now, r.started, hist, macros); known && quiet {
		why, _ := r.cfg.macro(h, QuietReasonMacro, "")
		if strings.TrimSpace(why) == "" {
			why = "stil venster"
		}
		return suppressQuiet + why
	}
	return ""
}

// severity weighs the severity of a trigger with the context of the host:
// lower in a test or lab cluster, higher on the VIP holder. Information
// (and not classified) stays as it is.
func (r *evalRound) severity(h *engHost, t *engTrigger) int {
	sev := t.severity
	if sev < 2 {
		return sev
	}
	if h.env == "test" || h.env == "lab" {
		sev += r.set.TestShift
	}
	if h.vipHolder {
		sev += r.set.VIPShift
	}
	return min(max(sev, 1), 5)
}

// allTags are the tags of the host with role, cluster and environment.
func (h *engHost) allTags() []Tag {
	out := append([]Tag{}, h.tags...)
	if h.role != "" {
		out = append(out, Tag{Tag: "role", Value: h.role})
	}
	if h.clusterName != "" {
		out = append(out, Tag{Tag: "cluster", Value: h.clusterName})
	}
	if h.env != "" {
		out = append(out, Tag{Tag: "env", Value: h.env})
	}
	return out
}

// subject evaluates the triggers of one host or cluster.
func (r *evalRound) subject(h *engHost, list []subjectTrigger) error {
	s, ctx, now := r.s, r.ctx, r.now
	var hist History
	if h.isCluster {
		hist = func(string) ([]Sample, bool) { return nil, false }
	} else {
		hist = s.itemHistory(r.cfg, h)
	}
	// notHere: the last expression has a nodata() on an item that does not
	// apply to this host.
	notHere := false
	na := func(key string) bool {
		s.eng.mu.Lock()
		defer s.eng.mu.Unlock()
		notHere = notHere || s.eng.na[itemRef{h.id, key}]
		return s.eng.na[itemRef{h.id, key}]
	}
	macros := func(name, c string) (string, bool) { return r.cfg.macro(h, name, c) }
	// After a maintenance window without data collection the host starts
	// over: nodata() and windows count from its end, not from before.
	started := r.started
	s.eng.mu.Lock()
	if t := s.eng.collectFrom[h.id]; t.After(started) {
		started = t
	}
	s.eng.mu.Unlock()
	// What was read back when the engine started reaches further back,
	// unless the host started over since.
	reach := s.reachOf(h.id, r.started)
	// State per trigger name for dependencies, within this host.
	state := map[string]bool{}
	// A trigger after the triggers it depends on, so their state is known.
	list = dependencyOrder(list)
	why := ""
	whyDone := false
	reason := func() string {
		if !whyDone {
			why, whyDone = r.contextReason(h, hist), true
		}
		return why
	}
	for _, st := range list {
		t := st.t
		k := problemKey{t.id, h.id}
		r.seen[k] = true
		p, isOpen := r.open[k]
		notHere = false
		c := evalCtx{now: now, hist: hist, macros: macros, started: started, each: st.each, na: na, reach: reach}
		if st.reach != nil {
			c.reach = st.reach
		}
		fired, last, known := t.expr.evalIn(&c)
		if known && (fired || isOpen) && t.expr.HasInfo() {
			// The values the expression names with info(), each in its
			// units, instead of the value of the first item.
			items := r.cfg.hostItems(h).byKey
			info := c
			info.na = nil
			if text := t.expr.infoText(&info, func(key string) string {
				if it := items[key]; it != nil {
					return it.units
				}
				return ""
			}); text != "" {
				last = text
			}
		}
		if !known && isOpen && notHere {
			// It alerted about missing data before the item turned out not to
			// apply; nothing else would ever close it.
			if err := s.resolveProblem(ctx, p, h, "item niet van toepassing"); err != nil {
				return err
			}
			state[t.name] = false
			continue
		}
		if !known {
			state[t.name] = isOpen
			if isOpen && h.isCluster {
				r.markCluster(h, t, p.name, p.severity)
			}
			continue
		}
		if !isOpen {
			wasClosed := r.closed[k]
			if wasClosed && !fired {
				s.clearClosed(ctx, k)
			}
			state[t.name] = false
			if !fired || wasClosed {
				continue
			}
			suppressed := r.suppression(h, t, state, reason)
			r.pending = append(r.pending, pendingOpen{h: h, t: t, severity: r.severity(h, t), last: last, suppressed: suppressed})
			state[t.name] = true
			if h.isCluster {
				r.markCluster(h, t, problemName(r.cfg, h, t), r.severity(h, t))
			}
			continue
		}
		// Open: does it recover?
		recovered := !fired
		if t.recovery != nil {
			rec, _, ok := t.recovery.evalIn(&c)
			recovered = ok && rec
		}
		if recovered {
			if err := s.resolveProblem(ctx, p, h, "hersteld"); err != nil {
				return err
			}
			state[t.name] = false
			continue
		}
		state[t.name] = true
		if h.isCluster {
			r.markCluster(h, t, p.name, p.severity)
		}
		// Open and unchanged for too long: close it, with the reason.
		if r.set.AutocloseDays > 0 && now.Sub(p.valueChanged) > time.Duration(r.set.AutocloseDays)*24*time.Hour {
			if err := markClosed(ctx, s.pool, k); err != nil {
				return err
			}
			if err := s.closeProblem(ctx, p, h, fmt.Sprintf("vanzelf gesloten na %d dagen zonder verandering", r.set.AutocloseDays)); err != nil {
				return err
			}
			continue
		}
		// Suppressed by a job, maintenance, a quiet window or an outage
		// elsewhere that is over, and still there: the alarm goes out after
		// all. Unless something else holds it back now, as it would a
		// problem that opens now: the maintenance of a guest ended while its
		// host is still out, or the outage is over and the trigger is muted.
		if contextual(p.suppressed) && !r.stillSuppressed(h, t, p.suppressed, reason()) {
			if still := r.suppression(h, t, state, reason); still != "" {
				if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET suppressed = $2 WHERE id = $1 AND resolved_at IS NULL`, p.id, still); err != nil {
					return err
				}
			} else if err := s.unsuppress(ctx, p, h, last, ""); err != nil {
				return err
			}
		}
		// Suppressed by a dependency, a mute or the host mode Zabbix: lifted
		// as soon as that reason is gone, so the problem alerts after all.
		if why := liftable(p.suppressed); why != "" {
			switch still := r.suppression(h, t, state, reason); {
			case still == "":
				if err := s.unsuppress(ctx, p, h, last, why); err != nil {
					return err
				}
			case strings.HasPrefix(p.suppressed, suppressDepends) && strings.HasPrefix(still, suppressDepends) && !r.waitsFor(h, t, state, p.suppressed):
				// The problem it waited for recovered and another one it
				// depends on is open: it keeps waiting, and says for which.
				// While the one it names is open the text stays as it is.
				if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET suppressed = $2 WHERE id = $1 AND resolved_at IS NULL`, p.id, still); err != nil {
					return err
				}
			}
		}
		if last != "" {
			_, _ = s.pool.Exec(ctx, `UPDATE mon_problems SET value_changed_at = CASE WHEN last_value <> $2 THEN $3 ELSE value_changed_at END, last_value = $2 WHERE id = $1`,
				p.id, last, now)
		}
	}
	return nil
}

// dependencyOrder puts every trigger after the triggers it depends on, by
// name within this host. Triggers without dependencies come first and the
// rest keeps its order where nothing says otherwise. Counting dependencies
// is not enough for that: a trigger that waits for one other trigger, which
// itself waits for a third, has as many as the one it waits for. A cycle
// has no such order: it is cut where it closes.
func dependencyOrder(list []subjectTrigger) []subjectTrigger {
	byName := map[string][]int{}
	for i, st := range list {
		byName[st.t.name] = append(byName[st.t.name], i)
	}
	order := make([]int, len(list))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return len(list[order[i]].t.dependsOn) < len(list[order[j]].t.dependsOn)
	})
	out := make([]subjectTrigger, 0, len(list))
	const visiting, done = 1, 2
	seen := make([]uint8, len(list))
	var place func(i int)
	place = func(i int) {
		if seen[i] != 0 {
			return
		}
		seen[i] = visiting
		for _, d := range list[i].t.dependsOn {
			for _, j := range byName[d] {
				place(j)
			}
		}
		seen[i] = done
		out = append(out, list[i])
	}
	for _, i := range order {
		place(i)
	}
	return out
}

// suppression gives why a problem of t on h that opens now is suppressed,
// or "" when it alerts. state holds the triggers of h evaluated so far.
func (r *evalRound) suppression(h *engHost, t *engTrigger, state map[string]bool, reason func() string) string {
	for _, d := range t.dependsOn {
		if state[d] {
			return suppressDepends + problemName(r.cfg, h, &engTrigger{name: d})
		}
	}
	if why := reason(); why != "" {
		return why
	}
	if name := r.coveringCluster(h, t); name != "" {
		return suppressCluster + name
	}
	if why := r.mutes.reason(t.id, h); why != "" {
		return why
	}
	if t.templateID != nil && h.mode == "zabbix" {
		if tpl := r.cfg.templates[*t.templateID]; tpl != nil && tpl.source == "zabbix" {
			return suppressZabbix
		}
	}
	// Last: only a problem that would alert is held back by the outage it
	// follows from, so the outage is never more severe than what it stands
	// for (cause.go).
	if o := r.causeOf(h, t); o != nil {
		return suppressCause + o.what
	}
	return ""
}

// waitsFor says whether the problem a dependency suppression names is still
// open: the problem of t on h goes on waiting for that one.
func (r *evalRound) waitsFor(h *engHost, t *engTrigger, state map[string]bool, suppressed string) bool {
	for _, d := range t.dependsOn {
		if state[d] && suppressDepends+problemName(r.cfg, h, &engTrigger{name: d}) == suppressed {
			return true
		}
	}
	return false
}

// liftable says whether a suppression is one that suppression() decides
// again every round (a dependency, a mute or the host mode), and gives the
// text for the alert when it is lifted; "" for any other suppression.
func liftable(suppressed string) string {
	switch {
	case strings.HasPrefix(suppressed, suppressDepends):
		return "het bovenliggende probleem is hersteld"
	case strings.HasPrefix(suppressed, suppressMuted):
		return "de demping is afgelopen"
	case suppressed == suppressZabbix:
		return "de host wordt nu door ClusterForge bewaakt"
	}
	return ""
}

// stillSuppressed says whether the context of a suppression still holds.
func (r *evalRound) stillSuppressed(h *engHost, t *engTrigger, suppressed, reason string) bool {
	switch {
	case strings.HasPrefix(suppressed, suppressCluster):
		return r.coveringCluster(h, t) != ""
	case strings.HasPrefix(suppressed, suppressCause):
		return r.causeUnknown || r.causeOf(h, t) != nil
	}
	return reason != ""
}

// causeOf gives the outage elsewhere that a problem of t on h follows from,
// or nil.
func (r *evalRound) causeOf(h *engHost, t *engTrigger) *outage {
	o, _ := r.cause.of(h.isCluster, h.nodeID, h.clusterID, t.templateID)
	return o
}

// clusterProblem is an open cluster problem that may stand in for the
// node problems of the same template.
type clusterProblem struct {
	name     string
	severity int
}

func (r *evalRound) markCluster(h *engHost, t *engTrigger, name string, severity int) {
	if t.templateID == nil {
		return
	}
	m := r.clusterOpen[h.id]
	if m == nil {
		m = map[uuid.UUID]clusterProblem{}
		r.clusterOpen[h.id] = m
	}
	if cur, ok := m[*t.templateID]; !ok || severity > cur.severity {
		m[*t.templateID] = clusterProblem{name: name, severity: severity}
	}
}

// coveringCluster gives the name of the open cluster problem that stands in
// for a problem of t on node h, or "". A cluster problem only stands in for
// node problems that are at most as severe: a warning such as "back-ups too
// old" must not silence a high node problem of the same template. Explicit
// dependencies (t.dependsOn) are handled apart and always suppress.
func (r *evalRound) coveringCluster(h *engHost, t *engTrigger) string {
	if h.isCluster || h.clusterID == nil || t.templateID == nil {
		return ""
	}
	cp, ok := r.clusterOpen[*h.clusterID][*t.templateID]
	if !ok || cp.severity < r.severity(h, t) {
		return ""
	}
	return cp.name
}

// unsuppress lifts a suppression whose context is over and alerts. why is
// the text of the alert; "" gives "nog steeds na" and the context.
func (s *Service) unsuppress(ctx context.Context, p openProblem, h *engHost, last, why string) error {
	if why == "" {
		why = "nog steeds na " + strings.TrimSpace(p.suppressed[strings.Index(p.suppressed, ":")+1:])
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE mon_problems SET suppressed = '' WHERE id = $1 AND resolved_at IS NULL`, p.id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return s.problemEvent(ctx, tx, EventProblemOpened, p.id, h, p.name, p.severity, last, "", why)
	})
}
