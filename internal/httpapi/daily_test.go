package httpapi

import (
	"context"
	"testing"
)

// TestDailyDigestContent (backlog 19): het dagoverzicht leest wat plat
// ligt, de uitval en mislukte taken van 24 uur en Wat moet ik doen.
func TestDailyDigestContent(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'down')`,
		`INSERT INTO jobs (kind, title, status, finished_at) VALUES ('x', 'x', 'failed', now()), ('x', 'oud', 'failed', now() - interval '2 days')`,
		`INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES ('system', 'cluster', 'c1', 'cluster.status_changed', '{"from":"healthy","to":"down"}'),
			('system', 'cluster', 'c1', 'cluster.status_changed', '{"from":"down","to":"healthy"}')`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	d, err := e.api.dailyDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Down) != 1 || d.WentDown != 1 || d.FailedJobs != 1 || d.AttentionTotal == 0 || len(d.Attention) == 0 {
		t.Fatalf("dagoverzicht: %+v", d)
	}
	for _, a := range d.Attention {
		if a == "Tweestapsverificatie staat uit voor je account" {
			t.Fatal("regel per gebruiker in het dagoverzicht")
		}
	}
}
