package monitor

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestValidKey(t *testing.T) {
	for _, c := range []struct {
		key string
		ok  bool
	}{
		{"agent.ping", true},
		{"vfs.fs.size[/,pfree]", true},
		{`proc.num[,,,"a]b"]`, true},
		{"net.if.in[eth0,bytes]", true},
		{"aiverslag.svc[aiverslag-web]", true},
		{"", false},
		{"bad key", false},
		{"vfs.fs.size[/", false},
		{"x[a]b", false},
		{`x["a]`, false},
	} {
		if err := validKey(c.key); (err == nil) != c.ok {
			t.Errorf("validKey(%q) = %v, want ok=%v", c.key, err, c.ok)
		}
	}
}

func TestItemDefaults(t *testing.T) {
	in := ItemInput{Key: "app.status", Type: "dependent", MasterKey: "app.raw", ValueType: "text"}
	if err := in.normalize(); err != nil {
		t.Fatal(err)
	}
	if in.Delay != "0" || in.Trends != "0" || in.Name != "app.status" {
		t.Errorf("defaults: %+v", in)
	}
	bad := ItemInput{Key: "a.b", Type: "agent", MasterKey: "x"}
	if err := bad.normalize(); err == nil {
		t.Error("master_key on a non-dependent item accepted")
	}
	bad = ItemInput{Key: "a.b", Delay: "5 minutes"}
	if err := bad.normalize(); err == nil {
		t.Error("bad delay accepted")
	}
	ok := ItemInput{Key: "a.b", Delay: "{$AIV.STATUS.INTERVAL}"}
	if err := ok.normalize(); err != nil {
		t.Errorf("macro delay: %v", err)
	}
}

func TestStore(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	actor := events.Actor{}

	var cluster, node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'database', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ('db-01', $1, 'galera') RETURNING id`, cluster).Scan(&node); err != nil {
		t.Fatal(err)
	}

	tpl, err := s.CreateTemplate(ctx, actor, TemplateInput{Name: "Galera", Macros: []Macro{{Macro: "{$GALERA.MIN}", Value: "2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTemplate(ctx, actor, TemplateInput{Name: "Galera"}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate name: %v", err)
	}
	if _, err := s.CreateTemplate(ctx, actor, TemplateInput{Name: "x", Macros: []Macro{{Macro: "GALERA"}}}); err == nil {
		t.Error("bad macro accepted")
	}

	raw, err := s.CreateItem(ctx, actor, tpl.ID, ItemInput{Key: "galera.status", Type: "script", ValueType: "text"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, actor, tpl.ID, ItemInput{Key: "galera.size", Type: "dependent", MasterKey: "galera.missing"}); err == nil {
		t.Error("dependent item with unknown master accepted")
	}
	size, err := s.CreateItem(ctx, actor, tpl.ID, ItemInput{Key: "galera.size", Type: "dependent", MasterKey: "galera.status", ValueType: "unsigned",
		Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{"$.size"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteItem(ctx, actor, raw.ID); err == nil {
		t.Error("master with dependents deleted")
	}
	if _, err := s.UpdateItem(ctx, actor, raw.ID, ItemInput{Key: "galera.renamed", Type: "script", ValueType: "text"}); err == nil {
		t.Error("master key renamed while dependents use it")
	}
	if _, err := s.CreateItem(ctx, actor, tpl.ID, ItemInput{Key: "galera.size"}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate key: %v", err)
	}

	nodata, err := s.CreateTrigger(ctx, actor, tpl.ID, TriggerInput{Name: "No data", Expression: "nodata(/Galera/galera.status,5m)=1", Severity: new(int)})
	if err != nil {
		t.Fatal(err)
	}
	sev := 5
	small, err := s.CreateTrigger(ctx, actor, tpl.ID, TriggerInput{Name: "Cluster too small", Expression: "last(/Galera/galera.size)<{$GALERA.MIN}",
		Severity: &sev, Scope: "cluster", DependsOn: []string{"No data"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTrigger(ctx, actor, tpl.ID, TriggerInput{Name: "y", Expression: "last(/Galera/galera.size)<1", DependsOn: []string{"Nope"}}); err == nil {
		t.Error("dependency on an unknown trigger accepted")
	}
	// Renaming keeps the dependency.
	if _, err := s.UpdateTrigger(ctx, actor, nodata.ID, TriggerInput{Name: "No Galera data", Expression: "nodata(/Galera/galera.status,5m)=1"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTemplate(ctx, tpl.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got Trigger
	for _, tr := range d.TriggerList {
		if tr.ID == small.ID {
			got = tr
		}
	}
	if len(got.DependsOn) != 1 || got.DependsOn[0] != "No Galera data" || got.Scope != "cluster" || got.Severity != 5 {
		t.Errorf("after rename: %+v", got)
	}
	if d.Items != 2 || d.Triggers != 2 || len(d.Macros) != 1 {
		t.Errorf("detail counts: %d items, %d triggers, %d macros", d.Items, d.Triggers, len(d.Macros))
	}
	// Deleting the trigger removes the dependency.
	if err := s.DeleteTrigger(ctx, actor, nodata.ID); err != nil {
		t.Fatal(err)
	}
	d, _ = s.GetTemplate(ctx, tpl.ID)
	if len(d.TriggerList) != 1 || len(d.TriggerList[0].DependsOn) != 0 {
		t.Errorf("dependency left after delete: %+v", d.TriggerList)
	}

	// Hosts: the node appears by itself; a role link applies the template.
	role := "galera"
	if _, err := s.CreateLink(ctx, actor, tpl.ID, LinkInput{Role: &role}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, actor, tpl.ID, LinkInput{Role: &role}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate link: %v", err)
	}
	if _, err := s.CreateLink(ctx, actor, tpl.ID, LinkInput{Role: &role, ClusterID: &cluster}); err == nil {
		t.Error("link with two targets accepted")
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Kind != "node" || hosts[0].ClusterName != "database" || len(hosts[0].Templates) != 1 || hosts[0].Mode != "zabbix" {
		t.Fatalf("hosts: %+v", hosts)
	}
	if err := s.DeleteHost(ctx, actor, hosts[0].ID); !errors.Is(err, ErrBuiltin) {
		t.Errorf("node host deleted: %v", err)
	}
	h, err := s.UpdateHost(ctx, actor, hosts[0].ID, HostInput{Name: "ignored", Mode: "both"})
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "db-01" || h.Mode != "both" {
		t.Errorf("node host update: %+v", h)
	}
	if _, err := s.CreateHost(ctx, actor, HostInput{Name: "switch-1"}); err == nil {
		t.Error("device without address accepted")
	}
	dev, err := s.CreateHost(ctx, actor, HostInput{Name: "switch-1", Address: "switch-1.lan"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHost(ctx, actor, dev.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ListProblems(ctx, true, 0); err != nil {
		t.Fatal(err)
	}
	ts, err := s.ListTemplates(ctx)
	if err != nil || len(ts) != 1 || ts[0].Items != 2 || ts[0].Links != 1 {
		t.Fatalf("list: %+v %v", ts, err)
	}
	_ = size
	if err := s.DeleteTemplate(ctx, actor, tpl.ID); err != nil {
		t.Fatal(err)
	}
}
