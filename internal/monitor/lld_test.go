package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestFillLLDKey(t *testing.T) {
	m := map[string]string{"{#FS}": "/srv,a", "{#N}": "eth0", "{#Q}": `say "hi"`}
	cases := map[string]string{
		"vfs.fs.size[{#FS},pused]": `vfs.fs.size["/srv,a",pused]`,
		"net.if.in[{#N}]":          "net.if.in[eth0]",
		`app["{#Q}"]`:              `app["say \"hi\""]`,
		`last(/T/vfs.fs.size[{#FS},pused])>{$MAX:"{#N}"}`: `last(/T/vfs.fs.size["/srv,a",pused])>{$MAX:"eth0"}`,
		"x[{#MISSING}]": "x[{#MISSING}]",
	}
	for in, want := range cases {
		if got := fillLLDKey(in, m); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestLLDFilter(t *testing.T) {
	id := func(s string) string { return s }
	row := map[string]string{"{#FSTYPE}": "ext4", "{#FSNAME}": "/boot"}
	cases := []struct {
		f    LLDFilter
		want bool
	}{
		{LLDFilter{EvalType: "AND_OR", Conditions: []LLDCondition{{Macro: "{#FSTYPE}", Value: "@File systems for discovery", Operator: "MATCHES_REGEX"}}}, true},
		{LLDFilter{EvalType: "AND_OR", Conditions: []LLDCondition{
			{Macro: "{#FSTYPE}", Value: "^xfs$", Operator: "MATCHES_REGEX"},
			{Macro: "{#FSTYPE}", Value: "^ext4$", Operator: "MATCHES_REGEX"},
			{Macro: "{#FSNAME}", Value: "^/boot", Operator: "NOT_MATCHES_REGEX"},
		}}, false},
		{LLDFilter{EvalType: "OR", Conditions: []LLDCondition{
			{Macro: "{#FSNAME}", Value: "^/boot", Operator: "NOT_MATCHES_REGEX"},
			{Macro: "{#FSTYPE}", Operator: "EXISTS"},
		}}, true},
		{LLDFilter{EvalType: "FORMULA", Formula: "A and not (B or C)", Conditions: []LLDCondition{
			{Macro: "{#FSTYPE}", Value: "ext", FormulaID: "A"},
			{Macro: "{#FSNAME}", Value: "^/srv", FormulaID: "B"},
			{Macro: "{#NONE}", Operator: "EXISTS", FormulaID: "C"},
		}}, true},
		{LLDFilter{EvalType: "AND_OR", Conditions: []LLDCondition{{Macro: "{#IFNAME}", Value: "@Network interfaces for discovery"}}}, false},
	}
	for i, c := range cases {
		for j := range c.f.Conditions {
			if c.f.Conditions[j].Operator == "" {
				c.f.Conditions[j].Operator = "MATCHES_REGEX"
			}
		}
		got, err := c.f.matches(row, id)
		if err != nil || got != c.want {
			t.Errorf("case %d: got %v %v", i, got, err)
		}
	}
	if _, err := parseFormula("A and"); err == nil {
		t.Error("incomplete formula accepted")
	}
}

func TestParseLLD(t *testing.T) {
	rows, err := parseLLD(`{"data":[{"{#A}":"x","n":{"v":3}}]}`, []MacroPath{{Macro: "{#V}", Path: "$.n.v"}})
	if err != nil || len(rows) != 1 || rows[0]["{#A}"] != "x" || rows[0]["{#V}"] != "3" {
		t.Fatalf("rows %v %v", rows, err)
	}
	if _, err := parseLLD(`{"a":1}`, nil); err == nil {
		t.Fatal("object accepted")
	}
}

// TestDiscovery runs a rule through the agent, makes items and triggers on
// the host, keeps a user item with the same key, and removes what is lost
// after the lifetime.
func TestDiscovery(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('fs-01', 'web') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Linux", Macros: []Macro{{Macro: "{$PUSED.MAX}", Value: "90"}}})
	if err != nil {
		t.Fatal(err)
	}
	four := 4
	rule, err := s.CreateDiscoveryRule(ctx, admin, tpl.ID, DiscoveryRuleInput{
		Key: "vfs.fs.discovery", Name: "File systems", Type: "agent", Lifetime: "1h",
		Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#FSTYPE}", Value: "@File systems for discovery"}}},
		ItemPrototypes: []ItemInput{
			{Key: "vfs.file.exists[{#FSNAME}]", Name: "{#FSNAME}: mounted", Type: "agent", ValueType: "unsigned", Tags: []Tag{{Tag: "fs", Value: "{#FSNAME}"}}},
		},
		TriggerPrototypes: []TriggerInput{
			{Name: "{#FSNAME} gone", Expression: "last(/Linux/vfs.file.exists[{#FSNAME}])=0", Severity: &four},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDiscoveryRule(ctx, admin, tpl.ID, DiscoveryRuleInput{Key: "bad", ItemPrototypes: []ItemInput{{Key: "no.macro"}}}); err == nil {
		t.Fatal("prototype without a macro accepted")
	}
	h, _ := s.CreateHost(ctx, admin, HostInput{Name: "fs-01", Address: "192.0.2.31", Mode: "cf"})
	if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET node_id = $2, kind = 'node' WHERE id = $1`, h.ID, node); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	// A user item on the host with a key the rule will also make.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_items (host_id, key, name, type) VALUES ($1, 'vfs.file.exists[/data]', 'mine', 'agent')`, h.ID); err != nil {
		t.Fatal(err)
	}

	found := `[{"{#FSNAME}":"/","{#FSTYPE}":"ext4"},{"{#FSNAME}":"/a,b","{#FSTYPE}":"xfs"},{"{#FSNAME}":"/data","{#FSTYPE}":"zfs"},{"{#FSNAME}":"/proc","{#FSTYPE}":"proc"}]`
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			if q.Key == "vfs.fs.discovery" {
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: found})
			} else {
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: "1"})
			}
		}
		return res, nil
	})
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	keys := func() map[string]string {
		rows, err := pool.Query(ctx, `SELECT key, name, coalesce(discovered_by::text, ''), lost_at IS NOT NULL FROM mon_items WHERE host_id = $1`, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, n, by string
			var lost bool
			if err := rows.Scan(&k, &n, &by, &lost); err != nil {
				t.Fatal(err)
			}
			v := n
			if by != "" {
				v += " (lld)"
			}
			if lost {
				v += " lost"
			}
			out[k] = v
		}
		return out
	}
	got := keys()
	want := map[string]string{
		"vfs.file.exists[/]":      "/: mounted (lld)",
		`vfs.file.exists["/a,b"]`: "/a,b: mounted (lld)",
		"vfs.file.exists[/data]":  "mine",
	}
	if len(got) != len(want) {
		t.Fatalf("items %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("items %v", got)
		}
	}
	var triggers int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM mon_triggers WHERE host_id = $1 AND discovered_by = $2`, h.ID, rule.ID).Scan(&triggers)
	if triggers != 3 {
		t.Fatalf("triggers %d", triggers)
	}
	st, err := s.HostDiscovery(ctx, h.ID)
	if err != nil || len(st) != 1 || st[0].Entities != 3 || st[0].Items != 2 || st[0].Error != "" {
		t.Fatalf("state %+v %v", st, err)
	}

	// "/" disappears: lost now, gone after the lifetime of an hour.
	found = `[{"{#FSNAME}":"/a,b","{#FSTYPE}":"xfs"}]`
	s.RunDiscoveryNow(h.ID)
	now = now.Add(time.Minute)
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := keys(); got["vfs.file.exists[/]"] != "/: mounted (lld) lost" {
		t.Fatalf("after loss %v", got)
	}
	s.RunDiscoveryNow(h.ID)
	now = now.Add(2 * time.Hour)
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := keys(); len(got) != 2 || got["vfs.file.exists[/]"] != "" {
		t.Fatalf("after lifetime %v", got)
	}
	// Deleting the rule removes what it made.
	if err := s.DeleteDiscoveryRule(ctx, admin, rule.ID); err != nil {
		t.Fatal(err)
	}
	if got := keys(); len(got) != 1 {
		t.Fatalf("after delete %v", got)
	}
}
