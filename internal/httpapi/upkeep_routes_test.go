package httpapi

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/upkeep"
)

// Backlog 156: onderhoud via de OpenAPI, ook met een gecodeerde scope.
func TestUpkeepRoutes(t *testing.T) {
	e, c := adminClient(t)
	if s := c.do("GET", "/api/v1/upkeep", nil, nil); s != 404 {
		t.Fatalf("zonder dienst: %d", s)
	}
	e.api.upkeep = upkeep.NewService(e.pool, events.NewWriter(store.New(e.pool), nil), nil, nil, nil)
	var ov struct {
		Scopes []struct {
			Scope string `json:"scope"`
			Mode  string `json:"mode"`
		} `json:"scopes"`
	}
	if s := c.do("PUT", "/api/v1/upkeep/scopes/env%3Alab", map[string]any{"mode": "off"}, &ov); s != 200 {
		t.Fatalf("instellen: %d", s)
	}
	// De gecodeerde scope komt als env:lab aan (anders 404).
	if len(ov.Scopes) == 0 || ov.Scopes[0].Scope != "env:lab" {
		t.Fatalf("overzicht: %+v", ov.Scopes)
	}
	if s := c.do("PUT", "/api/v1/upkeep/scopes/bestaat-niet", map[string]any{"mode": "off"}, nil); s != 404 {
		t.Fatalf("onbekend: %d", s)
	}
	var h struct {
		Results []any `json:"results"`
	}
	if s := c.do("GET", "/api/v1/upkeep/history?limit=5", nil, &h); s != 200 {
		t.Fatalf("geschiedenis: %d", s)
	}
	if s := c.do("GET", "/api/v1/upkeep/history?node=x", nil, nil); s != 400 {
		t.Fatalf("ongeldige node: %d", s)
	}
}
