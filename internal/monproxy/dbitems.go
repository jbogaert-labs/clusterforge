package monproxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Database items (type odbc): the proxy connects to PostgreSQL or
// MySQL/MariaDB and runs the query of the item (params.params) in a
// read-only transaction, as the database monitor items of Zabbix do. The
// keys are those of Zabbix:
//
//	db.odbc.select[description,<dsn>,<connection string>]  first column of the first row
//	db.odbc.get[description,<dsn>,<connection string>]     all rows as JSON
//	db.odbc.discovery[description,<dsn>,<connection string>] rows as LLD macros
//
// There is no ODBC driver manager in the proxy, so a DSN name alone
// cannot be used: give a connection string, either an ODBC one
// (Driver=PostgreSQL;Server=db;Port=5432;Database=app) or a URL
// (postgres://db:5432/app, mysql://db:3306/app). The user name and
// password come from params.username and params.password.

const (
	maxDBRows  = 1000
	maxDBValue = 64 << 10
)

// dbTarget is a parsed connection.
type dbTarget struct {
	engine         string // postgres or mysql
	host, port, db string
	options        map[string]string
}

// parseConnString reads an ODBC connection string or a URL.
func parseConnString(s string) (dbTarget, error) {
	s = strings.TrimSpace(s)
	t := dbTarget{options: map[string]string{}}
	if s == "" {
		return t, errors.New("geef een verbindingsreeks (Driver=...;Server=...;Database=... of postgres://..., mysql://...); een DSN-naam alleen kan de proxy niet opzoeken")
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return t, fmt.Errorf("verbindingsreeks: %w", shortNetErr(err))
		}
		switch u.Scheme {
		case "postgres", "postgresql":
			t.engine = "postgres"
		case "mysql", "mariadb":
			t.engine = "mysql"
		default:
			return t, fmt.Errorf("databank %q niet ondersteund (postgres of mysql)", u.Scheme)
		}
		t.host, t.port, t.db = u.Hostname(), u.Port(), strings.TrimPrefix(u.Path, "/")
		for k, v := range u.Query() {
			t.options[strings.ToLower(k)] = v[0]
		}
	} else {
		for _, part := range strings.Split(s, ";") {
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			k, v = strings.ToLower(strings.TrimSpace(k)), strings.Trim(strings.TrimSpace(v), "{}")
			switch k {
			case "driver":
				l := strings.ToLower(v)
				switch {
				case strings.Contains(l, "postgres"), strings.Contains(l, "psql"):
					t.engine = "postgres"
				case strings.Contains(l, "mysql"), strings.Contains(l, "maria"):
					t.engine = "mysql"
				default:
					return t, fmt.Errorf("ODBC-driver %q niet ondersteund (PostgreSQL of MySQL/MariaDB)", v)
				}
			case "server", "servername", "host":
				t.host = v
			case "port":
				t.port = v
			case "database", "db":
				t.db = v
			case "sslmode":
				t.options["sslmode"] = v
			}
		}
		if t.engine == "" {
			return t, errors.New("de verbindingsreeks noemt geen Driver (PostgreSQL of MySQL/MariaDB)")
		}
	}
	if t.host == "" {
		return t, errors.New("de verbindingsreeks noemt geen server")
	}
	if t.port == "" {
		t.port = map[string]string{"postgres": "5432", "mysql": "3306"}[t.engine]
	}
	return t, nil
}

// openDB connects and gives a read-only transaction.
func openDB(ctx context.Context, t dbTarget, user, password string, to time.Duration) (*sql.DB, *sql.Tx, error) {
	var db *sql.DB
	switch t.engine {
	case "postgres":
		cfg, err := pgx.ParseConfig("")
		if err != nil {
			return nil, nil, err
		}
		cfg.Host, cfg.User, cfg.Password, cfg.Database = t.host, user, password, t.db
		var port uint64
		if _, err := fmt.Sscan(t.port, &port); err != nil || port == 0 || port > 65535 {
			return nil, nil, fmt.Errorf("ongeldige poort %q", t.port)
		}
		cfg.Port = uint16(port)
		cfg.ConnectTimeout = to
		cfg.RuntimeParams["application_name"] = "clusterforge-monitor"
		if t.options["sslmode"] == "disable" {
			cfg.TLSConfig = nil
		}
		db = stdlib.OpenDB(*cfg)
	case "mysql":
		cfg := mysql.NewConfig()
		cfg.Net, cfg.Addr, cfg.User, cfg.Passwd, cfg.DBName = "tcp", net.JoinHostPort(t.host, t.port), user, password, t.db
		cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = to, to, to
		c, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, nil, err
		}
		db = sql.OpenDB(c)
	}
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, tx, nil
}

// dbQuery runs one database item.
func dbQuery(ctx context.Context, name string, param func(int) string, req monitor.CheckRequest, to time.Duration) (string, error) {
	query := strings.TrimSpace(str(req.Params, "params"))
	if query == "" {
		return "", fmt.Errorf("%s: geen query (params)", name)
	}
	conn := param(2)
	if conn == "" {
		conn = str(req.Params, "connstring")
	}
	t, err := parseConnString(conn)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	db, tx, err := openDB(ctx, t, str(req.Params, "username"), str(req.Params, "password"), to)
	if err != nil {
		return "", err
	}
	defer db.Close()
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	var out []map[string]any
	for rows.Next() && len(out) < maxDBRows {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = dbValue(vals[i])
		}
		if name == "db.odbc.select" {
			v := row[cols[0]]
			if v == nil {
				return "", nil
			}
			return fmt.Sprint(v), nil
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch name {
	case "db.odbc.select":
		return "", errors.New("db.odbc.select: de query gaf geen rijen")
	case "db.odbc.discovery":
		lld := make([]map[string]any, len(out))
		for i, row := range out {
			m := make(map[string]any, len(row))
			for k, v := range row {
				m["{#"+strings.ToUpper(k)+"}"] = v
			}
			lld[i] = m
		}
		b, err := json.Marshal(lld)
		return string(b), err
	}
	if out == nil {
		out = []map[string]any{}
	}
	b, err := json.Marshal(out)
	return string(b), err
}

func dbValue(v any) any {
	switch x := v.(type) {
	case []byte:
		if len(x) > maxDBValue {
			x = x[:maxDBValue]
		}
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case string:
		if len(x) > maxDBValue {
			return x[:maxDBValue]
		}
	}
	return v
}
