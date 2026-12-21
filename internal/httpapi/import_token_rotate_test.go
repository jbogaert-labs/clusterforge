package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Backlog 16: importsleutels met een vervaldatum, vernieuwen en een
// waarschuwing in Wat moet ik doen.
func TestImportTokenExpiryAndRotate(t *testing.T) {
	e, c := adminClient(t)
	type made struct {
		Secret string `json:"secret"`
		Token  struct {
			ID        string     `json:"id"`
			ExpiresAt *time.Time `json:"expires_at"`
			RotatedAt *time.Time `json:"rotated_at"`
		} `json:"token"`
	}
	runs := func(secret string) int {
		t.Helper()
		req, _ := http.NewRequest("GET", c.base+importBase+"/runs", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "pentest", "days": 1000}, nil); s != http.StatusBadRequest {
		t.Fatalf("te lang geldig: %d", s)
	}
	var m made
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "pentest", "days": 30}, &m); s != http.StatusCreated || m.Token.ExpiresAt == nil ||
		time.Until(*m.Token.ExpiresAt) < 29*24*time.Hour {
		t.Fatalf("maken: %d %+v", s, m)
	}
	old := m.Secret
	if s := runs(old); s != http.StatusOK {
		t.Fatalf("sleutel werkt niet: %d", s)
	}

	// Vernieuwen: nieuw geheim, het oude werkt meteen niet meer.
	var r made
	if s := c.do("POST", "/api/v1/security/import-tokens/"+m.Token.ID+"/rotate", map[string]any{"days": 0}, &r); s != http.StatusOK ||
		!strings.HasPrefix(r.Secret, "cfi_") || r.Secret == old || r.Token.ID != m.Token.ID || r.Token.ExpiresAt != nil || r.Token.RotatedAt == nil {
		t.Fatalf("vernieuwen: %d %+v", s, r)
	}
	if runs(old) != http.StatusUnauthorized || runs(r.Secret) != http.StatusOK {
		t.Fatalf("na vernieuwen: oud %d, nieuw %d", runs(old), runs(r.Secret))
	}
	if s := c.do("POST", "/api/v1/security/import-tokens/00000000-0000-0000-0000-000000000000/rotate", map[string]any{"days": 0}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekende sleutel: %d", s)
	}

	// Verlopen: werkt niet meer en staat in Wat moet ik doen.
	if _, err := e.pool.Exec(context.Background(), `UPDATE security_import_tokens SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if s := runs(r.Secret); s != http.StatusUnauthorized {
		t.Fatalf("verlopen sleutel werkt nog: %d", s)
	}
	var att struct {
		Items []struct {
			ID     string `json:"id"`
			Detail string `json:"detail"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &att)
	found := false
	for _, it := range att.Items {
		found = found || (it.ID == "import-tokens-expiring" && it.Detail == "pentest (verlopen)")
	}
	if !found {
		t.Fatalf("Wat moet ik doen: %+v", att.Items)
	}
	var list struct {
		Items []struct {
			Expired bool `json:"expired"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/security/import-tokens", nil, &list)
	if len(list.Items) != 1 || !list.Items[0].Expired {
		t.Fatalf("lijst: %+v", list)
	}
}

// Backlog 69: per importsleutel een rem; een andere sleutel merkt niets.
func TestImportTokenRateLimit(t *testing.T) {
	e, c := adminClient(t)
	e.api.importLimiter = newIPLimiter(time.Hour, 2)
	mint := func() string {
		var m struct {
			Secret string `json:"secret"`
		}
		if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "pentest", "days": 30}, &m); s != http.StatusCreated {
			t.Fatalf("maken: %d", s)
		}
		return m.Secret
	}
	runs := func(secret string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", c.base+importBase+"/runs", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	a, b := mint(), mint()
	for i := range 2 {
		if r := runs(a); r.StatusCode != http.StatusOK {
			t.Fatalf("aanvraag %d: %d", i, r.StatusCode)
		}
	}
	if r := runs(a); r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") == "" {
		t.Fatalf("derde: %d", r.StatusCode)
	}
	if r := runs(b); r.StatusCode != http.StatusOK {
		t.Fatalf("andere sleutel: %d", r.StatusCode)
	}
	// Backlog 79: de lijst toont hoe vaak een sleutel geremd werd.
	var list struct {
		Items []struct {
			Limited24h int `json:"limited_24h"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/security/import-tokens", nil, &list)
	total := 0
	for _, it := range list.Items {
		total += it.Limited24h
	}
	if len(list.Items) != 2 || total != 1 {
		t.Fatalf("geremd in de lijst: %+v", list.Items)
	}

	// Backlog 97: met de ruime rem een eigen, grotere emmer.
	e.api.importLimiterHigh = newIPLimiter(time.Hour, 4)
	var made struct {
		Secret string `json:"secret"`
		Token  struct {
			ID   string `json:"id"`
			Rate string `json:"rate"`
		} `json:"token"`
	}
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "snel", "rate": "turbo"}, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekende rem: %d", s)
	}
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "snel"}, &made); s != http.StatusCreated || made.Token.Rate != "normal" {
		t.Fatalf("maken: %d %+v", s, made)
	}
	var upd struct {
		Token struct {
			Rate string `json:"rate"`
		} `json:"token"`
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"rate": "high"}, &upd); s != http.StatusOK || upd.Token.Rate != "high" {
		t.Fatalf("rem wijzigen: %d %+v", s, upd)
	}
	// CF-21: automatic fixes are off for a new key and an explicit choice.
	var fix struct {
		Token struct {
			Rate    string `json:"rate"`
			AutoFix bool   `json:"auto_fix"`
		} `json:"token"`
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"auto_fix": true}, &fix); s != http.StatusOK || !fix.Token.AutoFix || fix.Token.Rate != "high" {
		t.Fatalf("auto_fix on: %d %+v", s, fix)
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"auto_fix": false}, &fix); s != http.StatusOK || fix.Token.AutoFix {
		t.Fatalf("auto_fix off: %d %+v", s, fix)
	}
	for i := range 4 {
		if r := runs(made.Secret); r.StatusCode != http.StatusOK {
			t.Fatalf("ruim %d: %d", i, r.StatusCode)
		}
	}
	if r := runs(made.Secret); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("ruim vijfde: %d", r.StatusCode)
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"rate": ""}, nil); s != http.StatusBadRequest {
		t.Fatalf("lege rem: %d", s)
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/00000000-0000-0000-0000-000000000000", map[string]any{"rate": "high"}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekend: %d", s)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'security.import_token_updated'`).Scan(&n); err != nil || n != 3 { // rate + auto_fix on and off
		t.Fatalf("logboek: %d %v", n, err)
	}
	// Backlog 107: hernoemen, het geheim en de rem blijven.
	var ren struct {
		Token struct {
			Name string `json:"name"`
			Rate string `json:"rate"`
		} `json:"token"`
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"name": " "}, nil); s != http.StatusBadRequest {
		t.Fatalf("lege naam: %d", s)
	}
	if s := c.do("PATCH", "/api/v1/security/import-tokens/"+made.Token.ID, map[string]any{"name": "orchestrator"}, &ren); s != http.StatusOK ||
		ren.Token.Name != "orchestrator" || ren.Token.Rate != "high" {
		t.Fatalf("hernoemen: %d %+v", s, ren)
	}
	var old string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload->>'old_name' FROM events WHERE action = 'security.import_token_updated' ORDER BY id DESC LIMIT 1`).Scan(&old); err != nil || old != "snel" {
		t.Fatalf("logboek hernoemen: %q %v", old, err)
	}
}
