package httpapi

import (
	"context"
	"testing"
)

// Backlog 317/318: taken filteren op soort, bv. alleen Toepassen.
func TestListJobsKind(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, error, finished_at) VALUES
		('cluster.apply', 'Toepassen', 'failed', 'niet gezond op hp-01', now()), ('node.upkeep', 'Onderhoud', 'succeeded', '', now())`); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Items []struct {
			Kind   string `json:"kind"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/jobs?kind=cluster.apply&limit=5", nil, &out); s != 200 {
		t.Fatalf("status %d", s)
	}
	if len(out.Items) != 1 || out.Items[0].Kind != "cluster.apply" || out.Items[0].Status != "failed" {
		t.Fatalf("%+v", out.Items)
	}
	if c.do("GET", "/api/v1/jobs?limit=5", nil, &out); len(out.Items) < 2 {
		t.Fatalf("zonder filter: %+v", out.Items)
	}
}
