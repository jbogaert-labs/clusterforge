package httpapi

import (
	"context"
	"net/http"
	"testing"
)

// Backlog 95: een API-token vanaf een nieuw adres geeft één logboekregel.
func TestAPITokenNewIP(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	mint := func(name string) (string, string) {
		var m struct {
			Token string `json:"token"`
			Item  struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": name, "scopes": []string{"metrics"}}, &m); s != http.StatusCreated {
			t.Fatalf("maken: %d", s)
		}
		return m.Token, m.Item.ID
	}
	get := func(tok string) {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	lines := func(id string) (n int, first []bool) {
		rows, err := e.pool.Query(ctx, `SELECT (payload->>'first')::bool FROM events WHERE action = 'api_token.new_ip' AND subject_id = $1 ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var f bool
			_ = rows.Scan(&f)
			first = append(first, f)
		}
		return len(first), first
	}
	a, aid := mint("nieuw")
	get(a)
	get(a)
	if n, f := lines(aid); n != 1 || !f[0] {
		t.Fatalf("eerste gebruik: %d %v", n, f)
	}
	b, bid := mint("verhuisd")
	if _, err := e.pool.Exec(ctx, `UPDATE api_tokens SET known_ips = '{10.9.9.9}' WHERE id = $1`, bid); err != nil {
		t.Fatal(err)
	}
	get(b)
	get(b)
	if n, f := lines(bid); n != 1 || f[0] {
		t.Fatalf("nieuw adres: %d %v", n, f)
	}
	var known []string
	if err := e.pool.QueryRow(ctx, `SELECT known_ips FROM api_tokens WHERE id = $1`, bid).Scan(&known); err != nil || len(known) != 2 {
		t.Fatalf("gekend: %v %v", known, err)
	}
	// Hoogstens 20 adressen: de oudste valt eraf.
	if _, err := e.pool.Exec(ctx, `UPDATE api_tokens SET known_ips = ARRAY(SELECT '10.0.0.' || g FROM generate_series(1, 20) g) WHERE id = $1`, bid); err != nil {
		t.Fatal(err)
	}
	get(b)
	if err := e.pool.QueryRow(ctx, `SELECT known_ips FROM api_tokens WHERE id = $1`, bid).Scan(&known); err != nil || len(known) != 20 || known[0] != "10.0.0.2" {
		t.Fatalf("na 20: %v %v", known, err)
	}

	// Backlog 106: de lijst toont ze, en wissen begint opnieuw.
	var list struct {
		Items []struct {
			ID       string   `json:"id"`
			KnownIPs []string `json:"known_ips"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/api-tokens", nil, &list)
	for _, it := range list.Items {
		if it.ID == aid && (len(it.KnownIPs) != 1 || it.KnownIPs[0] != "127.0.0.1") {
			t.Fatalf("lijst: %+v", it)
		}
	}
	if s := c.do("DELETE", "/api/v1/api-tokens/"+aid+"/known-ips", nil, nil); s != http.StatusNoContent {
		t.Fatalf("wissen: %d", s)
	}
	get(a)
	if n, f := lines(aid); n != 2 || !f[1] {
		t.Fatalf("na wissen: %d %v", n, f)
	}
	if s := c.do("DELETE", "/api/v1/api-tokens/00000000-0000-0000-0000-000000000000/known-ips", nil, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
}
