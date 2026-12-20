package dbsql

import "testing"

func TestCheckConsole(t *testing.T) {
	for _, tc := range []struct {
		sql    string
		engine string
		write  bool
		ok     bool
	}{
		// Gewone leesqueries.
		{"SELECT 1", "postgresql", false, true},
		{"select * from t where a = 'x;\\! id'", "postgresql", false, true},
		{"WITH x AS (SELECT 1) SELECT * FROM x; SHOW search_path; EXPLAIN SELECT 1", "postgresql", false, true},
		{"(SELECT 1) UNION (SELECT 2)", "postgresql", false, true},
		{"SET search_path TO app, public; SELECT * FROM t", "postgresql", false, true},
		{"SELECT $$ \\! rm $$, E'a\\'b'", "postgresql", false, true},
		{"-- \\! in commentaar\nSELECT 1 /* \\! */", "postgresql", false, true},
		{"SELECT 'lo_export(1)' AS x", "postgresql", false, true},
		{"SELECT * FROM `t` WHERE a = 'it\\'s'; SHOW TABLES; DESCRIBE t", "mariadb", false, true},
		{"SET @x := 1; SELECT @x", "mariadb", false, true},
		{"SELECT id,\n  source\nFROM t", "mariadb", false, true},
		{"USE app; SELECT 1", "mariadb", false, true},
		// Opdrachten van de client: nooit, ook niet met Schrijven.
		{"\\! id", "postgresql", true, false},
		{"SELECT 1;\n\\! id", "postgresql", false, false},
		{"\\copy t to program 'id'", "postgresql", true, false},
		{"SELECT 1 \\g /tmp/x", "postgresql", false, false},
		{"\\! id", "mariadb", true, false},
		{"system id", "mariadb", true, false},
		{"SELECT 1;\nSOURCE /etc/x.sql", "mariadb", true, false},
		{"delimiter //", "mariadb", true, false},
		// Zonder Schrijven: niets dat iets verandert.
		{"DELETE FROM t", "postgresql", false, false},
		{"SELECT 1; DROP TABLE t", "postgresql", false, false},
		{"COPY (SELECT 1) TO PROGRAM 'id'", "postgresql", false, false},
		{"SELECT lo_export(1, '/tmp/x')", "postgresql", false, false},
		{"SELECT pg_terminate_backend(42)", "postgresql", false, false},
		{"SELECT set_config('x', 'y', false)", "postgresql", false, false},
		{"SET default_transaction_read_only = off", "postgresql", false, false},
		{"BEGIN READ WRITE", "postgresql", false, false},
		{"SET SESSION TRANSACTION READ WRITE; DELETE FROM t", "mariadb", false, false},
		{"SELECT * FROM t INTO OUTFILE '/tmp/x'", "mariadb", false, false},
		{"SELECT 1 /*!INTO DUMPFILE '/tmp/x' */", "mariadb", false, false},
		{"/*!DELETE FROM t*/", "mariadb", false, false},
		{"/*!50001 DROP TABLE t */", "mariadb", false, false},
		{"SELECT 1 /*!50001 , 2 */", "mariadb", false, true},
		{"SET GLOBAL read_only = 0", "mariadb", false, false},
		// Met Schrijven mag SQL die iets verandert.
		{"DELETE FROM t WHERE id = 1", "postgresql", true, true},
		{"UPDATE t SET a = 1; INSERT INTO t VALUES (2)", "mariadb", true, true},
	} {
		err := CheckConsole(tc.sql, tc.engine, tc.write)
		if (err == nil) != tc.ok {
			t.Errorf("CheckConsole(%q, %s, write=%v) = %v, verwacht ok=%v", tc.sql, tc.engine, tc.write, err, tc.ok)
		}
	}
}
