package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/agent/agenttest"
	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestSplitStatements(t *testing.T) {
	cases := []struct {
		engine, sql string
		want        []string
		terminated  bool
	}{
		{"mariadb", "SELECT 1", []string{"SELECT 1"}, false},
		{"mariadb", "SELECT 1; SELECT 2;", []string{"SELECT 1", "SELECT 2"}, true},
		{"mariadb", "SELECT 'a;b'; -- c;d\nSELECT `x;y` # e;f", []string{"SELECT 'a;b'", "-- c;d\nSELECT `x;y` # e;f"}, false},
		{"mariadb", "SELECT 'it\\'s;'; ", []string{"SELECT 'it\\'s;'"}, true},
		{"mariadb", "SELECT 1; -- klaar", []string{"SELECT 1"}, true},
		{"mariadb", "/* a; */ SELECT 1 /* b; */;", []string{"/* a; */ SELECT 1 /* b; */"}, true},
		{"postgresql", "SELECT $$a;b$$; SELECT $f$ c; $$ $f$", []string{"SELECT $$a;b$$", "SELECT $f$ c; $$ $f$"}, false},
		{"postgresql", "SELECT 'x\\'; SELECT 2", []string{"SELECT 'x\\'", "SELECT 2"}, false},
		{"postgresql", "SELECT E'x\\';'; SELECT $1", []string{"SELECT E'x\\';'", "SELECT $1"}, false},
		{"postgresql", "/* a /* b; */ c; */ SELECT 1;", []string{"/* a /* b; */ c; */ SELECT 1"}, true},
		{"postgresql", "SELECT \"a;\"\"b\"", []string{"SELECT \"a;\"\"b\""}, false},
		{"postgresql", " ; ;-- niets\n", nil, true},
	}
	for _, c := range cases {
		got, term := dbsql.SplitStatements(c.sql, c.engine)
		if !slices.Equal(got, c.want) || term != c.terminated {
			t.Errorf("%s %q: %q %v, wil %q %v", c.engine, c.sql, got, term, c.want, c.terminated)
		}
	}
}

func queryAgent(t *testing.T) (*agenttest.Host, *Agent) {
	h := pgHost(t, "10.0.20.186", false)
	return h, pgAgent(h)
}

func TestDBQueryMariaRead(t *testing.T) {
	h, a := queryAgent(t)
	var got agenttest.Query
	h.Query = func(q agenttest.Query) agenttest.QueryResult {
		got = q
		one, name, amp := "1", "Morgan", "a<b & \"c\""
		return agenttest.QueryResult{Columns: []string{"id", "naam", "notitie"}, Rows: [][]*string{{&one, &name, nil}, {&one, &amp, &name}}, Affected: -1}
	}
	res := dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{Database: "nextcloud", SQL: "SELECT * FROM oc_users\n"}})
	if res.Error != "" || res.Query == nil {
		t.Fatalf("antwoord %+v", res)
	}
	if got.Write || got.Database != "nextcloud" || got.SQL != "SELECT * FROM oc_users" {
		t.Errorf("query %+v", got)
	}
	q := res.Query
	if !slices.Equal(q.Columns, []string{"id", "naam", "notitie"}) || len(q.Rows) != 2 || q.Rows[0][2] != nil || *q.Rows[1][1] != "a<b & \"c\"" || q.Affected != -1 {
		t.Errorf("resultaat %+v", q)
	}
	// Zonder Write weigert de agent een schrijfquery zelf, nog voor MariaDB.
	res = dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "DELETE FROM t"}})
	if !strings.Contains(res.Error, "zonder Schrijven") {
		t.Errorf("fout %q", res.Error)
	}
	// Opdrachten van de client (shell op de node) nooit, ook niet met Write.
	for _, sql := range []string{"\\! id", "system id", "SELECT 1;\nsource /tmp/x.sql"} {
		res = dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: sql, Write: true}})
		if !strings.Contains(res.Error, "opdrachten van de client") {
			t.Errorf("%q: fout %q", sql, res.Error)
		}
	}
}

func TestDBQueryMariaWrite(t *testing.T) {
	h, a := queryAgent(t)
	h.Query = func(q agenttest.Query) agenttest.QueryResult { return agenttest.QueryResult{Affected: 3} }
	before := h.MariaDB.Galera.Seqno
	res := dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "UPDATE t SET a = 1 -- alles", Write: true}})
	if res.Error != "" || res.Query.Affected != 3 || len(res.Query.Columns) != 0 {
		t.Fatalf("antwoord %+v %+v", res, res.Query)
	}
	if h.MariaDB.Galera.Seqno != before+1 {
		t.Errorf("seqno %d", h.MariaDB.Galera.Seqno)
	}
	stdin := h.Stdins()[len(h.Stdins())-1]
	if strings.Contains(stdin, "READ ONLY") || !strings.Contains(stdin, "-- alles;\nSELECT ROW_COUNT()") {
		t.Errorf("stdin %q", stdin)
	}
}

func TestDBQueryLimits(t *testing.T) {
	h, a := queryAgent(t)
	h.Query = func(q agenttest.Query) agenttest.QueryResult {
		var rows [][]*string
		for range 20 {
			v := strings.Repeat("é", protocol.DBQueryMaxCell)
			rows = append(rows, []*string{&v})
		}
		return agenttest.QueryResult{Columns: []string{"x"}, Rows: rows, Affected: -1}
	}
	res := dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "SELECT x FROM t", MaxRows: 5}})
	q := res.Query
	if res.Error != "" || len(q.Rows) != 5 || !q.Truncated {
		t.Fatalf("antwoord %+v", res)
	}
	if v := *q.Rows[0][0]; len(v) > protocol.DBQueryMaxCell+len("…") || !strings.HasSuffix(v, "é…") {
		t.Errorf("waarde van %d bytes", len(v))
	}
	for _, bad := range []protocol.DBQueryRequest{{SQL: " "}, {SQL: "SELECT 1", Database: "host=10.0.0.1"}, {SQL: "SELECT 1", Database: "-x"}} {
		if res := dbRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &bad}); res.Error == "" {
			t.Errorf("%+v werd aanvaard", bad)
		}
	}
}

func TestDBQueryPostgres(t *testing.T) {
	h, a := queryAgent(t)
	var got agenttest.Query
	h.Query = func(q agenttest.Query) agenttest.QueryResult {
		got = q
		if strings.HasPrefix(q.SQL, "UPDATE") {
			return agenttest.QueryResult{Tag: "UPDATE 2"}
		}
		empty, comma := "", "a,\"b\"\nc"
		return agenttest.QueryResult{Columns: []string{"leeg", "null", "lastig"}, Rows: [][]*string{{&empty, nil, &comma}}}
	}
	res := pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{Database: "app", SQL: "SET search_path = app; SELECT * FROM t;"}})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if got.Write || got.Database != "app" || got.SQL != "SET search_path = app; SELECT * FROM t" {
		t.Errorf("query %+v", got)
	}
	q := res.Query
	if len(q.Rows) != 1 || *q.Rows[0][0] != "" || q.Rows[0][1] != nil || *q.Rows[0][2] != "a,\"b\"\nc" {
		t.Errorf("rijen %+v", q.Rows)
	}
	res = pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "UPDATE t SET a = 1", Write: true}})
	if res.Error != "" || res.Query.Tag != "UPDATE 2" || res.Query.Affected != 2 {
		t.Errorf("antwoord %+v %+v", res, res.Query)
	}
	res = pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "UPDATE t SET a = 1"}})
	if !strings.Contains(res.Error, "zonder Schrijven") {
		t.Errorf("fout %q", res.Error)
	}
	// Een schrijvende CTE komt door de controle; de alleen-lezen sessie
	// van PostgreSQL houdt hem tegen.
	res = pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "WITH x AS (UPDATE t SET a = 1 RETURNING a) SELECT * FROM x"}})
	if !strings.Contains(res.Error, "read-only transaction") || strings.Contains(res.Error, "psql:") {
		t.Errorf("fout %q", res.Error)
	}
	for _, sql := range []string{"\\! id", "COPY (SELECT 1) TO PROGRAM 'id'", "SELECT lo_export(1, '/tmp/x')"} {
		res = pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: sql}})
		if res.Error == "" {
			t.Errorf("%q kwam door", sql)
		}
	}
	// Een replica schrijft niet, ook niet met Write.
	h.Postgres.Recovery = true
	res = pgRequest(t, a, protocol.DBRequest{Op: protocol.DBQuery, Query: &protocol.DBQueryRequest{SQL: "INSERT INTO t VALUES (1)", Write: true}})
	if res.Error == "" {
		t.Error("replica schreef")
	}
}
