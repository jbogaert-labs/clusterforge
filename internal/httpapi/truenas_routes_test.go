package httpapi

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/truenas"
)

// Backlog 159: de TrueNAS-routes via de OpenAPI.
func TestTrueNASRoutes(t *testing.T) {
	e, c := adminClient(t)
	e.api.truenas = truenas.NewService(e.pool, events.NewWriter(store.New(e.pool), nil), nil, nil, nil)
	var out struct {
		Items    []any `json:"items"`
		Protocol int   `json:"protocol"`
	}
	if s := c.do("GET", "/api/v1/truenas", nil, &out); s != 200 || out.Items == nil || out.Protocol == 0 {
		t.Fatalf("lijst: %d %+v", s, out)
	}
	if s := c.do("GET", "/api/v1/truenas/geen-uuid/overview", nil, nil); s != 400 {
		t.Fatalf("ongeldige node: %d", s)
	}
	if s := c.do("GET", "/api/v1/truenas/00000000-0000-0000-0000-000000000001/api", nil, nil); s != 400 {
		t.Fatalf("zonder methode: %d", s)
	}
	if s := c.do("GET", "/api/v1/truenas/00000000-0000-0000-0000-000000000001/overview", nil, nil); s != 404 {
		t.Fatalf("onbekende node: %d", s)
	}
}
