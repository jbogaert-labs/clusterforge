package updates

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSelfClusterLast (HA 6/12, punt 4): het cluster van ClusterForge zelf
// gaat nooit samen met andere clusters en begint pas als er geen andere
// update meer loopt.
func TestSelfClusterLast(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(q, log)
	runner := jobs.NewRunner(pool, ev, log)
	s := NewService(pool, ev, runner, nil)
	s.SelfCluster = "cf"
	mk := func(slug string) store.Cluster {
		c, err := q.CreateCluster(ctx, store.CreateClusterParams{Slug: slug, Name: strings.ToUpper(slug), Type: "generic", Environment: store.EnvironmentProd, Tags: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	web, cf := mk("web"), mk("cf")
	node := func(c store.Cluster, host string) Node {
		return Node{NodeID: uuid.New(), Hostname: host, ClusterID: &c.ID, ClusterName: c.Name, ClusterSlug: c.Slug, Online: true, Supported: true}
	}
	req := Request{Apt: &Apt{}}

	// Samen gekozen: web start, ClusterForge zelf niet.
	started, skipped, err := s.Start(ctx, events.System(), req, []Node{node(web, "web01"), node(web, "web02"), node(cf, "cf01"), node(cf, "cf02")})
	if err != nil || len(started) != 1 || *started[0].ClusterID != web.ID {
		t.Fatalf("samen: %+v %v %v", started, skipped, err)
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "als laatste") {
		t.Fatalf("overgeslagen: %v", skipped)
	}
	// Alleen ClusterForge zelf, terwijl web nog loopt: wachten.
	_, _, err = s.Start(ctx, events.System(), req, []Node{node(cf, "cf01"), node(cf, "cf02")})
	var ce *ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "andere update") {
		t.Fatalf("terwijl web loopt: %v", err)
	}
	// Web klaar: nu mag het.
	if _, err := pool.Exec(ctx, "UPDATE jobs SET status = 'succeeded', finished_at = now() WHERE id = $1", started[0].ID); err != nil {
		t.Fatal(err)
	}
	started, _, err = s.Start(ctx, events.System(), req, []Node{node(cf, "cf01"), node(cf, "cf02")})
	if err != nil || len(started) != 1 || *started[0].ClusterID != cf.ID {
		t.Fatalf("daarna: %+v %v", started, err)
	}
}
