package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/api"
	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/ollamaaccess"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// De AI met het lokale model (plugin ai): vraag → lezen →
// voorstel → bevestigen → uitvoeren, de scan, de AI-API met scopes en de
// toegang tot Ollama. Ollama zelf is nagespeeld; de test bewaakt dat
// ClusterForge er alleen leest en vragen stelt.

// aiOllama speelt Ollama na. Een test zet de antwoorden van het model in
// volgorde; de server onthoudt elke aanvraag.
type aiOllama struct {
	srv     *httptest.Server
	mu      sync.Mutex
	paths   []string
	chats   []aiops.ChatRequest
	replies []string
	// loaded is het model in de GPU (leeg: geen).
	loaded string
}

func newAIOllama(t *testing.T) *aiOllama {
	t.Helper()
	f := &aiOllama{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /api/version":
			_, _ = io.WriteString(w, `{"version":"0.12.3"}`)
		case "GET /api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3.5:9b","size":6600000000,"details":{"family":"qwen35","parameter_size":"9B","quantization_level":"Q4_K_M"}},`+
				`{"name":"llama3.2:3b","size":2000000000,"details":{}}]}`)
		case "GET /api/ps":
			if f.loaded == "" {
				_, _ = io.WriteString(w, `{"models":[]}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"models":[{"name":%q,"size_vram":3000000000,"context_length":4096,"expires_at":"2026-12-07T12:00:00Z"}]}`, f.loaded)
		case "POST /api/chat":
			var req aiops.ChatRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, `{"error":"geen JSON"}`, http.StatusBadRequest)
				return
			}
			f.chats = append(f.chats, req)
			content := `{"lezen":[],"antwoord":"(het script heeft geen antwoord meer)","acties":[]}`
			if len(f.replies) > 0 {
				content, f.replies = f.replies[0], f.replies[1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "done": true, "done_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": content}, "prompt_eval_count": 1500, "eval_count": 90})
		default:
			http.Error(w, `{"error":"niet nagespeeld"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *aiOllama) script(replies ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, replies...)
}

func (f *aiOllama) setLoaded(model string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loaded = model
}

func (f *aiOllama) requests() ([]string, []aiops.ChatRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.paths), slices.Clone(f.chats)
}

// checkOnlyAllowed: ClusterForge leest Ollama alleen en stelt vragen met
// het ingestelde model; het haalt, laadt of verwijdert nooit een model
// .
func (f *aiOllama) checkOnlyAllowed(t *testing.T) {
	t.Helper()
	paths, chats := f.requests()
	for _, p := range paths {
		if !slices.Contains([]string{"GET /api/version", "GET /api/tags", "GET /api/ps", "POST /api/chat"}, p) {
			t.Fatalf("ClusterForge vroeg %s aan Ollama", p)
		}
	}
	for _, c := range chats {
		if c.Model != "qwen3.5:9b" || c.Think == nil || *c.Think || c.Format == nil || c.Stream {
			t.Fatalf("vraag aan het model: model %q, think %v, format %v, stream %v", c.Model, c.Think, c.Format != nil, c.Stream)
		}
		if n, _ := c.Options["num_ctx"].(float64); n != 12288 {
			t.Fatalf("num_ctx: %v", c.Options["num_ctx"])
		}
	}
}

func aiSettingsIn(url string) map[string]any {
	return map[string]any{"ollama_url": url, "model": "qwen3.5:9b", "num_ctx": 12288, "windows": "", "request_timeout_seconds": 60,
		"max_wait_minutes": 120, "release_at_end": true, "allow_commands": false, "viewer_access": false}
}

// aiSetup zet de plugin ai aan en laat de AI met een nagespeelde Ollama
// praten, zonder GPU-vensters: de test hangt niet af van het uur.
func aiSetup(t *testing.T) (*testEnv, *client, *aiOllama) {
	t.Helper()
	e, c := adminClient(t)
	f := newAIOllama(t)
	if s := c.do("PUT", "/api/v1/plugins/ai", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin ai aanzetten: %d", s)
	}
	in := aiSettingsIn(f.srv.URL)
	// Een ander adres van Ollama (waar de gegevens heen gaan) vraagt het
	// wachtwoord.
	var ae apiErr
	if s := c.do("PUT", "/api/v1/ai/settings", in, &ae); s != http.StatusConflict || ae.Code != "needs_confirmation" {
		t.Fatalf("ander adres zonder wachtwoord: %d %+v", s, ae)
	}
	in["password"] = "een-lang-wachtwoord"
	var st gen.AiSettings
	if s := c.do("PUT", "/api/v1/ai/settings", in, &st); s != http.StatusOK || st.OllamaUrl != f.srv.URL || st.Windows != "" || st.WindowsLabel != "altijd" {
		t.Fatalf("instellingen: %d %+v", s, st)
	}
	return e, c, f
}

// aiTick laat de wachtrij één vraag of scan doen.
func (e *testEnv) aiTick(t *testing.T) {
	t.Helper()
	if !e.ai.Tick(context.Background()) {
		t.Fatalf("de wachtrij deed niets: %+v", e.ai.LastGate())
	}
}

// aiMint maakt een API-token (rem high: de tests doen veel aanvragen).
func aiMint(t *testing.T, c *client, name string, scopes []string) (string, uuid.UUID) {
	t.Helper()
	var tok struct {
		Token string `json:"token"`
		Item  struct {
			ID uuid.UUID `json:"id"`
		} `json:"item"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": name, "scopes": scopes, "rate": "high"}, &tok); s != http.StatusCreated || tok.Token == "" {
		t.Fatalf("token %s: %d", name, s)
	}
	return tok.Token, tok.Item.ID
}

// aiCall roept de AI-API aan met een token; out is een *string voor de
// ruwe tekst.
func aiCall(t *testing.T, c *client, method, path, token string, body, out any) (int, http.Header) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch o := out.(type) {
	case nil:
	case *string:
		b, _ := io.ReadAll(resp.Body)
		*o = string(b)
	default:
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, resp.Header
}

// aiErr leest een fout van de API of van de plugin-middleware.
type aiErr struct {
	Code    string `json:"code"`
	Error   string `json:"error"`
	Message string `json:"message"`
}

// TestAIPluginOff: de plugin ai staat standaard uit. Dan
// bestaan de AI-endpoints en de AI-API niet; ClusterForge werkt gewoon.
func TestAIPluginOff(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	for _, p := range []string{"/api/v1/ai/status", "/api/v1/ai/actions", "/api/v1/ai/tools", "/api/v1/ai/audit"} {
		var off aiErr
		if s := c.do("GET", p, nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s met de plugin uit: %d %+v", p, s, off)
		}
	}
	var off aiErr
	if s := c.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "hoi"}, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("vragen met de plugin uit: %d %+v", s, off)
	}
	// Een token met een AI-scope kan bestaan, maar de AI-API niet.
	tok, _ := aiMint(t, c, "ai-lezen", []string{"ai.read"})
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/", tok, nil, &off); s != http.StatusNotFound || off.Code != "plugin_off" {
		t.Fatalf("AI-API met de plugin uit: %d %+v", s, off)
	}
	// Een token met een AI-scope geldt voor heel ClusterForge.
	var cl struct {
		ID uuid.UUID `json:"id"`
	}
	if s := c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web", "name": "Web", "type": "keepalived", "environment": "lab"}, &cl); s != http.StatusCreated {
		t.Fatalf("cluster: %d", s)
	}
	var bad apiErr
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "ai-web", "scopes": []string{"ai.read"}, "cluster_ids": []uuid.UUID{cl.ID}}, &bad); s != http.StatusBadRequest ||
		!strings.Contains(bad.Message, "heel ClusterForge") {
		t.Fatalf("AI-token voor één cluster: %d %+v", s, bad)
	}
	// Ook niet achteraf: een token voor één cluster krijgt geen AI-scope.
	var dash struct {
		Item struct {
			ID uuid.UUID `json:"id"`
		} `json:"item"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "dash-web", "scopes": []string{"dashboard"}, "cluster_ids": []uuid.UUID{cl.ID}}, &dash); s != http.StatusCreated {
		t.Fatalf("dashboardtoken: %d", s)
	}
	if s := c.do("PATCH", "/api/v1/api-tokens/"+dash.Item.ID.String(), map[string]any{"scopes": []string{"dashboard", "ai.read"}}, &bad); s != http.StatusBadRequest ||
		!strings.Contains(bad.Message, "heel ClusterForge") {
		t.Fatalf("AI-scope erbij op een token voor één cluster: %d %+v", s, bad)
	}
	// De wachtrij draait niet; staat er toch iets, dan vraagt hij niets aan
	// een Ollama zonder vragen.
	if e.ai.Tick(ctx) {
		t.Fatal("de wachtrij deed iets zonder vragen")
	}
	// De Ollama-toegang staat aan maar heeft niets te doen: geen
	// mediacluster, en ClusterForge zelf alleen met de plugin ai.
	var ov ollamaaccess.Overview
	if s := c.do("GET", "/api/v1/ollama-access", nil, &ov); s != http.StatusOK || len(ov.Targets) != 0 || ov.Settings.OnlyAllowed {
		t.Fatalf("Ollama-toegang: %d %+v", s, ov)
	}
}

// TestAIAskProposeExecute: een vraag wacht in de wachtrij, het model leest
// met een tool, stelt een actie voor, en die gebeurt pas na de bevestiging
// van een beheerder, met het auditlog en het logboek.
func TestAIAskProposeExecute(t *testing.T) {
	e, c, f := aiSetup(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'degraded')`); err != nil {
		t.Fatal(err)
	}
	f.script(
		`{"lezen":[{"tool":"aandacht","invoer":{}}],"antwoord":"","acties":[]}`,
		`{"lezen":[],"antwoord":"Cluster **Web** is verminderd. Zet de regel weg als het bewust is.",`+
			`"acties":[{"actie":"aandacht_wegzetten","parameters":{"regel":"clusters-degraded","dagen":7,"reden":"schijf besteld"},"reden":"bewust zo"}]}`,
	)
	var cv gen.AiConversationDetail
	if s := c.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "Wat moet ik doen?"}, &cv); s != http.StatusAccepted {
		t.Fatalf("vragen: %d", s)
	}
	job, err := cv.Job.Get()
	if err != nil || job.Status != gen.AiJobStatusQueued || len(cv.Messages) != 1 || cv.Title != "Wat moet ik doen?" {
		t.Fatalf("na de vraag: %+v", cv)
	}
	// Nog een vraag in hetzelfde gesprek terwijl de eerste wacht: 409.
	var busy apiErr
	if s := c.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "en nu?", "conversation_id": cv.Id}, &busy); s != http.StatusConflict || busy.Code != "busy" {
		t.Fatalf("tweede vraag: %d %+v", s, busy)
	}

	// Een ander model in de GPU: ClusterForge laadt niets en wacht.
	f.setLoaded("llama3.2:3b")
	if e.ai.Tick(ctx) {
		t.Fatal("vraag gesteld terwijl een ander model in de GPU stond")
	}
	var st gen.AiStatus
	if s := c.do("GET", "/api/v1/ai/status", nil, &st); s != http.StatusOK || st.Gate.Ok || !strings.Contains(st.Gate.Why, "ander model") ||
		st.Queued != 1 || !st.CanAsk || !st.CanAct {
		t.Fatalf("status met een ander model: %d %+v", s, st)
	}
	f.setLoaded("")
	e.aiTick(t)

	if s := c.do("GET", "/api/v1/ai/conversations/"+cv.Id.String(), nil, &cv); s != http.StatusOK {
		t.Fatalf("gesprek: %d", s)
	}
	if job, err = cv.Job.Get(); err != nil || job.Status != gen.AiJobStatusDone {
		t.Fatalf("vraag niet klaar: %+v", cv.Job)
	}
	if len(cv.Messages) != 2 || cv.Messages[1].Role != gen.AiMessageRoleAssistant || !strings.Contains(cv.Messages[1].Content, "verminderd") {
		t.Fatalf("berichten: %+v", cv.Messages)
	}
	meta := cv.Messages[1].Meta
	if meta.Reads == nil || len(*meta.Reads) != 1 || (*meta.Reads)[0].Tool != "aandacht" || !(*meta.Reads)[0].Ok || meta.Rounds == nil || *meta.Rounds != 2 {
		t.Fatalf("meta: %+v", meta)
	}
	if len(cv.Actions) != 1 {
		t.Fatalf("voorstellen: %+v", cv.Actions)
	}
	act := cv.Actions[0]
	if act.Tool != "aandacht_wegzetten" || act.Status != gen.AiActionStatusPending || act.Method != "POST" || act.Path != "/attention/snoozes" ||
		act.Risk != gen.AiActionRiskLaag || act.Reason != "bewust zo" || act.Source != gen.AiActionSourceAssistant {
		t.Fatalf("voorstel: %+v", act)
	}
	if meta.Actions == nil || !slices.Contains(*meta.Actions, act.Id.String()) {
		t.Fatalf("het antwoord verwijst niet naar het voorstel: %+v", meta.Actions)
	}
	// Het model kreeg het resultaat van de tool, met de regel.
	_, chats := f.requests()
	if len(chats) != 2 || !strings.Contains(chats[1].Messages[len(chats[1].Messages)-1].Content, "clusters-degraded") {
		t.Fatalf("vragen aan het model: %d", len(chats))
	}
	if !strings.Contains(chats[0].Messages[0].Content, "aandacht_wegzetten") || !strings.Contains(chats[0].Messages[0].Content, "Wat moet ik doen") {
		t.Fatalf("opdracht zonder acties of korte stand: %s", chats[0].Messages[0].Content)
	}
	f.checkOnlyAllowed(t)

	// De AI voerde niets uit: de regel staat er nog.
	var snoozes struct {
		Items []struct {
			ItemID    string `json:"item_id"`
			Reason    string `json:"reason"`
			CreatedBy string `json:"created_by"`
		} `json:"items"`
	}
	if c.do("GET", "/api/v1/attention/snoozes", nil, &snoozes); len(snoozes.Items) != 0 {
		t.Fatalf("de regel is weggezet zonder bevestiging: %+v", snoozes)
	}
	// Een kijker mag niet bevestigen.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("kijker", "een-lang-wachtwoord", "")
	if s := v.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker bevestigt: %d", s)
	}
	// De beheerder bevestigt: de knop van Wat moet ik doen gebeurt.
	var res gen.AiExecuteResult
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{}, &res); s != http.StatusOK ||
		res.Status != http.StatusNoContent || res.Action.Status != gen.AiActionStatusDone || res.Action.DecidedBy != "admin" {
		t.Fatalf("uitvoeren: %d %+v", s, res)
	}
	if c.do("GET", "/api/v1/attention/snoozes", nil, &snoozes); len(snoozes.Items) != 1 || snoozes.Items[0].ItemID != "clusters-degraded" ||
		snoozes.Items[0].Reason != "AI: schijf besteld" || snoozes.Items[0].CreatedBy != "admin" {
		t.Fatalf("weggezet: %+v", snoozes)
	}
	// Maar één keer.
	var again apiErr
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{}, &again); s != http.StatusConflict || again.Code != "not_pending" {
		t.Fatalf("nog eens: %d %+v", s, again)
	}

	// Het auditlog: het model, de tool, het voorstel en het uitvoeren.
	var audit struct {
		Items []gen.AiAuditEntry `json:"items"`
	}
	if s := c.do("GET", "/api/v1/ai/audit", nil, &audit); s != http.StatusOK {
		t.Fatalf("auditlog: %d", s)
	}
	kinds := map[string]int{}
	for _, a := range audit.Items {
		kinds[string(a.Kind)+" "+a.Tool]++
		if a.Kind == gen.AiAuditEntryKindExecute && (a.Username != "admin" || a.Status != http.StatusNoContent || !a.Ok) {
			t.Fatalf("uitvoeren in het auditlog: %+v", a)
		}
	}
	for _, want := range []string{"model ask", "read aandacht", "propose aandacht_wegzetten", "execute aandacht_wegzetten"} {
		if kinds[want] == 0 {
			t.Fatalf("auditlog mist %q: %v", want, kinds)
		}
	}
	if kinds["model ask"] != 2 {
		t.Fatalf("twee vragen aan het model: %v", kinds)
	}
	// Het logboek: voorgesteld en uitgevoerd.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('ai.action_proposed', 'ai.action_executed') AND subject_id = $1`,
		act.Id.String()).Scan(&n); err != nil || n != 2 {
		t.Fatalf("logboek: %d %v", n, err)
	}

	// Het gesprek gaat verder; het vorige antwoord gaat mee.
	f.script(`{"lezen":[],"antwoord":"Graag gedaan.","acties":[]}`)
	if s := c.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "dank je", "conversation_id": cv.Id}, &cv); s != http.StatusAccepted {
		t.Fatalf("vervolgvraag: %d", s)
	}
	e.aiTick(t)
	_, chats = f.requests()
	last := chats[len(chats)-1].Messages
	if len(last) < 4 || last[len(last)-1].Content != "dank je" || !strings.Contains(last[len(last)-2].Content, "verminderd") {
		t.Fatalf("geschiedenis: %+v", last)
	}
	var list struct {
		Items []gen.AiConversation `json:"items"`
	}
	if s := c.do("GET", "/api/v1/ai/conversations", nil, &list); s != http.StatusOK || len(list.Items) != 1 {
		t.Fatalf("gesprekken: %d %+v", s, list)
	}
	// Een ander ziet het gesprek niet, ook geen beheerder.
	e.createUser("tweede", "een-lang-wachtwoord", store.UserRoleAdmin)
	b := e.client()
	b.login("tweede", "een-lang-wachtwoord", "")
	if s := b.do("GET", "/api/v1/ai/conversations/"+cv.Id.String(), nil, nil); s != http.StatusNotFound {
		t.Fatalf("gesprek van een ander: %d", s)
	}
	if s := c.do("DELETE", "/api/v1/ai/conversations/"+cv.Id.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("gesprek wissen: %d", s)
	}
}

// TestAIHighRisk: een actie met hoog risico vraagt het wachtwoord; zonder
// blijft ze wachten, en weigeren kan altijd.
func TestAIHighRisk(t *testing.T) {
	e, c, _ := aiSetup(t)
	var node struct {
		ID uuid.UUID `json:"id"`
	}
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web1", "primary_ip": "192.168.77.31"}, &node); s != http.StatusCreated {
		t.Fatalf("node: %d", s)
	}
	tok, _ := aiMint(t, c, "ai-alles", []string{"ai.read", "ai.propose"})
	var prop struct {
		Action gen.AiAction `json:"action"`
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/node_herstarten", tok, map[string]any{"node": "web1", "reden": "kernelupdate"}, &prop); s != http.StatusAccepted {
		t.Fatalf("voorstel: %d", s)
	}
	act := prop.Action
	if act.Risk != gen.AiActionRiskHoog || act.Path != "/nodes/"+node.ID.String()+"/actions" || act.Reason != "kernelupdate" {
		t.Fatalf("voorstel: %+v", act)
	}
	var body map[string]any
	if b, err := act.Body.Get(); err == nil {
		body = b
	}
	if body["action"] != "reboot" || body["drain"] != true || body["reason"] != "AI: kernelupdate" {
		t.Fatalf("body: %+v", body)
	}
	var ae apiErr
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{}, &ae); s != http.StatusConflict || ae.Code != "needs_confirmation" {
		t.Fatalf("zonder wachtwoord: %d %+v", s, ae)
	}
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{"password": "fout-wachtwoord-123"}, &ae); s < 400 {
		t.Fatalf("fout wachtwoord: %d", s)
	}
	var a gen.AiAction
	if s := c.do("GET", "/api/v1/ai/actions/"+act.Id.String(), nil, &a); s != http.StatusOK || a.Status != gen.AiActionStatusPending {
		t.Fatalf("na de geweigerde bevestiging: %d %+v", s, a)
	}
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/reject", map[string]any{"reason": "eerst updates"}, &a); s != http.StatusOK ||
		a.Status != gen.AiActionStatusRejected || a.DecidedBy != "admin" {
		t.Fatalf("weigeren: %d %+v", s, a)
	}
	if s := c.do("POST", "/api/v1/ai/actions/"+act.Id.String()+"/execute", map[string]any{"password": "een-lang-wachtwoord"}, &ae); s != http.StatusConflict {
		t.Fatalf("uitvoeren na weigeren: %d", s)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM node_actions WHERE node_id = $1`, node.ID).Scan(&n); err == nil && n != 0 {
		t.Fatalf("de node kreeg toch een actie: %d", n)
	}
}

// TestAIViewer: een kijker vraagt alleen als een beheerder dat toelaat, en
// krijgt geen acties en geen logs.
func TestAIViewer(t *testing.T) {
	e, c, f := aiSetup(t)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("kijker", "een-lang-wachtwoord", "")
	var st gen.AiStatus
	if s := v.do("GET", "/api/v1/ai/status", nil, &st); s != http.StatusOK || st.CanAsk || st.CanAct {
		t.Fatalf("status kijker: %d %+v", s, st)
	}
	var ae apiErr
	if s := v.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "hoe staat het?"}, &ae); s != http.StatusForbidden ||
		!strings.Contains(ae.Message, "viewers toelaten") {
		t.Fatalf("kijker vraagt: %d %+v", s, ae)
	}
	for _, p := range []string{"/api/v1/ai/actions", "/api/v1/ai/scans", "/api/v1/ai/audit"} {
		if s := v.do("GET", p, nil, nil); s != http.StatusForbidden {
			t.Fatalf("kijker %s: %d", p, s)
		}
	}
	if s := v.do("POST", "/api/v1/ai/scans", nil, nil); s != http.StatusForbidden {
		t.Fatalf("kijker scant: %d", s)
	}
	// Viewers toelaten vraagt het wachtwoord.
	in := aiSettingsIn(f.srv.URL)
	in["viewer_access"] = true
	if s := c.do("PUT", "/api/v1/ai/settings", in, &ae); s != http.StatusConflict || ae.Code != "needs_confirmation" {
		t.Fatalf("viewers toelaten zonder wachtwoord: %d %+v", s, ae)
	}
	in["password"] = "een-lang-wachtwoord"
	if s := c.do("PUT", "/api/v1/ai/settings", in, nil); s != http.StatusOK {
		t.Fatalf("viewers toelaten: %d", s)
	}
	// Het model probeert toch een actie: die komt er niet.
	f.script(`{"lezen":[],"antwoord":"Alles is gezond.","acties":[{"actie":"cronjobs_verversen","parameters":{},"reden":"x"}]}`)
	var cv gen.AiConversationDetail
	if s := v.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "hoe staat het?"}, &cv); s != http.StatusAccepted {
		t.Fatalf("kijker vraagt: %d", s)
	}
	e.aiTick(t)
	v.do("GET", "/api/v1/ai/conversations/"+cv.Id.String(), nil, &cv)
	if len(cv.Actions) != 0 || len(cv.Messages) != 2 || cv.Messages[1].Meta.Notes == nil ||
		!slices.Contains(*cv.Messages[1].Meta.Notes, "alleen een beheerder kan acties laten voorstellen") {
		t.Fatalf("kijker kreeg een voorstel: %+v", cv)
	}
	_, chats := f.requests()
	sys := chats[len(chats)-1].Messages[0].Content
	if strings.Contains(sys, "\n- logs ") || !strings.Contains(sys, "(geen: deze gebruiker kan geen acties laten uitvoeren)") {
		t.Fatalf("opdracht voor een kijker: %s", sys)
	}
	// Zijn eigen vraag annuleren kan; die van een ander niet.
	if s := v.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "en de back-ups?", "conversation_id": cv.Id}, &cv); s != http.StatusAccepted {
		t.Fatalf("tweede vraag: %d", s)
	}
	job, _ := cv.Job.Get()
	e.createUser("ander", "een-lang-wachtwoord", store.UserRoleViewer)
	o := e.client()
	o.login("ander", "een-lang-wachtwoord", "")
	if s := o.do("POST", "/api/v1/ai/jobs/"+job.Id.String()+"/cancel", nil, nil); s != http.StatusNotFound {
		t.Fatalf("vraag van een ander annuleren: %d", s)
	}
	var j gen.AiJob
	if s := v.do("POST", "/api/v1/ai/jobs/"+job.Id.String()+"/cancel", nil, &j); s != http.StatusOK || j.Status != gen.AiJobStatusCanceled {
		t.Fatalf("annuleren: %d %+v", s, j)
	}
	if e.ai.Tick(context.Background()) {
		t.Fatal("een geannuleerde vraag liep toch")
	}
}

// TestAIViewerReads: het model kiest wat het leest, maar ClusterForge beslist
// wat een kijker krijgt: geen logs en geen voorstellen, ook als het model ze
// toch vraagt. Een beheerder krijgt ze wel.
func TestAIViewerReads(t *testing.T) {
	e, c, f := aiSetup(t)
	in := aiSettingsIn(f.srv.URL)
	in["viewer_access"], in["password"] = true, "een-lang-wachtwoord"
	if s := c.do("PUT", "/api/v1/ai/settings", in, nil); s != http.StatusOK {
		t.Fatalf("viewers toelaten: %d", s)
	}
	var n node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "log1"}, &n)
	d := startDockerNode(t, e, c, n.ID, strings.Repeat("a", 32))
	writeStackFile(t, filepath.Join(d.root, "var/log/syslog"), time.Now().UTC().Format(time.RFC3339)+" log1 sudo[1]: regel-uit-het-logboek\n")
	eventually(t, "de agent", func() bool {
		var out struct {
			Nodes []logNodeT `json:"nodes"`
		}
		return c.do("GET", "/api/v1/logs/nodes", nil, &out) == http.StatusOK && len(out.Nodes) == 1 && out.Nodes[0].Online && out.Nodes[0].Supported
	})
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("kijker", "een-lang-wachtwoord", "")
	for _, who := range []struct {
		name string
		c    *client
		ok   bool
	}{{"beheerder", c, true}, {"kijker", v, false}} {
		f.script(`{"lezen":[{"tool":"versies","invoer":{}},{"tool":"ai_voorstellen","invoer":{}},{"tool":"logs","invoer":{"node":"log1","soort":"file",`+
			`"bron":"/var/log/syslog","sinds":"1h","zoek":"","niveau":""}}],"antwoord":"","acties":[]}`, `{"lezen":[],"antwoord":"Klaar.","acties":[]}`)
		var cv gen.AiConversationDetail
		if s := who.c.do("POST", "/api/v1/ai/conversations", map[string]any{"question": "lees de logs van log1"}, &cv); s != http.StatusAccepted {
			t.Fatalf("%s vraagt: %d", who.name, s)
		}
		e.aiTick(t)
		who.c.do("GET", "/api/v1/ai/conversations/"+cv.Id.String(), nil, &cv)
		if len(cv.Messages) != 2 || cv.Messages[1].Meta.Reads == nil || len(*cv.Messages[1].Meta.Reads) != 3 {
			t.Fatalf("%s: %+v", who.name, cv)
		}
		reads := *cv.Messages[1].Meta.Reads
		_, chats := f.requests()
		msgs := chats[len(chats)-1].Messages
		log := strings.Contains(msgs[len(msgs)-1].Content, "regel-uit-het-logboek")
		if !reads[0].Ok || reads[1].Ok != who.ok || reads[2].Ok != who.ok || log != who.ok {
			t.Errorf("%s: %+v, logregel bij het model: %v", who.name, reads, log)
		}
	}
}

// TestAIScan: de scan leest de hele toestand, de ernstigste bevinding
// komt eerst, een vreemde link valt weg en een actie wordt een voorstel.
func TestAIScan(t *testing.T) {
	e, c, f := aiSetup(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'degraded')`); err != nil {
		t.Fatal(err)
	}
	f.script(`{"samenvatting":"Eén cluster is verminderd.","bevindingen":[` +
		`{"titel":"Oude logs","ernst":"laag","impact":"geen","oorzaak":"logrotatie","oplossing":"opruimen","verwijzing":"https://evil.example/x","acties":[]},` +
		`{"titel":"Cluster Web verminderd","ernst":"kritiek","impact":"web traag","oorzaak":"een node ligt plat","oplossing":"node nakijken",` +
		`"verwijzing":"/clusters","acties":[{"actie":"aandacht_wegzetten","parameters":{"regel":"clusters-degraded","dagen":1,"reden":"bekend"},"reden":"bekend"},` +
		`{"actie":"bestaat_niet","parameters":{},"reden":"x"}]},` +
		`{"titel":"Vreemde ernst","ernst":"dringend","impact":"?","oorzaak":"?","oplossing":"?","verwijzing":"","acties":[]},` +
		`{"titel":"  ","ernst":"hoog","impact":"","oorzaak":"","oplossing":"","verwijzing":"","acties":[]}]}`)
	var job gen.AiJob
	if s := c.do("POST", "/api/v1/ai/scans", nil, &job); s != http.StatusAccepted || job.Kind != gen.AiJobKindScan {
		t.Fatalf("scan starten: %d %+v", s, job)
	}
	var ae apiErr
	if s := c.do("POST", "/api/v1/ai/scans", nil, &ae); s != http.StatusConflict || ae.Code != "busy" {
		t.Fatalf("tweede scan: %d %+v", s, ae)
	}
	e.aiTick(t)
	var scans struct {
		Items []gen.AiScan `json:"items"`
	}
	if s := c.do("GET", "/api/v1/ai/scans", nil, &scans); s != http.StatusOK || len(scans.Items) != 1 {
		t.Fatalf("scans: %d %+v", s, scans)
	}
	sc := scans.Items[0]
	if sc.Summary != "Eén cluster is verminderd." || sc.Model != "qwen3.5:9b" || sc.InputChars == 0 || len(sc.Findings) != 3 {
		t.Fatalf("scan: %+v", sc)
	}
	got := []string{}
	for _, fd := range sc.Findings {
		got = append(got, string(fd.Severity)+" "+fd.Title)
	}
	if !slices.Equal(got, []string{"kritiek Cluster Web verminderd", "middel Vreemde ernst", "laag Oude logs"}) {
		t.Fatalf("volgorde: %v", got)
	}
	crit, low := sc.Findings[0], sc.Findings[2]
	if low.Link != "" || crit.Link != "/clusters" || len(crit.Actions) != 1 || len(crit.Notes) != 1 || !strings.Contains(crit.Notes[0], "onbekende actie bestaat_niet") {
		t.Fatalf("bevindingen: %+v", sc.Findings)
	}
	if len(sc.Actions) != 1 || sc.Actions[0].Id.String() != crit.Actions[0] || sc.Actions[0].Source != gen.AiActionSourceScan || sc.Actions[0].Reason != "bekend" {
		t.Fatalf("voorstellen van de scan: %+v", sc.Actions)
	}
	if sid, err := sc.Actions[0].ScanId.Get(); err != nil || sid != sc.Id {
		t.Fatalf("scan_id: %v", sc.Actions[0].ScanId)
	}
	var st gen.AiStatus
	c.do("GET", "/api/v1/ai/status", nil, &st)
	if last, err := st.LastScan.Get(); err != nil || last.Id != sc.Id || st.PendingActions != 1 {
		t.Fatalf("status na de scan: %+v", st)
	}
	// De opdracht: de toestand in delen, met de clusters.
	_, chats := f.requests()
	if len(chats) != 1 || !strings.Contains(chats[0].Messages[1].Content, "## ") || !strings.Contains(chats[0].Messages[1].Content, "Web") {
		t.Fatalf("scanvraag: %+v", chats)
	}
	f.checkOnlyAllowed(t)
	// Weigeren; daarna kan uitvoeren niet meer.
	var a gen.AiAction
	if s := c.do("POST", "/api/v1/ai/actions/"+sc.Actions[0].Id.String()+"/reject", map[string]any{"reason": "bewust"}, &a); s != http.StatusOK || a.Status != gen.AiActionStatusRejected {
		t.Fatalf("weigeren: %d %+v", s, a)
	}
	if s := c.do("POST", "/api/v1/ai/actions/"+sc.Actions[0].Id.String()+"/execute", map[string]any{}, &ae); s != http.StatusConflict {
		t.Fatalf("uitvoeren na weigeren: %d", s)
	}
	var pending struct {
		Items   []gen.AiAction `json:"items"`
		Pending int            `json:"pending"`
	}
	if s := c.do("GET", "/api/v1/ai/actions?status=rejected", nil, &pending); s != http.StatusOK || len(pending.Items) != 1 || pending.Pending != 0 {
		t.Fatalf("voorstellen: %d %+v", s, pending)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('ai.scan_finished', 'ai.action_rejected')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("logboek: %d %v", n, err)
	}
}

// TestAIAPI: de AI-API voor een AI buiten ClusterForge. Lezen als
// alleen-lezen gebruiker zonder geheimen, acties alleen als voorstel, alles
// in het auditlog en per scope.
func TestAIAPI(t *testing.T) {
	e, c, _ := aiSetup(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'degraded')`); err != nil {
		t.Fatal(err)
	}
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web1", "primary_ip": "192.168.77.31"}, nil); s != http.StatusCreated {
		t.Fatalf("node: %d", s)
	}
	all, allID := aiMint(t, c, "ai-alles", []string{"ai.read", "ai.logs", "ai.propose"})
	read, _ := aiMint(t, c, "ai-lezen", []string{"ai.read"})
	other, _ := aiMint(t, c, "ai-ander", []string{"ai.propose"})
	dash, _ := aiMint(t, c, "dashboard", []string{"dashboard"})
	plain, _ := aiMint(t, c, "zonder-scope", nil)

	// De index.
	var idx struct {
		Name  string `json:"name"`
		Token struct {
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
		} `json:"token"`
		Endpoints []aiEndpoint `json:"endpoints"`
		Rules     []string     `json:"rules"`
	}
	if s, h := aiCall(t, c, "GET", "/api/ai/v1/", all, nil, &idx); s != http.StatusOK || idx.Token.Name != "ai-alles" || len(idx.Token.Scopes) != 3 ||
		len(idx.Endpoints) != len(aiEndpoints) || len(idx.Rules) == 0 || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("index: %d %+v", s, idx)
	}
	// Zonder AI-scope, zonder token of met een fout token: niet.
	for name, tok := range map[string]string{"dashboard": dash, "zonder scope": plain} {
		if s, _ := aiCall(t, c, "GET", "/api/ai/v1/", tok, nil, nil); s != http.StatusForbidden {
			t.Fatalf("%s: %d", name, s)
		}
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/", "", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("zonder token: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/", "cfa_fout", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("fout token: %d", s)
	}
	// Een AI-token leest de dashboard-API niet (scheiding van scopes).
	if s, _ := aiCall(t, c, "GET", "/api/dashboard/v1/", all, nil, nil); s != http.StatusForbidden {
		t.Fatalf("dashboard met AI-token: %d", s)
	}
	// Een sessie is geen token.
	if s := c.do("GET", "/api/ai/v1/", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("met een sessie: %d", s)
	}

	// Het tool-schema per scope en per formaat.
	var tools struct {
		Tools []gen.AiToolDef `json:"tools"`
	}
	aiCall(t, c, "GET", "/api/ai/v1/tools", read, nil, &tools)
	readNames := map[string]string{}
	for _, td := range tools.Tools {
		readNames[td.Name] = string(td.Kind)
		if td.Parameters["type"] != "object" {
			t.Fatalf("schema van %s: %+v", td.Name, td.Parameters)
		}
	}
	if readNames["aandacht"] != "read" || readNames["logs"] != "" || readNames["aandacht_wegzetten"] != "" {
		t.Fatalf("tools met ai.read: %v", readNames)
	}
	aiCall(t, c, "GET", "/api/ai/v1/tools", all, nil, &tools)
	allNames := map[string]gen.AiToolDef{}
	for _, td := range tools.Tools {
		allNames[td.Name] = td
	}
	if allNames["logs"].Kind != "read" || allNames["aandacht_wegzetten"].Kind != "action" || allNames["commando_uitvoeren"].Name != "" {
		t.Fatalf("tools met alle scopes: %v", slices.Collect(maps.Keys(allNames)))
	}
	if r := allNames["node_herstarten"]; r.Risk == nil || *r.Risk != "hoog" || !strings.Contains(r.Description, "bevestigt") {
		t.Fatalf("actie in het schema: %+v", r)
	}
	var oa struct {
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name       string         `json:"name"`
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/tools?format=openai", all, nil, &oa); s != http.StatusOK || len(oa.Tools) != len(tools.Tools) ||
		oa.Tools[0].Type != "function" || oa.Tools[0].Function.Name == "" || oa.Tools[0].Function.Parameters == nil {
		t.Fatalf("openai: %d %+v", s, oa.Tools[:1])
	}
	var an struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"input_schema"`
		} `json:"tools"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/tools?format=anthropic", all, nil, &an); s != http.StatusOK || len(an.Tools) != len(tools.Tools) || an.Tools[0].InputSchema == nil {
		t.Fatalf("anthropic: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/tools?format=xml", all, nil, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekend formaat: %d", s)
	}

	// Een leestool.
	var out struct {
		Kind   string          `json:"kind"`
		Result json.RawMessage `json:"result"`
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht", read, map[string]any{}, &out); s != http.StatusOK || out.Kind != "read" ||
		!strings.Contains(string(out.Result), "clusters-degraded") {
		t.Fatalf("aandacht: %d %s", s, out.Result)
	}
	var ae apiErr
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht", read, map[string]any{"x": 1}, &ae); s != http.StatusBadRequest {
		t.Fatalf("onbekende invoer: %d %+v", s, ae)
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/logs", read, map[string]any{}, nil); s != http.StatusForbidden {
		t.Fatalf("logs zonder ai.logs: %d", s)
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/bestaat_niet", all, map[string]any{}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekende tool: %d", s)
	}

	// Een actie wordt een voorstel; met dezelfde aanroep hetzelfde voorstel.
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht_wegzetten", read, map[string]any{}, nil); s != http.StatusForbidden {
		t.Fatalf("voorstellen zonder ai.propose: %d", s)
	}
	in := map[string]any{"regel": "clusters-degraded", "dagen": 1, "reden": "bekend probleem"}
	var prop struct {
		Kind    string       `json:"kind"`
		Action  gen.AiAction `json:"action"`
		Message string       `json:"message"`
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht_wegzetten", all, in, &prop); s != http.StatusAccepted || prop.Kind != "action" ||
		prop.Action.Status != gen.AiActionStatusPending || prop.Action.Source != gen.AiActionSourceApi || prop.Action.TokenName == nil ||
		*prop.Action.TokenName != "ai-alles" || !strings.Contains(prop.Message, "bevestigt") {
		t.Fatalf("voorstel: %d %+v", s, prop)
	}
	first := prop.Action.Id
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht_wegzetten", all, in, &prop); s != http.StatusAccepted || prop.Action.Id != first {
		t.Fatalf("hetzelfde voorstel nog eens: %d %v", s, prop.Action.Id)
	}
	for name, bad := range map[string]map[string]any{
		"onbekende parameter": {"regel": "clusters-degraded", "dagen": 1, "reden": "x", "kleur": "rood"},
		"dagen 3":             {"regel": "clusters-degraded", "dagen": 3, "reden": "x"},
		"zonder regel":        {"dagen": 1, "reden": "x"},
	} {
		if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/aandacht_wegzetten", all, bad, &ae); s != http.StatusBadRequest || ae.Code != "validation" {
			t.Fatalf("%s: %d %+v", name, s, ae)
		}
	}
	// Commando's alleen als een beheerder ze toelaat.
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/commando_uitvoeren", all, map[string]any{"node": "web1", "script": "uptime"}, &ae); s != http.StatusBadRequest ||
		!strings.Contains(ae.Message, "commando's voorstellen staat uit") {
		t.Fatalf("commando: %d %+v", s, ae)
	}
	// Een onbekende node: geen voorstel.
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/schijf_meten", all, map[string]any{"node": "bestaat-niet"}, &ae); s != http.StatusBadRequest && s != http.StatusNotFound {
		t.Fatalf("onbekende node: %d %+v", s, ae)
	}

	// De voorstellen van het token.
	var acts struct {
		Items []gen.AiAction `json:"items"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/actions", all, nil, &acts); s != http.StatusOK || len(acts.Items) != 1 || acts.Items[0].Id != first {
		t.Fatalf("voorstellen: %d %+v", s, acts)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/actions?status=raar", all, nil, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekende status: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/actions/"+first.String(), read, nil, nil); s != http.StatusForbidden {
		t.Fatalf("voorstel lezen zonder ai.propose: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/actions/"+first.String(), other, nil, nil); s != http.StatusNotFound {
		t.Fatalf("voorstel van een ander token: %d", s)
	}
	if s, _ := aiCall(t, c, "DELETE", "/api/ai/v1/actions/"+first.String(), other, nil, nil); s != http.StatusNotFound {
		t.Fatalf("intrekken door een ander token: %d", s)
	}
	// De beheerder ziet het voorstel met de naam van het token.
	var adm struct {
		Items []gen.AiAction `json:"items"`
	}
	if c.do("GET", "/api/v1/ai/actions?status=pending", nil, &adm); len(adm.Items) != 1 || adm.Items[0].TokenName == nil || *adm.Items[0].TokenName != "ai-alles" {
		t.Fatalf("voorstellen voor de beheerder: %+v", adm)
	}
	var a gen.AiAction
	if s, _ := aiCall(t, c, "DELETE", "/api/ai/v1/actions/"+first.String(), all, nil, &a); s != http.StatusOK || a.Status != gen.AiActionStatusRejected {
		t.Fatalf("intrekken: %d %+v", s, a)
	}
	if s, _ := aiCall(t, c, "DELETE", "/api/ai/v1/actions/"+first.String(), all, nil, &ae); s != http.StatusConflict || ae.Code != "not_pending" {
		t.Fatalf("nog eens intrekken: %d %+v", s, ae)
	}

	// De toestand.
	var state struct {
		Sections []struct {
			Title string   `json:"title"`
			Lines []string `json:"lines"`
		} `json:"sections"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/state", read, nil, &state); s != http.StatusOK || len(state.Sections) == 0 {
		t.Fatalf("toestand: %d %+v", s, state)
	}
	var text string
	if s, h := aiCall(t, c, "GET", "/api/ai/v1/state?format=text&max=5000", read, nil, &text); s != http.StatusOK ||
		!strings.HasPrefix(h.Get("Content-Type"), "text/plain") || !strings.Contains(text, "## ") || len(text) > 6000 {
		t.Fatalf("toestand als tekst: %d %q", s, text)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/state?format=pdf", read, nil, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekend formaat: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/state", other, nil, nil); s != http.StatusForbidden {
		t.Fatalf("toestand zonder ai.read: %d", s)
	}

	// Elke GET van de API, als alleen-lezen gebruiker.
	var clusters struct {
		Items []struct {
			Slug string `json:"slug"`
		} `json:"items"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/clusters", read, nil, &clusters); s != http.StatusOK || len(clusters.Items) != 1 || clusters.Items[0].Slug != "web" {
		t.Fatalf("clusters: %d %+v", s, clusters)
	}
	var nodes struct {
		Items []map[string]any `json:"items"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/nodes?limit=5", read, nil, &nodes); s != http.StatusOK || len(nodes.Items) != 1 {
		t.Fatalf("nodes: %d %+v", s, nodes)
	}
	var spec string
	if s, h := aiCall(t, c, "GET", "/api/ai/v1/read/openapi.yaml", read, nil, &spec); s != http.StatusOK ||
		!strings.HasPrefix(h.Get("Content-Type"), "application/yaml") || !strings.HasPrefix(spec, "openapi:") {
		t.Fatalf("openapi.yaml: %d %q %q", s, h.Get("Content-Type"), spec[:min(len(spec), 40)])
	}
	// Alleen-lezen: wat een kijker niet mag, mag de AI ook niet.
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/events", read, nil, nil); s != http.StatusForbidden {
		t.Fatalf("logboek (alleen beheerders): %d", s)
	}
	// Gebruikers, logins, sleutels, tokens, consoles, exports en downloads:
	// nooit, ook niet diep in een pad.
	id := uuid.NewString()
	for _, p := range []string{"users", "auth/me", "api-tokens", "enrollment-tokens", "security/import-tokens", "security/oidc", "audit/export",
		"ai/actions", "assistant/conversations", "stream", "nodes/" + id + "/console", "opnsense/backups/" + id + "/download",
		"pbs/servers/" + id + "/tokens", "clusters/" + id + "/git/export", "proxmox/" + id + "/Secret", "x/revealed", "docs/download"} {
		if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/"+p, read, nil, &ae); s != http.StatusForbidden || !strings.Contains(ae.Message, "niet beschikbaar voor de AI") {
			t.Fatalf("/read/%s: %d %+v", p, s, ae)
		}
	}
	// Logs (ook via /read) alleen met ai.logs, zoals de tools logs en
	// kube_logs.
	for _, p := range []string{"kubernetes/clusters/" + id + "/logs", "logs/nodes", "nodes/" + id + "/log-sources", "monitor/firewall-logs",
		"pve/datacenters/thuislab/api?path=/nodes/pve1/journal", "pbs/servers/" + id + "/api?path=/nodes/localhost/syslog",
		"opnsense/firewalls/" + id + "/api?path=diagnostics/firewall/log"} {
		if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/"+p, read, nil, &ae); s != http.StatusForbidden || !strings.Contains(ae.Message, "ai.logs") {
			t.Fatalf("/read/%s zonder ai.logs: %d %+v", p, s, ae)
		}
		ae = apiErr{}
		if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/"+p, all, nil, &ae); strings.Contains(ae.Message, "ai.logs") {
			t.Fatalf("/read/%s met ai.logs: %d %+v", p, s, ae)
		}
	}
	for _, p := range []string{"/api/ai/v1/read/", "/api/ai/v1/read/clusters/../users", "/api/ai/v1/read/clusters/./x",
		// An encoded question mark would hide its parameters from the checks above.
		"/api/ai/v1/read/pve/datacenters/thuislab/api%3Fpath=/nodes/pve1/journal"} {
		if s, _ := aiCall(t, c, "GET", p, read, nil, nil); s != http.StatusBadRequest {
			t.Fatalf("%s: %d", p, s)
		}
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/read/clusters", other, nil, nil); s != http.StatusForbidden {
		t.Fatalf("lezen zonder ai.read: %d", s)
	}
	// Schrijven via /read of /state bestaat niet.
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/read/clusters", all, map[string]any{}, nil); s != http.StatusMethodNotAllowed {
		t.Fatalf("POST /read: %d", s)
	}
	if s, _ := aiCall(t, c, "DELETE", "/api/ai/v1/state", all, nil, nil); s != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /state: %d", s)
	}

	// Het auditlog van het token: alleen zijn eigen regels.
	var audit struct {
		Items []gen.AiAuditEntry `json:"items"`
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/audit", all, nil, &audit); s != http.StatusOK || len(audit.Items) == 0 {
		t.Fatalf("auditlog: %d", s)
	}
	kinds := map[string]bool{}
	for _, it := range audit.Items {
		if it.TokenName != "ai-alles" || it.Source != gen.AiAuditEntrySourceApi {
			t.Fatalf("regel van een ander: %+v", it)
		}
		kinds[string(it.Kind)] = true
	}
	if !kinds["propose"] || !kinds["reject"] {
		t.Fatalf("auditlog van het token: %v", kinds)
	}
	var readAudit struct {
		Items []gen.AiAuditEntry `json:"items"`
	}
	aiCall(t, c, "GET", "/api/ai/v1/audit?limit=500", read, nil, &readAudit)
	denied, readOK := false, false
	for _, it := range readAudit.Items {
		if it.TokenName != "ai-lezen" {
			t.Fatalf("regel van een ander token: %+v", it)
		}
		if it.Tool == "GET /api/v1/users" && it.Status == http.StatusForbidden {
			denied = true
		}
		if it.Tool == "GET /api/v1/clusters" && it.Ok {
			readOK = true
		}
	}
	if !denied || !readOK {
		t.Fatalf("auditlog van het leestoken: %+v", readAudit.Items)
	}
	// De beheerder ziet alles in het auditlog, met de naam van het token.
	var full struct {
		Items []gen.AiAuditEntry `json:"items"`
	}
	c.do("GET", "/api/v1/ai/audit?limit=500", nil, &full)
	if !slices.ContainsFunc(full.Items, func(it gen.AiAuditEntry) bool { return it.TokenName == "ai-alles" && it.Kind == "propose" }) {
		t.Fatalf("auditlog voor de beheerder: %d regels", len(full.Items))
	}
	// Een ingetrokken token werkt niet meer.
	if s := c.do("DELETE", "/api/v1/api-tokens/"+allID.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("token intrekken: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/", all, nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("ingetrokken token: %d", s)
	}
	// Met de plugin uit bestaat de AI-API niet meer.
	if s := c.do("PUT", "/api/v1/plugins/ai", map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin uit: %d", s)
	}
	var off aiErr
	if s, _ := aiCall(t, c, "GET", "/api/ai/v1/tools", read, nil, &off); s != http.StatusNotFound || off.Code != "plugin_off" {
		t.Fatalf("AI-API met de plugin uit: %d %+v", s, off)
	}
}

// TestAIReadMask: /read haalt geheime velden uit elk antwoord, ook diep,
// en laat getallen zoals ze zijn.
func TestAIReadMask(t *testing.T) {
	in := `{"name":"pve1","password":"x","token_id":"root@pam!cf","nested":[{"private_key":"k","kubeconfig":"y","db_password":"z","ok":2.50,` +
		`"big":12345678901234567890}],"otpauth_url":"otpauth://x","recovery_codes":["a"],"ip":"10.0.0.1"}`
	out, ok := maskJSON([]byte(in))
	if !ok {
		t.Fatal("niet te lezen")
	}
	s := string(out)
	for _, secret := range []string{"password", "token_id", "private_key", "kubeconfig", "db_password", "otpauth", "recovery_codes", `"ip"`} {
		if strings.Contains(s, secret) {
			t.Fatalf("%s staat er nog in: %s", secret, s)
		}
	}
	if !strings.Contains(s, `"ok":2.50`) || !strings.Contains(s, `12345678901234567890`) || !strings.Contains(s, `"name":"pve1"`) {
		t.Fatalf("gewone velden: %s", s)
	}
	if _, ok := maskJSON([]byte(`{"a":`)); ok {
		t.Fatal("kapotte JSON gelezen")
	}
	for p, want := range map[string]bool{
		"/clusters": false, "/nodes/x/facts": false, "/tokens": true, "/x/Tokens": true, "/x/download": true, "/x/console": true,
		"/users/x": true, "/users": true, "/userstats": true, "/x/unrevealed": true, "/ai": true, "/aiverslag": false,
		"/config-files/compare": true, "/config-backups/versions/x/diff": true, "/commands": true, "/newthing": true, "/openapi.yaml": false,
	} {
		if aiReadDenied(p) != want {
			t.Fatalf("aiReadDenied(%q) = %v", p, !want)
		}
	}
}

// aiFakeResolver geeft voor elke naam dezelfde node en hetzelfde cluster,
// zodat de test elke actie bouwt zonder echte nodes.
type aiFakeResolver struct{ node, cluster aiops.Target }

func (r aiFakeResolver) Cluster(context.Context, assistant.Caller, string) (aiops.Target, error) {
	return r.cluster, nil
}

func (r aiFakeResolver) Node(context.Context, assistant.Caller, string) (aiops.Target, error) {
	return r.node, nil
}

func (r aiFakeResolver) Heal(context.Context, assistant.Caller, string) (string, string, error) {
	return "galera:" + r.cluster.ID.String(), "0123abcd", nil
}

// aiActionArgs geeft de parameters voor elke vorm van een actie: met een
// node en met een cluster als ze allebei kunnen, en met ja en nee.
func aiActionArgs(spec aiops.ActionSpec) []aiops.Args {
	val := func(p aiops.Param) any {
		switch p.Name {
		case "taak", "cronjob", "incident", "test":
			return uuid.NewString()
		case "eventid":
			return "12345"
		case "regel":
			return "clusters-degraded"
		case "dagen":
			return float64(7)
		case "container":
			return "nginx"
		}
		switch p.Type {
		case "boolean":
			return true
		case "integer":
			return float64(1)
		}
		return "test"
	}
	base := aiops.Args{}
	var hasNode, hasCluster, hasBool bool
	for _, p := range spec.Params {
		switch p.Name {
		case "node":
			hasNode = true
		case "cluster":
			hasCluster = true
		default:
			base[p.Name] = val(p)
			hasBool = hasBool || p.Type == "boolean"
		}
	}
	var out []aiops.Args
	with := func(k string) aiops.Args {
		a := maps.Clone(base)
		a[k] = "x"
		return a
	}
	switch {
	case hasNode && hasCluster:
		out = append(out, with("node"), with("cluster"))
	case hasNode:
		out = append(out, with("node"))
	case hasCluster:
		out = append(out, with("cluster"))
	default:
		out = append(out, base)
	}
	if hasBool {
		no := maps.Clone(out[0])
		for _, p := range spec.Params {
			if p.Type == "boolean" {
				no[p.Name] = false
			}
		}
		out = append(out, no)
	}
	return out
}

// TestAIActionRoutes: elke actie die de AI kan voorstellen, is een
// bestaande aanroep van de API met een body die de handler aanvaardt, ook
// met de bevestigingen die de knop vraagt. Zo faalt een bevestigde actie
// nooit op een verkeerd pad of veld, en zet de plugin van het pad de actie
// uit.
func TestAIActionRoutes(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	// Alle plugins aan: een actie moet de route van haar plugin raken.
	for range plugins.Catalog {
		more := false
		for _, p := range plugins.Catalog {
			if !e.api.plugins.Enabled(p.Key) {
				if _, err := e.api.plugins.Set(ctx, events.System(), p.Key, true); err == nil {
					more = true
				}
			}
		}
		if !more {
			break
		}
	}
	u, err := store.New(e.pool).GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{User: u}
	px := uuid.New()
	r := aiFakeResolver{
		node:    aiops.Target{ID: uuid.New(), Name: "web1", ClusterName: "Web", ProxmoxID: &px, VMID: 101},
		cluster: aiops.Target{ID: uuid.New(), Name: "Web", Slug: "web"},
	}
	confirm := map[string]string{"confirm": "web", "password": "een-lang-wachtwoord", "totp_code": "123456"}
	doc, err := openapi3.NewLoader().LoadFromData(api.Spec)
	if err != nil {
		t.Fatal(err)
	}
	// Docker en Zabbix draaien niet in de testomgeving: daar volstaat dat
	// de handler de body aanvaardde (hij leest hem eerst) en het schema klopt.
	notHere := map[string]bool{"/docker/": e.api.docker == nil, "/zabbix/": e.api.zabbixMon == nil}
	for _, spec := range aiops.Catalog {
		if spec.Route == "" || spec.Label == "" || spec.Description == "" || !slices.Contains([]string{aiops.RiskLow, aiops.RiskMedium, aiops.RiskHigh}, spec.Risk) {
			t.Errorf("%s: onvolledig", spec.Name)
		}
		for _, args := range aiActionArgs(spec) {
			call, err := spec.Build(ctx, r, assistant.Caller{Principal: p}, args)
			if err != nil {
				t.Errorf("%s %v: %v", spec.Name, args, err)
				continue
			}
			if call.Title == "" || !strings.HasPrefix(call.Path, "/") {
				t.Errorf("%s: titel %q, pad %q", spec.Name, call.Title, call.Path)
			}
			if plugins.Owner(spec.Route) != plugins.Owner(call.Path) {
				t.Errorf("%s: de route %s hoort bij plugin %q, het pad %s bij %q", spec.Name, spec.Route, plugins.Owner(spec.Route), call.Path, plugins.Owner(call.Path))
			}
			body := maps.Clone(call.Body)
			for _, f := range spec.ConfirmFields {
				if body == nil {
					body = map[string]any{}
				}
				body[f] = confirm[f]
			}
			// De aanroep staat in de beschrijving van de API, en de body
			// (met de bevestigingen) past in haar schema.
			tmpl, op := aiSpecOp(doc, call.Method, call.Path)
			if op == nil {
				t.Errorf("%s: %s %s staat niet in openapi.yaml", spec.Name, call.Method, call.Path)
				continue
			}
			if body != nil {
				var v any
				b, _ := json.Marshal(body)
				_ = json.Unmarshal(b, &v)
				switch {
				case op.RequestBody == nil || op.RequestBody.Value.Content.Get("application/json") == nil:
					t.Errorf("%s: %s %s heeft geen body", spec.Name, call.Method, tmpl)
				default:
					sch := op.RequestBody.Value.Content.Get("application/json").Schema.Value
					if err := sch.VisitJSON(v, openapi3.MultiErrors()); err != nil {
						t.Errorf("%s: de body past niet in het schema van %s %s: %v", spec.Name, call.Method, tmpl, err)
					}
					if extra := aiStrict(v, sch, ""); len(extra) > 0 {
						t.Errorf("%s: velden die %s %s niet kent: %v", spec.Name, call.Method, tmpl, extra)
					}
				}
			} else if op.RequestBody != nil && op.RequestBody.Value.Required {
				t.Errorf("%s: %s %s vraagt een body", spec.Name, call.Method, tmpl)
			}
			status, out, _ := e.api.runInner(ctx, p, call.Method, call.Path, body)
			var er aiErr
			_ = json.Unmarshal(out, &er)
			t.Logf("%-22s %-6s %-60s → %d %s %s", spec.Name, call.Method, call.Path, status, cmpOr(er.Code, er.Error), er.Message)
			switch {
			case status == http.StatusMethodNotAllowed || (status == http.StatusNotFound && er.Message == "onbekend endpoint"):
				t.Errorf("%s: %s %s bestaat niet (%d)", spec.Name, call.Method, call.Path, status)
			case status == http.StatusBadRequest && strings.HasPrefix(er.Message, "ongeldige JSON"):
				t.Errorf("%s: de body past niet bij %s %s: %s", spec.Name, call.Method, call.Path, er.Message)
			case er.Error == "plugin_off":
				t.Errorf("%s: %s", spec.Name, er.Message)
			case status >= 500 && !notHere[aiTop(call.Path)]:
				t.Errorf("%s: %s %s gaf %d %s", spec.Name, call.Method, call.Path, status, er.Message)
			}
		}
	}
}

// aiTop is het eerste deel van een pad, zoals /docker/.
func aiTop(p string) string {
	seg, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	return "/" + seg + "/"
}

// aiSpecOp zoekt de bewerking in de beschrijving van de API voor een echt
// pad (het sjabloon met de meeste vaste delen).
func aiSpecOp(doc *openapi3.T, method, path string) (string, *openapi3.Operation) {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	best, bestLit := "", -1
	var op *openapi3.Operation
	for tmpl, item := range doc.Paths.Map() {
		ts := strings.Split(strings.Trim(tmpl, "/"), "/")
		if len(ts) != len(segs) {
			continue
		}
		lit, ok := 0, true
		for i, x := range ts {
			if strings.HasPrefix(x, "{") {
				continue
			}
			if x != segs[i] {
				ok = false
				break
			}
			lit++
		}
		if o := item.GetOperation(method); ok && o != nil && lit > bestLit {
			best, bestLit, op = tmpl, lit, o
		}
	}
	return best, op
}

// aiStrict geeft de velden in v die het schema niet kent: de API leest
// JSON strikt, een onbekend veld is een fout.
func aiStrict(v any, s *openapi3.Schema, at string) []string {
	if s == nil {
		return nil
	}
	var out []string
	switch x := v.(type) {
	case map[string]any:
		props := map[string]*openapi3.SchemaRef{}
		var collect func(s *openapi3.Schema)
		collect = func(s *openapi3.Schema) {
			for k, p := range s.Properties {
				props[k] = p
			}
			for _, a := range s.AllOf {
				if a.Value != nil {
					collect(a.Value)
				}
			}
		}
		collect(s)
		free := len(props) == 0 || s.AdditionalProperties.Schema != nil || (s.AdditionalProperties.Has != nil && *s.AdditionalProperties.Has)
		for k, e := range x {
			p, ok := props[k]
			switch {
			case !ok && !free:
				out = append(out, at+k)
			case ok:
				out = append(out, aiStrict(e, p.Value, at+k+".")...)
			}
		}
	case []any:
		if s.Items != nil {
			for i, e := range x {
				out = append(out, aiStrict(e, s.Items.Value, fmt.Sprintf("%s%d.", at, i))...)
			}
		}
	}
	return out
}

// TestAIExecuteFailure: een knop die faalt, een server die stopte tijdens
// het uitvoeren of een panic: de actie staat dan op mislukt, niet voor
// altijd op lopend.
func TestAIExecuteFailure(t *testing.T) {
	e, c, _ := aiSetup(t)
	tok, _ := aiMint(t, c, "ai-alles", []string{"ai.read", "ai.propose"})
	id := uuid.NewString()
	var prop struct {
		Action gen.AiAction `json:"action"`
	}
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/taak_opnieuw", tok, map[string]any{"taak": id}, &prop); s != http.StatusAccepted {
		t.Fatalf("voorstel: %d", s)
	}
	// De taak bestaat niet: de knop antwoordt met een fout, de actie is
	// mislukt met die fout.
	var res gen.AiExecuteResult
	if s := c.do("POST", "/api/v1/ai/actions/"+prop.Action.Id.String()+"/execute", map[string]any{}, &res); s != http.StatusOK ||
		res.Action.Status != gen.AiActionStatusFailed || res.Status < 400 {
		t.Fatalf("uitvoeren van een onbekende taak: %d %+v", s, res)
	}
	if rs, err := res.Action.ResultStatus.Get(); err != nil || rs != res.Status {
		t.Fatalf("result_status: %v", res.Action.ResultStatus)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = 'ai.action_failed' AND subject_id = $1`,
		prop.Action.Id.String()).Scan(&n); err != nil || n != 1 {
		t.Fatalf("logboek: %d %v", n, err)
	}
	// Een actie die nog liep toen de server stopte, blijft niet hangen.
	if s, _ := aiCall(t, c, "POST", "/api/ai/v1/tools/taak_annuleren", tok, map[string]any{"taak": id}, &prop); s != http.StatusAccepted {
		t.Fatalf("tweede voorstel: %d", s)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE ai_actions SET status = 'running', decided_at = now() - interval '2 hours' WHERE id = $1`,
		prop.Action.Id); err != nil {
		t.Fatal(err)
	}
	var a gen.AiAction
	if s := c.do("GET", "/api/v1/ai/actions/"+prop.Action.Id.String(), nil, &a); s != http.StatusOK || a.Status != gen.AiActionStatusFailed {
		t.Fatalf("onderbroken actie: %d %+v", s, a)
	}
	// Een panic in een handler wordt een fout van de aanroep.
	u, _ := store.New(e.pool).GetUserByUsername(context.Background(), "admin")
	e.api.inner = nil
	e.api.innerOnce = sync.Once{}
	panicky := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("kapot") })
	e.api.innerOnce.Do(func() { e.api.inner = panicky })
	status, out, _ := e.api.runInner(context.Background(), auth.Principal{User: u}, "POST", "/jobs/"+id+"/retry", nil)
	if status != http.StatusInternalServerError || !strings.Contains(string(out), "interne fout") {
		t.Fatalf("panic: %d %s", status, out)
	}
}

// TestOllamaAccess: de media-nodes met de AI-assistent (en ClusterForge
// zelf met de plugin ai) mogen naar de Ollama-poort van de AI-machine.
// ClusterForge zet daarvoor alleen eigen firewallregels op die node; de
// poort voor anderen dichtzetten is een keuze (standaard uit), en Ollama
// zelf blijft onaangeroerd.
func TestOllamaAccess(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var ai uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, primary_ip) VALUES ('lokaleai-1', '10.42.10.151') RETURNING id`).Scan(&ai); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO agents (id, node_id, nkey_public) VALUES (gen_random_uuid(), $1, $2)`, ai, "UTEST"+uuid.NewString())
	exec(`INSERT INTO firewall_nodes (node_id, mode) VALUES ($1, 'managed')`, ai)
	// Een eigen regel op de AI-machine: die raakt de plugin nooit.
	exec(`INSERT INTO firewall_rules (node_id, action, proto, port, source, comment) VALUES ($1, 'open', 'tcp', '8088', 'lan', 'aiverslag')`, ai)
	// Een lange naam met letters van twee bytes: het commentaar wordt
	// afgekapt op een hele letter.
	name := "a" + strings.Repeat("é", 30)
	var media uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, spec)
		VALUES ('media', $1, 'generic', 'prod', 'media-platform', '{"params":{"camera_nodes":1,"ollama_url":"http://10.42.10.151:11434"}}') RETURNING id`, name).Scan(&media); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{"jbogaertmedia", "jbogaertmedia2", "jbogaertmedia3"} {
		exec(`INSERT INTO nodes (hostname, primary_ip, cluster_id, role) VALUES ($1, $2, $3, 'node')`, h, fmt.Sprintf("10.42.10.%d", 146+i), media)
	}
	// De camera-node praat niet met Ollama.
	exec(`INSERT INTO nodes (hostname, primary_ip, cluster_id, role) VALUES ('camera1', '10.42.10.149', $1, 'camera')`, media)

	ours := func() []string {
		t.Helper()
		rows, err := e.pool.Query(ctx, `SELECT action || ' ' || proto || '/' || port || ' ' || source, comment FROM firewall_rules
			WHERE node_id = $1 AND comment LIKE 'ollama-toegang:%' ORDER BY 1`, ai)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var r, cm string
			if err := rows.Scan(&r, &cm); err != nil {
				t.Fatal(err)
			}
			if len(cm) > 60 || !utf8.ValidString(cm) {
				t.Fatalf("commentaar %q", cm)
			}
			out = append(out, strings.TrimSpace(r))
		}
		return out
	}
	var ov ollamaaccess.Overview
	if s := c.do("GET", "/api/v1/ollama-access", nil, &ov); s != http.StatusOK || len(ov.Targets) != 1 {
		t.Fatalf("overzicht: %d %+v", s, ov)
	}
	tg := ov.Targets[0]
	if tg.Host != "10.42.10.151" || tg.Port != "11434" || tg.NodeID == nil || *tg.NodeID != ai || tg.Firewall != "managed" ||
		!slices.Equal(tg.Users, []string{name}) || len(tg.Sources) != 3 || len(tg.Rules) != 3 || tg.Rules[0].Present || ov.Settings.OnlyAllowed {
		t.Fatalf("doel: %+v", tg)
	}
	// Het overzicht verandert niets.
	if got := ours(); len(got) != 0 {
		t.Fatalf("regels zonder sync: %v", got)
	}
	if s := c.do("POST", "/api/v1/ollama-access/sync", nil, &ov); s != http.StatusOK || !ov.Targets[0].Rules[0].Present || ov.SyncedAt == nil {
		t.Fatalf("sync: %d %+v", s, ov)
	}
	want := []string{"open tcp/11434 10.42.10.146", "open tcp/11434 10.42.10.147", "open tcp/11434 10.42.10.148"}
	if got := ours(); !slices.Equal(got, want) {
		t.Fatalf("regels: %v", got)
	}
	// Nog eens: niets dubbel.
	c.do("POST", "/api/v1/ollama-access/sync", nil, &ov)
	if got := ours(); !slices.Equal(got, want) {
		t.Fatalf("tweede sync: %v", got)
	}

	// Extra bronnen en de poort voor de rest dicht (een keuze).
	var ae apiErr
	for _, bad := range []string{"any", "geen-ip", "192.168.1.300"} {
		if s := c.do("PUT", "/api/v1/ollama-access", map[string]any{"extra_sources": []string{bad}, "only_allowed": false}, &ae); s != http.StatusBadRequest {
			t.Fatalf("extra bron %q: %d", bad, s)
		}
	}
	if s := c.do("PUT", "/api/v1/ollama-access", map[string]any{"extra_sources": []string{"192.168.90.0/24", " 192.168.90.0/24 ", ""}, "only_allowed": true}, &ov); s != http.StatusOK ||
		!slices.Equal(ov.Settings.ExtraSources, []string{"192.168.90.0/24"}) || !ov.Settings.OnlyAllowed {
		t.Fatalf("instellingen: %d %+v", s, ov.Settings)
	}
	want = []string{"close tcp/11434", "open tcp/11434 10.42.10.146", "open tcp/11434 10.42.10.147", "open tcp/11434 10.42.10.148",
		"open tcp/11434 192.168.90.0/24"}
	if got := ours(); !slices.Equal(got, want) {
		t.Fatalf("met extra bron en dicht: %v", got)
	}

	// Een tweede mediacluster gebruikt hetzelfde Ollama onder zijn
	// hostnaam: één doel, geen dubbele regels.
	e.oac.Resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "lokaleai-1.lan" {
			return []netip.Addr{netip.MustParseAddr("10.42.10.151")}, nil
		}
		return nil, fmt.Errorf("onbekend: %s", host)
	}
	var media2 uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, spec)
		VALUES ('media2', 'Media 2', 'generic', 'lab', 'media-platform', '{"params":{"ollama_url":"http://lokaleai-1.lan:11434"}}') RETURNING id`).Scan(&media2); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO nodes (hostname, primary_ip, cluster_id, role) VALUES ('media2-1', '10.42.10.150', $1, 'node')`, media2)
	if s := c.do("POST", "/api/v1/ollama-access/sync", nil, &ov); s != http.StatusOK || len(ov.Targets) != 1 || !slices.Equal(ov.Targets[0].Users, []string{name, "Media 2"}) {
		t.Fatalf("twee namen voor één Ollama: %d %+v", s, ov.Targets)
	}
	want = []string{"close tcp/11434", "open tcp/11434 10.42.10.146", "open tcp/11434 10.42.10.147", "open tcp/11434 10.42.10.148",
		"open tcp/11434 10.42.10.150", "open tcp/11434 192.168.90.0/24"}
	for range 2 {
		if got := ours(); !slices.Equal(got, want) {
			t.Fatalf("regels voor twee clusters: %v", got)
		}
		c.do("POST", "/api/v1/ollama-access/sync", nil, &ov)
	}
	exec(`UPDATE clusters SET spec = '{"params":{"ai_assistent":false}}' WHERE id = $1`, media2)

	// ClusterForge zelf met de plugin ai.
	e.oac.AIOn = func() bool { return e.api.plugins.Enabled("ai") }
	e.oac.AIURL = func(context.Context) string { return "http://10.42.10.151:11434" }
	e.oac.Self = func(context.Context) []string { return []string{"192.168.113.153"} }
	exec(`UPDATE clusters SET spec = '{"params":{"ai_assistent":false}}' WHERE id = $1`, media)
	c.do("POST", "/api/v1/ollama-access/sync", nil, &ov)
	if got := ours(); len(got) != 0 || len(ov.Targets) != 0 {
		t.Fatalf("zonder gebruikers: %v %+v", got, ov.Targets)
	}
	if s := c.do("PUT", "/api/v1/plugins/ai", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin ai: %d", s)
	}
	c.do("POST", "/api/v1/ollama-access/sync", nil, &ov)
	if len(ov.Targets) != 1 || !slices.Equal(ov.Targets[0].Users, []string{"ClusterForge (AI-assistent)"}) {
		t.Fatalf("ClusterForge zelf: %+v", ov.Targets)
	}
	want = []string{"close tcp/11434", "open tcp/11434 192.168.113.153", "open tcp/11434 192.168.90.0/24"}
	if got := ours(); !slices.Equal(got, want) {
		t.Fatalf("regels voor ClusterForge: %v", got)
	}

	// De plugin uit: de endpoints weg en de eigen regels weg; de rest blijft.
	if s := c.do("PUT", "/api/v1/plugins/ollama-toegang", map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin uit: %d", s)
	}
	var off aiErr
	if s := c.do("GET", "/api/v1/ollama-access", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("met de plugin uit: %d %+v", s, off)
	}
	e.oac.Enabled = func() bool { return e.api.plugins.Enabled("ollama-toegang") }
	e.oac.CleanupIfOff()
	if got := ours(); len(got) != 0 {
		t.Fatalf("na uitzetten: %v", got)
	}
	var rest int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM firewall_rules WHERE node_id = $1 AND comment = 'aiverslag'`, ai).Scan(&rest); err != nil || rest != 1 {
		t.Fatalf("eigen regel: %d %v", rest, err)
	}
	// ClusterForge zette de firewall van de AI-machine niet zelf op een
	// andere stand.
	var mode string
	if err := e.pool.QueryRow(ctx, `SELECT mode FROM firewall_nodes WHERE node_id = $1`, ai).Scan(&mode); err != nil || mode != "managed" {
		t.Fatalf("stand van de firewall: %q %v", mode, err)
	}
}
