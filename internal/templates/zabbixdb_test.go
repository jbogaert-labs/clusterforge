package templates

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testZabbixDBScript draait zabbix-db.sh met nagebootste mariadb, ip en
// sleep (testronde 30/11, punt 4): een mislukte ALTER USER geeft geen
// crashlus meer maar een nieuwe poging met de melding van MariaDB in de
// log; tabellen zonder gebruikers stoppen met code 2.
func testZabbixDBScript(t *testing.T, script string) {
	t.Helper()
	run := func(t *testing.T, tables string, env ...string) (string, int, string) {
		t.Helper()
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		write := func(name, body string) {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		write("ip", `echo "2: eth0    inet 10.0.30.100/24 brd 10.0.30.255 scope global eth0"`+"\n")
		// De laatste parameter is de SQL.
		write("mariadb", `for q; do :; done
echo "$q" >> "$STATE/sql.log"
case "$q" in
*wsrep_local_state_comment*) printf 'wsrep_local_state_comment\tSynced\n' ;;
*"FROM zabbix.dbversion"*) echo "${DBVERSION:-}" ;;
*"FROM zabbix.users"*) echo "$USERS" ;;
*"FROM zabbix.config"*)
	echo "ERROR 1146 (42S02): Table 'zabbix.config' doesn't exist" >&2
	exit 1 ;;
*"FROM zabbix."*) echo 0 ;;
*information_schema.tables*) echo "$TABLES" ;;
*"ALTER USER"*)
	if [ ! -e "$STATE/altered" ]; then
		touch "$STATE/altered"
		echo "ERROR 1396 (HY000): Operation ALTER USER failed" >&2
		exit 1
	fi ;;
esac
exit 0
`)
		write("systemctl", `[ "${ZABBIX_ACTIVE:-}" = 1 ]`+"\n")
		write("sleep", `n=$(cat "$STATE/sleeps" 2>/dev/null || echo 0)
n=$((n + 1))
echo $n > "$STATE/sleeps"
[ $n -lt 3 ] || kill -TERM $PPID
`)
		path := filepath.Join(dir, "zabbix-db.sh")
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cnf := filepath.Join(dir, "galera.cnf")
		if err := os.WriteFile(cnf, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		users := "1"
		if tables != "" {
			users = "0"
		}
		cmd := exec.Command("sh", path)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "STATE="+dir, "CF_GALERA_CNF="+cnf, "USERS="+users, "TABLES="+tables)
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		sqlLog, _ := os.ReadFile(filepath.Join(dir, "sql.log"))
		return string(out), code, string(sqlLog)
	}

	t.Run("ALTER USER mislukt", func(t *testing.T) {
		out, code, sqlLog := run(t, "")
		if code == 1 || code == 0 {
			t.Fatalf("script stopte zelf met %d (crashlus):\n%s", code, out)
		}
		if !strings.Contains(out, "ERROR 1396") || !strings.Contains(out, "bijwerken mislukt") {
			t.Errorf("melding van MariaDB ontbreekt:\n%s", out)
		}
		if n := strings.Count(sqlLog, "ALTER USER 'zabbix'@'10.0.30.11'"); n != 2 {
			t.Errorf("ALTER USER %d keer, wil 2 (opnieuw na een minuut):\n%s", n, sqlLog)
		}
	})
	t.Run("tabellen zonder gebruikers", func(t *testing.T) {
		out, code, _ := run(t, "5")
		if code != 2 || !strings.Contains(out, "al 5 tabellen") || !strings.Contains(out, "Verwijder de database NIET") {
			t.Fatalf("code %d:\n%s", code, out)
		}
	})
	// Bug 13/12: Zabbix 8.0 zonder tabel config, geen rij in users of
	// settings in deze nabootsing: dbversion volstaat, geen crash, de PSK
	// van de proxy's loopt.
	t.Run("Zabbix 8.0 met dbversion", func(t *testing.T) {
		out, code, _ := run(t, "527", "DBVERSION=8000000")
		if code == 2 || code == 1 || !strings.Contains(out, "klaar (dbversion 8000000)") {
			t.Fatalf("code %d:\n%s", code, out)
		}
		if strings.Contains(strings.ToLower(out), "verwijder") {
			t.Errorf("advies om te wissen:\n%s", out)
		}
	})
	t.Run("schema niet herkend maar Zabbix draait", func(t *testing.T) {
		out, code, _ := run(t, "5", "ZABBIX_ACTIVE=1")
		if code == 2 || code == 1 || !strings.Contains(out, "blijft zoals ze is") || !strings.Contains(out, "zijn klaar") {
			t.Fatalf("code %d:\n%s", code, out)
		}
	})
}
