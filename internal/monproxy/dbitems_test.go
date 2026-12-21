package monproxy

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestParseConnString(t *testing.T) {
	for in, want := range map[string]dbTarget{
		"Driver={PostgreSQL Unicode};Server=db1;Port=5433;Database=app": {engine: "postgres", host: "db1", port: "5433", db: "app"},
		"DRIVER=MariaDB;SERVER=db2;DATABASE=zabbix":                     {engine: "mysql", host: "db2", port: "3306", db: "zabbix"},
		"postgres://db3/app?sslmode=disable":                            {engine: "postgres", host: "db3", port: "5432", db: "app"},
		"mysql://db4:3307/x":                                            {engine: "mysql", host: "db4", port: "3307", db: "x"},
	} {
		got, err := parseConnString(in)
		if err != nil || got.engine != want.engine || got.host != want.host || got.port != want.port || got.db != want.db {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "mydsn", "Driver=Oracle;Server=x", "mssql://x/y", "Driver=PostgreSQL;Database=x"} {
		if _, err := parseConnString(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDBQuery(t *testing.T) {
	raw := os.Getenv("CF_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("CF_TEST_DATABASE_URL not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	conn := "postgres://" + u.Host + u.Path
	run := func(key, query string) (string, error) {
		return runCheck(context.Background(), monitor.CheckRequest{Key: key, Timeout: 5,
			Params: map[string]any{"params": query, "username": u.User.Username(), "password": pw, "connstring": conn}})
	}
	if v, err := run("db.odbc.select[count]", "SELECT 41 + 1"); err != nil || v != "42" {
		t.Fatalf("select: %q %v", v, err)
	}
	v, err := run("db.odbc.get[x]", "SELECT 'a' AS name, 1 AS n UNION ALL SELECT 'b', 2")
	var rows []map[string]any
	if err != nil || json.Unmarshal([]byte(v), &rows) != nil || len(rows) != 2 || rows[1]["name"] != "b" {
		t.Fatalf("get: %q %v", v, err)
	}
	v, err = run("db.odbc.discovery[x]", "SELECT 'app' AS dbname")
	if err != nil || v != `[{"{#DBNAME}":"app"}]` {
		t.Fatalf("discovery: %q %v", v, err)
	}
	// The transaction is read-only.
	if _, err := run("db.odbc.select[w]", "CREATE TABLE cf_should_not_exist (x int)"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("write allowed: %v", err)
	}
	// The connection string can also be the third key parameter.
	if v, err := runCheck(context.Background(), monitor.CheckRequest{Key: `db.odbc.select[x,,"` + conn + `"]`, Timeout: 5,
		Params: map[string]any{"params": "SELECT 'ok'", "username": u.User.Username(), "password": pw}}); err != nil || v != "ok" {
		t.Fatalf("key conn: %q %v", v, err)
	}
}
