package components

// Databasebeheer (plugin databasebeheer, Jonas 19/12): een eigen query in
// de database van een cluster, met de agents van alle datanodes erbij.
//
//  1. Afspraak: elke agent zegt hoe zijn database ervoor staat (Galera:
//     Synced en de laatste transactie; Patroni: primary of replica). Samen
//     kiezen ze wie uitvoert: bij MariaDB de Synced node met het VIP (of de
//     eerste Synced), bij PostgreSQL de primary. Lezen kan ook op een
//     gekozen node of op alle nodes tegelijk, om te vergelijken.
//  2. Uitvoeren: de gekozen agent voert de query uit (protocol.DBQuery).
//  3. Bevestigen: na een schrijfquery zeggen de andere agents dat de
//     wijziging bij hen is: Galera tot dezelfde transactie, PostgreSQL met
//     een replica zonder achterstand.
//
// Een run staat alleen in het geheugen van de server: de webinterface
// vraagt hem op tot hij klaar is, met per node een live log. Een
// schrijfquery komt ook in het logboek, met de query zelf.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Grenzen van de runs.
const (
	// queryRunKeep is hoe lang een afgeronde run bewaard blijft, en
	// queryRunMax hoeveel runs er hoogstens in het geheugen staan.
	queryRunKeep = time.Hour
	queryRunMax  = 200
	// queryRunTimeout is hoe lang een hele run mag duren.
	queryRunTimeout = 2 * time.Minute
	// queryConfirmTimeout is hoe lang de andere nodes krijgen om een
	// schrijfquery te bevestigen.
	queryConfirmTimeout = 15 * time.Second
)

// QueryTargetAuto laat de agents afspreken wie uitvoert; QueryTargetAll
// leest op elke datanode.
const (
	QueryTargetAuto = "auto"
	QueryTargetAll  = "all"
)

// De toestand van een run en van een node erin.
const (
	QueryRunning = "running"
	QueryDone    = "done"
	QueryFailed  = "failed"

	QueryNodeWaiting   = "waiting"
	QueryNodeAgreed    = "agreed"
	QueryNodeRunning   = "running"
	QueryNodeDone      = "done"
	QueryNodeConfirmed = "confirmed"
	QueryNodeBehind    = "behind"
	QueryNodeFailed    = "failed"
	QueryNodeSkipped   = "skipped"
)

// readWriteRe herkent een query die alleen-lezen zelf weer uitzet; zonder
// Schrijven weigert ClusterForge die (een vangrail, geen grens).
var readWriteRe = regexp.MustCompile(`(?i)\bread\s+write\b|\b(tx|transaction|default_transaction)_read_only\b`)

// QueryInput is een nieuwe run.
type QueryInput struct {
	ClusterID   uuid.UUID
	ComponentID uuid.UUID
	Database    string
	SQL         string
	Write       bool
	// Target is QueryTargetAuto, QueryTargetAll of het id van een datanode.
	Target  string
	MaxRows int
}

// QueryRun is een query met wat de agents erover zeiden.
type QueryRun struct {
	ID          uuid.UUID
	ClusterID   uuid.UUID
	ComponentID uuid.UUID
	ClusterName string
	Engine      string
	Database    string
	SQL         string
	Write       bool
	Target      string
	State       string
	// Error zegt waarom de run mislukte, als code met parameters; de
	// webinterface vertaalt het.
	Error      *QueryLogLine
	StartedAt  time.Time
	FinishedAt *time.Time
	Nodes      []QueryRunNode
	Log        []QueryLogLine
	Results    []QueryNodeResult

	actor events.Actor
}

// QueryRunNode is een datanode in een run.
type QueryRunNode struct {
	NodeID   uuid.UUID
	Hostname string
	// Role is wat de agent zei: synced, donor, joiner, primary, replica,
	// ... of leeg als hij niet antwoordde.
	Role     string
	State    string
	Executor bool
	// Position is de laatste transactie bij Galera; -1 als onbekend.
	Position int64
}

// QueryLogLine is één regel in de live log: Node is de hostname, leeg voor
// de server zelf. Code en Params vertaalt de webinterface (dbc.log.*);
// Detail is tekst van de database of de agent die niet vertaald wordt.
type QueryLogLine struct {
	At     time.Time
	Node   string
	Level  string
	Code   string
	Params map[string]string
	Detail string
}

// QueryNodeResult is wat één node teruggaf.
type QueryNodeResult struct {
	NodeID     uuid.UUID
	Hostname   string
	Columns    []string
	Rows       [][]*string
	Truncated  bool
	Affected   int64
	Tag        string
	DurationMS int64
	Error      string
}

// queryRuns houdt de runs bij.
type queryRuns struct {
	mu   sync.Mutex
	runs map[uuid.UUID]*QueryRun
}

func (s *Service) runs() *queryRuns {
	s.queryOnce.Do(func() { s.queries = &queryRuns{runs: map[uuid.UUID]*QueryRun{}} })
	return s.queries
}

// put bewaart een nieuwe run en ruimt oude op.
func (q *queryRuns) put(r *QueryRun) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	for id, old := range q.runs {
		if old.FinishedAt != nil && now.Sub(*old.FinishedAt) > queryRunKeep {
			delete(q.runs, id)
		}
	}
	if len(q.runs) >= queryRunMax {
		var oldest *QueryRun
		for _, old := range q.runs {
			if old.FinishedAt != nil && (oldest == nil || old.StartedAt.Before(oldest.StartedAt)) {
				oldest = old
			}
		}
		if oldest != nil {
			delete(q.runs, oldest.ID)
		}
	}
	q.runs[r.ID] = r
}

// QueryRun geeft een kopie van een run.
func (s *Service) QueryRun(id uuid.UUID) (QueryRun, bool) {
	q := s.runs()
	q.mu.Lock()
	defer q.mu.Unlock()
	r, ok := q.runs[id]
	if !ok {
		return QueryRun{}, false
	}
	c := *r
	c.Nodes = slices.Clone(r.Nodes)
	c.Log = slices.Clone(r.Log)
	c.Results = slices.Clone(r.Results)
	return c, true
}

// update verandert een run onder het slot.
func (s *Service) update(r *QueryRun, fn func(r *QueryRun)) {
	q := s.runs()
	q.mu.Lock()
	defer q.mu.Unlock()
	fn(r)
}

func (s *Service) logLine(r *QueryRun, node, level, code string, params map[string]string, detail string) {
	s.update(r, func(r *QueryRun) {
		r.Log = append(r.Log, QueryLogLine{At: time.Now(), Node: node, Level: level, Code: code, Params: params, Detail: detail})
	})
}

func (s *Service) setNode(r *QueryRun, i int, fn func(n *QueryRunNode)) {
	s.update(r, func(r *QueryRun) { fn(&r.Nodes[i]) })
}

// StartQuery controleert een query en start de run op de achtergrond.
func (s *Service) StartQuery(ctx context.Context, actor events.Actor, in QueryInput) (QueryRun, error) {
	in.SQL = strings.TrimSpace(in.SQL)
	in.Target = cmp.Or(in.Target, QueryTargetAuto)
	switch {
	case in.SQL == "":
		return QueryRun{}, &InvalidError{"sql", "geef een query"}
	case len(in.SQL) > protocol.DBQueryMaxSQL:
		return QueryRun{}, &InvalidError{"sql", fmt.Sprintf("de query is langer dan %d KiB", protocol.DBQueryMaxSQL>>10)}
	case in.MaxRows < 0 || in.MaxRows > protocol.DBQueryMaxRows:
		return QueryRun{}, &InvalidError{"max_rows", fmt.Sprintf("hoogstens %d rijen", protocol.DBQueryMaxRows)}
	case !in.Write && readWriteRe.MatchString(in.SQL):
		return QueryRun{}, &InvalidError{"sql", "deze query zet alleen-lezen uit; zet Schrijven aan als je wilt schrijven"}
	case in.Write && in.Target == QueryTargetAll:
		return QueryRun{}, &InvalidError{"target", "een schrijfquery draait op één node; de andere krijgen hem via de replicatie"}
	}
	r, err := s.dbComponent(ctx, in.ClusterID, in.ComponentID)
	if err != nil {
		return QueryRun{}, err
	}
	if err := dbsql.CheckConsole(in.SQL, r.Engine, in.Write); err != nil {
		return QueryRun{}, &InvalidError{"sql", err.Error()}
	}
	spec, err := parseSpec(r.Spec)
	if err != nil {
		return QueryRun{}, err
	}
	c, err := s.q.GetCluster(ctx, r.ClusterID)
	if err != nil {
		return QueryRun{}, err
	}
	nodes := dataNodes(spec, nil)
	if in.Target != QueryTargetAuto && in.Target != QueryTargetAll &&
		!slices.ContainsFunc(nodes, func(n Node) bool { return n.NodeID.String() == in.Target }) {
		return QueryRun{}, &InvalidError{"target", "die node is geen datanode van deze database"}
	}
	run := &QueryRun{
		ID: uuid.New(), ClusterID: r.ClusterID, ComponentID: r.ID, ClusterName: c.Name, Engine: r.Engine,
		Database: in.Database, SQL: in.SQL, Write: in.Write, Target: in.Target, State: QueryRunning, StartedAt: time.Now(), actor: actor,
		Nodes: []QueryRunNode{}, Log: []QueryLogLine{}, Results: []QueryNodeResult{},
	}
	for _, n := range nodes {
		run.Nodes = append(run.Nodes, QueryRunNode{NodeID: n.NodeID, Hostname: n.Hostname, State: QueryNodeWaiting, Position: -1})
	}
	s.runs().put(run)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryRunTimeout)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("database management: run stopped", "panic", p)
				s.fail(run, "", "internal", nil, fmt.Sprint(p))
			}
		}()
		s.runQuery(ctx, run, spec, in.MaxRows)
	}()
	run2, _ := s.QueryRun(run.ID)
	return run2, nil
}

// fail beëindigt een run als mislukt.
func (s *Service) fail(r *QueryRun, node, code string, params map[string]string, detail string) {
	now := time.Now()
	line := QueryLogLine{At: now, Node: node, Level: "error", Code: code, Params: params, Detail: detail}
	s.update(r, func(r *QueryRun) {
		r.Log = append(r.Log, line)
		r.State, r.Error, r.FinishedAt = QueryFailed, &line, &now
	})
}

// queryObs is wat een agent in de afspraak zei.
type queryObs struct {
	pos      *protocol.DBPositionResult
	srv      *protocol.DBServer
	err      error
	protocol int
	address  string
	ok       bool // kan uitvoeren: Synced, of PostgreSQL draait in dit cluster
	writer   bool // mag schrijven: Synced, of de primary
}

func (s *Service) runQuery(ctx context.Context, run *QueryRun, spec Spec, maxRows int) {
	nodes := dataNodes(spec, nil)
	slug := spec.Cluster.Slug
	pg := run.Engine == protocol.DBPostgreSQL
	s.logLine(run, "", "info", "start", map[string]string{"engine": run.Engine, "nodes": strconv.Itoa(len(nodes))}, "")

	cands, err := s.q.ListComponentCandidates(ctx, &run.ClusterID)
	if err != nil {
		s.fail(run, "", "internal", nil, err.Error())
		return
	}
	// 1. Afspraak: alle agents tegelijk.
	obs := make([]queryObs, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		if j := slices.IndexFunc(cands, func(c store.ListComponentCandidatesRow) bool { return c.ID == n.NodeID }); j >= 0 {
			obs[i].address = cands[j].PrimaryIp
			if cands[j].HasAgent {
				obs[i].protocol = int(cands[j].AgentProtocol)
			}
		}
		s.logLine(run, n.Hostname, "info", "ask", nil, "")
		wg.Go(func() {
			o := &obs[i]
			if pg {
				o.srv, o.err = s.server(ctx, n.NodeID, protocol.DBPostgreSQL)
			} else {
				o.pos, o.err = s.position(ctx, n, false)
			}
			s.reportState(run, i, n, o, slug)
		})
	}
	wg.Wait()

	// Wie voert uit?
	var exec []int
	reason := ""
	switch run.Target {
	case QueryTargetAll:
		for i := range nodes {
			if obs[i].ok {
				exec = append(exec, i)
			}
		}
		reason = "all"
	case QueryTargetAuto:
		i, why := s.pickWriter(ctx, run.ClusterID, spec, nodes, obs)
		if i >= 0 {
			exec, reason = []int{i}, why
		}
	default:
		i := slices.IndexFunc(nodes, func(n Node) bool { return n.NodeID.String() == run.Target })
		switch {
		case !obs[i].ok:
			s.fail(run, nodes[i].Hostname, "chosen_unavailable", map[string]string{"node": nodes[i].Hostname}, "")
			return
		case run.Write && !obs[i].writer:
			s.fail(run, nodes[i].Hostname, "chosen_not_writer", map[string]string{"node": nodes[i].Hostname}, "")
			return
		}
		exec, reason = []int{i}, "chosen"
	}
	if len(exec) == 0 {
		s.fail(run, "", "no_executor", map[string]string{"engine": run.Engine}, "")
		return
	}
	for _, i := range exec {
		if obs[i].protocol < protocol.DBQuerySince {
			s.fail(run, nodes[i].Hostname, "old_agent", map[string]string{"node": nodes[i].Hostname,
				"have": strconv.Itoa(obs[i].protocol), "need": strconv.Itoa(protocol.DBQuerySince)}, "")
			return
		}
	}
	names := make([]string, len(exec))
	for k, i := range exec {
		names[k] = nodes[i].Hostname
	}
	for i, n := range nodes {
		executor := slices.Contains(exec, i)
		s.setNode(run, i, func(x *QueryRunNode) {
			x.Executor = executor
			if obs[i].err == nil {
				x.State = QueryNodeAgreed
			} else {
				x.State = QueryNodeSkipped
			}
		})
		if obs[i].err == nil {
			s.logLine(run, n.Hostname, "ok", "agree", map[string]string{"executor": strings.Join(names, ", "), "reason": reason}, "")
		}
	}

	// 2. Uitvoeren.
	results := make([]QueryNodeResult, len(exec))
	for k, i := range exec {
		n := nodes[i]
		s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeRunning })
		mode := "read"
		if run.Write {
			mode = "write"
		}
		s.logLine(run, n.Hostname, "info", "execute", map[string]string{"mode": mode, "database": cmp.Or(run.Database, "-")}, "")
		wg.Go(func() {
			results[k] = s.execQuery(ctx, run, n, maxRows)
			res := results[k]
			if res.Error != "" {
				s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeFailed })
				s.logLine(run, n.Hostname, "error", "exec_failed", nil, res.Error)
				return
			}
			s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeDone })
			p := map[string]string{"rows": strconv.Itoa(len(res.Rows)), "ms": strconv.FormatInt(res.DurationMS, 10)}
			switch {
			case len(res.Columns) > 0:
				s.logLine(run, n.Hostname, "ok", "exec_rows", p, "")
			case res.Affected >= 0:
				p["affected"] = strconv.FormatInt(res.Affected, 10)
				s.logLine(run, n.Hostname, "ok", "exec_affected", p, res.Tag)
			default:
				s.logLine(run, n.Hostname, "ok", "exec_ok", p, res.Tag)
			}
		})
	}
	wg.Wait()
	s.update(run, func(r *QueryRun) { r.Results = results })
	failed := slices.ContainsFunc(results, func(r QueryNodeResult) bool { return r.Error != "" })

	if run.Write {
		s.queryEvent(ctx, run, nodes[exec[0]].Hostname, results[0])
	}
	if failed {
		if len(exec) == 1 {
			s.fail(run, nodes[exec[0]].Hostname, "failed", nil, results[0].Error)
			return
		}
		s.fail(run, "", "some_failed", nil, "")
		return
	}

	// 3. Bevestigen na een schrijfquery.
	if run.Write {
		s.confirmWrite(ctx, run, spec, nodes, obs, exec[0])
	}
	now := time.Now()
	s.update(run, func(r *QueryRun) {
		r.Log = append(r.Log, QueryLogLine{At: now, Level: "ok", Code: "finished", Params: map[string]string{"ms": strconv.FormatInt(now.Sub(r.StartedAt).Milliseconds(), 10)}})
		r.State, r.FinishedAt = QueryDone, &now
	})
}

// reportState zet wat een agent in de afspraak zei in de run.
func (s *Service) reportState(run *QueryRun, i int, n Node, o *queryObs, slug string) {
	if o.err != nil {
		s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeSkipped })
		s.logLine(run, n.Hostname, "error", "no_answer", nil, o.err.Error())
		return
	}
	if o.srv != nil {
		state, healthy := patroniHealthy(o.srv, slug)
		role := ""
		if o.srv.Patroni != nil {
			role = o.srv.Patroni.Role
		}
		o.ok = healthy && o.srv.Running
		o.writer = o.ok && role == "primary"
		lag := ""
		if o.srv.Patroni != nil && o.srv.Patroni.LagBytes != nil {
			lag = strconv.FormatInt(*o.srv.Patroni.LagBytes, 10)
		}
		s.setNode(run, i, func(x *QueryRunNode) { x.Role = role })
		level := "ok"
		if !o.ok {
			level = "warn"
		}
		s.logLine(run, n.Hostname, level, "state_pg", map[string]string{"role": cmp.Or(role, "?"), "lag": lag}, state)
		return
	}
	ob := obs{node: n, pos: o.pos}
	o.ok = ob.synced(slug)
	o.writer = o.ok
	role := ""
	if o.pos.Galera != nil {
		role = strings.ToLower(o.pos.Galera.State)
	}
	s.setNode(run, i, func(x *QueryRunNode) { x.Role, x.Position = role, o.pos.Seqno })
	level := "ok"
	if !o.ok {
		level = "warn"
	}
	s.logLine(run, n.Hostname, level, "state_maria", map[string]string{"state": cmp.Or(role, "?"), "seqno": strconv.FormatInt(o.pos.Seqno, 10)}, ob.describe(slug))
}

// pickWriter kiest de node die schrijft, zoals targetOf: bij Galera de
// Synced node met het VIP, anders de eerste Synced; bij PostgreSQL de
// primary.
func (s *Service) pickWriter(ctx context.Context, clusterID uuid.UUID, spec Spec, nodes []Node, obs []queryObs) (int, string) {
	owner := ""
	if spec.VIP != nil {
		if vips, err := s.q.ListVIPsByCluster(ctx, clusterID); err == nil {
			for _, v := range vips {
				if v.Vip.ID == spec.VIP.ID {
					owner = deref(v.OwnerHostname)
				}
			}
		}
	}
	best, why := -1, ""
	for i, o := range obs {
		if !o.writer {
			continue
		}
		if o.srv != nil {
			return i, "primary"
		}
		if best < 0 || nodes[i].Hostname == owner {
			best, why = i, "synced"
			if nodes[i].Hostname == owner {
				why = "vip"
			}
		}
	}
	return best, why
}

// execQuery stuurt de query naar de agent van n.
func (s *Service) execQuery(ctx context.Context, run *QueryRun, n Node, maxRows int) QueryNodeResult {
	out := QueryNodeResult{NodeID: n.NodeID, Hostname: n.Hostname, Columns: []string{}, Rows: [][]*string{}, Affected: -1}
	timeout := protocol.DBTimeout + 5*time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := protocol.DBRequest{ID: uuid.NewString(), Op: protocol.DBQuery, Deadline: time.Now().Add(timeout),
		Query: &protocol.DBQueryRequest{Database: run.Database, SQL: run.SQL, Write: run.Write, MaxRows: maxRows}}
	if run.Engine == protocol.DBPostgreSQL {
		req.Engine = run.Engine
	}
	res, err := s.bus.DB(ctx, n.NodeID, req)
	switch {
	case err != nil:
		out.Error = err.Error()
	case strings.HasPrefix(res.Error, "onbekend databaseverzoek"):
		out.Error = "de agent kent dit verzoek nog niet; werk hem bij met het installatiescript en --upgrade"
	case res.Error != "":
		out.Error = res.Error
	case res.Query == nil:
		out.Error = "de agent gaf geen resultaat"
	default:
		q := res.Query
		out.Columns, out.Rows, out.Truncated, out.Affected, out.Tag, out.DurationMS = q.Columns, q.Rows, q.Truncated, q.Affected, q.Tag, q.DurationMS
		if out.Columns == nil {
			out.Columns = []string{}
		}
		if out.Rows == nil {
			out.Rows = [][]*string{}
		}
	}
	return out
}

// confirmWrite laat de andere nodes bevestigen dat de schrijfquery van
// exec bij hen is.
func (s *Service) confirmWrite(ctx context.Context, run *QueryRun, spec Spec, nodes []Node, obs []queryObs, exec int) {
	var others []int
	for i := range nodes {
		if i != exec && obs[i].err == nil {
			others = append(others, i)
		}
	}
	if len(others) == 0 {
		return
	}
	poll := cmp.Or(s.Poll, 500*time.Millisecond)
	poll = min(poll, time.Second)
	deadline := time.Now().Add(queryConfirmTimeout)
	if run.Engine == protocol.DBPostgreSQL {
		s.confirmPG(ctx, run, nodes, obs, exec, others, poll, deadline)
		return
	}
	// Galera: tot dezelfde transactie als de node die schreef.
	p, err := s.position(ctx, nodes[exec], false)
	if err != nil || p.Seqno < 0 {
		s.logLine(run, nodes[exec].Hostname, "warn", "confirm_unknown", nil, errText(err))
		return
	}
	want := p.Seqno
	s.setNode(run, exec, func(x *QueryRunNode) { x.Position = want })
	s.logLine(run, nodes[exec].Hostname, "info", "committed", map[string]string{"seqno": strconv.FormatInt(want, 10)}, "")
	for _, i := range others {
		s.logLine(run, nodes[i].Hostname, "info", "wait_seqno", map[string]string{"seqno": strconv.FormatInt(want, 10)}, "")
	}
	pending := slices.Clone(others)
	for len(pending) > 0 {
		var next []int
		for _, i := range pending {
			p, err := s.position(ctx, nodes[i], false)
			if err == nil && p.Seqno >= want {
				seq := p.Seqno
				s.setNode(run, i, func(x *QueryRunNode) { x.State, x.Position = QueryNodeConfirmed, seq })
				s.logLine(run, nodes[i].Hostname, "ok", "confirmed_seqno", map[string]string{"seqno": strconv.FormatInt(seq, 10)}, "")
				continue
			}
			next = append(next, i)
		}
		pending = next
		if len(pending) == 0 || time.Now().After(deadline) || !sleepCtx(ctx, poll) {
			break
		}
	}
	for _, i := range pending {
		s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeBehind })
		s.logLine(run, nodes[i].Hostname, "warn", "not_confirmed", map[string]string{"seconds": strconv.Itoa(int(queryConfirmTimeout / time.Second))}, "")
	}
}

// confirmPG kijkt op de primary of elke replica de WAL heeft afgespeeld
// (pg_stat_replication zonder achterstand).
func (s *Service) confirmPG(ctx context.Context, run *QueryRun, nodes []Node, obs []queryObs, exec int, others []int, poll time.Duration, deadline time.Time) {
	for _, i := range others {
		s.logLine(run, nodes[i].Hostname, "info", "wait_wal", nil, "")
	}
	pending := slices.Clone(others)
	for len(pending) > 0 {
		srv, err := s.server(ctx, nodes[exec].NodeID, protocol.DBPostgreSQL)
		var next []int
		for _, i := range pending {
			var lag int64 = -1
			if err == nil && srv != nil {
				for _, r := range srv.Replicas {
					if r.Address == obs[i].address {
						lag = r.LagBytes
					}
				}
			}
			if lag == 0 {
				s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeConfirmed })
				s.logLine(run, nodes[i].Hostname, "ok", "confirmed_wal", nil, "")
				continue
			}
			next = append(next, i)
		}
		pending = next
		if len(pending) == 0 || time.Now().After(deadline) || !sleepCtx(ctx, poll) {
			break
		}
	}
	for _, i := range pending {
		s.setNode(run, i, func(x *QueryRunNode) { x.State = QueryNodeBehind })
		s.logLine(run, nodes[i].Hostname, "warn", "not_confirmed", map[string]string{"seconds": strconv.Itoa(int(queryConfirmTimeout / time.Second))}, "")
	}
}

// queryEvent zet een schrijfquery in het logboek, met de query zelf
// (afgekapt) en hoe het afliep.
func (s *Service) queryEvent(ctx context.Context, run *QueryRun, node string, res QueryNodeResult) {
	sql := run.SQL
	if len(sql) > 2000 {
		sql = sql[:2000] + "…"
	}
	payload := map[string]any{"name": run.ClusterName, "database": run.Database, "node": node, "query": sql, "affected": res.Affected}
	if res.Error != "" {
		payload["error"] = res.Error
	}
	err := s.ev.Write(ctx, s.q, events.Event{
		Actor: run.actor, SubjectType: "cluster", SubjectID: run.ClusterID.String(), ClusterID: &run.ClusterID,
		Action: "cluster.database_query", Payload: payload,
	})
	if err != nil {
		s.log.Error("writing an event failed", "action", "cluster.database_query", "err", err)
	}
	if s.DBChanged != nil {
		s.DBChanged()
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// ErrQueryRunNotFound: de run bestaat niet (meer).
var ErrQueryRunNotFound = errors.New("deze query bestaat niet meer; een afgeronde query blijft een uur bewaard")
