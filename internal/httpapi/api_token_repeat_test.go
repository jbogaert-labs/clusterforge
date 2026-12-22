package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// A double click on "Create" sends the request several times at once: one
// token is made, the rest get 409. Another name still works.
func TestAPITokenRepeat(t *testing.T) {
	e, c := adminClient(t)
	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := range codes {
		wg.Go(func() {
			codes[i] = c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "homepage"}, nil)
		})
	}
	wg.Wait()
	created := 0
	for _, s := range codes {
		switch s {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("unexpected %d in %v", s, codes)
		}
	}
	if created != 1 {
		t.Fatalf("created %d tokens: %v", created, codes)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM api_tokens`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("tokens in the database: %d %v", n, err)
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "grafana"}, nil); s != http.StatusCreated {
		t.Fatalf("other name: %d", s)
	}
}

// A NUL character in a JSON text is a bad request, not an internal error.
func TestNULIsBadRequest(t *testing.T) {
	e := newTestEnv(t)
	e.createUser("admin", "een-lang-wachtwoord", "admin")
	c := e.client()
	if s, _, _ := c.login("ad\x00min", "een-lang-wachtwoord", ""); s != http.StatusBadRequest {
		t.Fatalf("login with NUL: %d", s)
	}
	if s, _, _ := c.login("admin", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "a\x00b"}, nil); s != http.StatusBadRequest {
		t.Fatalf("token name with NUL: %d", s)
	}
}
