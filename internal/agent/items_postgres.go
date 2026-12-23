package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Items for Patroni and the PostgreSQL it runs: what the REST API of
// Patroni says about this node, and what PostgreSQL says about the work in
// it. The measurements for the graphs (node_db_*) say how busy the database
// is; these say what is stuck.
//
//	cf.patroni[api]                     1 when the REST API of Patroni answers, 0 when Patroni runs and it does not
//	cf.patroni[state]                   what PostgreSQL does according to Patroni: running, starting, stopped, start failed, creating replica, ...
//	cf.patroni[state.problem]           the same when it is not running, as "Patroni: start failed"; empty when it runs
//	cf.patroni[paused]                  1 when the cluster is paused: Patroni does not fail over
//	cf.patroni[pending_restart]         1 when a changed setting waits for a restart of PostgreSQL
//	cf.patroni[pending_restart.reason]  the settings that wait, with the old and the new value; empty without one
//	cf.patroni[replication]             on a replica: streaming, in archive recovery or stopped
//
//	cf.postgresql[transaction.age]      seconds the oldest open transaction has been open; 0 without one
//	cf.postgresql[transaction.detail]   whose transaction that is; empty without one
//	cf.postgresql[deadlocks]            deadlocks since the statistics were reset
//	cf.postgresql[xid.pused]            share of the transaction ids in use before PostgreSQL refuses to write, in percent
//
// Patroni is asked on the address of the agent (PatroniURL), PostgreSQL
// through its socket with one fixed query (dbsql.PGActivity). On a node
// without Patroni or without PostgreSQL the items do not apply, and neither
// while their service is stopped: the check of the services reports that.

func init() {
	nativeItems["cf.patroni"] = itemPatroni
	nativeItems["cf.postgresql"] = itemPostgreSQL
}

const (
	// patroniItemTimeout and pgItemTimeout bound one question; a database
	// that hangs does not hold up the other items of the batch.
	patroniItemTimeout = 4 * time.Second
	pgItemTimeout      = 5 * time.Second
	// xidLimit is where the counter of transaction ids is round: PostgreSQL
	// refuses to write shortly before 2^31 ids are in use.
	xidLimit = 1 << 31
	// pgDetailMax bounds the text about a transaction or a setting.
	pgDetailMax = 300
	// pendingReasonsMax is how many waiting settings the reason names.
	pendingReasonsMax = 8
)

// errPatroniDown is Patroni that is installed here and does not answer.
var errPatroniDown = errors.New("de REST-API van Patroni antwoordt niet")

// patroniAnswer is what GET /patroni says, as far as the items use it.
type patroniAnswer struct {
	State            string `json:"state"`
	Role             string `json:"role"`
	ReplicationState string `json:"replication_state"`
	Pause            bool   `json:"pause"`
	PendingRestart   bool   `json:"pending_restart"`
	// PendingReason names the settings that wait for a restart; an older
	// Patroni leaves it out.
	PendingReason map[string]struct {
		Old json.RawMessage `json:"old_value"`
		New json.RawMessage `json:"new_value"`
	} `json:"pending_restart_reason"`
}

func itemPatroni(ctx context.Context, r *itemReader, p []string) (string, error) {
	what := param(p, 0)
	if !slices.Contains([]string{"api", "state", "state.problem", "paused", "pending_restart", "pending_restart.reason", "replication"}, what) {
		return "", errors.New("kies api, state, state.problem, paused, pending_restart, pending_restart.reason of replication: cf.patroni[state]")
	}
	v, err := r.patroniStatus(ctx)
	if what == "api" && errors.Is(err, errPatroniDown) {
		return "0", nil
	}
	if err != nil {
		return "", err
	}
	switch what {
	case "api":
		return "1", nil
	case "state":
		return bounded(v.State, 64), nil
	case "state.problem":
		if v.State == "running" {
			return "", nil
		}
		return "Patroni: " + bounded(v.State, 64), nil
	case "paused":
		return bit(v.Pause), nil
	case "pending_restart":
		return bit(v.PendingRestart), nil
	case "pending_restart.reason":
		return v.pendingReason(), nil
	}
	return r.patroniReplication(ctx, v)
}

// patroniStatus asks Patroni about this node. errPatroniDown when Patroni
// runs and nothing answers, or something else does. Without Patroni on
// this node the item does not apply, and neither while its service is
// stopped.
func (r *itemReader) patroniStatus(ctx context.Context) (patroniAnswer, error) {
	var v patroniAnswer
	if r.patroniGet != nil {
		_, body, err := r.patroniGet(ctx, "/patroni", patroniItemTimeout)
		if err == nil && json.Unmarshal(body, &v) == nil && v.State != "" {
			return v, nil
		}
	}
	u, ok := r.dbUnit(ctx, func(u UnitInfo) bool { return u.Name == "patroni" })
	switch {
	case !ok:
		return patroniAnswer{}, itemNotApplicable("op deze node staat geen Patroni")
	case u.Active != "active":
		return patroniAnswer{}, itemNotApplicable("de dienst van Patroni draait niet op deze node")
	}
	return patroniAnswer{}, errPatroniDown
}

// dbUnit gives the first database unit on this node that fits.
func (r *itemReader) dbUnit(ctx context.Context, fits func(UnitInfo) bool) (UnitInfo, bool) {
	for _, u := range r.units(ctx) {
		if fits(u) {
			return u, true
		}
	}
	return UnitInfo{}, false
}

// units lists the database units on this node; none when they cannot be
// read, such as on a system without systemd.
func (r *itemReader) units(ctx context.Context) []UnitInfo {
	if r.dbUnits == nil {
		return nil
	}
	units, err := r.dbUnits(ctx)
	if err != nil {
		return nil
	}
	return units
}

// pendingReason names the settings that wait for a restart, in the order of
// their names: max_connections (100 -> 300).
func (v patroniAnswer) pendingReason() string {
	names := make([]string, 0, len(v.PendingReason))
	for name := range v.PendingReason {
		names = append(names, name)
	}
	sort.Strings(names)
	more := 0
	if len(names) > pendingReasonsMax {
		more = len(names) - pendingReasonsMax
		names = names[:pendingReasonsMax]
	}
	parts := make([]string, 0, len(names)+1)
	for _, name := range names {
		x := v.PendingReason[name]
		parts = append(parts, name+" ("+settingValue(x.Old)+" -> "+settingValue(x.New)+")")
	}
	if more > 0 {
		parts = append(parts, "+"+strconv.Itoa(more))
	}
	return bounded(strings.Join(parts, ", "), pgDetailMax)
}

// settingValue writes a value of a setting as Patroni gives it: a string
// without its quotes, anything else as it stands, and - without a value.
func settingValue(raw json.RawMessage) string {
	t := strings.TrimSpace(string(raw))
	var s string
	if json.Unmarshal(raw, &s) == nil {
		t = s
	}
	if t = oneLine(t); t == "" || t == "null" {
		return "-"
	}
	return t
}

// patroniReplication says whether this replica receives the changes of the
// leader. Patroni leaves replication_state out for a replica that receives
// nothing, and an older Patroni does not know it; only PostgreSQL knows the
// difference then.
func (r *itemReader) patroniReplication(ctx context.Context, v patroniAnswer) (string, error) {
	if v.Role != "replica" && v.Role != "standby_leader" {
		return "", itemNotApplicable("alleen een replica ontvangt wijzigingen van een leider")
	}
	if v.State != "running" {
		return "", itemNotApplicable("PostgreSQL draait niet op deze replica; de toestand van Patroni zegt waarom")
	}
	if v.ReplicationState != "" {
		return bounded(v.ReplicationState, 64), nil
	}
	rows, err := r.pgQuery(ctx, dbsql.PGReceiver)
	if err != nil {
		return "", errors.New("PostgreSQL zegt niet of deze replica wijzigingen ontvangt: " + dbError(err))
	}
	if len(rows) != 1 || len(rows[0]) < 1 {
		return "", errors.New("onverwacht antwoord van PostgreSQL")
	}
	switch rows[0][0] {
	case "":
		// Not in recovery after all: promoted since Patroni answered.
		return "", itemNotApplicable("alleen een replica ontvangt wijzigingen van een leider")
	case "streaming":
		return "streaming", nil
	}
	return protocol.DBReplicationStopped, nil
}

// pgQuery runs a fixed query on the PostgreSQL of this node.
func (r *itemReader) pgQuery(ctx context.Context, query string) ([][]string, error) {
	if r.psql == nil {
		return nil, errors.New("PostgreSQL is hier niet te lezen")
	}
	ctx, cancel := context.WithTimeout(ctx, pgItemTimeout)
	defer cancel()
	return r.psql(ctx, "", query)
}

// pgActivity is one row of dbsql.PGActivity.
type pgActivity struct {
	replica bool
	// age is how long the oldest open transaction has been open, in
	// seconds; the fields after it say whose it is.
	age                              int64
	user, database, app, addr, state string
	pid                              int
	deadlocks                        int64
	// xidAge is the age of the oldest transaction id that is not frozen.
	xidAge int64
}

func itemPostgreSQL(ctx context.Context, r *itemReader, p []string) (string, error) {
	what := param(p, 0)
	if !slices.Contains([]string{"transaction.age", "transaction.detail", "deadlocks", "xid.pused"}, what) {
		return "", errors.New("kies transaction.age, transaction.detail, deadlocks of xid.pused: cf.postgresql[deadlocks]")
	}
	a, err := r.pgActivity(ctx)
	if err != nil {
		return "", err
	}
	switch what {
	case "transaction.age":
		return strconv.FormatInt(a.age, 10), nil
	case "transaction.detail":
		return a.detail(), nil
	case "deadlocks":
		return strconv.FormatInt(a.deadlocks, 10), nil
	}
	if a.replica {
		// A replica has the numbers of its primary: one node reports them.
		return "", itemNotApplicable("een replica volgt de transactie-ID's van de primary")
	}
	return strconv.FormatFloat(float64(a.xidAge)/xidLimit*100, 'f', 2, 64), nil
}

// pgActivity reads the work in PostgreSQL. Without PostgreSQL on this node
// the item does not apply, and neither while its service is stopped; a
// PostgreSQL that runs and does not answer is an error.
func (r *itemReader) pgActivity(ctx context.Context) (pgActivity, error) {
	var a pgActivity
	rows, err := r.pgQuery(ctx, dbsql.PGActivity)
	if err != nil {
		u, ok := pgUnit(r.units(ctx))
		switch {
		case !ok:
			return a, itemNotApplicable("op deze node staat geen PostgreSQL")
		case u.Active != "active":
			return a, itemNotApplicable("de dienst van PostgreSQL draait niet op deze node")
		}
		return a, errors.New("PostgreSQL antwoordt niet: " + dbError(err))
	}
	if len(rows) != 1 || len(rows[0]) < 10 {
		return a, errors.New("onverwacht antwoord van PostgreSQL")
	}
	f := rows[0]
	num := func(i int) (int64, bool) {
		n, err := strconv.ParseInt(f[i], 10, 64)
		return n, err == nil && n >= 0
	}
	age, ok1 := num(1)
	pid, ok2 := num(7)
	deadlocks, ok3 := num(8)
	xid, ok4 := num(9)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return a, errors.New("onverwacht antwoord van PostgreSQL")
	}
	return pgActivity{
		replica: f[0] == "t", age: age, user: f[2], database: f[3], app: f[4], addr: f[5], state: f[6], pid: int(pid),
		deadlocks: deadlocks, xidAge: xid,
	}, nil
}

// detail says whose the oldest open transaction is, without words that
// need a translation: shop@orders (idle in transaction), app worker,
// 10.42.0.7, pid 4711. Empty without an open transaction.
func (a pgActivity) detail() string {
	if a.state == "" {
		return ""
	}
	s := oneLine(a.user) + "@" + oneLine(a.database) + " (" + a.state + ")"
	if a.state == "prepared" {
		// A prepared transaction has no session: its name is all there is.
		return bounded(s+", gid "+oneLine(a.app), pgDetailMax)
	}
	if a.app != "" {
		s += ", app " + oneLine(a.app)
	}
	if a.addr != "" {
		s += ", " + a.addr
	}
	if a.pid > 0 {
		s += ", pid " + strconv.Itoa(a.pid)
	}
	return bounded(s, pgDetailMax)
}

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// oneLine keeps a name from the database on one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// bounded cuts a text at limit characters.
func bounded(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
