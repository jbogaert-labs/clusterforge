package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/migrations"
)

// Migration 00295 makes the credentials of earlier imports secret.
func TestImportMacrosMigration(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 294); err != nil {
		t.Fatal(err)
	}
	macros := `[
		{"macro": "{$ROLE}", "value": "frontend", "description": "Nagios-variabele _ROLE"},
		{"macro": "{$RO}", "value": "s3cret", "description": "Nagios-variabele _RO"},
		{"macro": "{$DB_PASSWORD}", "value": "x", "description": "Nagios-variabele _DB_PASSWORD"},
		{"macro": "{$HTTP}", "value": "-a bob:x", "description": "Nagios-variabele _HTTP"},
		{"macro": "{$SNMP_COMMUNITY}", "value": "s3cret", "description": "Uit Nagios (check_snmp -C)"},
		{"macro": "{$CF.SNMP.AUTHPASSPHRASE}", "value": "x", "description": "Zabbix SNMP-interface"},
		{"macro": "{$CF.SNMP.PORT}", "value": "161", "description": "Zabbix SNMP-interface"},
		{"macro": "{$OWN_KEY}", "value": "x", "description": "mine"}]`
	var host, tpl uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO mon_hosts (name, kind, address, macros) VALUES ('import-macros', 'device', '192.0.2.71', $1) RETURNING id`, macros).Scan(&host); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO mon_templates (name, source) VALUES ('import-macros', 'nagios') RETURNING id`).Scan(&tpl); err != nil {
		t.Fatal(err)
	}
	for k, d := range map[string]string{"a": "Uit Nagios: check_snmp!s3cret!1.3.6", "b": "Uit Nagios: check_ping", "c": "my own!text"} {
		if _, err := pool.Exec(ctx, `INSERT INTO mon_items (template_id, key, name, type, value_type, description) VALUES ($1, $2, $2, 'simple', 'text', $3)`, tpl, k, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT macros FROM mon_hosts WHERE id = $1`, host).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Macro, Value string
		Secret       bool
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := []bool{false, true, true, true, true, true, false, false}
	if len(got) != len(want) {
		t.Fatalf("macros: %s", raw)
	}
	for i, m := range got {
		if m.Secret != want[i] || m.Value == "" {
			t.Errorf("%s: secret %v, want %v (value %q)", m.Macro, m.Secret, want[i], m.Value)
		}
	}
	for k, d := range map[string]string{"a": "Uit Nagios: check_snmp", "b": "Uit Nagios: check_ping", "c": "my own!text"} {
		var v string
		if err := pool.QueryRow(ctx, `SELECT description FROM mon_items WHERE template_id = $1 AND key = $2`, tpl, k).Scan(&v); err != nil || v != d {
			t.Errorf("%s: %q, want %q (%v)", k, v, d, err)
		}
	}
}
