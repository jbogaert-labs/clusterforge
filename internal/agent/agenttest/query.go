package agenttest

import (
	"encoding/csv"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
)

// Query is een eigen query van Databasebeheer zoals de agent hem stuurt.
type Query struct {
	Engine   string
	Database string
	SQL      string
	Write    bool
}

// QueryResult is wat de nagespeelde database antwoordt. Err is de fout
// zoals de client hem meldt, zonder ERROR ervoor.
type QueryResult struct {
	Columns  []string
	Rows     [][]*string
	Affected int64
	// Tag is de opdracht van PostgreSQL zonder rijen, zoals UPDATE 3.
	Tag string
	Err string
}

// writeRe herkent een statement dat schrijft, voor de alleen-lezen sessie.
var writeRe = regexp.MustCompile(`(?i)^\s*(insert|update|delete|create|drop|alter|truncate|grant|revoke|replace)\b|\bas\s*\(\s*(insert|update|delete)\b`)

func (h *Host) answer(q Query) QueryResult {
	if h.Query != nil {
		return h.Query(q)
	}
	ok := "ok"
	return QueryResult{Columns: []string{"result"}, Rows: [][]*string{{&ok}}, Affected: -1}
}

// mariaQuery speelt mariadb --xml na met de query van de agent op stdin.
// Een alleen-lezen sessie weigert te schrijven; een geslaagde schrijfquery
// in Galera telt de transactie (Seqno).
func (h *Host) mariaQuery(args []string, stdin string) ([]byte, error) {
	m := h.MariaDB
	if m == nil || m.Down {
		return []byte("ERROR 2002 (HY000): Can't connect to local server through socket '/run/mysqld/mysqld.sock' (2)\n"), errExit1
	}
	q := Query{Engine: "mariadb"}
	for _, a := range args {
		if db, ok := strings.CutPrefix(a, "--database="); ok {
			q.Database = db
		}
	}
	sql, ok := strings.CutPrefix(stdin, "SET SESSION max_statement_time=25; ")
	if !ok {
		return []byte("agenttest: mariadb --xml zonder tijdslimiet\n"), errExit1
	}
	sql, readOnly := strings.CutPrefix(sql, "SET SESSION TRANSACTION READ ONLY; ")
	sql, ok = strings.CutSuffix(sql, "\nSELECT ROW_COUNT() AS cf_affected;\n")
	if !ok {
		return []byte("agenttest: mariadb --xml zonder ROW_COUNT\n"), errExit1
	}
	q.SQL, q.Write = strings.TrimSuffix(sql, ";"), !readOnly
	if g := m.Galera; g != nil && (g.Status != "Primary" || g.State != 4 || !g.Ready) {
		return []byte("ERROR 1047 (08S01) at line 1: WSREP has not yet prepared node for application use\n"), errExit1
	}
	if readOnly && writeRe.MatchString(q.SQL) {
		return []byte("ERROR 1792 (25006) at line 1: Cannot execute statement in a READ ONLY transaction\n"), errExit1
	}
	r := h.answer(q)
	if r.Err != "" {
		return []byte("ERROR " + r.Err + "\n"), errExit1
	}
	if q.Write && m.Galera != nil && writeRe.MatchString(q.SQL) {
		m.Galera.Seqno++
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n\n")
	if len(r.Columns) > 0 {
		writeXMLSet(&b, q.SQL, r.Columns, r.Rows)
	}
	b.WriteString("<?xml version=\"1.0\"?>\n\n")
	affected := fmt.Sprint(r.Affected)
	writeXMLSet(&b, "SELECT ROW_COUNT() AS cf_affected", []string{"cf_affected"}, [][]*string{{&affected}})
	return []byte(b.String()), nil
}

func writeXMLSet(b *strings.Builder, stmt string, cols []string, rows [][]*string) {
	fmt.Fprintf(b, "<resultset statement=\"%s\n\" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\">\n", html.EscapeString(stmt))
	for _, row := range rows {
		b.WriteString("  <row>\n")
		for i, v := range row {
			if v == nil {
				fmt.Fprintf(b, "\t<field name=\"%s\" xsi:nil=\"true\" />\n", html.EscapeString(cols[i]))
				continue
			}
			fmt.Fprintf(b, "\t<field name=\"%s\">%s</field>\n", html.EscapeString(cols[i]), html.EscapeString(*v))
		}
		b.WriteString("  </row>\n")
	}
	b.WriteString("</resultset>\n")
}

// pgQuery speelt runuser -u postgres -- env PGOPTIONS=... psql --csv na.
// Een replica (Recovery) of een alleen-lezen sessie weigert te schrijven.
func (h *Host) pgQuery(args []string, stdin string) ([]byte, error) {
	p := h.Postgres
	if p == nil || p.Down {
		return []byte("psql: error: connection to server on socket \"/var/run/postgresql/.s.PGSQL.5432\" failed: No such file or directory\n"),
			errors.New("exit status 2")
	}
	q := Query{Engine: "postgresql", Write: true}
	for i, a := range args {
		if opts, ok := strings.CutPrefix(a, "PGOPTIONS="); ok && strings.Contains(opts, "default_transaction_read_only=on") {
			q.Write = false
		}
		if a == "-d" && i+1 < len(args) {
			q.Database = args[i+1]
		}
	}
	null := ""
	if i := slices.Index(args, "-P"); i >= 0 {
		null = strings.TrimPrefix(args[i+1], "null=")
	}
	q.SQL = strings.TrimSuffix(strings.ReplaceAll(strings.TrimSuffix(stdin, "\n"), " \\;\n", "; "), ";")
	if writeRe.MatchString(q.SQL) && (!q.Write || p.Recovery) {
		return []byte("psql:<stdin>:1: ERROR:  cannot execute " + strings.ToUpper(strings.Fields(q.SQL)[0]) + " in a read-only transaction\n"), errExit1
	}
	r := h.answer(q)
	if r.Err != "" {
		return []byte("psql:<stdin>:1: ERROR:  " + r.Err + "\n"), errExit1
	}
	if r.Tag != "" {
		return []byte(r.Tag + "\n"), nil
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(r.Columns)
	for _, row := range r.Rows {
		rec := make([]string, len(row))
		for i, v := range row {
			if v == nil {
				rec[i] = null
			} else {
				rec[i] = *v
			}
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return []byte(b.String()), nil
}
