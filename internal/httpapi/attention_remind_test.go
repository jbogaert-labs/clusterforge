package httpapi

import (
	"context"
	"testing"
	"time"
)

// TestRemindIDs: alleen wat lang genoeg openstaat, en maar één keer.
func TestRemindIDs(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO attention_seen (id, first_seen) VALUES
		('oud', now() - interval '5 hours'), ('nieuw', now() - interval '1 hour'), ('anders', now() - interval '9 hours')`); err != nil {
		t.Fatal(err)
	}
	got, err := e.api.remindIDs(ctx, []string{"oud", "nieuw", "weg"}, 4*time.Hour, false)
	if err != nil || len(got) != 1 || got["oud"].IsZero() {
		t.Fatalf("eerste ronde: %v %v", got, err)
	}
	if got, _ := e.api.remindIDs(ctx, []string{"oud", "nieuw"}, 4*time.Hour, true); len(got) != 0 {
		t.Fatalf("tweede keer: %v", got)
	}
	if got, _ := e.api.remindIDs(ctx, nil, time.Hour, false); len(got) != 0 {
		t.Fatalf("leeg: %v", got)
	}
	// Backlog 86: met herhalen opnieuw na 24 uur, zonder niet.
	if _, err := e.pool.Exec(ctx, `UPDATE attention_seen SET reminded_at = now() - interval '25 hours' WHERE id = 'oud'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.api.remindIDs(ctx, []string{"oud"}, 4*time.Hour, false); len(got) != 0 {
		t.Fatalf("zonder herhalen: %v", got)
	}
	if got, _ := e.api.remindIDs(ctx, []string{"oud"}, 4*time.Hour, true); got["oud"].IsZero() {
		t.Fatalf("met herhalen: %v", got)
	}
	if got, _ := e.api.remindIDs(ctx, []string{"oud"}, 4*time.Hour, true); len(got) != 0 {
		t.Fatalf("meteen opnieuw: %v", got)
	}
}
