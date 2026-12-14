package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/eventseal"
)

// Backlog 75: nakijken via de API en een rode regel bij een gewijzigd event.
func TestAuditIntegrity(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var out struct {
		Last *eventseal.Result `json:"last"`
	}
	if s := c.do("GET", "/api/v1/audit/integrity", nil, &out); s != http.StatusServiceUnavailable {
		t.Fatalf("zonder dienst: %d", s)
	}
	e.api.seal = eventseal.NewService(e.pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if s := c.do("GET", "/api/v1/audit/integrity", nil, &out); s != http.StatusOK || out.Last != nil {
		t.Fatalf("nog niets: %d %+v", s, out.Last)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
		VALUES ($1, 'system', 'node', 'n1', 'node.created', '{}')`, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s := c.do("POST", "/api/v1/audit/integrity", nil, &out); s != http.StatusOK || out.Last == nil || out.Last.Sealed == 0 || len(out.Last.Problems) != 0 {
		t.Fatalf("nakijken: %d %+v", s, out.Last)
	}
	if items := e.api.auditIntegrityAttention(ctx); len(items) != 0 {
		t.Fatalf("in orde: %+v", items)
	}
	for _, q := range []string{
		`ALTER TABLE events DISABLE TRIGGER events_no_update`,
		`UPDATE events SET payload = '{"x": 1}' WHERE subject_id = 'n1'`,
		`ALTER TABLE events ENABLE TRIGGER events_no_update`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if s := c.do("POST", "/api/v1/audit/integrity", nil, &out); s != http.StatusOK || len(out.Last.Problems) != 1 || out.Last.Problems[0].Kind != "changed" {
		t.Fatalf("gewijzigd: %d %+v", s, out.Last)
	}
	if items := e.api.auditIntegrityAttention(ctx); len(items) != 1 || items[0].Id != "audit-integrity" || items[0].Tone != "red" {
		t.Fatalf("aandacht: %+v", items)
	}
	// Backlog 82: een regel die al twee uur op een zegel wacht.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
		VALUES ($1, 'system', 'node', 'n2', 'node.created', '{}')`, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, it := range e.api.auditIntegrityAttention(ctx) {
		ids[it.Id] = true
	}
	if !ids["audit-seal-lag"] || !ids["audit-integrity"] {
		t.Fatalf("achterstand: %v", ids)
	}
}
