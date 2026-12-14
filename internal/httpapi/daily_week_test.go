package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestDailyWeek: een certificaat dat binnen een week verloopt, staat in
// het dagoverzicht (backlog 56).
func TestDailyWeek(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if got := e.api.dailyWeek(ctx, time.Now()); len(got) != 0 {
		t.Fatalf("leeg: %v", got)
	}
	var nodeID string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('web-01', 'node') RETURNING id`).Scan(&nodeID); err != nil {
		t.Fatal(err)
	}
	after := time.Now().Add(3*24*time.Hour + time.Hour).UTC().Format(time.RFC3339)
	facts := `{"certificates":[{"path":"/a.pem","subject":"eigen.example.be","dns_names":["eigen.example.be"],"issuer":"Eigen CA","not_after":"` + after + `"}]}`
	if _, err := e.pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, nodeID, facts); err != nil {
		t.Fatal(err)
	}
	got := e.api.dailyWeek(ctx, time.Now())
	if len(got) != 1 || !strings.Contains(got[0], "certificaat verloopt: eigen.example.be (3 dagen)") {
		t.Fatalf("%v", got)
	}
	// Backlog 105: sleutels die binnen een week verlopen; verlopen en
	// verre niet.
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, expires_at) VALUES
		('homepage', '\x01', 'a', now() + interval '2 days 1 hour'), ('lang', '\x02', 'b', now() + interval '30 days'),
		('weg', '\x03', 'c', now() - interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_import_tokens (name, token_hash, expires_at) VALUES ('pentest', '\x04', now() + interval '5 hours')`); err != nil {
		t.Fatal(err)
	}
	got = e.api.dailyWeek(ctx, time.Now())
	if len(got) != 2 || got[1] != "sleutel verloopt: importsleutel pentest (binnen een dag), token homepage (over 2 dagen)" {
		t.Fatalf("sleutels: %q", got)
	}
}
