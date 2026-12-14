package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/security"
)

// Backlog 118: een importsleutel vanaf een nieuw adres geeft één regel in
// het logboek, een bekend adres niet.
func TestImportTokenNewIP(t *testing.T) {
	e, c := adminClient(t)
	var m struct {
		Secret string `json:"secret"`
	}
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "pentest", "days": 30}, &m); s != http.StatusCreated {
		t.Fatalf("maken: %d", s)
	}
	for range 3 {
		req, _ := http.NewRequest("GET", c.base+importBase+"/runs", nil)
		req.Header.Set("Authorization", "Bearer "+m.Secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("runs: %d", resp.StatusCode)
		}
	}
	var n int
	var first bool
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*), bool_and((payload->>'first')::boolean) FROM events
		WHERE action = 'security.import_token_new_ip' AND payload->>'name' = 'pentest'`).Scan(&n, &first); err != nil || n != 1 || !first {
		t.Fatalf("logboek: %d %v %v", n, first, err)
	}
	var known []string
	if err := e.pool.QueryRow(context.Background(), `SELECT known_ips FROM security_import_tokens WHERE name = 'pentest'`).Scan(&known); err != nil || len(known) != 1 {
		t.Fatalf("gekend: %v %v", known, err)
	}
	// Een tweede adres: nog een regel, niet meer de eerste.
	var tok security.ImportToken
	if err := e.pool.QueryRow(context.Background(), `SELECT id, name FROM security_import_tokens WHERE name = 'pentest'`).Scan(&tok.ID, &tok.Name); err != nil {
		t.Fatal(err)
	}
	e.api.importNewIP(context.Background(), tok, "10.9.9.9")
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'security.import_token_new_ip'
		AND payload->>'ip' = '10.9.9.9' AND payload->>'first' = 'false'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("tweede adres: %d %v", n, err)
	}

	// Backlog 125: de lijst toont de adressen, en wissen maakt ze leeg.
	var list struct {
		Items []struct {
			ID       string   `json:"id"`
			KnownIPs []string `json:"known_ips"`
			Usage14d []int64  `json:"usage_14d"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/security/import-tokens", nil, &list)
	if len(list.Items) != 1 || len(list.Items[0].KnownIPs) != 2 || len(list.Items[0].Usage14d) != 14 {
		t.Fatalf("lijst: %+v", list.Items)
	}
	if s := c.do("DELETE", "/api/v1/security/import-tokens/"+list.Items[0].ID+"/known-ips", nil, nil); s != http.StatusNoContent {
		t.Fatalf("wissen: %d", s)
	}
	c.do("GET", "/api/v1/security/import-tokens", nil, &list)
	if len(list.Items[0].KnownIPs) != 0 {
		t.Fatalf("na wissen: %+v", list.Items)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'security.import_token_known_ips_cleared' AND payload->>'count' = '2'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek wissen: %d %v", n, err)
	}
	if s := c.do("DELETE", "/api/v1/security/import-tokens/00000000-0000-0000-0000-000000000001/known-ips", nil, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
}
