package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestAutoBrakes: een gestopte automatische actie staat in de lijst en in
// Wat moet ik doen; weer aanzetten haalt ze weg, een tweede keer is 404.
func TestAutoBrakes(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var node uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('truenas') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO auto_brakes (kind, target_id, target_name, reason) VALUES ('crowdsec.apply', $1, 'truenas', '3 keer op rij mislukt')`, node); err != nil {
		t.Fatal(err)
	}
	var l struct {
		Items []struct {
			Kind, Label, Reason string
			TargetID            string `json:"target_id"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/auto-brakes", nil, &l); s != http.StatusOK || len(l.Items) != 1 || l.Items[0].Label != "CrowdSec toepassen" {
		t.Fatalf("lijst: %d %+v", s, l)
	}
	var a struct {
		Items []struct{ ID, Detail string } `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	found := false
	for _, it := range a.Items {
		if it.ID == "auto-stopped" {
			found = it.Detail == "CrowdSec toepassen op truenas (3 keer op rij mislukt)"
		}
	}
	if !found {
		t.Fatalf("aandacht: %+v", a.Items)
	}
	body := map[string]any{"kind": "crowdsec.apply", "target_id": node}
	if s := c.do("POST", "/api/v1/auto-brakes/resume", body, nil); s != http.StatusNoContent {
		t.Fatalf("weer aan: %d", s)
	}
	if s := c.do("POST", "/api/v1/auto-brakes/resume", body, nil); s != http.StatusNotFound {
		t.Fatalf("tweede keer: %d", s)
	}
}
