package httpapi

import (
	"context"
	"strings"
	"testing"
)

// Backlog 127: drie nieuwe adressen in 24 uur voor één sleutel is rood;
// het eerste gebruik en oude regels tellen niet.
func TestManyIPsAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	ins := func(action, subj, payload, ago string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload, ts)
			VALUES ('system', 'api_token', $1, $2, $3::jsonb, now() - $4::interval)`, subj, action, payload, ago); err != nil {
			t.Fatal(err)
		}
	}
	ins("api_token.new_ip", "a", `{"name": "homepage", "ip": "10.0.0.1", "first": true}`, "1 hour")
	ins("api_token.new_ip", "a", `{"name": "homepage", "ip": "10.0.0.2", "first": false}`, "2 hours")
	ins("api_token.new_ip", "a", `{"name": "homepage", "ip": "10.0.0.3", "first": false}`, "3 hours")
	ins("api_token.new_ip", "a", `{"name": "homepage", "ip": "10.0.0.4", "first": false}`, "30 hours")
	if items := e.api.manyIPsAttention(ctx); len(items) != 0 {
		t.Fatalf("twee: %+v", items)
	}
	ins("api_token.new_ip", "a", `{"name": "homepage", "ip": "203.0.113.9", "first": false}`, "10 minutes")
	ins("security.import_token_new_ip", "b", `{"name": "pentest", "ip": "10.1.0.1", "first": false}`, "1 hour")
	items := e.api.manyIPsAttention(ctx)
	if len(items) != 1 || items[0].Id != "token-many-ips" || items[0].Tone != "red" ||
		!strings.Contains(items[0].Detail, "token homepage: 3 nieuwe adressen (203.0.113.9, 10.0.0.2, 10.0.0.3)") || items[0].Href != "/instellingen#dashboard-api" {
		t.Fatalf("drie: %+v", items)
	}
}
