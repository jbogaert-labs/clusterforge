package httpapi

import (
	"net/http"
	"testing"
)

func TestCapacityAPI(t *testing.T) {
	_, c := adminClient(t)
	var out struct {
		Weeks int   `json:"weeks"`
		Items []any `json:"items"`
	}
	if s := c.do("GET", "/api/v1/capacity", nil, &out); s != http.StatusOK || out.Weeks != 4 || out.Items == nil {
		t.Fatalf("capaciteit: %d %+v", s, out)
	}
	if s := c.do("PUT", "/api/v1/capacity/settings", map[string]any{"weeks": 60}, nil); s != http.StatusBadRequest {
		t.Fatalf("60 weken: %d", s)
	}
	if s := c.do("PUT", "/api/v1/capacity/settings", map[string]any{"weeks": 8}, &out); s != http.StatusOK || out.Weeks != 8 {
		t.Fatalf("8 weken: %d %+v", s, out)
	}
}
