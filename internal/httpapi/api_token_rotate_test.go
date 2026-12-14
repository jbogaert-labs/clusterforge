package httpapi

import (
	"net/http"
	"testing"
)

// Backlog 77: een API-token vernieuwen geeft een nieuw geheim met dezelfde
// naam en scope; het oude werkt meteen niet meer.
func TestAPITokenRotate(t *testing.T) {
	_, c := adminClient(t)
	type made struct {
		Token string `json:"token"`
		Item  struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Scopes  []string `json:"scopes"`
			Expires *string  `json:"expires_at"`
		} `json:"item"`
	}
	var m made
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "scraper", "scopes": []string{"metrics"}}, &m); s != http.StatusCreated {
		t.Fatalf("maken: %d", s)
	}
	get := func(tok string) int {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if s := get(m.Token); s != http.StatusOK {
		t.Fatalf("oud werkt niet: %d", s)
	}
	if s := c.do("POST", "/api/v1/api-tokens/"+m.Item.ID+"/rotate", map[string]any{"ttl_days": 5000}, nil); s != http.StatusBadRequest {
		t.Fatalf("te lang: %d", s)
	}
	var r made
	if s := c.do("POST", "/api/v1/api-tokens/"+m.Item.ID+"/rotate", map[string]any{"ttl_days": 30}, &r); s != http.StatusOK ||
		r.Token == "" || r.Token == m.Token || r.Item.ID != m.Item.ID || r.Item.Name != "scraper" || len(r.Item.Scopes) != 1 || r.Item.Expires == nil {
		t.Fatalf("vernieuwen: %d %+v", s, r)
	}
	if get(m.Token) != http.StatusUnauthorized || get(r.Token) != http.StatusOK {
		t.Fatalf("na vernieuwen: oud %d, nieuw %d", get(m.Token), get(r.Token))
	}
	if s := c.do("POST", "/api/v1/api-tokens/00000000-0000-0000-0000-000000000000/rotate", map[string]any{"ttl_days": 0}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
}
