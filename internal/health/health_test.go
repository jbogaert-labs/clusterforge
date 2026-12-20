package health

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestNodeReadyUntracked: een unit die de agent niet volgt, zoals postfix
// op een agent van voor 8/12, laat NodeReady niet hangen (job 40cb78fe);
// een unit die hij wel meldt en die niet active is, wel.
func TestNodeReadyUntracked(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('relay-02') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	beat := func(services string) {
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, services) VALUES ($1, now(), $2)
ON CONFLICT (node_id) DO UPDATE SET heartbeat_at = now(), services = $2`, id, services); err != nil {
			t.Error(err)
		}
	}
	g := NewGate(pool)
	g.Poll = 20 * time.Millisecond
	run := func(services string, want []string) ([]string, error) {
		since := time.Now().Add(-time.Second)
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(60 * time.Millisecond):
					beat(services)
				}
			}
		}()
		defer close(stop)
		var log []string
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		err := g.NodeReady(rctx, id, since, want, func(s string) { log = append(log, s) })
		return log, err
	}
	log, err := run(`{"keepalived":"active","ssh":"active"}`, []string{"postfix", "keepalived"})
	if err != nil || !strings.Contains(strings.Join(log, "\n"), "volgt postfix niet") {
		t.Fatalf("postfix niet gevolgd: %v %v", err, log)
	}
	if _, err := run(`{"keepalived":"activating","postfix":"active"}`, []string{"postfix", "keepalived"}); err == nil {
		t.Fatal("keepalived activating moet blijven wachten")
	}
}

// TestSettledSkipsNodesThatWereAlreadyOffline: an automatic update on a
// cluster with a node that was powered off before the update started must
// not wait for that node until the timeout ("de VIP's hebben geen vaste
// houder: context deadline exceeded"). A node that was online is waited for.
func TestSettledSkipsNodesThatWereAlreadyOffline(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'test') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	node := func(host string, beat time.Duration, addrs string) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ($1, $2) RETURNING id`, host, cluster).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, 68)`, id, "U"+host); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at, addresses) VALUES ($1, now() + $2::interval, $3::text[])`, id, beat.String(), addrs); err != nil {
			t.Fatal(err)
		}
		return id
	}
	node("web-01", 0, "{192.0.2.11,192.0.2.10}")
	node("web-02", -20*time.Minute, "{192.0.2.12}") // powered off long before
	g := NewGate(pool)
	g.Poll = 20 * time.Millisecond
	since := time.Now().Add(-time.Second)

	var log []string
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	snap, err := g.Settled(rctx, cluster, []string{"192.0.2.10"}, since, nil, func(s string) { log = append(log, s) })
	if err != nil {
		t.Fatalf("waited for the offline node: %v %v", err, log)
	}
	if h, ok := snap.Owner("192.0.2.10"); !ok || h.Hostname != "web-01" {
		t.Fatalf("owner %+v", snap.Holders)
	}
	if !strings.Contains(strings.Join(log, "\n"), "web-02") {
		t.Errorf("offline node not mentioned: %v", log)
	}

	// A node that was online just before since is still waited for, and the
	// error says what was missing.
	node("web-03", -30*time.Second, "{192.0.2.13}")
	rctx2, cancel2 := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel2()
	if _, err := g.Settled(rctx2, cluster, []string{"192.0.2.10"}, since, nil, nil); err == nil || !strings.Contains(err.Error(), "web-03") {
		t.Fatalf("want a timeout naming web-03, got %v", err)
	}
}
