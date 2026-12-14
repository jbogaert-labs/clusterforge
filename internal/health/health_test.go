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
