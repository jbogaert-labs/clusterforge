package httpapi

import (
	"context"
	"strings"
	"testing"
)

func TestVIPFlapAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cl string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'nginx', 'prod') RETURNING id::text`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	// Vijf wissels het voorbije uur voor .100, drie voor .101 en vier
	// voor .102 maar twee uur geleden.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		SELECT now() - make_interval(mins => i), 'system', 'vip', v.id, $1::uuid, 'vip.owner_changed', jsonb_build_object('address', v.addr)
		FROM (VALUES ('a', '10.0.0.100', 5, 0), ('b', '10.0.0.101', 3, 0), ('c', '10.0.0.102', 4, 120)) v(id, addr, n, off),
		LATERAL generate_series(v.off + 1, v.off + v.n) i`, cl); err != nil {
		t.Fatal(err)
	}
	items := e.api.vipFlapAttention(ctx)
	if len(items) != 1 || items[0].Count != 1 || items[0].Detail != "10.0.0.100 (5 keer, Web)" || items[0].Href != "/clusters/detail?id="+cl {
		t.Fatalf("%+v", items)
	}
}

// Backlog 162: VIP-wissels van 24 uur in Prometheus.
func TestPromVIPChanges(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
		SELECT now() - make_interval(hours => i), 'system', 'vip', v.id, 'vip.owner_changed', jsonb_build_object('address', v.addr)
		FROM (VALUES ('a', '10.0.0.100', 3, 0), ('c', '10.0.0.102', 2, 30)) v(id, addr, n, off),
		LATERAL generate_series(v.off + 1, v.off + v.n) i`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promVIPChanges(ctx, m)
	out := m.b.String()
	if !strings.Contains(out, `clusterforge_vip_owner_changes_24h{address="10.0.0.100",cluster=""} 3`) || strings.Contains(out, "10.0.0.102") {
		t.Fatalf("%s", out)
	}
}
