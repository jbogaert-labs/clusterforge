package httpapi

import (
	"testing"
)

// Backlog 157: de resources-routes via de OpenAPI.
func TestResourceRoutes(t *testing.T) {
	_, c := adminClient(t)
	var st map[string]struct {
		DiskPct int `json:"disk_pct"`
	}
	if s := c.do("GET", "/api/v1/resources/settings", nil, &st); s != 200 || st["prod"].DiskPct != 85 {
		t.Fatalf("drempels: %d %+v", s, st)
	}
	in := map[string]any{"lab": map[string]any{"disk_pct": 80, "disk_days": 14, "swap_pct": 80, "mem_pct": 90, "load_ratio": 1.5}}
	if s := c.do("PUT", "/api/v1/resources/settings", in, &st); s != 200 || st["lab"].DiskPct != 80 {
		t.Fatalf("instellen: %d %+v", s, st)
	}
	var list struct {
		Items []any `json:"items"`
	}
	if s := c.do("GET", "/api/v1/resources?fresh=1", nil, &list); s != 200 {
		t.Fatalf("voorstellen: %d", s)
	}
	if s := c.do("POST", "/api/v1/resources/apply", map[string]any{"id": "bestaat-niet"}, nil); s != 404 {
		t.Fatalf("onbekend voorstel: %d", s)
	}
}
