package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/agent/agenttest"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type consoleRunT struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Error *struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	} `json:"error"`
	Nodes []struct {
		Hostname string `json:"hostname"`
		State    string `json:"state"`
		Executor bool   `json:"executor"`
		Role     string `json:"role"`
		Position int64  `json:"position"`
	} `json:"nodes"`
	Log []struct {
		Node   string            `json:"node"`
		Level  string            `json:"level"`
		Code   string            `json:"code"`
		Params map[string]string `json:"params"`
		Detail string            `json:"detail"`
	} `json:"log"`
	Results []struct {
		Hostname string      `json:"hostname"`
		Columns  []string    `json:"columns"`
		Rows     [][]*string `json:"rows"`
		Affected int64       `json:"affected"`
		Tag      string      `json:"tag"`
		Error    string      `json:"error"`
	} `json:"results"`
}

// codes zijn de codes in de log van node, in volgorde.
func (v consoleRunT) codes(node string) []string {
	var out []string
	for _, l := range v.Log {
		if l.Node == node {
			out = append(out, l.Code)
		}
	}
	return out
}

func (v consoleRunT) node(name string) (state string, executor bool) {
	for _, n := range v.Nodes {
		if n.Hostname == name {
			return n.State, n.Executor
		}
	}
	return "", false
}

// runConsole start een query en wacht tot hij klaar is.
func runConsole(t *testing.T, c *client, in map[string]any) consoleRunT {
	t.Helper()
	var v consoleRunT
	var ae apiErr
	if s := c.do("POST", "/api/v1/database-console/runs", in, &v); s != http.StatusAccepted {
		c.do("POST", "/api/v1/database-console/runs", in, &ae)
		t.Fatalf("starten: %d %+v", s, ae)
	}
	deadline := time.Now().Add(30 * time.Second)
	for v.State == "running" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		if s := c.do("GET", "/api/v1/database-console/runs/"+v.ID, nil, &v); s != http.StatusOK {
			t.Fatalf("run: %d", s)
		}
	}
	return v
}

// TestDatabaseConsoleGalera: Databasebeheer op Nextcloud met MariaDB
// Galera op nc1 tot nc3. De agents spreken af wie uitvoert, lezen kan op
// alle nodes, alleen-lezen weigert te schrijven, en na een schrijfquery
// bevestigen de andere nodes dezelfde transactie.
func TestDatabaseConsoleGalera(t *testing.T) {
	lab := newGaleraLab(t)
	e, c, g := lab.e, lab.c, lab.g
	ctx := context.Background()
	var got []agenttest.Query
	for name, h := range g.hosts {
		h.Locked(func() {
			h.Query = func(q agenttest.Query) agenttest.QueryResult {
				got = append(got, q)
				switch {
				case strings.Contains(q.SQL, "information_schema.COLUMNS"):
					str := func(s string) *string { return &s }
					return agenttest.QueryResult{Columns: []string{"a", "b", "c", "d", "e", "f", "g", "h"}, Rows: [][]*string{
						{str("nextcloud"), str("oc_users"), str("BASE TABLE"), str("uid"), str("varchar(64)"), str("NO"), str("PRI"), str("12")},
						{str("nextcloud"), str("oc_users"), str("BASE TABLE"), str("displayname"), str("varchar(64)"), str("YES"), str(""), str("12")},
						{str("nextcloud"), str("v_actief"), str("VIEW"), str("uid"), str("varchar(64)"), str("NO"), str(""), nil},
					}, Affected: -1}
				case strings.HasPrefix(q.SQL, "UPDATE"):
					return agenttest.QueryResult{Affected: 2}
				}
				host := name
				return agenttest.QueryResult{Columns: []string{"node", "leeg"}, Rows: [][]*string{{&host, nil}}, Affected: -1}
			}
		})
		// Galera: een geslaagde schrijfquery staat meteen op de andere nodes.
		old := g.after(name, h)
		h.SetAfter(func(call string, err error) {
			old(call, err)
			if err != nil || !strings.HasPrefix(call, "mariadb --xml") {
				return
			}
			var seq int64
			h.Locked(func() { seq = h.MariaDB.Galera.Seqno })
			for other, o := range g.hosts {
				if other != name {
					o.Locked(func() { o.MariaDB.Galera.Seqno = max(o.MariaDB.Galera.Seqno, seq) })
				}
			}
		})
	}

	// De lijst met databases.
	var targets []struct {
		ClusterName string `json:"cluster_name"`
		ComponentID string `json:"component_id"`
		Engine      string `json:"engine"`
		Nodes       []struct {
			NodeID   string `json:"node_id"`
			Hostname string `json:"hostname"`
		} `json:"nodes"`
	}
	if s := c.do("GET", "/api/v1/database-console/targets", nil, &targets); s != http.StatusOK || len(targets) != 1 ||
		targets[0].ComponentID != lab.cid || targets[0].Engine != "mariadb" || len(targets[0].Nodes) != 3 {
		t.Fatalf("targets: %d %+v", s, targets)
	}
	base := map[string]any{"cluster_id": lab.cluster.ID, "component_id": lab.cid, "database": "nextcloud"}
	with := func(kv ...any) map[string]any {
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	// Lezen: de agents spreken af dat nc1 uitvoert (Synced, geen VIP).
	v := runConsole(t, c, with("sql", "SELECT * FROM oc_users"))
	if v.State != "done" || len(v.Results) != 1 || v.Results[0].Hostname != "nc1" || *v.Results[0].Rows[0][0] != "nc1" || v.Results[0].Rows[0][1] != nil {
		t.Fatalf("lezen: %+v", v)
	}
	for _, n := range []string{"nc1", "nc2", "nc3"} {
		codes := v.codes(n)
		if !slices.Contains(codes, "state_maria") || !slices.Contains(codes, "agree") {
			t.Errorf("%s: log %v", n, codes)
		}
		if _, exec := v.node(n); exec != (n == "nc1") {
			t.Errorf("%s: uitvoerder %v", n, exec)
		}
	}
	if q := got[len(got)-1]; q.Write || q.Database != "nextcloud" {
		t.Errorf("query: %+v", q)
	}

	// Op alle nodes tegelijk: drie resultaten.
	v = runConsole(t, c, with("sql", "SELECT 1", "target", "all"))
	if v.State != "done" || len(v.Results) != 3 {
		t.Fatalf("alle nodes: %+v", v)
	}
	// Op een gekozen node.
	v = runConsole(t, c, with("sql", "SELECT 1", "target", lab.ids["nc3"]))
	if v.State != "done" || len(v.Results) != 1 || v.Results[0].Hostname != "nc3" {
		t.Fatalf("nc3: %+v", v)
	}

	// Read-only refuses a write before the query starts (the server checks
	// the statement; MariaDB's READ ONLY session stays the second line).
	var ae apiErr
	if s := c.do("POST", "/api/v1/database-console/runs", with("sql", "UPDATE oc_users SET displayname = 'x'"), &ae); s != http.StatusBadRequest || ae.Code != "validation" {
		t.Fatalf("alleen-lezen: %d %+v", s, ae)
	}
	// Alleen-lezen zelf uitzetten kan niet zonder Schrijven.
	if s := c.do("POST", "/api/v1/database-console/runs", with("sql", "SET SESSION TRANSACTION READ WRITE; DELETE FROM t"), &ae); s != http.StatusBadRequest {
		t.Fatalf("read write: %d %+v", s, ae)
	}
	// Schrijven op alle nodes kan niet.
	if s := c.do("POST", "/api/v1/database-console/runs", with("sql", "UPDATE t SET a = 1", "write", true, "target", "all"), nil); s != http.StatusBadRequest {
		t.Fatalf("schrijven op alle nodes: %d", s)
	}

	// Schrijven: nc1 voert uit, nc2 en nc3 bevestigen dezelfde transactie,
	// en het logboek kent de query.
	v = runConsole(t, c, with("sql", "UPDATE oc_users SET displayname = 'Morgan' WHERE uid = 'morgan'", "write", true))
	if v.State != "done" || v.Results[0].Affected != 2 {
		t.Fatalf("schrijven: %+v", v)
	}
	for _, n := range []string{"nc2", "nc3"} {
		if st, _ := v.node(n); st != "confirmed" || !slices.Contains(v.codes(n), "confirmed_seqno") {
			t.Errorf("%s: %s %v", n, st, v.codes(n))
		}
	}
	if !slices.Contains(v.codes("nc1"), "committed") {
		t.Errorf("nc1: %v", v.codes("nc1"))
	}
	var query string
	if err := e.pool.QueryRow(ctx, "SELECT payload->>'query' FROM events WHERE action = 'cluster.database_query' ORDER BY id DESC LIMIT 1").Scan(&query); err != nil ||
		!strings.Contains(query, "displayname = 'Morgan'") {
		t.Fatalf("logboek: %q %v", query, err)
	}

	// Het schema: tabellen en views met hun kolommen.
	var schema struct {
		Tables []struct {
			Name    string `json:"name"`
			View    bool   `json:"view"`
			Rows    int64  `json:"rows"`
			Columns []struct {
				Name     string `json:"name"`
				Key      string `json:"key"`
				Nullable bool   `json:"nullable"`
			} `json:"columns"`
		} `json:"tables"`
	}
	if s := c.do("POST", "/api/v1/database-console/schema", base, &schema); s != http.StatusOK || len(schema.Tables) != 2 {
		t.Fatalf("schema: %d %+v", s, schema)
	}
	if tb := schema.Tables[0]; tb.Name != "oc_users" || tb.View || tb.Rows != 12 || len(tb.Columns) != 2 || tb.Columns[0].Key != "PRI" || !tb.Columns[1].Nullable {
		t.Errorf("oc_users: %+v", tb)
	}
	if tb := schema.Tables[1]; !tb.View || tb.Rows != -1 {
		t.Errorf("view: %+v", tb)
	}

	// Een kijker ziet de lijst, maar voert niets uit.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login kijker: %d", s)
	}
	if s := viewer.do("POST", "/api/v1/database-console/runs", with("sql", "SELECT 1"), nil); s != http.StatusForbidden {
		t.Fatalf("kijker: %d", s)
	}
	if s := viewer.do("GET", "/api/v1/database-console/runs/"+v.ID, nil, nil); s != http.StatusForbidden {
		t.Fatalf("kijker run: %d", s)
	}
}

// TestDatabaseConsolePatroni: bij PostgreSQL voert de primary uit, een
// schrijfquery op een replica kan niet, en na een schrijfquery bevestigen
// de replica's dat ze de WAL hebben afgespeeld.
func TestDatabaseConsolePatroni(t *testing.T) {
	lab := newPatroniHosts(t)
	c, g := lab.c, lab.g
	cid := lab.deploy(t)
	for _, h := range g.hosts {
		h.Locked(func() {
			h.Query = func(q agenttest.Query) agenttest.QueryResult {
				if strings.HasPrefix(q.SQL, "INSERT") {
					return agenttest.QueryResult{Tag: "INSERT 0 1"}
				}
				one := "1"
				return agenttest.QueryResult{Columns: []string{"x"}, Rows: [][]*string{{&one}}}
			}
		})
	}
	g.hosts["nc1"].Locked(func() {
		g.hosts["nc1"].Postgres.Replicas = []agenttest.PGReplica{{Address: "10.0.20.187", State: "streaming", Sync: "async"}, {Address: "10.0.20.188", State: "streaming", Sync: "async"}}
	})
	base := map[string]any{"cluster_id": lab.nc.ID, "component_id": cid}

	v := runConsole(t, c, map[string]any{"cluster_id": base["cluster_id"], "component_id": cid, "sql": "SELECT 1"})
	if v.State != "done" || v.Results[0].Hostname != "nc1" {
		t.Fatalf("lezen: %+v", v)
	}
	if st, _ := v.node("nc2"); st != "agreed" {
		t.Errorf("nc2: %s", st)
	}
	// Schrijven op een replica kan niet.
	v = runConsole(t, c, map[string]any{"cluster_id": base["cluster_id"], "component_id": cid, "sql": "INSERT INTO t VALUES (1)", "write": true, "target": lab.ids["nc2"]})
	if v.State != "failed" || v.Error == nil || v.Error.Code != "chosen_not_writer" {
		t.Fatalf("replica: %+v", v)
	}
	// Schrijven: de primary voert uit, de replica's bevestigen.
	v = runConsole(t, c, map[string]any{"cluster_id": base["cluster_id"], "component_id": cid, "database": "postgres", "sql": "INSERT INTO t VALUES (1)", "write": true})
	if v.State != "done" || v.Results[0].Tag != "INSERT 0 1" || v.Results[0].Affected != 1 {
		t.Fatalf("schrijven: %+v", v)
	}
	for _, n := range []string{"nc2", "nc3"} {
		if st, _ := v.node(n); st != "confirmed" {
			t.Errorf("%s: %s %v", n, st, v.codes(n))
		}
	}
}
