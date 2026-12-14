package precopy

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/gitops"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

func TestIsVersionParam(t *testing.T) {
	for name, want := range map[string]bool{
		"version": true, "image": true, "authentik_version": true, "platform_ref": true,
		"vip": false, "memory": false, "versions": false,
	} {
		if got := IsVersionParam(name); got != want {
			t.Errorf("IsVersionParam(%q) = %v, wil %v", name, got, want)
		}
	}
}

func TestChangeOf(t *testing.T) {
	plan := gitops.Plan{Template: gitops.PlanTemplate{Name: "authentik", From: "1.0.0", To: "1.1.0"},
		Params: []gitops.FieldChange{{Field: "template.version"}, {Field: "params.authentik_version"}, {Field: "params.vip"}}}
	ch := ChangeOf(plan, &templates.Template{NoSnapshot: true})
	if ch.FromVersion != "1.0.0" || ch.ToVersion != "1.1.0" || !ch.NoSnapshot {
		t.Fatalf("change = %+v", ch)
	}
	if strings.Join(ch.Params, ",") != "authentik_version,vip" {
		t.Fatalf("params = %v", ch.Params)
	}
}

// fixture maakt een cluster met een PostgreSQL-onderdeel en een nachtelijke
// dump van bytes groot.
func fixture(t *testing.T, bytes int64) (*Service, *pgxpool.Pool, uuid.UUID) {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	var cl, comp uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('ak', 'Authentik', 'generic', 'prod') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO cluster_components (cluster_id, engine, spec, applied_revision) VALUES ($1, 'postgresql', '{}', 1) RETURNING id`, cl).Scan(&comp); err != nil {
		t.Fatal(err)
	}
	if bytes > 0 {
		if _, err := pool.Exec(ctx, `INSERT INTO db_dumps (component_id, cluster_id, hostname, database, file, trigger, status, started_at, raw_bytes)
			VALUES ($1, $2, 'ak1', 'authentik', 'a.sql.zst', 'schedule', 'ok', now() - interval '1 hour', $3)`, comp, cl, bytes); err != nil {
			t.Fatal(err)
		}
	}
	return NewService(pool, slog.New(slog.DiscardHandler)), pool, cl
}

func TestAssess(t *testing.T) {
	ctx := context.Background()
	s, pool, cl := fixture(t, 200<<20)

	// Alleen een andere VIP: geen migratie, snapshot volgt het cluster.
	a, err := s.Assess(ctx, cl, Change{FromVersion: "1.0.0", ToVersion: "1.0.0", Params: []string{"vip"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.Migration || a.Dump || !a.Snapshot || len(a.Databases) != 1 || a.Databases[0].Name != "authentik" {
		t.Fatalf("zonder versie: %+v", a)
	}
	if _, err := pool.Exec(ctx, `UPDATE clusters SET apply_snapshot = false WHERE id = $1`, cl); err != nil {
		t.Fatal(err)
	}
	if a, _ = s.Assess(ctx, cl, Change{FromVersion: "1.0.0", ToVersion: "1.0.0"}); a.Snapshot {
		t.Fatalf("apply_snapshot uit, zonder migratie: %+v", a)
	}

	// Nieuwe versie van de app: migratie, beide vinkjes aan (klein).
	a, err = s.Assess(ctx, cl, Change{FromVersion: "1.0.0", ToVersion: "1.1.0", Params: []string{"authentik_version"}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Migration || !a.Dump || !a.Snapshot || !strings.Contains(a.Reason, "1.1.0") || !strings.Contains(a.Reason, "authentik_version") {
		t.Fatalf("nieuwe versie: %+v", a)
	}
	snap, dump := s.ForApply(func() bool { return true })(ctx, cl, gitops.Plan{Template: gitops.PlanTemplate{From: "1.0.0", To: "1.1.0"}}, nil)
	if snap == nil || !*snap || !dump {
		t.Fatalf("ForApply = %v, %v", snap, dump)
	}
	if snap, dump = s.ForApply(func() bool { return false })(ctx, cl, gitops.Plan{Template: gitops.PlanTemplate{From: "1.0.0", To: "1.1.0"}}, nil); snap != nil || dump {
		t.Fatal("plugin uit moet niets veranderen")
	}

	// Groot: geen dump, wel de snapshot; zonder snapshot een waarschuwing.
	if _, err := pool.Exec(ctx, `UPDATE db_dumps SET raw_bytes = $1`, int64(8)<<30); err != nil {
		t.Fatal(err)
	}
	a, _ = s.Assess(ctx, cl, Change{FromVersion: "1.0.0", ToVersion: "1.1.0", NoSnapshot: true})
	if !a.Migration || a.Dump || !a.Snapshot || !a.Databases[0].Big || len(a.Notes) != 2 {
		t.Fatalf("groot: %+v", a)
	}
}

func TestAssessWithoutDatabase(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var cl uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'lab') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, slog.New(slog.DiscardHandler))
	a, err := s.Assess(ctx, cl, Change{FromVersion: "1.0.0", ToVersion: "2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Migration || a.Dump || len(a.Databases) != 0 {
		t.Fatalf("zonder database: %+v", a)
	}
}

func TestCopiesAndPrune(t *testing.T) {
	ctx := context.Background()
	s, pool, cl := fixture(t, 0)
	var comp, node, old, fresh uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM cluster_components WHERE cluster_id = $1`, cl).Scan(&comp); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ('ak1', $1) RETURNING id`, cl).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO db_dumps (component_id, cluster_id, hostname, database, file, trigger, status, started_at, raw_bytes)
		VALUES ($1, $2, 'ak1', 'authentik', 'pre.sql.zst', 'preupdate', 'ok', now(), 1000),
		       ($1, $2, 'ak1', 'authentik', 'nacht.sql.zst', 'schedule', 'ok', now(), 1000)`, comp, cl); err != nil {
		t.Fatal(err)
	}
	ins := `INSERT INTO update_snapshots (node_id, host_node_id, guest_type, vmid, name, taken_at) VALUES ($1, $1, 'lxc', 101, $2, $3) RETURNING id`
	if err := pool.QueryRow(ctx, ins, node, "cfupd20261120T1000", time.Now().Add(-10*24*time.Hour)).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, ins, node, "cfupd20261208T0400", time.Now().Add(-time.Hour)).Scan(&fresh); err != nil {
		t.Fatal(err)
	}

	list, err := s.Copies(ctx, cl)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, c := range list {
		kinds = append(kinds, c.Kind+":"+c.Name)
		if c.Restore == "" || c.Href == "" {
			t.Errorf("%s zonder terugzetten: %+v", c.Name, c)
		}
	}
	// De nachtelijke dump hoort er niet bij; nieuwste eerst.
	if strings.Join(kinds, ",") != "dump:pre.sql.zst,snapshot:cfupd20261208T0400,snapshot:cfupd20261120T1000" {
		t.Fatalf("kopieën = %v", kinds)
	}

	var deleted []uuid.UUID
	s.DeleteSnapshot = func(_ context.Context, _ events.Actor, _ *uuid.UUID, id uuid.UUID) (store.Job, error) {
		deleted = append(deleted, id)
		return store.Job{}, nil
	}
	n, err := s.Prune(ctx)
	if err != nil || n != 1 || len(deleted) != 1 || deleted[0] != old {
		t.Fatalf("prune = %d, %v, %v (oud %s)", n, err, deleted, old)
	}
}
