package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Backlog 98: aanvragen per token per dag, en het gebruik in het weekrapport.
func TestTokenUsageWeek(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var live uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO api_tokens (name, token_hash, prefix) VALUES ('homepage', '\\x01', 'a') RETURNING id`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	gone := uuid.New()
	u := newTokenUsage()
	now := time.Now()
	for i := range 5 {
		if err := u.hit(ctx, e.pool, live, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Eén keer weggeschreven (de eerste), vier wachten op de volgende minuut.
	if err := u.hit(ctx, e.pool, live, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := e.pool.QueryRow(ctx, `SELECT requests FROM api_token_usage WHERE token_id = $1`, live).Scan(&n); err != nil || n != 6 {
		t.Fatalf("weggeschreven: %d %v", n, err)
	}
	if err := u.hit(ctx, e.pool, gone, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'api_token', $1, 'api_token.new_ip', '{}'), ('system', 'api_token', $1, 'api_token.rate_limited', '{}'),
		('system', 'api_token', $1, 'api_token.rate_limited', '{}')`, live.String()); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	from := now.Add(-24 * time.Hour)
	if err := e.api.weekReportAPI(ctx, from, now.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.API) != 2 || out.API[0].Name != "homepage" || out.API[0].Requests != 6 || out.API[0].NewIPs != 1 || out.API[0].LimitedHours != 2 ||
		!out.API[1].Revoked || out.API[1].Name != "ingetrokken token" || out.API[1].Requests != 1 {
		t.Fatalf("%+v", out.API)
	}
	// Een andere week: niets.
	out.API = nil
	if err := e.api.weekReportAPI(ctx, from.AddDate(0, 0, -14), from.AddDate(0, 0, -7), &out); err != nil || len(out.API) != 0 {
		t.Fatalf("andere week: %+v %v", out.API, err)
	}
}

// Backlog 102: bij het stoppen wordt weggeschreven wat nog wacht.
func TestTokenUsageFlush(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	id := uuid.New()
	now := time.Now()
	e.api.tokenUsage = newTokenUsage()
	for i := range 4 {
		if err := e.api.tokenUsage.hit(ctx, e.pool, id, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.api.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := e.pool.QueryRow(ctx, `SELECT requests FROM api_token_usage WHERE token_id = $1`, id).Scan(&n); err != nil || n != 4 {
		t.Fatalf("na flush: %d %v", n, err)
	}
	// Twee keer na elkaar: niets dubbel.
	if err := e.api.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = e.pool.QueryRow(ctx, `SELECT requests FROM api_token_usage WHERE token_id = $1`, id).Scan(&n)
	if n != 4 {
		t.Fatalf("dubbel: %d", n)
	}
}

// Backlog 117: de tokenlijst geeft het gebruik per dag van 14 dagen.
func TestTokenUsageList(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO api_tokens (name, token_hash, prefix) VALUES ('homepage', '\\x02', 'b') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_token_usage (token_id, day, requests) VALUES
		($1, current_date, 9), ($1, current_date - 13, 4), ($1, current_date - 14, 100)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (name, token_hash, prefix) VALUES ('stil', '\\x03', 'c')`); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Items []struct {
			Name     string  `json:"name"`
			Usage14d []int64 `json:"usage_14d"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/api-tokens", nil, &out); s != 200 || len(out.Items) != 2 {
		t.Fatalf("lijst: %d %+v", s, out)
	}
	for _, it := range out.Items {
		u := it.Usage14d
		if len(u) != 14 {
			t.Fatalf("%s: %v", it.Name, u)
		}
		var sum int64
		for _, n := range u {
			sum += n
		}
		switch it.Name {
		case "homepage":
			if u[0] != 4 || u[13] != 9 || sum != 13 {
				t.Errorf("homepage: %v", u)
			}
		case "stil":
			if sum != 0 {
				t.Errorf("stil: %v", u)
			}
		}
	}
}

// Backlog 119: importsleutels tellen mee in het weekrapport.
func TestTokenUsageWeekImport(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.api.tokenUsage = newTokenUsage()
	var m struct {
		Secret string `json:"secret"`
	}
	if s := c.do("POST", "/api/v1/security/import-tokens", map[string]any{"name": "pentest", "days": 30}, &m); s != 201 {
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
	}
	if err := e.api.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	now := time.Now()
	if err := e.api.weekReportAPI(ctx, now.Add(-24*time.Hour), now.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.API) != 1 || out.API[0].Name != "pentest" || out.API[0].Kind != "import" || out.API[0].Requests != 3 || out.API[0].NewIPs != 1 || out.API[0].Revoked {
		t.Fatalf("%+v", out.API)
	}
}
