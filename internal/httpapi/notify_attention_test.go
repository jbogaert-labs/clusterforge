package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Backlog 101: een kanaal dat drie keer na elkaar mislukte, geeft een regel.
func TestNotifyChannelAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if items := e.api.notifyChannelAttention(ctx); len(items) != 0 {
		t.Fatalf("zonder kanalen: %+v", items)
	}
	st, err := e.api.notify.Update(ctx, events.System(), nil, notify.DefaultRules,
		[]notify.ChannelInput{{Kind: "webhook", Name: "gsm", URL: "https://hook.example.be/x"}, {Kind: "webhook", Name: "mail", URL: "https://hook.example.be/y"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := func(status string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `UPDATE notify_settings SET channel_status = $1::jsonb`, status); err != nil {
			t.Fatal(err)
		}
	}
	a, b := st.Channels[0].ID, st.Channels[1].ID
	set(`{"` + a + `": {"at": "2026-12-01T08:00:00Z", "ok": false, "error": "404 Not Found", "fails": 2}, "` + b + `": {"at": "2026-12-01T08:00:00Z", "ok": true}}`)
	if items := e.api.notifyChannelAttention(ctx); len(items) != 0 {
		t.Fatalf("twee keer: %+v", items)
	}
	set(`{"` + a + `": {"at": "2026-12-01T08:00:00Z", "ok": false, "error": "404 Not Found", "fails": 3}}`)
	items := e.api.notifyChannelAttention(ctx)
	if len(items) != 1 || items[0].Id != "notify-channel-failing" || !strings.Contains(items[0].Detail, "gsm: 3 keer na elkaar mislukt (404 Not Found)") ||
		items[0].Href != "/instellingen#meldingen" {
		t.Fatalf("drie keer: %+v", items)
	}
}
