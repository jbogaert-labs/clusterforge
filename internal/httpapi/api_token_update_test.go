package httpapi

import (
	"context"
	"net/http"
	"testing"
)

// Backlog 91: naam, scopes en rem wijzigen zonder nieuw geheim.
func TestAPITokenUpdate(t *testing.T) {
	e, c := adminClient(t)
	var m struct {
		Token string `json:"token"`
		Item  struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "scraper", "scopes": []string{"dashboard"}}, &m); s != http.StatusCreated {
		t.Fatalf("maken: %d", s)
	}
	get := func() int {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
		req.Header.Set("Authorization", "Bearer "+m.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if s := get(); s != http.StatusForbidden {
		t.Fatalf("zonder metrics-scope: %d", s)
	}
	path := "/api/v1/api-tokens/" + m.Item.ID
	for _, body := range []map[string]any{{"name": " "}, {"scopes": []string{"alles"}}, {"rate": "snel"},
		{"cluster_ids": []string{"00000000-0000-0000-0000-000000000001"}}} {
		if s := c.do("PATCH", path, body, nil); s != http.StatusBadRequest {
			t.Fatalf("%v: %d", body, s)
		}
	}
	var out struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
		Rate   string   `json:"rate"`
	}
	if s := c.do("PATCH", path, map[string]any{"name": "prometheus", "scopes": []string{"metrics"}, "rate": "high"}, &out); s != http.StatusOK ||
		out.Name != "prometheus" || len(out.Scopes) != 1 || out.Scopes[0] != "metrics" || out.Rate != "high" {
		t.Fatalf("wijzigen: %d %+v", s, out)
	}
	if s := get(); s != http.StatusOK {
		t.Fatalf("zelfde geheim, nieuwe scope: %d", s)
	}
	// Niets veranderd: geen tweede regel in het logboek.
	if s := c.do("PATCH", path, map[string]any{"rate": "high"}, nil); s != http.StatusOK {
		t.Fatalf("niets: %d", s)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'api_token.updated'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
	if s := c.do("PATCH", "/api/v1/api-tokens/00000000-0000-0000-0000-000000000000", map[string]any{"name": "x"}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
}
