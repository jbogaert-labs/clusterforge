package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Backlog 115: per meldingskanaal de laatste aflevering in /metrics.
func TestPromNotify(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	render := func() string {
		m := &promWriter{}
		e.api.promNotify(ctx, m)
		return m.b.String()
	}
	if out := render(); out != "" {
		t.Fatalf("zonder kanalen: %q", out)
	}
	st, err := e.api.notify.Update(ctx, events.System(), nil, notify.DefaultRules,
		[]notify.ChannelInput{{Kind: "webhook", Name: "gsm", URL: "https://hook.example.be/x"}, {Kind: "webhook", Name: "mail", URL: "https://hook.example.be/y"},
			{Kind: "webhook", Name: "stil", URL: "https://hook.example.be/z"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b := st.Channels[0].ID, st.Channels[1].ID
	if _, err := e.pool.Exec(ctx, `UPDATE notify_settings SET channel_status = $1::jsonb`,
		`{"`+a+`": {"at": "2026-12-01T08:00:00Z", "ok": false, "error": "404", "fails": 4}, "`+b+`": {"at": "2026-12-01T08:00:00Z", "ok": true}}`); err != nil {
		t.Fatal(err)
	}
	// Backlog 263: afleveringen in 24 uur; een test en een oude tellen niet.
	if _, err := e.pool.Exec(ctx, `INSERT INTO notify_deliveries (ts, channel_id, channel, kind, ok, test) VALUES
		(now(), $1, 'gsm', 'webhook', true, false), (now(), $1, 'gsm', 'webhook', false, false), (now(), $1, 'gsm', 'webhook', false, false),
		(now(), $1, 'gsm', 'webhook', false, true), (now() - interval '2 days', $1, 'gsm', 'webhook', false, false)`, a); err != nil {
		t.Fatal(err)
	}
	// Backlog 197: uitkomsten van de laatste 24 uur; een oude telt niet.
	if _, err := e.pool.Exec(ctx, `INSERT INTO notify_log (ts, event, level, title, key, outcome, channels) VALUES
		(now(), 'job.failed', 'warning', 'a', 'k1', 'sent', 1), (now(), 'job.failed', 'warning', 'a', 'k1', 'repeat', 0),
		(now(), 'job.failed', 'warning', 'a', 'k1', 'repeat', 0), (now() - interval '2 days', 'job.failed', 'warning', 'a', 'k1', 'sent', 1)`); err != nil {
		t.Fatal(err)
	}
	// Backlog 216: gedempt, voor altijd en voor een tijd.
	if err := e.api.notify.SetMuted(ctx, events.System(), "job.failed", true, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.api.notify.SetMuted(ctx, events.System(), "vip.flapping", true, 24); err != nil {
		t.Fatal(err)
	}
	// Backlog 250: ook een titel.
	if err := e.api.notify.SetMuted(ctx, events.System(), "backup.failed|Back-up vm-x mislukt", true, 0); err != nil {
		t.Fatal(err)
	}
	out := render()
	for _, want := range []string{
		`clusterforge_notify_muted{event="job.failed"} 1`,
		`clusterforge_notify_muted_count{kind="event"} 2`,
		`clusterforge_notify_muted_count{kind="title"} 1`,
		`clusterforge_notify_muted_count{kind="cluster"} 0`,
		`clusterforge_notify_muted{event="vip.flapping"} 1`,
		`clusterforge_notify_muted_until_timestamp_seconds{event="vip.flapping"} `,
		`clusterforge_notify_outcomes_24h{outcome="sent"} 1`,
		`clusterforge_notify_outcomes_24h{outcome="repeat"} 2`,
		`clusterforge_notify_outcomes_24h{outcome="muted"} 0`,
		"# TYPE clusterforge_notify_channel_ok gauge",
		`clusterforge_notify_channel_ok{channel="gsm",kind="webhook"} 0`,
		`clusterforge_notify_channel_ok{channel="mail",kind="webhook"} 1`,
		`clusterforge_notify_channel_failures{channel="gsm",kind="webhook"} 4`,
		`clusterforge_notify_channel_failures{channel="mail",kind="webhook"} 0`,
		`clusterforge_notify_channel_last_timestamp_seconds{channel="gsm",kind="webhook"} 1.796112e+09`,
		`clusterforge_notify_deliveries_24h{channel="gsm",kind="webhook",result="ok"} 1`,
		`clusterforge_notify_deliveries_24h{channel="gsm",kind="webhook",result="failed"} 2`,
		`clusterforge_notify_deliveries_24h{channel="mail",kind="webhook",result="failed"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `until_timestamp_seconds{event="job.failed"}`) {
		t.Errorf("voor altijd met een einde:\n%s", out)
	}
	if strings.Contains(out, `channel="stil"`) {
		t.Errorf("kanaal zonder aflevering:\n%s", out)
	}
}
