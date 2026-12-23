package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
)

// patroniNode is a node as the items for Patroni see it.
type patroniNode struct {
	// answer is what GET /patroni gives; down is Patroni that does not
	// answer.
	answer string
	down   bool
	// units are the database units on the node.
	units []UnitInfo
	// receiver is what PostgreSQL says about its WAL receiver.
	receiver    string
	receiverErr error
	asked       []string
}

func (n *patroniNode) reader() *itemReader {
	return &itemReader{now: time.Now,
		patroniGet: func(_ context.Context, path string, _ time.Duration) (int, []byte, error) {
			n.asked = append(n.asked, path)
			if n.down {
				return 0, nil, errors.New("de REST-API van Patroni op http://127.0.0.1:8008 antwoordt niet")
			}
			return 200, []byte(n.answer), nil
		},
		dbUnits: func(context.Context) ([]UnitInfo, error) { return n.units, nil },
		psql: func(_ context.Context, _, query string) ([][]string, error) {
			n.asked = append(n.asked, query)
			if query != dbsql.PGReceiver {
				return nil, errors.New("unexpected query")
			}
			if n.receiverErr != nil {
				return nil, n.receiverErr
			}
			return [][]string{{n.receiver}}, nil
		},
	}
}

func TestItemPatroni(t *testing.T) {
	patroni := []UnitInfo{{Name: "mariadb", Active: "active"}, {Name: "patroni", Active: "active"}}
	n := &patroniNode{units: patroni}
	r := n.reader()
	want := func(what, value string) {
		t.Helper()
		if v := readItem(r, "cf.patroni["+what+"]"); v.Value != value || v.Error != "" || v.NotApplicable {
			t.Errorf("%s: %+v, want %q", what, v, value)
		}
	}
	notApplicable := func(what string) {
		t.Helper()
		if v := readItem(r, "cf.patroni["+what+"]"); !v.NotApplicable {
			t.Errorf("%s should not apply: %+v", what, v)
		}
	}
	fails := func(what string) {
		t.Helper()
		if v := readItem(r, "cf.patroni["+what+"]"); v.Error == "" || v.NotApplicable {
			t.Errorf("%s should be an error: %+v", what, v)
		}
	}
	all := []string{"api", "state", "state.problem", "paused", "pending_restart", "pending_restart.reason", "replication"}

	// A primary that runs: nothing waits, and it receives from nobody.
	n.answer = `{"state":"running","postmaster_start_time":"2026-12-01 08:00:00+00:00","role":"primary","server_version":160004,
		"xlog":{"location":67395656},"timeline":3,"dcs_last_seen":1766500000,"patroni":{"version":"4.0.4","scope":"db","name":"db-01"}}`
	want("api", "1")
	want("state", "running")
	want("state.problem", "")
	want("paused", "0")
	want("pending_restart", "0")
	want("pending_restart.reason", "")
	notApplicable("replication")
	// The old name of the role.
	n.answer = `{"state":"running","role":"master"}`
	notApplicable("replication")
	// Patroni said it is no replica: PostgreSQL is not asked.
	if slices.Contains(n.asked, dbsql.PGReceiver) {
		t.Errorf("PostgreSQL was asked about a primary: %v", n.asked)
	}

	// A paused cluster, and settings that wait for a restart: in the order
	// of their names, with the old and the new value.
	n.answer = `{"state":"running","role":"primary","pause":true,"pending_restart":true,"pending_restart_reason":{
		"shared_buffers":{"old_value":"2GB","new_value":"4GB"},"max_connections":{"old_value":"100","new_value":"300"},
		"wal_level":{"old_value":null,"new_value":"logical"},"max_wal_senders":{"old_value":10,"new_value":20}}}`
	want("paused", "1")
	want("pending_restart", "1")
	want("pending_restart.reason", "max_connections (100 -> 300), max_wal_senders (10 -> 20), shared_buffers (2GB -> 4GB), wal_level (- -> logical)")
	// An older Patroni says that a restart waits, not for which setting.
	n.answer = `{"state":"running","role":"primary","pending_restart":true}`
	want("pending_restart", "1")
	want("pending_restart.reason", "")
	// Many settings: the first eight and how many more.
	var many []string
	for i := range 11 {
		many = append(many, fmt.Sprintf(`"p%02d":{"old_value":"a","new_value":"b"}`, i))
	}
	n.answer = `{"state":"running","role":"primary","pending_restart":true,"pending_restart_reason":{` + strings.Join(many, ",") + `}}`
	if v := readItem(r, "cf.patroni[pending_restart.reason]"); !strings.HasPrefix(v.Value, "p00 (a -> b), p01 (a -> b), ") || !strings.HasSuffix(v.Value, "p07 (a -> b), +3") {
		t.Errorf("many settings: %+v", v)
	}

	// A replica says what it receives; PostgreSQL is not asked then.
	n.asked = nil
	n.answer = `{"state":"running","role":"replica","replication_state":"streaming","timeline":3}`
	want("replication", "streaming")
	n.answer = `{"state":"running","role":"replica","replication_state":"in archive recovery"}`
	want("replication", "in archive recovery")
	n.answer = `{"state":"running","role":"standby_leader","replication_state":"streaming"}`
	want("replication", "streaming")
	if slices.Contains(n.asked, dbsql.PGReceiver) {
		t.Errorf("PostgreSQL was asked although Patroni answered: %v", n.asked)
	}
	// Patroni leaves the state out for a replica that receives nothing,
	// and an older Patroni always does: PostgreSQL knows.
	n.answer = `{"state":"running","role":"replica"}`
	n.receiver = "streaming"
	want("replication", "streaming")
	for _, status := range []string{"none", "waiting", "starting", "stopping"} {
		n.receiver = status
		want("replication", "stopped")
	}
	// Promoted since Patroni answered: no replica any more.
	n.receiver = ""
	notApplicable("replication")
	// PostgreSQL does not say: no value, and no guess.
	n.receiverErr = errors.New("exit status 2: psql: error: connection to server on socket failed")
	fails("replication")
	n.receiverErr = nil

	// A replica that does not run receives nothing; its state says why.
	// What PostgreSQL said last does not count then.
	n.receiver = "streaming"
	for _, state := range []string{"starting", "start failed", "stopped", "creating replica", "crashed", "unknown"} {
		n.answer = `{"state":"` + state + `","role":"replica"}`
		want("state", state)
		want("state.problem", "Patroni: "+state)
		want("api", "1")
		notApplicable("replication")
	}
	// A role in between says nothing about receiving either.
	n.answer = `{"state":"running","role":"demoted"}`
	notApplicable("replication")

	// A parameter the item does not know is refused before Patroni is asked.
	n.asked = nil
	for _, bad := range []string{"cf.patroni", "cf.patroni[]", "cf.patroni[role]", "cf.patroni[State]"} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v", bad, v)
		}
	}
	if len(n.asked) != 0 {
		t.Errorf("asked for an unknown parameter: %v", n.asked)
	}

	// Patroni runs and does not answer: the API item says so, the others
	// have no value.
	n.down = true
	want("api", "0")
	for _, what := range all[1:] {
		fails(what)
	}
	// Its service is stopped: the check of the services reports that, and
	// the items stay out of it.
	for _, state := range []string{"inactive", "failed", "activating"} {
		n.units = []UnitInfo{{Name: "patroni", Active: state}}
		for _, what := range all {
			notApplicable(what)
		}
	}
	n.units = patroni
	// Something else answers on its port: the same.
	n.down, n.answer = false, `<html>not patroni</html>`
	want("api", "0")
	fails("state")
	n.answer = `{"health":"true"}`
	want("api", "0")
	fails("paused")

	// No Patroni on this node: none of the items apply, whatever answers.
	n.units = []UnitInfo{{Name: "mariadb", Active: "active"}, {Name: "postgresql@16-main", Active: "active"}}
	for _, what := range all {
		notApplicable(what)
	}
	n.down = true
	for _, what := range all {
		notApplicable(what)
	}
	// Neither on a node whose agent cannot ask at all.
	r = &itemReader{now: time.Now}
	for _, what := range all {
		notApplicable(what)
	}
}

// pgNode is a node as the items for PostgreSQL see it.
type pgNode struct {
	row   []string
	err   error
	units []UnitInfo
	asked []string
}

func (n *pgNode) reader() *itemReader {
	return &itemReader{now: time.Now,
		dbUnits: func(context.Context) ([]UnitInfo, error) { return n.units, nil },
		psql: func(_ context.Context, db, query string) ([][]string, error) {
			n.asked = append(n.asked, query)
			if db != "" || query != dbsql.PGActivity {
				return nil, errors.New("unexpected query")
			}
			if n.err != nil {
				return nil, n.err
			}
			if n.row == nil {
				return nil, nil
			}
			return [][]string{n.row}, nil
		},
	}
}

func TestItemPostgreSQL(t *testing.T) {
	if !slices.Contains(dbsql.All, dbsql.PGActivity) {
		t.Error("the query of the items is not in the list of fixed queries")
	}
	n := &pgNode{units: []UnitInfo{{Name: "patroni", Active: "active"}}}
	r := n.reader()
	want := func(what, value string) {
		t.Helper()
		if v := readItem(r, "cf.postgresql["+what+"]"); v.Value != value || v.Error != "" || v.NotApplicable {
			t.Errorf("%s: %+v, want %q", what, v, value)
		}
	}
	all := []string{"transaction.age", "transaction.detail", "deadlocks", "xid.pused"}

	// A quiet primary: no open transaction, a tenth of the ids in use.
	n.row = []string{"f", "0", "", "", "", "", "", "0", "3", "214748365"}
	want("transaction.age", "0")
	want("transaction.detail", "")
	want("deadlocks", "3")
	want("xid.pused", "10.00")

	// A session that left its transaction open, over the network.
	n.row = []string{"f", "8040", "shop", "orders", "worker 1", "10.42.0.7", "idle in transaction", "4711", "3", "1073741824"}
	want("transaction.age", "8040")
	want("transaction.detail", "shop@orders (idle in transaction), app worker 1, 10.42.0.7, pid 4711")
	want("xid.pused", "50.00")
	// A query through the socket, from a program without a name.
	n.row = []string{"f", "75", "postgres", "postgres", "", "", "active", "12", "0", "1000"}
	want("transaction.detail", "postgres@postgres (active), pid 12")
	// A prepared transaction has no session, only its name.
	n.row = []string{"f", "90000", "shop", "orders", "tx-42", "", "prepared", "0", "0", "1000"}
	want("transaction.age", "90000")
	want("transaction.detail", "shop@orders (prepared), gid tx-42")
	// A name over several lines stays on one, and a long one is cut.
	n.row = []string{"f", "75", "shop", "orders", "a\n b\tc", "", "active", "12", "0", "1000"}
	want("transaction.detail", "shop@orders (active), app a b c, pid 12")
	n.row[4] = strings.Repeat("x", 400)
	if v := readItem(r, "cf.postgresql[transaction.detail]"); len([]rune(v.Value)) != pgDetailMax+1 || !strings.HasSuffix(v.Value, "…") {
		t.Errorf("long name: %d characters", len([]rune(v.Value)))
	}

	// A replica has the ids of its primary: only the primary reports them.
	n.row = []string{"t", "12", "report", "orders", "psql", "", "active", "99", "1", "1073741824"}
	want("transaction.age", "12")
	want("deadlocks", "1")
	if v := readItem(r, "cf.postgresql[xid.pused]"); !v.NotApplicable {
		t.Errorf("xid.pused on a replica: %+v", v)
	}

	// An answer the agent does not understand is an error, not a zero.
	for _, row := range [][]string{nil, {"f", "0"}, {"f", "x", "", "", "", "", "", "0", "0", "1"}, {"f", "0", "", "", "", "", "", "0", "-1", "1"}} {
		n.row = row
		for _, what := range all {
			if v := readItem(r, "cf.postgresql["+what+"]"); v.Error == "" || v.NotApplicable {
				t.Errorf("row %v, %s: %+v", row, what, v)
			}
		}
	}

	// A parameter the item does not know is refused before the query.
	n.asked = nil
	for _, bad := range []string{"cf.postgresql", "cf.postgresql[]", "cf.postgresql[xid]", "cf.postgresql[Deadlocks]"} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v", bad, v)
		}
	}
	if len(n.asked) != 0 {
		t.Errorf("asked for an unknown parameter: %v", n.asked)
	}

	// PostgreSQL runs and does not answer: an error with the reason.
	n.err = errors.New("exit status 2: psql: error: connection to server on socket \"/var/run/postgresql/.s.PGSQL.5432\" failed")
	for _, units := range [][]UnitInfo{
		{{Name: "patroni", Active: "active"}},
		{{Name: "postgresql", Active: "active"}, {Name: "postgresql@16-main", Active: "active"}},
	} {
		n.units = units
		for _, what := range all {
			if v := readItem(r, "cf.postgresql["+what+"]"); v.NotApplicable || !strings.Contains(v.Error, "PostgreSQL antwoordt niet") || !strings.Contains(v.Error, "connection to server") {
				t.Errorf("units %v, %s: %+v", units, what, v)
			}
		}
	}
	// No PostgreSQL on this node, or its service is stopped: none of the
	// items apply. The check of the services reports a stopped one.
	for _, units := range [][]UnitInfo{nil, {{Name: "mariadb", Active: "active"}}, {{Name: "patroni", Active: "failed"}},
		{{Name: "postgresql", Active: "active"}, {Name: "postgresql@16-main", Active: "failed"}}} {
		n.units = units
		for _, what := range all {
			if v := readItem(r, "cf.postgresql["+what+"]"); !v.NotApplicable {
				t.Errorf("units %v, %s: %+v", units, what, v)
			}
		}
	}
	r = &itemReader{now: time.Now}
	for _, what := range all {
		if v := readItem(r, "cf.postgresql["+what+"]"); !v.NotApplicable {
			t.Errorf("no access, %s: %+v", what, v)
		}
	}
}

// TestItemPostgreSQLReal runs the fixed query against a real PostgreSQL:
// psql with the data from CF_TEST_DATABASE_URL instead of runuser. Other
// tests use the same server, so the oldest transaction may be theirs: the
// test opens one of its own and checks what must hold whoever is oldest.
func TestItemPostgreSQLReal(t *testing.T) {
	raw := os.Getenv("CF_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("CF_TEST_DATABASE_URL niet gezet")
	}
	if _, err := exec.LookPath("psql"); err != nil {
		t.Skip("psql ontbreekt")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := u.User.Password()
	env := append(os.Environ(), "PGHOST="+u.Hostname(), "PGPORT="+u.Port(), "PGUSER="+u.User.Username(), "PGPASSWORD="+pass,
		"PGDATABASE="+strings.TrimPrefix(u.Path, "/"), "PGSSLMODE=disable")
	a := &Agent{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.Exec = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "systemctl":
			return []byte("Id=postgresql@16-main.service\nLoadState=loaded\nActiveState=active\n\n"), nil
		case "runuser":
			cmd := exec.CommandContext(ctx, "psql", args[slices.Index(args, "psql")+1:]...)
			cmd.Env = env
			out, err := cmd.Output()
			if ee, ok := err.(*exec.ExitError); ok {
				err = fmt.Errorf("%w: %s", err, ee.Stderr)
			}
			return out, err
		}
		return nil, errors.New("unexpected command " + name)
	}
	r := &itemReader{now: time.Now, psql: a.psql, dbUnits: a.dbUnits}

	direct := func(query string) string {
		cmd := exec.Command("psql", "-XAtq", "-c", query)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return strings.TrimSpace(string(out))
	}
	// Two sessions that hold a transaction open while the test looks; the
	// older one calls itself a dump, which never counts. Each says its pid,
	// so the test knows its own sessions on a server it shares, and ends
	// them: a backend that sleeps does not notice that its client is gone.
	pids := map[string]string{}
	for _, name := range []string{"pg_dump", "cf-item-test"} {
		app := exec.Command("psql", "-XAtq", "-c", "BEGIN", "-c", "SELECT pg_backend_pid()", "-c", "SELECT pg_sleep(600)")
		app.Env = append(slices.Clone(env), "PGAPPNAME="+name)
		out, err := app.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := app.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(out).ReadString('\n')
		pid := strings.TrimSpace(line)
		t.Cleanup(func() {
			if _, err := strconv.Atoi(pid); err == nil {
				direct("SELECT pg_terminate_backend(" + pid + ")")
			}
			_ = app.Process.Kill()
			_ = app.Wait()
		})
		if _, bad := strconv.Atoi(pid); err != nil || bad != nil {
			t.Fatalf("session %s did not say its pid: %q, %v", name, line, err)
		}
		pids[name] = pid
	}
	// What the query chooses from: the session of the test is in it, the
	// one that calls itself a dump and the session that asks are not.
	if got := direct("SELECT count(*) FILTER (WHERE x.pid = " + pids["cf-item-test"] + "), count(*) FILTER (WHERE x.pid = " + pids["pg_dump"] +
		"), count(*) FILTER (WHERE x.pid = pg_backend_pid()) FROM (" + dbsql.PGOpenTransactions + ") x"); got != "1|0|0" {
		t.Errorf("open transactions of the test, of a dump and of the asker: %s, want 1|0|0", got)
	}
	if got := direct("SELECT count(*) FROM pg_stat_activity WHERE pid = " + pids["pg_dump"] + " AND xact_start IS NOT NULL AND application_name = 'pg_dump'"); got != "1" {
		t.Errorf("the session that calls itself a dump is not open: %s", got)
	}

	shape := regexp.MustCompile(`^\S+@\S+ \([a-z ()]+\)(, .+)?$`)
	deadline := time.Now().Add(30 * time.Second)
	for {
		age := readItem(r, "cf.postgresql[transaction.age]")
		detail := readItem(r, "cf.postgresql[transaction.detail]")
		if age.Error != "" || detail.Error != "" || age.NotApplicable || detail.NotApplicable {
			t.Fatalf("age %+v, detail %+v", age, detail)
		}
		if strings.HasSuffix(detail.Value, ", pid "+pids["pg_dump"]) {
			t.Fatalf("a dump counts as an open transaction: %+v", detail)
		}
		// Once the session of the test is two seconds old, the oldest open
		// transaction is at least that old.
		if n, err := strconv.Atoi(age.Value); err == nil && n >= 2 && shape.MatchString(detail.Value) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no open transaction seen: age %+v, detail %+v", age, detail)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if v := readItem(r, "cf.postgresql[deadlocks]"); v.Error != "" || v.NotApplicable {
		t.Errorf("deadlocks: %+v", v)
	} else if n, err := strconv.Atoi(v.Value); err != nil || n < 0 {
		t.Errorf("deadlocks: %q", v.Value)
	}
	// The server of the tests is a primary.
	if v := readItem(r, "cf.postgresql[xid.pused]"); v.Error != "" || v.NotApplicable {
		t.Errorf("xid.pused: %+v", v)
	} else if f, err := strconv.ParseFloat(v.Value, 64); err != nil || f < 0 || f > 100 {
		t.Errorf("xid.pused: %q", v.Value)
	}
}
