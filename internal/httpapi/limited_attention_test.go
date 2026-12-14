package httpapi

import (
	"context"
	"strings"
	"testing"
)

// Backlog 104: een sleutel die in 6 van de laatste 24 uur geremd werd.
func TestLimitedTokenAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	add := func(subject, name, kind string, hours ...int) {
		t.Helper()
		for _, h := range hours {
			if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
				VALUES (now() - make_interval(hours => $1), 'system', 'api_token', $2, 'api_token.rate_limited', jsonb_build_object('name', $3::text, 'kind', $4::text))`,
				h, subject, name, kind); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("a", "homepage", "api", 1, 2, 3, 4, 5)
	add("b", "pentest", "import", 1, 2, 3, 4, 5, 6)
	add("c", "oud", "api", 30, 31, 32, 33, 34, 35, 36)
	items := e.api.limitedTokenAttention(ctx)
	if len(items) != 1 || items[0].Id != "api-token-limited" || items[0].Count != 1 || items[0].Href != "/kwetsbaarheden/scans" ||
		!strings.Contains(items[0].Detail, "importsleutel pentest: 6 uur") {
		t.Fatalf("%+v", items)
	}
	add("a", "homepage", "api", 7, 8)
	items = e.api.limitedTokenAttention(ctx)
	if len(items) != 1 || items[0].Count != 2 || items[0].Href != "/instellingen#dashboard-api" || !strings.HasPrefix(items[0].Detail, "token homepage: 7 uur") {
		t.Fatalf("met token: %+v", items)
	}
}
