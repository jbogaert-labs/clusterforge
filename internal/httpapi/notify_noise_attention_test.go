package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Backlog 200: een soort melding die meer dan 50 keer per dag kwam.
func TestNotifyNoiseAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if items := e.api.notifyNoiseAttention(ctx); len(items) != 0 {
		t.Fatalf("zonder meldingen: %+v", items)
	}
	log := func(event string, n int, ago string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `INSERT INTO notify_log (ts, event, level, title, key, outcome)
			SELECT now() - $3::interval, $1, 'warning', 't', 'k', 'repeat' FROM generate_series(1, $2)`, event, n, ago); err != nil {
			t.Fatal(err)
		}
	}
	log("job.failed", 51, "1 hour")
	log("vip.flapping", 50, "1 hour")
	log("backup.failed", 80, "2 days")
	log("service.down", 90, "1 hour")
	items := e.api.notifyNoiseAttention(ctx)
	if len(items) != 1 || items[0].Count != 1 || !strings.Contains(items[0].Detail, "(51)") || items[0].Href != "/instellingen#meldingen" {
		t.Fatalf("ruis: %+v", items)
	}
	// Gedempt telt niet meer.
	if err := e.api.notify.SetMuted(ctx, events.System(), "job.failed", true, 24); err != nil {
		t.Fatal(err)
	}
	if items := e.api.notifyNoiseAttention(ctx); len(items) != 0 {
		t.Fatalf("gedempt: %+v", items)
	}
}

// Backlog 238: al 30 dagen voor altijd gedempt; tijdelijk of recent niet.
func TestNotifyMutedLongAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	for _, m := range []struct {
		ev    string
		hours int
	}{{"job.failed", 0}, {"vip.flapping", 0}, {"backup.failed", 168}} {
		if err := e.api.notify.SetMuted(ctx, events.System(), m.ev, true, m.hours); err != nil {
			t.Fatal(err)
		}
	}
	if items := e.api.notifyMutedLongAttention(ctx); len(items) != 0 {
		t.Fatalf("net gedempt: %+v", items)
	}
	// job.failed 31 dagen geleden; vip.flapping heeft geen datum (van voor
	// deze versie).
	if _, err := e.pool.Exec(ctx, `UPDATE notify_settings SET rules = jsonb_set(rules, '{muted_since}',
		jsonb_build_object('job.failed', to_jsonb(now() - interval '31 days'), 'backup.failed', to_jsonb(now() - interval '31 days'))) WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	items := e.api.notifyMutedLongAttention(ctx)
	if len(items) != 1 || items[0].Id != "notify-muted-long" || items[0].Count != 1 || items[0].Since == nil {
		t.Fatalf("lang gedempt: %+v", items)
	}
	// Weer aanzetten en opnieuw dempen begint de telling opnieuw.
	if err := e.api.notify.SetMuted(ctx, events.System(), "job.failed", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.api.notify.SetMuted(ctx, events.System(), "job.failed", true, 0); err != nil {
		t.Fatal(err)
	}
	if items := e.api.notifyMutedLongAttention(ctx); len(items) != 0 {
		t.Fatalf("opnieuw gedempt: %+v", items)
	}
}
