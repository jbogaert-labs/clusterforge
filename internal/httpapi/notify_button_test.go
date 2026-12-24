package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// TestNotifyButton: a button in a notification reaches ClusterForge from a
// phone that is not signed in. The key in its body is the permission.
func TestNotifyButton(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	type answer struct {
		Code    string `json:"code"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	// As the phone and the web app of ntfy do it: no cookie, no CSRF
	// token, the key as plain text.
	press := func(key, query string) (int, answer, http.Header) {
		t.Helper()
		resp, err := http.Post(e.srv.URL+"/api/v1/notify/button"+query, "text/plain;charset=UTF-8", strings.NewReader(key))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		var a answer
		_ = json.Unmarshal(raw, &a)
		return resp.StatusCode, a, resp.Header
	}

	// The plugin is off: the address is not there.
	if s, a, _ := press("x", ""); s != http.StatusNotFound || a.Error != "plugin_off" {
		t.Fatalf("plugin off: %d %+v", s, a)
	}
	for _, p := range []string{"clusterforge-monitoring", "meldknoppen"} {
		if s := c.do("PUT", "/api/v1/plugins/"+p, map[string]any{"enabled": true}, nil); s != http.StatusOK {
			t.Fatalf("plugin %s on: %d", p, s)
		}
	}
	if err := e.api.plugins.Load(ctx); err != nil {
		t.Fatal(err)
	}

	// A problem, and the buttons its notification on ntfy carries.
	id, _, err := e.api.monitor.OpenExternal(ctx, monitor.External{Source: "test", Key: "disk", Name: "Schijf vol", Severity: 4})
	if err != nil {
		t.Fatal(err)
	}
	phone := notify.Channel{Name: "phone", Kind: "ntfy"}
	opened := notify.Message{Event: monitor.EventProblemOpened, Ref: id.String()}
	buttons := e.api.buttons.Buttons(ctx, phone, opened)
	if len(buttons) != 2 || buttons[0].URL != "https://cf.example.com/api/v1/notify/button" {
		t.Fatalf("buttons: %+v", buttons)
	}

	// Not a key. Any site may read the answer: the web app of ntfy sends
	// the request from its own address.
	s, a, h := press("nonsense", "")
	if s != http.StatusBadRequest || a.Code != "invalid_button" || a.Message != "deze knop is niet geldig" || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("no key: %d %+v %q", s, a, h.Get("Access-Control-Allow-Origin"))
	}
	if s, a, _ := press("", ""); s != http.StatusBadRequest || a.Code != "invalid_button" {
		t.Fatalf("empty body: %d %+v", s, a)
	}
	// More than a key can be: not read to the end.
	if s, a, _ := press(strings.Repeat("a", 200000), ""); s != http.StatusBadRequest || a.Code != "invalid_button" {
		t.Fatalf("a long body: %d %+v", s, a)
	}

	// Quiet for an hour, then the same button again: done once, and both
	// times an answer the phone shows as a success.
	if s, a, _ := press(buttons[1].Body, ""); s != http.StatusOK || a.Message != "Herinneringen 60 minuten stil: Schijf vol" {
		t.Fatalf("quiet: %d %+v", s, a)
	}
	if s, a, _ := press(buttons[1].Body, ""); s != http.StatusOK || a.Message != "Deze knop is al gebruikt." {
		t.Fatalf("quiet again: %d %+v", s, a)
	}
	// Asked in English, answered in English.
	if s, a, _ := press(buttons[1].Body, "?lang=en"); s != http.StatusOK || a.Message != "This button was used already." {
		t.Fatalf("in English: %d %+v", s, a)
	}
	p, err := e.api.monitor.Problem(ctx, id)
	if err != nil || p.SnoozedUntil == nil || p.AcknowledgedAt != nil || len(p.Comments) != 1 {
		t.Fatalf("after the quiet button: %+v %v", p, err)
	}
	// Acknowledge.
	if s, a, _ := press(buttons[0].Body, ""); s != http.StatusOK || a.Message != "Bevestigd: Schijf vol" {
		t.Fatalf("acknowledge: %d %+v", s, a)
	}
	if p, err = e.api.monitor.Problem(ctx, id); err != nil || p.AcknowledgedAt == nil {
		t.Fatalf("after the acknowledge button: %+v %v", p, err)
	}

	// A button of more than a day ago.
	e.api.buttons.Now = func() time.Time { return time.Now().Add(-25 * time.Hour) }
	old := e.api.buttons.Buttons(ctx, phone, opened)
	e.api.buttons.Now = time.Now
	if len(old) != 2 {
		t.Fatalf("old buttons: %+v", old)
	}
	if s, a, _ := press(old[0].Body, ""); s != http.StatusGone || a.Code != "button_expired" {
		t.Fatalf("expired: %d %+v", s, a)
	}

	// A remedy that no longer allows its button: the key is good, the
	// action is refused.
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	node := one(`INSERT INTO nodes (hostname, role) VALUES ('web-01', 'web') RETURNING id`)
	if err := e.api.monitor.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	host := one(`SELECT id FROM mon_hosts WHERE node_id = $1`, node)
	tpl := one(`INSERT INTO mon_templates (name) VALUES ('Web') RETURNING id`)
	trig := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'nginx down', 'last(/Web/x)=0') RETURNING id`, tpl)
	cmd := one(`INSERT INTO commands (name, script) VALUES ('Restart nginx', 'systemctl restart nginx') RETURNING id`)
	down := one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity) VALUES ($1, $2, 'nginx down', 3) RETURNING id`, trig, host)
	yes, no := true, false
	rem, err := e.api.monitor.SaveRemedy(ctx, events.System(), nil, monitor.RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &yes})
	if err != nil {
		t.Fatal(err)
	}
	three := e.api.buttons.Buttons(ctx, phone, notify.Message{Event: monitor.EventProblemOpened, Ref: down.String()})
	if len(three) != 3 {
		t.Fatalf("buttons with a remedy: %+v", three)
	}
	if _, err := e.api.monitor.SaveRemedy(ctx, events.System(), &rem.ID, monitor.RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "confirm", Button: &no}); err != nil {
		t.Fatal(err)
	}
	if s, a, _ := press(three[2].Body, ""); s != http.StatusConflict || a.Code != "refused" || a.Message != "dit herstel mag niet vanuit een melding gestart worden" {
		t.Fatalf("remedy that does not allow it: %d %+v", s, a)
	}

	// The API tells the page what the buttons did and what a remedy allows.
	var list []struct {
		ID           string  `json:"id"`
		SnoozedUntil *string `json:"snoozed_until"`
	}
	if s := c.do("GET", "/api/v1/monitor/problems", nil, &list); s != http.StatusOK {
		t.Fatalf("problems: %d", s)
	}
	quiet := map[string]bool{}
	for _, it := range list {
		quiet[it.ID] = it.SnoozedUntil != nil
	}
	if !quiet[id.String()] || quiet[down.String()] || len(list) != 2 {
		t.Fatalf("snoozed_until in the list: %v", quiet)
	}
	var remedies []struct {
		Button bool `json:"button"`
	}
	if s := c.do("PUT", "/api/v1/monitor/remedies/"+rem.ID.String(), map[string]any{"template_id": tpl, "trigger_name": "nginx down", "command_id": cmd, "mode": "confirm", "button": true}, nil); s != http.StatusOK {
		t.Fatalf("allow the button through the API: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/remedies", nil, &remedies); s != http.StatusOK || len(remedies) != 1 || !remedies[0].Button {
		t.Fatalf("remedies: %d %+v", s, remedies)
	}

	// Someone who keeps trying keys from one address is slowed down.
	limited := false
	for range 40 {
		s, a, h := press("nonsense", "")
		if s == http.StatusTooManyRequests {
			if a.Code != "rate_limited" || h.Get("Retry-After") == "" {
				t.Fatalf("limited: %+v %q", a, h.Get("Retry-After"))
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("40 wrong keys in a row from one address were all answered")
	}
}
