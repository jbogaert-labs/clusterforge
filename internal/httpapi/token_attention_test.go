package httpapi

import (
	"context"
	"strings"
	"testing"
)

func TestUnusedTokenAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, created_at, last_used_at, expires_at) VALUES
		('oud', '\x01', 'a', now() - interval '200 days', now() - interval '100 days', NULL),
		('nooit', '\x02', 'b', now() - interval '95 days', NULL, NULL),
		('recent', '\x03', 'c', now() - interval '200 days', now() - interval '1 day', NULL),
		('nieuw', '\x04', 'd', now() - interval '10 days', NULL, NULL),
		('verlopen', '\x05', 'e', now() - interval '200 days', NULL, now() - interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_import_tokens (name, token_hash, created_at) VALUES ('pentest', '\x06', now() - interval '91 days')`); err != nil {
		t.Fatal(err)
	}
	items := e.api.unusedTokenAttention(ctx)
	if len(items) != 2 || items[0].Id != "api-tokens-unused" || items[0].Count != 2 ||
		!strings.Contains(items[0].Detail, "oud (laatst ") || !strings.Contains(items[0].Detail, "nooit (nooit gebruikt)") ||
		items[1].Id != "import-tokens-unused" || items[1].Count != 1 || items[1].Title != "1 importsleutel al 90 dagen niet gebruikt" {
		t.Fatalf("%+v", items)
	}
}

// Backlog 71: API-tokens die binnen 14 dagen verlopen of net verliepen.
func TestAPITokenExpiryAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, expires_at) VALUES
		('bijna', '\x01', 'a', now() + interval '3 days'),
		('net', '\x02', 'b', now() - interval '2 days'),
		('lang', '\x03', 'c', now() + interval '60 days'),
		('oud', '\x04', 'd', now() - interval '30 days'),
		('nooit', '\x05', 'e', NULL)`); err != nil {
		t.Fatal(err)
	}
	items := e.api.apiTokenExpiryAttention(ctx)
	if len(items) != 1 || items[0].Id != "api-tokens-expiring" || items[0].Count != 2 ||
		!strings.Contains(items[0].Detail, "net (verlopen op ") || !strings.Contains(items[0].Detail, "bijna (tot ") ||
		items[0].Help == nil {
		t.Fatalf("%+v", items)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM api_tokens`); err != nil {
		t.Fatal(err)
	}
	if items := e.api.apiTokenExpiryAttention(ctx); len(items) != 0 {
		t.Fatalf("zonder tokens: %+v", items)
	}
}
