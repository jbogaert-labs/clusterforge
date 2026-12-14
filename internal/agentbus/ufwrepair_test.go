package agentbus

import (
	"context"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestUFWRepairEvent (incident 9/12): één event per herstel-ID, ook over
// een herstart van de server heen.
func TestUFWRepairEvent(t *testing.T) {
	b, node := testBus(t)
	ctx := context.Background()
	count := func(action string) int {
		var n int
		if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	r := &protocol.UFWRepair{ID: "1", At: time.Now(), Reason: "ufw.service is gefaald", Open: true, Missing: []string{"xt_comment"}, Error: "line 2 failed"}
	for range 3 {
		if err := b.ufwRepairEvent(ctx, node.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	if count(EventUFWRepairFailed) != 1 {
		t.Fatalf("mislukt: %d events", count(EventUFWRepairFailed))
	}
	// Een nieuwe server (leeg geheugen) schrijft het niet opnieuw.
	b.ufw = ufwSeen{}
	if err := b.ufwRepairEvent(ctx, node.ID, r); err != nil || count(EventUFWRepairFailed) != 1 {
		t.Fatalf("na herstart: %v %d", err, count(EventUFWRepairFailed))
	}
	ok := &protocol.UFWRepair{ID: "2", At: time.Now(), Reason: "ufw.service is gefaald", OK: true}
	if err := b.ufwRepairEvent(ctx, node.ID, ok); err != nil || count(EventUFWRepaired) != 1 {
		t.Fatalf("hersteld: %v %d", err, count(EventUFWRepaired))
	}
	var host, missing string
	if err := b.pool.QueryRow(ctx, `SELECT payload->>'hostname', payload->'missing'->>0 FROM events WHERE action = $1`, EventUFWRepairFailed).Scan(&host, &missing); err != nil {
		t.Fatal(err)
	}
	if host != "web-01" || missing != "xt_comment" {
		t.Fatalf("payload: %s %s", host, missing)
	}
}
