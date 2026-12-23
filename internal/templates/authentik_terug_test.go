package templates

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestAuthentikTerugzetten (backlog 292): stoppen op alle nodes, dan de
// dump van vóór de update terug in één transactie; met een andere
// verbinding of een draaiende Authentik weigert het; starten weigert tot
// het recept op de versie van de dump staat.
func TestAuthentikTerugzetten(t *testing.T) {
	url := os.Getenv("CF_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CF_TEST_DATABASE_URL ontbreekt")
	}
	for _, tool := range []string{"psql", "pg_dump", "pg_restore"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " staat niet op deze machine")
		}
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	cfg := admin.Config()
	for _, q := range []string{akn("DROP DATABASE IF EXISTS cf_ak_terug"), akn("DROP ROLE IF EXISTS cf_ak_terug"), akn("CREATE ROLE cf_ak_terug LOGIN PASSWORD 'Wachtwoord123'"), akn("CREATE DATABASE cf_ak_terug OWNER cf_ak_terug")} {
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), akn("DROP DATABASE IF EXISTS cf_ak_terug WITH (FORCE)"))
		_, _ = admin.Exec(context.Background(), akn("DROP ROLE IF EXISTS cf_ak_terug"))
	})
	host := cfg.Host
	if host == "" || strings.HasPrefix(host, "/") {
		host = "127.0.0.1"
	}
	dbURL := fmt.Sprintf(akn("postgres://cf_ak_terug:Wachtwoord123@%s:%d/cf_ak_terug"), host, cfg.Port)
	db, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"CREATE TABLE gebruikers (naam text)", "INSERT INTO gebruikers VALUES ('morgan')"} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	dbEnv := fmt.Sprintf(akn("AUTHENTIK_POSTGRESQL__HOST=%s\nAUTHENTIK_POSTGRESQL__PORT=%d\nAUTHENTIK_POSTGRESQL__NAME=cf_ak_terug\nAUTHENTIK_POSTGRESQL__USER=cf_ak_terug\nAUTHENTIK_POSTGRESQL__PASSWORD=Wachtwoord123\n"), host, cfg.Port)
	tpl, c := akContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newAKNode(t, files["/usr/local/lib/clusterforge/authentik-ctl.sh"], "ak-01", dbEnv)
	// systemctl: cf-authentik is actief zolang $CF_TEST_DIR/actief bestaat.
	write(t, map[string]string{filepath.Join(n.bin, "systemctl"): `#!/bin/sh
echo "systemctl $*" >> "$CF_TEST_DIR/log"
case "$*" in
"is-active --quiet cf-authentik") [ -f "$CF_TEST_DIR/actief" ] ;;
"stop cf-authentik") rm -f "$CF_TEST_DIR/actief" ;;
"start cf-authentik") touch "$CF_TEST_DIR/actief" ;;
*) exit 0 ;;
esac
`, filepath.Join(n.dir, "actief"): "", n.state + "/versie": "2026.2.1\n"})
	version := fmt.Sprint(c.Params["version"])
	mark := func(m string) {
		t.Helper()
		if _, err := admin.Exec(ctx, akn("COMMENT ON DATABASE cf_ak_terug IS '"+m+"'")); err != nil {
			t.Fatal(err)
		}
	}
	mark("cf-authentik key=k ready=1")
	// De dump van vóór de update (2026.2.1 -> de versie van het recept).
	if out, err := n.run(nil, "voor-update"); err != nil || !strings.Contains(out, "back-up klaar") {
		t.Fatalf("voor-update: %v %s", err, out)
	}
	// De "migratie" van de nieuwe versie.
	for _, q := range []string{"ALTER TABLE gebruikers ADD COLUMN mail text", "INSERT INTO gebruikers VALUES ('nieuw', 'x')"} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// Draait hier nog: weigert.
	if out, err := n.run(nil, "terugzetten"); err == nil || !strings.Contains(out, "draait hier nog") {
		t.Fatalf("terugzetten met draaiende Authentik: %v %s", err, out)
	}
	if out, err := n.run(nil, "stoppen"); err != nil {
		t.Fatalf("stoppen: %v %s", err, out)
	}
	// Een andere node is nog verbonden: weigert.
	if out, err := n.run(nil, "terugzetten"); err == nil || !strings.Contains(out, "verbindingen") {
		t.Fatalf("terugzetten met een andere verbinding: %v %s", err, out)
	}
	_ = db.Close(ctx)
	out, err := n.run(nil, "terugzetten")
	if err != nil || !strings.Contains(out, "Zet nu Versie van Authentik op 2026.2.1") {
		t.Fatalf("terugzetten: %v %s", err, out)
	}
	var cnt int
	var hasMail bool
	db2, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close(ctx) }()
	if err := db2.QueryRow(ctx, "SELECT count(*), EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'gebruikers' AND column_name = 'mail') FROM gebruikers").Scan(&cnt, &hasMail); err != nil || cnt != 1 || hasMail {
		t.Fatalf("na terugzetten: %d rijen, mail %v, %v", cnt, hasMail, err)
	}
	_ = db2.Close(ctx)
	var m string
	if err := admin.QueryRow(ctx, akn("SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = 'cf_ak_terug'")).Scan(&m); err != nil || m != "cf-authentik key=k ready=1 terug=2026.2.1" {
		t.Fatalf("markering: %q %v", m, err)
	}
	// Het recept staat nog op de nieuwe versie: starten en up weigeren.
	if out, err := n.run(nil, "starten"); err == nil || !strings.Contains(out, "teruggezet naar Authentik 2026.2.1") || n.exists("actief") {
		t.Fatalf("starten op %s: %v %s", version, err, out)
	}
	if out, err := n.run(nil, "up"); err == nil || !strings.Contains(out, "teruggezet") {
		t.Fatalf("up: %v %s", err, out)
	}
	// Backlog 310: status zegt waarom Authentik niet start.
	if out, _ := n.run(nil, "status"); !strings.Contains(out, "LET OP:     de database is teruggezet naar Authentik 2026.2.1") ||
		!strings.Contains(out, "draait:") || !strings.Contains(out, "van vóór een update") {
		t.Errorf("status na terugzetten:\n%s", out)
	}
	// De stand van vóór het terugzetten is bewaard.
	if out, _ := n.run(nil, "backups"); !strings.Contains(out, "-voor-terugzetten") {
		t.Errorf("backups: %s", out)
	}
	// Een handmatige back-up houdt de vergrendeling; een nieuw image
	// (pull) heft haar op.
	if out, err := n.run(nil, "voor-update"); err != nil {
		t.Fatalf("voor-update: %v %s", err, out)
	}
	if out, err := n.run(nil, "starten"); err == nil {
		t.Fatalf("starten na voor-update: %s", out)
	}
	if out, err := n.run(nil, "pull"); err != nil || !strings.Contains(out, "opgeheven") {
		t.Fatalf("pull: %v %s", err, out)
	}
	if err := admin.QueryRow(ctx, akn("SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = 'cf_ak_terug'")).Scan(&m); err != nil || m != "cf-authentik key=k ready=1" {
		t.Fatalf("markering na voor-update: %q %v", m, err)
	}
	if out, err := n.run(nil, "starten"); err != nil || !n.exists("actief") {
		t.Fatalf("starten: %v %s", err, out)
	}
}

func (n *akNode) exists(p string) bool { _, err := os.Stat(filepath.Join(n.dir, p)); return err == nil }
