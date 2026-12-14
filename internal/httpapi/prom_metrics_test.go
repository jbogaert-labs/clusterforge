package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/eventseal"
)

// TestPromMetrics: /api/v1/metrics alleen met de scope 'metrics' en voor
// alle clusters; het antwoord is het Prometheus-tekstformaat.
func TestPromMetrics(t *testing.T) {
	e, c := adminClient(t)
	// Backlog 54: een cluster dat plat ligt, met een VIP zonder eigenaar.
	var clusterID string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'down') RETURNING id`).Scan(&clusterID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO vips (cluster_id, address) VALUES ($1, '10.0.0.50')`, clusterID); err != nil {
		t.Fatal(err)
	}
	mint := func(body map[string]any) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", body, &tok); s != http.StatusCreated || tok.Token == "" {
			t.Fatalf("token (%v): %d", body, s)
		}
		return tok.Token
	}
	metricsTok := mint(map[string]any{"name": "scraper", "scopes": []string{"metrics"}})
	plainTok := mint(map[string]any{"name": "homepage"})
	dashTok := mint(map[string]any{"name": "dash", "scopes": []string{"dashboard"}})
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "prom1", "primary_ip": "192.168.77.41"}, nil); s != http.StatusCreated {
		t.Fatalf("node: %d", s)
	}
	// Backlog 72: een node met een agent die zich niet meer meldt.
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "prom2", "primary_ip": "192.168.77.42"}, nil); s != http.StatusCreated {
		t.Fatalf("node: %d", s)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE nodes SET status = 'down' WHERE hostname = 'prom2'`); err != nil {
		t.Fatal(err)
	}
	// Backlog 152: wanneer de agent zich laatst meldde.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO agents (id, node_id, nkey_public, protocol_version, last_seen_at)
		SELECT gen_random_uuid(), id, 'Uprom2', 29, to_timestamp(1790000000) FROM nodes WHERE hostname = 'prom2'`); err != nil {
		t.Fatal(err)
	}
	get := func(auth string) (int, string, string) {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	// Backlog 81: de logboekketen, na één controle.
	e.api.seal = eventseal.NewService(e.pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := e.api.seal.Verify(context.Background()); err != nil {
		t.Fatal(err)
	}
	s, ct, body := get(metricsTok)
	if s != http.StatusOK || !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("metrics: %d %s %s", s, ct, body)
	}
	for _, want := range []string{
		"# TYPE clusterforge_nodes gauge",
		`clusterforge_nodes{lifecycle="active",status="unknown"} 1`,
		`clusterforge_node_up{cluster="",lifecycle="active",node="prom2",status="down"} 0`,
		`clusterforge_agent_last_seen_timestamp_seconds{cluster="",node="prom2"} 1.79e+09`,
		`clusterforge_attention_items{tone="red"} `,
		"clusterforge_build_info{version=",
		`clusterforge_cluster_status{cluster="web",env="prod",status="down"} 1`,
		`clusterforge_cluster_down{cluster="web"} 1`,
		`clusterforge_vip_owned{address="10.0.0.50",cluster="web",owner=""} 0`,
		"# TYPE clusterforge_certificate_expiry_seconds gauge",
		// Backlog 63: de server zelf.
		"\nclusterforge_database_up 1\n",
		`clusterforge_database_connections{state="max"} `,
		"\nclusterforge_process_start_time_seconds ",
		"\nclusterforge_goroutines ",
		"\nclusterforge_audit_chain_ok 1\n",
		"\nclusterforge_audit_unsealed 0\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("mist %q in:\n%s", want, body)
		}
	}
	for name, tok := range map[string]string{"ongescoped": plainTok, "dashboard": dashTok} {
		if s, _, _ := get(tok); s != http.StatusForbidden {
			t.Errorf("%s: %d, wil 403", name, s)
		}
	}
	if s, _, _ := get(""); s != http.StatusUnauthorized {
		t.Errorf("zonder token: %d", s)
	}
}

func getBody(t *testing.T, url, tok string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestPromEscape(t *testing.T) {
	if got := promEscape("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Fatalf("%s", got)
	}
}

// TestAPITokenRateLimit: per token geremd (backlog 46); een ander token
// heeft er geen last van.
func TestAPITokenRateLimit(t *testing.T) {
	e, c := adminClient(t)
	e.api.tokenLimiter = newIPLimiter(time.Hour, 3)
	mint := func(name string) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": name, "scopes": []string{"metrics"}}, &tok); s != http.StatusCreated {
			t.Fatalf("token: %d", s)
		}
		return tok.Token
	}
	a, b := mint("a"), mint("b")
	get := func(tok string) *http.Response {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/metrics", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	for i := range 3 {
		if r := get(a); r.StatusCode != http.StatusOK {
			t.Fatalf("aanvraag %d: %d", i, r.StatusCode)
		}
	}
	if r := get(a); r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") == "" {
		t.Fatalf("vierde: %d %q", r.StatusCode, r.Header.Get("Retry-After"))
	}
	if r := get(b); r.StatusCode != http.StatusOK {
		t.Fatalf("ander token: %d", r.StatusCode)
	}
	// Backlog 58: de lijst toont de scope en hoe vaak het token geremd werd.
	var list struct {
		Items []struct {
			Name       string   `json:"name"`
			Scopes     []string `json:"scopes"`
			Limited24h int      `json:"limited_24h"`
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/api-tokens", nil, &list); s != http.StatusOK {
		t.Fatalf("lijst: %d", s)
	}
	got := map[string]int{}
	for _, it := range list.Items {
		if len(it.Scopes) != 1 || it.Scopes[0] != "metrics" {
			t.Errorf("%s: scopes %v", it.Name, it.Scopes)
		}
		got[it.Name] = it.Limited24h
	}
	if got["a"] != 1 || got["b"] != 0 {
		t.Fatalf("geremd: %v", got)
	}
	// Backlog 93: de teller staat ook in /metrics.
	if r, body := getBody(t, c.base+"/api/v1/metrics", b); r != http.StatusOK ||
		!strings.Contains(body, "# TYPE clusterforge_api_token_rate_limited_total counter") ||
		!strings.Contains(body, `clusterforge_api_token_rate_limited_total{kind="api",token="a"} 1`) ||
		strings.Contains(body, `rate_limited_total{kind="api",token="b"}`) ||
		!strings.Contains(body, "# TYPE clusterforge_api_token_requests_total counter") ||
		!strings.Contains(body, `clusterforge_api_token_requests_total{token="b"} 2`) {
		t.Fatalf("metrics: %d\n%s", r, body)
	}
	// Backlog 88: een token met rem high heeft een eigen, ruimere emmer.
	e.api.tokenLimiterHigh = newIPLimiter(time.Hour, 5)
	var hi struct {
		Token string `json:"token"`
		Item  struct {
			Rate string `json:"rate"`
		} `json:"item"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "hoog", "scopes": []string{"metrics"}, "rate": "turbo"}, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekende rem: %d", s)
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "hoog", "scopes": []string{"metrics"}, "rate": "high"}, &hi); s != http.StatusCreated || hi.Item.Rate != "high" {
		t.Fatalf("token high: %d %+v", s, hi)
	}
	for i := range 5 {
		if r := get(hi.Token); r.StatusCode != http.StatusOK {
			t.Fatalf("high %d: %d", i, r.StatusCode)
		}
	}
	if r := get(hi.Token); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("high zesde: %d", r.StatusCode)
	}
	// Backlog 74: één regel in het logboek, ook na een tweede remming.
	_ = get(a)
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'api_token.rate_limited' AND payload->>'name' = 'a'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}

func TestHourCounter(t *testing.T) {
	c := newHourCounter()
	id := uuid.New()
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	c.add(id, now.Add(-30*time.Hour))
	c.add(id, now.Add(-23*time.Hour))
	// Backlog 74: alleen de eerste van het uur zegt true.
	if !c.add(id, now) || c.add(id, now) {
		t.Fatal("eerste van het uur")
	}
	if n := c.count(id, now); n != 3 {
		t.Fatalf("%d", n)
	}
	if n := c.count(uuid.New(), now); n != 0 {
		t.Fatalf("onbekend: %d", n)
	}
	if n := c.count(id, now.Add(25*time.Hour)); n != 0 {
		t.Fatalf("later: %d", n)
	}
}
