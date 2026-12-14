package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

func TestAttentionSince(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	items := []gen.AttentionItem{{Id: "a"}, {Id: "b"}}
	if err := e.api.attentionSince(ctx, items); err != nil {
		t.Fatal(err)
	}
	if items[0].Since == nil || items[1].Since == nil {
		t.Fatalf("sinds ontbreekt: %+v", items)
	}
	// a staat er al een uur; b verdwijnt.
	if _, err := e.pool.Exec(ctx, `UPDATE attention_seen SET first_seen = now() - interval '1 hour' WHERE id = 'a'`); err != nil {
		t.Fatal(err)
	}
	items = []gen.AttentionItem{{Id: "a"}, {Id: "a"}}
	if err := e.api.attentionSince(ctx, items); err != nil {
		t.Fatal(err)
	}
	if items[0].Since == nil || items[1].Since == nil || time.Since(*items[0].Since) < 50*time.Minute || !items[0].Since.Equal(*items[1].Since) {
		t.Fatalf("a: %+v", items)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM attention_seen WHERE id = 'b' OR (id = 'a' AND first_seen < now() - interval '50 minutes')`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("b vergeten, a behouden: %d %v", n, err)
	}
}
