package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/npmfill"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// TestNPMFill: the trusted proxies of LabBeacon follow the nodes of Nginx
// Proxy Manager. The change is a spec revision that waits for Apply, a
// typed address stays, and without NPM nothing changes.
func TestNPMFill(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	tpl, ok := e.deploy.Templates.Latest("homepage")
	if !ok {
		t.Fatal("no homepage template")
	}
	params, err := tpl.Validate(map[string]any{"vip": "192.0.2.50", "db_vip": "192.0.2.60"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range tpl.Secrets() {
		delete(params, s)
	}
	params["npm_ip"] = "198.51.100.7"
	spec := deploy.Spec{
		Template: deploy.SpecTemplate{Name: tpl.Name, Version: tpl.Version}, Params: params, Secrets: tpl.Secrets(),
		Cluster: templates.ClusterInfo{Name: "Home", Slug: "home", Environment: "prod"},
		Nodes:   []deploy.SpecNode{{NodeID: uuid.New(), Hostname: "home1", Role: "node", Index: 1}},
	}
	raw, _ := json.Marshal(spec)
	var home uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec, spec_revision, applied_revision)
		VALUES ('home', 'Home', 'generic', 'prod', $1, $2, $3, 1, 1) RETURNING id`, tpl.Name, tpl.Version, raw).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO cluster_spec_revisions (cluster_id, revision, spec, source) VALUES ($1, 1, $2, 'ui')`, home, raw); err != nil {
		t.Fatal(err)
	}
	fill := npmfill.New(e.pool, e.deploy.Templates, e.git, slog.Default())
	state := func() (string, int32, int32, string) {
		var ip, src string
		var rev, applied int32
		if err := e.pool.QueryRow(ctx, `SELECT coalesce(c.spec->'params'->>'npm_ip', ''), c.spec_revision, c.applied_revision, r.source
			FROM clusters c JOIN cluster_spec_revisions r ON r.cluster_id = c.id AND r.revision = c.spec_revision WHERE c.id = $1`, home).Scan(&ip, &rev, &applied, &src); err != nil {
			t.Fatal(err)
		}
		return ip, rev, applied, src
	}

	// Without Nginx Proxy Manager: nothing changes.
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ip, rev, _, _ := state(); ip != "198.51.100.7" || rev != 1 {
		t.Fatalf("without NPM: %q revision %d", ip, rev)
	}

	// An NPM cluster with two nodes and a shared address.
	var npm uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, spec) VALUES ('npm', 'NPM', 'generic', 'prod', '{"params":{"vip":"192.0.2.10"}}') RETURNING id`).Scan(&npm); err != nil {
		t.Fatal(err)
	}
	var npm2 uuid.UUID
	for i, ip := range []string{"192.0.2.11", "192.0.2.12"} {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle, cluster_id, primary_ip) VALUES ($1, 'active', $2, $3) RETURNING id`,
			[]string{"npm1", "npm2"}[i], npm, ip).Scan(&id); err != nil {
			t.Fatal(err)
		}
		npm2 = id
	}
	if _, err := e.pool.Exec(ctx, `UPDATE publish_settings SET npm_cluster_id = $1`, npm); err != nil {
		t.Fatal(err)
	}
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	ip, rev, applied, src := state()
	if ip != "198.51.100.7,192.0.2.10,192.0.2.11,192.0.2.12" || rev != 2 || applied != 1 || src != "auto" {
		t.Fatalf("filled: %q revision %d applied %d source %s", ip, rev, applied, src)
	}
	// Again: up to date, no new revision.
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, rev, _, _ := state(); rev != 2 {
		t.Fatalf("second run wrote revision %d", rev)
	}

	// The second node gets another address: the old one goes, the typed
	// one stays.
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET primary_ip = '192.0.2.22' WHERE id = $1`, npm2); err != nil {
		t.Fatal(err)
	}
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ip, rev, _, _ := state(); ip != "198.51.100.7,192.0.2.10,192.0.2.11,192.0.2.22" || rev != 3 {
		t.Fatalf("new address: %q revision %d", ip, rev)
	}

	// Publishing off: nothing changes, not even with a node gone.
	fill.Enabled = func() bool { return false }
	if _, err := e.pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1`, npm2); err != nil {
		t.Fatal(err)
	}
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, rev, _, _ := state(); rev != 3 {
		t.Fatalf("publishing off wrote revision %d", rev)
	}
	// NPM no longer set up: no address known, the list stays.
	fill.Enabled = nil
	if _, err := e.pool.Exec(ctx, `UPDATE publish_settings SET npm_cluster_id = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := fill.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ip, rev, _, _ := state(); rev != 3 || ip != "198.51.100.7,192.0.2.10,192.0.2.11,192.0.2.22" {
		t.Fatalf("without NPM: %q revision %d", ip, rev)
	}
}
