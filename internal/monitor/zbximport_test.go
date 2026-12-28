package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/zabbixpacks"
)

// The six template packs that ClusterForge ships for Zabbix import almost
// completely: only discovery rules are left for phase 2.
func TestImportBuiltinPacks(t *testing.T) {
	for _, p := range zabbixpacks.Builtin() {
		x, err := parseExport(p.TemplateYAML)
		if err != nil {
			t.Fatalf("%s: %v", p.Key, err)
		}
		for _, pl := range planImport(x) {
			if pl.report.Items == 0 {
				t.Errorf("%s/%s: no items", p.Key, pl.report.Name)
			}
			for _, sk := range pl.report.Skipped {
				t.Errorf("%s/%s: %s %s skipped: %s", p.Key, pl.report.Name, sk.Kind, sk.Name, sk.Reason)
			}
			t.Logf("%s/%s: %d items, %d triggers, %d macros, %d discovery rules left out",
				p.Key, pl.report.Name, pl.report.Items, pl.report.Triggers, pl.report.Macros, pl.report.Discovery)
		}
	}
}

const sampleExport = `zabbix_export:
  version: '7.0'
  templates:
    - template: 'Web by HTTP'
      name: 'Web by HTTP'
      vendor: { version: '7.0-1' }
      macros:
        - { macro: '{$WEB.PORT}', value: '443' }
      valuemaps:
        - name: up
          mappings: [{ value: '0', newvalue: down }, { value: '1', newvalue: up }]
      items:
        - name: HTTPS
          type: SIMPLE
          key: 'net.tcp.service[https,,{$WEB.PORT}]'
          valuemap: { name: up }
          triggers:
            - name: 'HTTPS down'
              expression: 'max(/Web by HTTP/net.tcp.service[https,,{$WEB.PORT}],#3)=0'
              priority: HIGH
              manual_close: 'YES'
        - name: Raw
          key: web.raw
          value_type: TEXT
        - name: Status
          type: DEPENDENT
          key: web.status
          master_item: { key: web.raw }
          preprocessing:
            - type: JSONPATH
              parameters: ['$.status']
        - name: Orphan
          type: DEPENDENT
          key: web.orphan
          master_item: { key: web.missing }
        - name: Internal
          type: INTERNAL
          key: 'zabbix[host,,items]'
      discovery_rules:
        - name: Pages
          key: web.pages.discovery
  triggers:
    - name: 'Status bad while HTTPS up'
      expression: 'last(/Web by HTTP/web.status)<>"ok" and last(/Web by HTTP/net.tcp.service[https,,{$WEB.PORT}])=1'
      priority: WARNING
      dependencies: [{ name: 'HTTPS down' }]
    - name: 'Cross template'
      expression: 'last(/Other/x)=1 and last(/Web by HTTP/web.status)=1'
`

func TestImport(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	if _, err := s.Import(ctx, admin, ImportInput{Content: "<zabbix_export/>"}); err == nil {
		t.Fatal("XML accepted")
	}
	dry, err := s.Import(ctx, admin, ImportInput{Content: sampleExport, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	r := dry.Templates[0]
	if !dry.DryRun || r.Action != "created" || r.ID != nil || r.Items != 3 || r.Triggers != 2 || r.Discovery != 1 || r.ReadableNow != 1 {
		t.Fatalf("dry run: %+v", r)
	}
	// web.raw is an agent key the ClusterForge agent does not have: it is
	// imported, and listed as not measured with what hangs below it.
	unread := map[string]string{}
	for _, u := range r.Unread {
		unread[u.Kind+" "+u.Name] = u.Reason
	}
	if len(unread) != 3 || !strings.Contains(unread["item web.raw"], "UserParameter") ||
		!strings.Contains(unread["item web.status"], "web.raw") || unread["discovery web.pages.discovery"] == "" || r.ReadableHint == "" {
		t.Fatalf("unread: %+v, hint %q", r.Unread, r.ReadableHint)
	}
	reasons := map[string]string{}
	for _, sk := range r.Skipped {
		reasons[sk.Name] = sk.Reason
	}
	if !strings.Contains(reasons["web.orphan"], "web.missing") || !strings.Contains(reasons["zabbix[host,,items]"], "INTERNAL") || !strings.Contains(reasons["Cross template"], "Other") {
		t.Fatalf("skipped: %+v", r.Skipped)
	}
	if list, _ := s.ListTemplates(ctx); len(list) != 0 {
		t.Fatal("dry run wrote")
	}

	rep, err := s.Import(ctx, admin, ImportInput{Content: sampleExport})
	if err != nil || rep.Templates[0].ID == nil {
		t.Fatalf("import: %+v %v", rep, err)
	}
	d, err := s.GetTemplate(ctx, *rep.Templates[0].ID)
	if err != nil || d.Source != "zabbix" || d.Version != "7.0-1" || len(d.ItemList) != 3 || len(d.TriggerList) != 2 || len(d.ValueMaps) != 1 {
		t.Fatalf("template: %+v %v", d, err)
	}
	for _, tr := range d.TriggerList {
		if tr.Name == "HTTPS down" && (tr.Severity != 4 || !tr.ManualClose) {
			t.Fatalf("HTTPS down: %+v", tr)
		}
		if tr.Name == "Status bad while HTTPS up" && (len(tr.DependsOn) != 1 || tr.Severity != 2) {
			t.Fatalf("dependency: %+v", tr)
		}
	}
	// Again: skipped without replace, replaced with.
	again, _ := s.Import(ctx, admin, ImportInput{Content: sampleExport})
	if again.Templates[0].Action != "skipped" {
		t.Fatalf("again: %+v", again.Templates[0])
	}
	h, _ := s.CreateHost(ctx, admin, HostInput{Name: "web", Address: "192.0.2.5"})
	if _, err := s.CreateLink(ctx, admin, d.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	repl, err := s.Import(ctx, admin, ImportInput{Content: sampleExport, Replace: true})
	if err != nil || repl.Templates[0].Action != "replaced" || *repl.Templates[0].ID != d.ID {
		t.Fatalf("replace: %+v %v", repl, err)
	}
	if hosts, _ := s.ListHosts(ctx); len(hosts) != 1 || len(hosts[0].Templates) != 1 {
		t.Fatalf("link lost on replace: %+v", hosts)
	}
	// A custom template with the same name is never overwritten.
	if _, err := pool.Exec(ctx, `UPDATE mon_templates SET source = 'custom'`); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Import(ctx, admin, ImportInput{Content: sampleExport, Replace: true}); r.Templates[0].Action != "skipped" {
		t.Fatalf("custom overwritten: %+v", r.Templates[0])
	}

	// Test run: no proxy, so the simple item errors; the raw value comes
	// from what ClusterForge already has.
	s.Record(ctx, h.ID, "web.status", time.Now(), "ok", "")
	run, err := s.TestTemplate(ctx, d.ID, h.ID)
	if err != nil || len(run.Items) != 3 || len(run.Triggers) != 2 {
		t.Fatalf("test run: %+v %v", run, err)
	}
	st := map[string]string{}
	for _, it := range run.Items {
		st[it.Key] = it.Status
	}
	if st["web.status"] != "ok" || st["web.raw"] != "later" || st["net.tcp.service[https,,{$WEB.PORT}]"] != "error" {
		t.Fatalf("items: %+v", run.Items)
	}
}
