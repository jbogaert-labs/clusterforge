package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// TestAIDiagnose: de plugin ai-diagnose. De AI leest alleen; bevindingen
// in vijf ernstniveaus met het commando; een fix gebeurt pas na Ja, met de
// vangrails (nooit twee clusterleden tegelijk, nooit firewall of SSH,
// kill-switch) en een snapshot of een bewuste "zonder snapshot".
func TestAIDiagnose(t *testing.T) {
	e, c, f := aiSetup(t)
	ctx := context.Background()
	var ae apiErr
	if s := c.do("GET", "/api/v1/ai/diagnose", nil, &ae); s != http.StatusNotFound {
		t.Fatalf("plugin uit: %d %+v", s, ae)
	}
	if s := c.do("PUT", "/api/v1/plugins/ai-diagnose", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin ai-diagnose aanzetten: %d", s)
	}
	var cl uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'degraded') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"web1", "web2"} {
		if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": h, "primary_ip": "192.168.77." + map[string]string{"web1": "31", "web2": "32"}[h]}, nil); s != http.StatusCreated {
			t.Fatalf("node %s: %d", h, s)
		}
	}
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET cluster_id = $1, status = 'healthy' WHERE hostname IN ('web1', 'web2')`, cl); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET status = 'down' WHERE hostname = 'web2'`); err != nil {
		t.Fatal(err)
	}
	f.script(`{"samenvatting":"Web is verminderd.","bevindingen":[` +
		`{"titel":"Ter info","ernst":"info","impact":"geen","oorzaak":"-","oplossing":"niets","commando":"","verwijzing":"","acties":[]},` +
		`{"titel":"web1 in onderhoud zetten","ernst":"hoog","impact":"web traag","oorzaak":"nginx hangt","oplossing":"onderhoud en herstarten",` +
		`"commando":"# op web1\nsystemctl restart nginx","verwijzing":"/clusters","acties":[{"actie":"node_onderhoud","parameters":{"node":"web1","aan":true},"reden":"nginx"}]},` +
		`{"titel":"Poort dicht","ernst":"kritiek","impact":"niemand kan erbij","oorzaak":"ufw","oplossing":"poort openen","commando":"ufw allow 443",` +
		`"verwijzing":"","acties":[{"actie":"firewall_toepassen","parameters":{"node":"web1"},"reden":"poort"}]}]}`)
	var job gen.AiJob
	if s := c.do("POST", "/api/v1/ai/diagnose", nil, &job); s != http.StatusAccepted || job.Kind != gen.AiJobKindDiagnose {
		t.Fatalf("diagnose starten: %d %+v", s, job)
	}
	e.aiTick(t)
	var list struct {
		Items []gen.AiScan `json:"items"`
	}
	if s := c.do("GET", "/api/v1/ai/diagnose", nil, &list); s != http.StatusOK || len(list.Items) != 1 {
		t.Fatalf("diagnoses: %d %+v", s, list)
	}
	d := list.Items[0]
	if d.Kind != gen.AiScanKindDiagnose || len(d.Findings) != 3 {
		t.Fatalf("diagnose: %+v", d)
	}
	if d.Findings[0].Severity != "kritiek" || d.Findings[1].Severity != "hoog" || d.Findings[2].Severity != "info" {
		t.Fatalf("volgorde: %+v", d.Findings)
	}
	crit, high := d.Findings[0], d.Findings[1]
	if high.Command == nil || !strings.Contains(*high.Command, "systemctl restart nginx") || len(high.Actions) != 1 {
		t.Fatalf("hoog: %+v", high)
	}
	// Firewall: geen voorstel, wel een waarschuwing bij het commando.
	if len(crit.Actions) != 0 || len(crit.Notes) < 2 || !strings.Contains(strings.Join(crit.Notes, " "), "ufw") {
		t.Fatalf("firewall-bevinding: %+v", crit)
	}
	// De scanlijst toont de diagnose niet.
	var scans struct {
		Items []gen.AiScan `json:"items"`
	}
	if c.do("GET", "/api/v1/ai/scans", nil, &scans); len(scans.Items) != 0 {
		t.Fatalf("diagnose bij de scans: %+v", scans.Items)
	}
	act := d.Actions[0]
	if act.Source != gen.AiActionSourceDiagnose || act.Disruptive == nil || !*act.Disruptive {
		t.Fatalf("voorstel: %+v", act)
	}
	exec := "/api/v1/ai/actions/" + act.Id.String() + "/execute"

	// web2 ligt plat: nooit twee clusterleden tegelijk.
	if s := c.do("POST", exec, map[string]any{}, &ae); s != http.StatusConflict || ae.Code != "peer_unhealthy" || !strings.Contains(ae.Message, "web2") {
		t.Fatalf("andere lid plat: %d %+v", s, ae)
	}
	// Er loopt een taak op web2: ook niet.
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET status = 'healthy' WHERE hostname = 'web2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, node_id, cluster_id) SELECT 'test', 'updates web2', 'running', id, cluster_id FROM nodes WHERE hostname = 'web2'`); err != nil {
		t.Fatal(err)
	}
	if s := c.do("POST", exec, map[string]any{}, &ae); s != http.StatusConflict || ae.Code != "busy" {
		t.Fatalf("taak op ander lid: %d %+v", s, ae)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE jobs SET status = 'succeeded' WHERE title = 'updates web2'`); err != nil {
		t.Fatal(err)
	}
	// Geen Proxmox-gast: geen snapshot mogelijk, dus pas met "zonder
	// snapshot".
	if s := c.do("POST", exec, map[string]any{}, &ae); s != http.StatusConflict || ae.Code != "no_backup" {
		t.Fatalf("zonder snapshot: %d %+v", s, ae)
	}
	var res gen.AiExecuteResult
	if s := c.do("POST", exec, map[string]any{"no_backup": true}, &res); s != http.StatusOK || res.Action.Status != gen.AiActionStatusDone {
		t.Fatalf("uitvoeren: %d %+v", s, res)
	}
	if b, _ := json.Marshal(res.Action.Backup); !strings.Contains(string(b), "skipped") {
		t.Fatalf("backup: %s", b)
	}
	// Het onderhoud loopt als gewone taak.
	if jid, err := res.Action.JobId.Get(); err != nil || jid == uuid.Nil || res.Status >= 300 {
		t.Fatalf("taak van de fix: %v %d %+v", err, res.Status, res.Result)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM ai_audit WHERE kind = 'guard'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditlog vangrails: %d %v", n, err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('ai.action_blocked', 'ai.diagnose_finished')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("logboek: %d %v", n, err)
	}

	// De kill-switch: aan zonder wachtwoord, dan doet de AI niets meer.
	var st gen.AiSettings
	if s := c.do("POST", "/api/v1/ai/kill-switch", map[string]any{"on": true}, &st); s != http.StatusOK || !st.KillSwitch {
		t.Fatalf("kill-switch aan: %d %+v", s, st)
	}
	if s := c.do("POST", "/api/v1/ai/diagnose", nil, &ae); s != http.StatusConflict || ae.Code != "killed" {
		t.Fatalf("diagnose met kill-switch: %d %+v", s, ae)
	}
	// Uitzetten vraagt het wachtwoord.
	if s := c.do("POST", "/api/v1/ai/kill-switch", map[string]any{"on": false}, &ae); s != http.StatusConflict || ae.Code != "needs_confirmation" {
		t.Fatalf("kill-switch uit zonder wachtwoord: %d %+v", s, ae)
	}
	if s := c.do("POST", "/api/v1/ai/kill-switch", map[string]any{"on": false, "password": "een-lang-wachtwoord"}, &st); s != http.StatusOK || st.KillSwitch {
		t.Fatalf("kill-switch uit: %d %+v", s, st)
	}
	f.checkOnlyAllowed(t)
}

// TestAIDiagnoseCloud: het cloudmodel van Anthropic, met een versleutelde
// sleutel waarvan alleen de laatste 4 tekens terugkomen.
func TestAIDiagnoseCloud(t *testing.T) {
	e, c, _ := aiSetup(t)
	if s := c.do("PUT", "/api/v1/plugins/ai-diagnose", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin: %d", s)
	}
	key := "sk-ant-api03-testsleutel-0000-ABCD"
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"x"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/models/"):
			_, _ = io.WriteString(w, `{"id":"claude-opus-5-5","type":"model","display_name":"Claude Opus 5.5","created_at":"2026-01-01T00:00:00Z","max_input_tokens":1000000}`)
		case r.URL.Path == "/v1/messages":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["model"] != "claude-opus-5-5" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ans := `Hier is de diagnose: {"samenvatting":"Alles goed.","bevindingen":[{"titel":"Ter info","ernst":"info","impact":"geen","oorzaak":"-","oplossing":"niets","commando":"","verwijzing":"","acties":[]}]}`
			out, _ := json.Marshal(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
				"content": []map[string]any{{"type": "text", "text": ans}}, "stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 100, "output_tokens": 50}})
			_, _ = w.Write(out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	e.ai.CloudBaseURL = srv.URL

	in := aiSettingsIn("")
	var cur gen.AiSettings
	c.do("GET", "/api/v1/ai/settings", nil, &cur)
	in["ollama_url"] = cur.OllamaUrl
	in["provider"] = "anthropic"
	in["cloud_key"] = key
	var ae apiErr
	if s := c.do("PUT", "/api/v1/ai/settings", in, &ae); s != http.StatusConflict || ae.Code != "needs_confirmation" {
		t.Fatalf("cloud zonder wachtwoord: %d %+v", s, ae)
	}
	in["password"] = "een-lang-wachtwoord"
	var st gen.AiSettings
	if s := c.do("PUT", "/api/v1/ai/settings", in, &st); s != http.StatusOK || st.Provider != "anthropic" || !st.CloudKeySet || st.CloudKeyLast4 != "ABCD" || st.CloudModel != "claude-opus-5-5" {
		t.Fatalf("cloud: %d %+v", s, st)
	}
	_, _, raw := c.get("/api/v1/ai/settings")
	if strings.Contains(raw, "testsleutel") {
		t.Fatal("de sleutel komt terug in de API")
	}
	var job gen.AiJob
	if s := c.do("POST", "/api/v1/ai/diagnose", nil, &job); s != http.StatusAccepted {
		t.Fatalf("diagnose: %d", s)
	}
	e.aiTick(t)
	var list struct {
		Items []gen.AiScan `json:"items"`
	}
	if c.do("GET", "/api/v1/ai/diagnose", nil, &list); len(list.Items) != 1 || list.Items[0].Model != "claude-opus-5-5" || list.Items[0].Findings[0].Severity != "info" {
		t.Fatalf("cloud-diagnose: %+v", list.Items)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM ai_audit WHERE args::text LIKE '%testsleutel%' OR error LIKE '%testsleutel%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sleutel in het auditlog: %d %v", n, err)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE payload::text LIKE '%testsleutel%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sleutel in het logboek: %d %v", n, err)
	}
}
