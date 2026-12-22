package monitor

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/sealing"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

const canary = "canary-7f3a"

// findPlain looks through every table for text and gives where it is.
func findPlain(t *testing.T, pool *pgxpool.Pool, text string) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tbl := range tables {
		var n int
		// bytea shows as hex in the text of a row.
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+pgx.Identifier{tbl}.Sanitize()+` x
			WHERE strpos(x::text, $1) > 0 OR strpos(x::text, encode(convert_to($1, 'UTF8'), 'hex')) > 0`, text).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			out = append(out, tbl)
		}
	}
	return out
}

// TestSecretsSealed stores every kind of monitoring secret, first plain as
// an older server did and then sealed, and looks for them in all tables.
func TestSecretsSealed(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	t.Cleanup(func() { sealer.Store(nil) })

	macros := []Macro{{Macro: "{$PW}", Value: canary + "-macro", Secret: true}, {Macro: "{$PORT}", Value: "22"}}
	params := func() map[string]any {
		return map[string]any{"params": "uptime", "username": "cf", "password": canary + "-param", "private_key": "{$KEY}"}
	}
	var host, tpl, item, rule, subnet uuid.UUID
	make1 := func(suffix string) {
		t.Helper()
		tp, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "T" + suffix, Macros: macros})
		if err != nil {
			t.Fatal(err)
		}
		it, err := s.CreateItem(ctx, admin, tp.ID, ItemInput{Key: "ssh.run[uptime]", Type: "simple", ValueType: "text", Params: params()})
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.CreateDiscoveryRule(ctx, admin, tp.ID, DiscoveryRuleInput{Key: "ssh.run[disc]", Name: "d", Type: "simple", Params: params(),
			ItemPrototypes: []ItemInput{{Key: "ssh.run[p,{#X}]", Name: "p", Type: "simple", ValueType: "text", Params: params()}}})
		if err != nil {
			t.Fatal(err)
		}
		h, err := s.CreateHost(ctx, admin, HostInput{Name: "h" + suffix, Address: "192.0.2.5", Mode: "cf", Macros: macros})
		if err != nil {
			t.Fatal(err)
		}
		sn, err := s.SaveSubnetRule(ctx, admin, nil, SubnetRuleInput{Name: "s" + suffix, CIDR: "192.0.2.0/24",
			SNMP: &SubnetSNMP{Version: "3", SecName: "u", SecLevel: "authPriv", AuthProto: "SHA1", AuthPass: canary + "-auth", PrivProto: "AES128", PrivPass: canary + "-priv"}})
		if err != nil {
			t.Fatal(err)
		}
		tpl, item, rule, host, subnet = tp.ID, it.ID, r.ID, h.ID, sn.ID
	}
	// check reads everything back through the service.
	check := func() {
		t.Helper()
		h, err := s.host(ctx, host)
		if err != nil || h.Macros[0].Value != canary+"-macro" || h.Macros[1].Value != "22" {
			t.Fatalf("host: %+v %v", h.Macros, err)
		}
		d, err := s.GetTemplate(ctx, tpl)
		if err != nil || d.Macros[0].Value != canary+"-macro" || d.ItemList[0].ID != item || d.ItemList[0].Params["password"] != canary+"-param" ||
			d.ItemList[0].Params["private_key"] != "{$KEY}" {
			t.Fatalf("template: %+v %v", d, err)
		}
		rs, err := s.ListDiscoveryRules(ctx, tpl)
		if err != nil || rs[0].ID != rule || rs[0].Params["password"] != canary+"-param" || rs[0].ItemPrototypes[0].Params["password"] != canary+"-param" {
			t.Fatalf("rule: %+v %v", rs, err)
		}
		sn, err := s.subnetRule(ctx, subnet)
		if err != nil || sn.SNMP.AuthPass != canary+"-auth" || sn.SNMP.PrivPass != canary+"-priv" {
			t.Fatalf("subnet: %+v %v", sn.SNMP, err)
		}
		cfg, err := s.loadConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.templates[tpl].macros[0].Value; got != canary+"-macro" {
			t.Fatalf("engine: %q", got)
		}
	}

	make1("1")
	if _, err := s.senderCA(ctx); err != nil {
		t.Fatal(err)
	}
	if len(findPlain(t, pool, canary)) == 0 || len(findPlain(t, pool, "EC PRIVATE KEY")) == 0 {
		t.Fatal("the search finds nothing")
	}
	check()

	box, err := secrets.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	x := sealing.New(box)
	s.SetSealer(x)
	check() // plain rows still work before the sweep
	x.Sweep(ctx, slog.New(slog.DiscardHandler))
	for _, text := range []string{canary, "PRIVATE KEY"} {
		if where := findPlain(t, pool, text); len(where) > 0 {
			t.Fatalf("%s still open in %v after the sweep", text, where)
		}
	}
	check()
	ca, err := s.senderCA(ctx)
	if err != nil || ca.key == nil {
		t.Fatalf("sender CA: %v", err)
	}

	// Saving with masked secrets, and new rows.
	if _, err := s.UpdateHost(ctx, admin, host, HostInput{Name: "h1", Address: "192.0.2.6", Mode: "cf", Macros: MaskMacros(macros)}); err != nil {
		t.Fatal(err)
	}
	check()
	make1("2")
	check()
	if where := findPlain(t, pool, canary); len(where) > 0 {
		t.Fatalf("new secrets open in %v", where)
	}
	n := 0
	for _, fn := range []func(context.Context) (int, error){s.sweepMacros("mon_hosts"), s.sweepMacros("mon_templates"), s.sweepItems, s.sweepRules, s.sweepSubnets} {
		c, err := fn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n += c
	}
	if n != 0 {
		t.Fatalf("%d rows sealed again", n)
	}

	// Another master key: the stored value stays, it is not lost.
	other, _ := secrets.New(bytes.Repeat([]byte{4}, 32))
	sealer.Store(sealing.New(other))
	h, err := s.host(ctx, host)
	if err != nil || !strings.HasPrefix(h.Macros[0].Value, sealing.Prefix) {
		t.Fatalf("other key: %+v %v", h.Macros, err)
	}
}
