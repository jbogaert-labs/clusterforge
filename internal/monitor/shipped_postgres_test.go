package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

const dbTemplate = "ClusterForge database"

// dbRule evaluates a rule of the database template on the history of one
// node and gives what the problem shows. host holds macros set on the host.
func dbRule(t *testing.T, name string, now time.Time, hist map[string][]Sample, host map[string]string) (fired, known bool, shown string) {
	t.Helper()
	e, err := ParseExpression(shippedTrigger(t, dbTemplate, name).Expression)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	h := func(ref string) ([]Sample, bool) { v, ok := hist[ref]; return v, ok }
	macros := func(macro, _ string) (string, bool) {
		if v, ok := host[macro]; ok {
			return v, true
		}
		v := shippedMacro(dbTemplate, macro)
		return v, v != ""
	}
	units := func(key string) string {
		for _, st := range shippedTemplates() {
			if st.input.Name != dbTemplate {
				continue
			}
			for _, it := range st.items {
				if it.Key == key {
					return it.Units
				}
			}
		}
		t.Errorf("%s: the rule names %s, which the template does not have", name, key)
		return ""
	}
	started := now.Add(-24 * time.Hour)
	fired, _, known = e.EvalEach(now, started, h, nil, nil, macros)
	return fired, known, e.InfoText(now, started, h, nil, macros, units)
}

// The items the rules read are in the template, as agent items, and the
// rules about PostgreSQL keep quiet while the database does not answer.
func TestShippedPostgresChecks(t *testing.T) {
	var tpl shippedTemplate
	for _, st := range shippedTemplates() {
		if st.input.Name == dbTemplate {
			tpl = st
		}
	}
	types := map[string]string{}
	for _, it := range tpl.items {
		if types[it.Key] != "" {
			t.Errorf("item %s twice", it.Key)
		}
		types[it.Key] = it.Type + "/" + it.ValueType
	}
	for key, want := range map[string]string{
		"cf.db.down":                         "builtin/text",
		"cf.patroni[api]":                    "agent/unsigned",
		"cf.patroni[state]":                  "agent/char",
		"cf.patroni[state.problem]":          "agent/char",
		"cf.patroni[paused]":                 "agent/unsigned",
		"cf.patroni[pending_restart]":        "agent/unsigned",
		"cf.patroni[pending_restart.reason]": "agent/text",
		"cf.patroni[replication]":            "agent/char",
		"cf.postgresql[transaction.age]":     "agent/unsigned",
		"cf.postgresql[transaction.detail]":  "agent/text",
		"cf.postgresql[deadlocks]":           "agent/unsigned",
		"cf.postgresql[xid.pused]":           "agent/float",
	} {
		if types[key] != want {
			t.Errorf("item %s: %q, want %q", key, types[key], want)
		}
	}
	const down = "Database antwoordt niet"
	for name, c := range map[string]struct {
		severity int
		scope    string
		waits    bool
	}{
		down:                                      {4, "", false},
		"Patroni antwoordt niet":                  {3, "", false},
		"PostgreSQL wacht op een herstart":        {1, "", false},
		"Replica ontvangt geen wijzigingen":       {4, "", true},
		"Transactie staat lang open":              {2, "", true},
		"Deadlocks in PostgreSQL":                 {2, "", true},
		"Transactie-ID's van PostgreSQL raken op": {3, "", true},
		"Patroni staat op pauze":                  {2, "cluster", false},
	} {
		tr := shippedTrigger(t, dbTemplate, name)
		waits := len(tr.DependsOn) == 1 && tr.DependsOn[0] == down
		if *tr.Severity != c.severity || tr.Scope != c.scope || waits != c.waits || tr.Description == "" {
			t.Errorf("%s: severity %d, scope %q, depends on %v", name, *tr.Severity, tr.Scope, tr.DependsOn)
		}
	}
}

func TestShippedPostgresRules(t *testing.T) {
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)
	rep := func(value string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = value
		}
		return out
	}
	minutes := func(values ...string) []Sample { return series(now, time.Minute, values...) }
	five := func(values ...string) []Sample { return series(now, 5*time.Minute, values...) }
	// The counter of deadlocks over the last 70 minutes, newest first.
	counter := func(newest ...string) []Sample {
		return minutes(append(newest, rep(newest[len(newest)-1], 70-len(newest))...)...)
	}
	const (
		down     = "Database antwoordt niet"
		api      = "Patroni antwoordt niet"
		restart  = "PostgreSQL wacht op een herstart"
		receives = "Replica ontvangt geen wijzigingen"
		long     = "Transactie staat lang open"
		locks    = "Deadlocks in PostgreSQL"
		ids      = "Transactie-ID's van PostgreSQL raken op"
	)
	for _, c := range []struct {
		name, rule string
		hist       map[string][]Sample
		host       map[string]string
		fires      bool
		shows      string
	}{
		// The rule about the database itself says which one and why.
		{"PostgreSQL does not start", down, map[string][]Sample{"cf.db.up": minutes(rep("0", 5)...),
			"cf.db.down": minutes("PostgreSQL"), "cf.patroni[state.problem]": minutes("Patroni: start failed")}, nil, true, "PostgreSQL; Patroni: start failed"},
		{"MariaDB hangs next to a PostgreSQL that runs", down, map[string][]Sample{"cf.db.up": minutes(rep("0", 5)...),
			"cf.db.down": minutes("MariaDB"), "cf.patroni[state.problem]": minutes("")}, nil, true, "MariaDB"},
		{"a node with MariaDB only", down, map[string][]Sample{"cf.db.up": minutes(rep("0", 5)...), "cf.db.down": minutes("MariaDB")}, nil, true, "MariaDB"},
		{"a replica that is rebuilt", down, map[string][]Sample{"cf.db.up": minutes(rep("0", 5)...),
			"cf.db.down": minutes("PostgreSQL"), "cf.patroni[state.problem]": minutes("Patroni: creating replica")}, nil, true, "PostgreSQL; Patroni: creating replica"},
		{"a database that answers", down, map[string][]Sample{"cf.db.up": minutes(rep("1", 5)...), "cf.db.down": minutes("")}, nil, false, ""},
		{"a database that was away for two minutes", down, map[string][]Sample{"cf.db.up": minutes("0", "0", "1", "1"), "cf.db.down": minutes("PostgreSQL")}, nil, false, "PostgreSQL"},

		{"Patroni hangs", api, map[string][]Sample{"cf.patroni[api]": minutes(rep("0", 5)...)}, nil, true, ""},
		{"Patroni restarts", api, map[string][]Sample{"cf.patroni[api]": minutes("0", "0", "1", "1")}, nil, false, ""},
		{"Patroni answers", api, map[string][]Sample{"cf.patroni[api]": minutes(rep("1", 5)...)}, nil, false, ""},

		{"a setting waits for over an hour", restart, map[string][]Sample{"cf.patroni[pending_restart]": five(rep("1", 14)...),
			"cf.patroni[pending_restart.reason]": five("max_connections (100 -> 300)")}, nil, true, "max_connections (100 -> 300)"},
		{"an older Patroni does not say which setting", restart, map[string][]Sample{"cf.patroni[pending_restart]": five(rep("1", 14)...),
			"cf.patroni[pending_restart.reason]": five("")}, nil, true, ""},
		{"a setting waits for half an hour", restart, map[string][]Sample{"cf.patroni[pending_restart]": five(append(rep("1", 6), rep("0", 8)...)...)}, nil, false, ""},
		{"nothing waits", restart, map[string][]Sample{"cf.patroni[pending_restart]": five(rep("0", 14)...)}, nil, false, ""},

		{"a replica that receives nothing", receives, map[string][]Sample{"cf.patroni[replication]": minutes(rep("stopped", 12)...)}, nil, true, ""},
		{"a replica that streams", receives, map[string][]Sample{"cf.patroni[replication]": minutes(rep("streaming", 12)...)}, nil, false, ""},
		{"a replica that reads the archive", receives, map[string][]Sample{"cf.patroni[replication]": minutes(rep("in archive recovery", 12)...)}, nil, false, ""},
		{"a replica that lost the stream five minutes ago", receives, map[string][]Sample{"cf.patroni[replication]": minutes(append(rep("stopped", 5), rep("streaming", 7)...)...)}, nil, false, ""},
		{"a primary: the item does not apply", receives, map[string][]Sample{}, nil, false, ""},

		{"a session left its transaction open", long, map[string][]Sample{"cf.postgresql[transaction.age]": minutes("8040", "7980"),
			"cf.postgresql[transaction.detail]": minutes("shop@orders (idle in transaction), app worker, 10.42.0.7, pid 4711")}, nil,
			true, "2h 14m; shop@orders (idle in transaction), app worker, 10.42.0.7, pid 4711"},
		{"a query of two minutes", long, map[string][]Sample{"cf.postgresql[transaction.age]": minutes("120"),
			"cf.postgresql[transaction.detail]": minutes("report@orders (active), pid 12")}, nil, false, "2m; report@orders (active), pid 12"},
		{"no open transaction", long, map[string][]Sample{"cf.postgresql[transaction.age]": minutes("0"), "cf.postgresql[transaction.detail]": minutes("")}, nil, false, "0s"},
		{"a host that allows long reports", long, map[string][]Sample{"cf.postgresql[transaction.age]": minutes("8040")},
			map[string]string{"{$DB.TRANSACTION.AGE.MAX}": "14400"}, false, "2h 14m"},

		{"three deadlocks in the last hour", locks, map[string][]Sample{"cf.postgresql[deadlocks]": counter("7", "7", "6", "4")}, nil, true, "3"},
		{"no deadlock in the last hour", locks, map[string][]Sample{"cf.postgresql[deadlocks]": counter("7")}, nil, false, "0"},
		{"the statistics were reset", locks, map[string][]Sample{"cf.postgresql[deadlocks]": counter("0", "0", "7")}, nil, false, "0"},
		{"a deadlock after a reset", locks, map[string][]Sample{"cf.postgresql[deadlocks]": counter("1", "0", "7")}, nil, true, "1"},
		{"an app that is allowed a few", locks, map[string][]Sample{"cf.postgresql[deadlocks]": counter("7", "7", "6", "4")},
			map[string]string{"{$DB.DEADLOCKS.MAX}": "5"}, false, "3"},

		{"half of the ids in use", ids, map[string][]Sample{"cf.postgresql[xid.pused]": series(now, 15*time.Minute, "51.2", "51.1")}, nil, true, "51.2 %"},
		{"a tenth of the ids in use", ids, map[string][]Sample{"cf.postgresql[xid.pused]": series(now, 15*time.Minute, "9.31")}, nil, false, "9.31 %"},
	} {
		fired, known, shown := dbRule(t, c.rule, now, c.hist, c.host)
		if fired != c.fires || (c.fires && !known) || shown != c.shows {
			t.Errorf("%s: fires %v (known %v), shows %q; want %v, %q", c.name, fired, known, shown, c.fires, c.shows)
		}
	}

	// The first value of the counter is no deadlock: it counts from the
	// start of the statistics, not from the last hour.
	if fired, known, shown := dbRule(t, locks, now, map[string][]Sample{"cf.postgresql[deadlocks]": minutes("7")}, nil); fired || !known || shown != "0" {
		t.Errorf("the first value of the counter: fires %v (known %v), shows %q", fired, known, shown)
	}

	// A paused cluster is one problem of the cluster, after an hour.
	paused := shippedTrigger(t, dbTemplate, "Patroni staat op pauze")
	on, off := five(rep("1", 14)...), five(rep("0", 14)...)
	for _, c := range []struct {
		name  string
		hosts [][]Sample
		fires bool
	}{
		{"paused for over an hour", [][]Sample{on, on, on}, true},
		{"paused for half an hour", [][]Sample{five(append(rep("1", 6), rep("0", 8)...)...), five(append(rep("1", 6), rep("0", 8)...)...)}, false},
		{"not paused", [][]Sample{off, off, off}, false},
		{"a cluster without Patroni", nil, false},
	} {
		got, ok := evalTrigger(t, dbTemplate, paused, now, nil, map[string][][]Sample{"cf.patroni[paused]": c.hosts})
		if (got && ok) != c.fires {
			t.Errorf("%s: fires %v (known %v), want %v", c.name, got, ok, c.fires)
		}
	}
}

// On a node with two databases the item says 0 as soon as one of them does
// not answer, and names it.
func TestDatabaseDown(t *testing.T) {
	ids := map[string]uuid.UUID{}
	for _, n := range []string{"both", "pgdown", "mariadown", "bothdown", "pgonly", "pgonlydown", "mariaonly", "nodb", "silent"} {
		ids[n] = uuid.New()
	}
	const pg, maria = `max by (node_id) (node_db_up{engine="postgresql"})`, `max by (node_id) (node_db_up{engine="mariadb"})`
	answers := map[string]map[string]string{
		pg:                                {"both": "1", "pgdown": "0", "mariadown": "1", "bothdown": "0", "pgonly": "1", "pgonlydown": "0"},
		maria:                             {"both": "1", "pgdown": "1", "mariadown": "0", "bothdown": "0", "mariaonly": "1"},
		"min by (node_id) (node_db_up{})": {"both": "1", "pgdown": "0", "mariadown": "0", "bothdown": "0", "pgonly": "1", "pgonlydown": "0", "mariaonly": "1"},
		"max by (node_id) (node_db_up{})": {"both": "1", "pgdown": "1", "mariadown": "1", "bothdown": "0", "pgonly": "1", "pgonlydown": "0", "mariaonly": "1"},
		"max by (node_id) (node_load1)":   {"both": "1", "pgdown": "1", "mariadown": "1", "bothdown": "1", "pgonly": "1", "pgonlydown": "1", "mariaonly": "1", "nodb": "1"},
		`min by (node_id) (node_db_up{engine="mariadb"})`: {"both": "1", "pgdown": "1", "mariadown": "0", "bothdown": "0", "mariaonly": "1"},
	}
	var mu sync.Mutex
	var unknown []string
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		per, ok := answers[q]
		if !ok {
			mu.Lock()
			unknown = append(unknown, q)
			mu.Unlock()
		}
		var res []string
		for name, v := range per {
			res = append(res, fmt.Sprintf(`{"metric":{"node_id":%q},"value":[0,%q]}`, ids[name], v))
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	value := func(node, key string) (string, error) {
		r := s.newBuiltinRun(context.Background(), time.Now())
		id := ids[node]
		return r.value(&engHost{nodeID: &id}, key)
	}
	for node, want := range map[string][2]string{
		"both": {"1", ""}, "pgdown": {"0", "PostgreSQL"}, "mariadown": {"0", "MariaDB"}, "bothdown": {"0", "PostgreSQL, MariaDB"},
		"pgonly": {"1", ""}, "pgonlydown": {"0", "PostgreSQL"}, "mariaonly": {"1", ""},
	} {
		if got, err := value(node, "cf.db.up"); err != nil || got != want[0] {
			t.Errorf("%s: cf.db.up %q, %v; want %q", node, got, err, want[0])
		}
		if got, err := value(node, "cf.db.down"); err != nil || got != want[1] {
			t.Errorf("%s: cf.db.down %q, %v; want %q", node, got, err, want[1])
		}
	}
	// One database by name still works as before.
	if got, err := value("pgdown", "cf.db.up[mariadb]"); err != nil || got != "1" {
		t.Errorf("cf.db.up[mariadb] next to a PostgreSQL that is down: %q, %v", got, err)
	}
	// A node that measures no database, or nothing at all, has no value:
	// neither item guesses that all is well.
	for _, node := range []string{"nodb", "silent"} {
		for _, key := range []string{"cf.db.up", "cf.db.down"} {
			if got, err := value(node, key); err == nil || naReason(err) != "" {
				t.Errorf("%s: %s gives %q, %v", node, key, got, err)
			}
		}
	}
	for _, q := range unknown {
		t.Errorf("query the test does not know: %s", q)
	}
}
