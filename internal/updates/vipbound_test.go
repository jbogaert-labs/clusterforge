package updates

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/health"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestVIPBound: na een failover draaien de worker en de stack alleen op de
// nieuwe VIP-houder; de gate wacht er op de oude houder niet op (bug 13/12).
// Wat hier faalt of herstart, telt wel mee.
func TestVIPBound(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	cl := uuid.New()
	exec(`INSERT INTO clusters (id, slug, name, type, environment) VALUES ($1, 'wger', 'wger', 'keepalived', 'prod')`, cl)
	exec(`INSERT INTO vips (cluster_id, address, interface) VALUES ($1, '192.168.10.50', 'eth0')`, cl)
	node := func(host string, addrs []string, services string) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO nodes (id, hostname, cluster_id) VALUES ($1, $2, $3)`, id, host, cl)
		exec(`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, 68)`, id, "U"+host)
		exec(`INSERT INTO node_status (node_id, heartbeat_at, addresses, services) VALUES ($1, now(), $2, $3)`, id, addrs, services)
		return id
	}
	old := node("wger-02", []string{"192.168.10.52"},
		`{"cf-wger-worker":"inactive","cf-web":"inactive","ssh":"active","cf-kapot":"failed"}`)
	holder := node("wger-01", []string{"192.168.10.51", "192.168.10.50"},
		`{"cf-wger-worker":"active","cf-web":"active","ssh":"active","cf-kapot":"active"}`)

	s := &Service{pool: pool, q: store.New(pool), Gate: health.NewGate(pool), ReadyTimeout: 5 * time.Second, Now: time.Now}
	s.Gate.Poll = 10 * time.Millisecond
	s.Containers = func(_ context.Context, id uuid.UUID) (map[string]string, error) {
		if id == holder {
			return map[string]string{"wger-web-1": "healthy", "wger-db-1": "running", "wger-cache-1": "running"}, nil
		}
		return map[string]string{"wger-db-1": "exited", "wger-cache-1": "restarting", "eigen-1": "running"}, nil
	}
	var log []string
	since := time.Now().Add(-time.Minute)
	svc, cont := s.vipBound(ctx, jobNode{ID: old, Hostname: "wger-02"},
		[]string{"cf-kapot", "cf-web", "cf-wger-worker", "ssh"}, []string{"eigen-1", "wger-cache-1", "wger-db-1", "wger-web-1"},
		since, func(m string) { log = append(log, m) })
	if !slices.Equal(svc, []string{"cf-kapot", "ssh"}) {
		t.Fatalf("diensten %v, log %v", svc, log)
	}
	if !slices.Equal(cont, []string{"eigen-1", "wger-cache-1"}) {
		t.Fatalf("containers %v, log %v", cont, log)
	}

	// Op de VIP-houder zelf blijft alles meetellen.
	svc, cont = s.vipBound(ctx, jobNode{ID: holder, Hostname: "wger-01"}, []string{"cf-web"}, []string{"wger-web-1"}, since, func(string) {})
	if len(svc) != 1 || len(cont) != 1 {
		t.Fatalf("houder: %v %v", svc, cont)
	}
}
