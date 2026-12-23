package selfhost

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/migrations"
)

// oldSchema is the migration the dump of an older version is at.
const oldSchema = 257

// restoreEnv is a database at an older version with one recognisable row, a
// dump of it, and the database updated to the latest version after that.
type restoreEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	url  string
	dump string
	dir  string
	// latest is the newest migration.
	latest int64
}

func newRestoreEnv(t *testing.T) *restoreEnv {
	t.Helper()
	for _, bin := range []string{"psql", "pg_dump", "pg_restore"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin, "is missing")
		}
	}
	e := &restoreEnv{t: t, pool: storetest.DB(t), url: os.Getenv("CF_TEST_DATABASE_URL"), dir: t.TempDir()}
	e.latest = e.version()
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(e.pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, oldSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('before', 'Before', 'generic', 'lab')`); err != nil {
		t.Fatal(err)
	}
	e.dump = filepath.Join(e.dir, "cf.dump")
	if out, err := exec.Command("pg_dump", "-Fc", "-f", e.dump, e.url).CombinedOutput(); err != nil {
		t.Skipf("pg_dump: %v %s", err, out) // a client older than the server
	}
	e.update()
	return e
}

// update migrates to the latest version, as a newer server does.
func (e *restoreEnv) update() {
	e.t.Helper()
	e.pool.Reset()
	if err := store.Migrate(context.Background(), e.pool); err != nil {
		e.t.Fatalf("migrating: %v", err)
	}
	if v := e.version(); v != e.latest {
		e.t.Fatalf("at %d after migrating, want %d", v, e.latest)
	}
}

func (e *restoreEnv) version() (v int64) {
	e.t.Helper()
	e.pool.Reset()
	if err := e.pool.QueryRow(context.Background(), `SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *restoreEnv) restored() {
	e.t.Helper()
	if v := e.version(); v != oldSchema {
		e.t.Fatalf("at %d after the restore, want %d", v, oldSchema)
	}
	var left bool
	if err := e.pool.QueryRow(context.Background(), `SELECT to_regnamespace('clusterforge_voor_terugzetten') IS NOT NULL`).Scan(&left); err != nil || left {
		e.t.Fatalf("the tables put aside are still there (%v)", err)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM clusters WHERE slug = 'before'`).Scan(&n); err != nil || n != 1 {
		e.t.Fatalf("the row of the dump: %d (%v)", n, err)
	}
	// The newer tables are gone, so the server can migrate again.
	e.update()
}

// halfDump is the dump with its end cut off.
func (e *restoreEnv) halfDump() string {
	e.t.Helper()
	b, err := os.ReadFile(e.dump)
	if err != nil {
		e.t.Fatal(err)
	}
	p := filepath.Join(e.dir, "half.dump")
	if err := os.WriteFile(p, b[:len(b)*3/4], 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// shellFuncs gives the named functions of a script.
func shellFuncs(t *testing.T, path string, names ...string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, name := range names {
		m := regexp.MustCompile(`(?ms)^` + name + `\(\) \{(?: [^\n]*\}$|\n.*?^\}$)`).Find(b)
		if m == nil {
			t.Fatalf("%s has no function %s", path, name)
		}
		out.Write(m)
		out.WriteString("\n")
	}
	return out.String()
}

// The way back of an update, in both scripts: the database goes back to the
// dump, twice in a row, and a dump that cannot be read changes nothing.
func TestRestoreScripts(t *testing.T) {
	e := newRestoreEnv(t)
	for name, script := range map[string]string{
		"compose": "compose() { shift 3; c=$1; shift; if [ \"$c\" = psql ]; then psql \"$@\" -d \"$URL\"; else \"$c\" \"$@\"; fi; }\n" +
			shellFuncs(t, "scripts/compose-update.sh", "pgq", "pgin", "aside_sql", "drop_aside_sql", "restore_db"),
		"cluster": "dburl() { echo \"$URL\"; }\n" +
			shellFuncs(t, "../templates/builtin/clusterforge/1.0.0/files/clusterforge-ctl.sh.tmpl", "pgbin", "pg", "aside_sql", "drop_aside_sql", "dump_sql", "restore_db"),
	} {
		// PostgreSQL has room for 6,400 locks by default, shared by all. The
		// restore itself says how many it holds, right before the COMMIT.
		if !strings.Contains(script, "'COMMIT;'") {
			t.Fatalf("%s: no COMMIT", name)
		}
		script = strings.ReplaceAll(script, "'COMMIT;'", "'SELECT 1 / (CASE WHEN count(*) < 5000 THEN 1 ELSE 0 END) FROM pg_locks WHERE pid = pg_backend_pid();' 'COMMIT;'")
		restore := func(dump string) error {
			cmd := exec.Command("sh", "-c", script+"restore_db "+dump)
			cmd.Env = append(os.Environ(), "URL="+e.url)
			out, err := cmd.CombinedOutput()
			t.Logf("%s: %s", name, out)
			return err
		}
		for range 2 {
			if err := restore(e.dump); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			e.restored()
		}
		if err := restore(e.halfDump()); err == nil {
			t.Fatalf("%s: a broken dump counts as restored", name)
		}
		if v := e.version(); v != e.latest {
			t.Fatalf("%s: at %d after a failed restore, want %d", name, v, e.latest)
		}
	}
}

// In a cluster the user is no superuser: it owns its database and tables,
// but not what else is in there.
func TestRestoreAsOrdinaryUser(t *testing.T) {
	e := newRestoreEnv(t)
	ctx := context.Background()
	const name = "cf_restore_user"
	exe := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	drop := func() {
		_, _ = e.pool.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_, _ = e.pool.Exec(ctx, "DROP ROLE IF EXISTS "+name)
	}
	drop()
	t.Cleanup(drop)
	exe("CREATE ROLE " + name + " LOGIN PASSWORD 'x'")
	exe("CREATE DATABASE " + name + " OWNER " + name)
	cfg := e.pool.Config()
	cfg.ConnConfig.User, cfg.ConnConfig.Password, cfg.ConnConfig.Database = name, "x", name
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	url := fmt.Sprintf("postgres://%s:x@%s:%d/%s?sslmode=disable", name, cfg.ConnConfig.Host, cfg.ConnConfig.Port, name)
	script := "dburl() { echo \"$URL\"; }\n" +
		shellFuncs(t, "../templates/builtin/clusterforge/1.0.0/files/clusterforge-ctl.sh.tmpl", "pgbin", "pg", "aside_sql", "drop_aside_sql", "dump_sql", "restore_db")
	for round := range 2 { // an empty database, then one with newer tables
		cmd := exec.Command("sh", "-c", script+"restore_db "+e.dump)
		cmd.Env = append(os.Environ(), "URL="+url)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("round %d: %v %s", round, err, out)
		}
		db.Reset()
		var version int64
		var rows int
		if err := db.QueryRow(ctx, `SELECT (SELECT max(version_id) FROM goose_db_version WHERE is_applied),
			(SELECT count(*) FROM clusters WHERE slug = 'before')`).Scan(&version, &rows); err != nil || version != oldSchema || rows != 1 {
			t.Fatalf("round %d: at %d with %d rows (%v)", round, version, rows, err)
		}
		if err := store.Migrate(ctx, db); err != nil {
			t.Fatalf("round %d: migrating: %v", round, err)
		}
	}
}

// The nightly dump of both compose files: one a day, readable, and only the
// newest stay.
func TestNightlyDump(t *testing.T) {
	e := newRestoreEnv(t)
	for _, file := range []string{"../../compose.yaml", "../../deploy/docker-compose.yml"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Services map[string]struct{ Command []string } `yaml:"services"`
		}
		// The other services have commands of other forms.
		_ = yaml.Unmarshal(b, &c)
		if len(c.Services["backup"].Command) != 1 {
			t.Fatalf("%s: no backup command", file)
		}
		dir := t.TempDir()
		for _, day := range []string{"20260101", "20260102", "20260103"} {
			if err := os.WriteFile(filepath.Join(dir, "clusterforge-"+day+"-nightly.dump"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		script := strings.NewReplacer("cd /backups", "cd "+dir, "sleep 1800", "exit 0", "$(date +%H)", "${HOUR}",
			"$(date +%Y%m%d)", "20260104", "pg_dump -Fc", "pg_dump -d '"+e.url+"' -Fc",
			// It waits for the tables of the server; they are here, so waiting is a failure.
			"psql -Atc", "psql -d '"+e.url+"' -Atc", "sleep 20", "exit 1").Replace(strings.ReplaceAll(c.Services["backup"].Command[0], "$$", "$"))
		run := func(hour, keep string) []string {
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = append(os.Environ(), "HOUR="+hour, "KEEP="+keep)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", file, err, out)
			}
			files, _ := filepath.Glob(filepath.Join(dir, "*"))
			for i := range files {
				files[i] = filepath.Base(files[i])
			}
			return files
		}
		if got := run("01", "2"); len(got) != 3 {
			t.Fatalf("%s: before 2 am: %v", file, got)
		}
		if got := run("08", "0"); len(got) != 3 {
			t.Fatalf("%s: switched off: %v", file, got)
		}
		want := "clusterforge-20260103-nightly.dump clusterforge-20260104-nightly.dump"
		for range 2 {
			if got := strings.Join(run("08", "2"), " "); got != want {
				t.Fatalf("%s: %s, want %s", file, got, want)
			}
		}
	}
}

// The commands under Restore in the manual work on a database that was
// updated after the dump, in both languages.
func TestRestoreManual(t *testing.T) {
	e := newRestoreEnv(t)
	c := e.pool.Config().ConnConfig
	bin := filepath.Join(e.dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// docker compose exec -T postgres <command>; the rest does nothing here.
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n[ \"$2\" = exec ] || exit 0\nshift 4\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for file, heading := range map[string]string{"backup.md": "## Restore", "backup.nl.md": "## Terugzetten"} {
		b, err := os.ReadFile("../../docs/" + file)
		if err != nil {
			t.Fatal(err)
		}
		_, text, ok := strings.Cut(string(b), "\n"+heading+"\n")
		if !ok {
			t.Fatalf("%s has no %s", file, heading)
		}
		_, text, _ = strings.Cut(text, "```sh\n")
		text, _, _ = strings.Cut(text, "```")
		text = regexp.MustCompile(`(?m)^(cd|cp) .*$`).ReplaceAllString(text, "")
		text = regexp.MustCompile(`< \S+<[a-z]+>\.dump`).ReplaceAllString(text, "< "+e.dump)
		text = strings.NewReplacer("-U clusterforge", "-U "+c.User, "-d clusterforge", "-d "+c.Database,
			"DATABASE clusterforge OWNER clusterforge", "DATABASE "+c.Database+" OWNER "+c.User,
			"EXISTS clusterforge", "EXISTS "+c.Database).Replace(text)
		cmd := exec.Command("sh", "-ec", text)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "PGHOST="+c.Host, fmt.Sprintf("PGPORT=%d", c.Port), "PGPASSWORD="+c.Password)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s\n%s", file, err, text, out)
		}
		e.restored()
	}
}
