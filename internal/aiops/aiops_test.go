package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestParseWindows(t *testing.T) {
	for _, tc := range []struct {
		in, want, label string
	}{
		{"00-20,35-45", "00-20,35-45", ":00-:20 en :35-:45 van elk uur"},
		{" :35-:45 , :00-:20 ", "00-20,35-45", ":00-:20 en :35-:45 van elk uur"},
		{"50-10", "50-10", ":50-:10 van elk uur"},
		{"45-0", "45-60", ":45-:00 van elk uur"},
		{"", "", "altijd"},
		{"altijd", "", "altijd"},
		{"*", "", "altijd"},
	} {
		ws, err := ParseWindows(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if ws.String() != tc.want || ws.Label() != tc.label {
			t.Fatalf("%q: %q / %q", tc.in, ws.String(), ws.Label())
		}
	}
	for _, bad := range []string{"20", "a-b", "60-70", "10-10", "-5-10", "00-61"} {
		if _, err := ParseWindows(bad); err == nil {
			t.Fatalf("%q zou fout moeten zijn", bad)
		}
	}
}

func TestWindowsOpen(t *testing.T) {
	ws, _ := ParseWindows(DefaultWindows) // 00-20,35-45
	at := func(loc *time.Location, h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 30, 0, loc) }
	// Een tijdzone met een half uur: het uur begint niet op een UTC-uur.
	for _, loc := range []*time.Location{time.UTC, time.FixedZone("IST", 5*3600+1800)} {
		open, closes := ws.Open(at(loc, 10, 10))
		if !open || !closes.Equal(time.Date(2026, 12, 7, 10, 20, 0, 0, loc)) {
			t.Fatalf("%s 10:10: %v %v", loc, open, closes)
		}
		if open, _ := ws.Open(at(loc, 10, 25)); open {
			t.Fatalf("%s 10:25 hoort dicht (upscaling)", loc)
		}
		if next := ws.Next(at(loc, 10, 25)); !next.Equal(time.Date(2026, 12, 7, 10, 35, 0, 0, loc)) {
			t.Fatalf("%s volgende na 10:25: %v", loc, next)
		}
		if open, _ := ws.Open(at(loc, 10, 50)); open {
			t.Fatalf("%s 10:50 hoort dicht (pentest)", loc)
		}
		if next := ws.Next(at(loc, 10, 50)); !next.Equal(time.Date(2026, 12, 7, 11, 0, 0, 0, loc)) {
			t.Fatalf("%s volgende na 10:50: %v", loc, next)
		}
	}
	// Over het uur heen.
	wrap, _ := ParseWindows("50-10")
	if open, closes := wrap.Open(at(time.UTC, 10, 55)); !open || !closes.Equal(time.Date(2026, 12, 7, 11, 10, 0, 0, time.UTC)) {
		t.Fatalf("50-10 om 10:55: %v %v", open, closes)
	}
	if open, closes := wrap.Open(at(time.UTC, 10, 5)); !open || !closes.Equal(time.Date(2026, 12, 7, 10, 10, 0, 0, time.UTC)) {
		t.Fatalf("50-10 om 10:05: %v %v", open, closes)
	}
	// Aansluitende vensters tellen als één.
	joined, _ := ParseWindows("00-20,20-30")
	if _, closes := joined.Open(at(time.UTC, 10, 10)); !closes.Equal(time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)) {
		t.Fatalf("00-20,20-30 sluit om %v", closes)
	}
	// Geen vensters: altijd open, zonder einde.
	if open, closes := Windows(nil).Open(at(time.UTC, 10, 25)); !open || !closes.IsZero() {
		t.Fatal("zonder vensters altijd open")
	}
	if got := describeWait(ws, at(time.UTC, 10, 25)); !strings.Contains(got, "opent om :35") {
		t.Fatalf("wachtzin: %q", got)
	}
}

func TestValidURLAndHostPort(t *testing.T) {
	for in, want := range map[string]string{
		"http://192.168.10.151:11434":  "http://192.168.10.151:11434",
		" http://ai.lan:11434/ ":       "http://ai.lan:11434",
		"https://ollama.example.com":   "https://ollama.example.com",
		"http://[fd00::151]:11434":     "http://[fd00::151]:11434",
		"http://192.168.10.151:11434/": "http://192.168.10.151:11434",
	} {
		got, err := ValidURL(in)
		if err != nil || got != want {
			t.Fatalf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "192.168.10.151:11434", "ftp://x", "http://u:p@x:1", "http://x:1/api", "http://x:1?a=b", "http://x:1#f"} {
		if _, err := ValidURL(bad); err == nil {
			t.Fatalf("%q zou fout moeten zijn", bad)
		}
	}
	for in, want := range map[string][2]string{
		"http://192.168.10.151:11434": {"192.168.10.151", "11434"},
		"http://ai.lan":               {"ai.lan", "80"},
		"https://ai.lan":              {"ai.lan", "443"},
		"http://[fd00::151]:11434":    {"fd00::151", "11434"},
	} {
		h, p, ok := HostPort(in)
		if !ok || h != want[0] || p != want[1] {
			t.Fatalf("%q: %q %q %v", in, h, p, ok)
		}
	}
}

// TestOllamaPaths bewaakt Morgans regel van 7/12: ClusterForge beheert
// Ollama niet en laadt geen ander model. De client gebruikt alleen lezen en
// /api/chat; nergens in het pakket staat een pad om te halen, te maken,
// te kopiëren of te verwijderen.
func TestOllamaPaths(t *testing.T) {
	allowed := []string{"/api/version", "/api/tags", "/api/ps", "/api/chat"}
	if !slices.Equal(ollamaPaths, allowed) {
		t.Fatalf("ollamaPaths: %v", ollamaPaths)
	}
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`"/api/[a-z_]+`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllString(string(b), -1) {
			if !slices.Contains(allowed, strings.TrimPrefix(m, `"`)) {
				t.Errorf("%s: pad %s van Ollama is niet toegestaan", f, m)
			}
		}
		for _, bad := range []string{"/api/pull", "/api/push", "/api/create", "/api/delete", "/api/copy", "/api/generate", "/api/blobs"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s gebruikt %s", f, bad)
			}
		}
	}
}

// fakeOllama speelt Ollama na en onthoudt elke aanvraag.
type fakeOllama struct {
	srv    *httptest.Server
	mu     sync.Mutex
	paths  []string
	chats  []ChatRequest
	models []string
	loaded []Loaded
}

func newFakeOllama(t *testing.T) *fakeOllama {
	f := &fakeOllama{models: []string{"qwen3.5:9b", "llama3.2:3b"}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /api/version":
			_, _ = io.WriteString(w, `{"version":"0.12.3"}`)
		case "GET /api/tags":
			var ms []map[string]any
			for _, m := range f.models {
				ms = append(ms, map[string]any{"name": m, "size": 6_600_000_000, "details": map[string]any{"parameter_size": "9B"}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": ms})
		case "GET /api/ps":
			var ms []map[string]any
			for _, l := range f.loaded {
				ms = append(ms, map[string]any{"name": l.Name, "size_vram": l.SizeVRAM, "context_length": l.Context, "expires_at": l.ExpiresAt})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": ms})
		case "POST /api/chat":
			var req ChatRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.chats = append(f.chats, req)
			_, _ = io.WriteString(w, `{"model":"qwen3.5:9b","message":{"role":"assistant","content":"{\"antwoord\":\"ok\"}"},"done":true}`)
		default:
			http.Error(w, `{"error":"niet nagespeeld"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// testService is een service zonder database: voor Check en wat niet
// schrijft of de instellingen leest.
func testService(t *testing.T, now time.Time) *Service {
	s := NewService(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Now = func() time.Time { return now }
	return s
}

// dbService heeft een lege database (CF_TEST_DATABASE_URL).
func dbService(t *testing.T, now time.Time) *Service {
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Now = func() time.Time { return now }
	return s
}

func TestCheckGate(t *testing.T) {
	f := newFakeOllama(t)
	open := time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC)    // venster 00-20
	closed := time.Date(2026, 12, 7, 10, 25, 0, 0, time.UTC) // upscaling
	st := Defaults()
	st.OllamaURL = f.srv.URL
	ctx := context.Background()

	g := testService(t, open).Check(ctx, st)
	if !g.OK || !g.Reachable || g.Version != "0.12.3" || !g.ModelPresent || g.NumCtx != DefaultNumCtx || !g.WindowOpen {
		t.Fatalf("klaar: %+v", g)
	}
	if !g.Closes.Equal(time.Date(2026, 12, 7, 10, 20, 0, 0, time.UTC)) {
		t.Fatalf("sluit: %v", g.Closes)
	}

	// Buiten het venster: wachten, met de minuut van het volgende.
	g = testService(t, closed).Check(ctx, st)
	if g.OK || g.WindowOpen || !strings.Contains(g.Why, "opent om :35") || !g.NextOpen.Equal(time.Date(2026, 12, 7, 10, 35, 0, 0, time.UTC)) {
		t.Fatalf("dicht: %+v", g)
	}

	// Te kort voor het einde van het venster.
	g = testService(t, time.Date(2026, 12, 7, 10, 19, 30, 0, time.UTC)).Check(ctx, st)
	if g.OK || !strings.Contains(g.Why, "te kort") {
		t.Fatalf("te kort: %+v", g)
	}

	// Het geladen model bepaalt de context (anders laadt Ollama opnieuw).
	f.mu.Lock()
	f.loaded = []Loaded{{Name: "qwen3.5:9b", SizeVRAM: 7e9, Context: 16384, ExpiresAt: open.Add(10 * time.Minute)}}
	f.mu.Unlock()
	if g = testService(t, open).Check(ctx, st); !g.OK || g.NumCtx != 16384 {
		t.Fatalf("geladen: %+v", g)
	}

	// Een ander model in de GPU: wachten, niets laden.
	f.mu.Lock()
	f.loaded = []Loaded{{Name: "llama3.2:3b", SizeVRAM: 3e9, Context: 4096}}
	f.mu.Unlock()
	if g = testService(t, open).Check(ctx, st); g.OK || !strings.Contains(g.Why, "ander model") {
		t.Fatalf("ander model: %+v", g)
	}

	// Het model staat er niet: ClusterForge haalt het niet.
	f.mu.Lock()
	f.loaded = nil
	f.mu.Unlock()
	st2 := st
	st2.Model = "mistral:7b"
	if g = testService(t, open).Check(ctx, st2); g.OK || g.ModelPresent || !strings.Contains(g.Why, "haalt of laadt zelf geen modellen") {
		t.Fatalf("zonder model: %+v", g)
	}

	// Onbereikbaar.
	st3 := st
	st3.OllamaURL = "http://127.0.0.1:1"
	if g = testService(t, open).Check(ctx, st3); g.OK || g.Reachable || !strings.Contains(g.Why, "antwoordt niet") {
		t.Fatalf("onbereikbaar: %+v", g)
	}

	// Check leest alleen.
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.paths {
		if !strings.HasPrefix(p, "GET ") || !slices.Contains(ollamaPaths, strings.TrimPrefix(p, "GET ")) {
			t.Fatalf("Check vroeg %s", p)
		}
	}
}

func TestKeepAlive(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 10, 0, 0, time.UTC)
	st := Defaults() // 00-20,35-45, vrijgeven aan het eind
	model := func(left time.Duration) Loaded {
		return Loaded{Name: "qwen3.5:9b", Context: 12288, ExpiresAt: now.Add(left)}
	}
	for _, tc := range []struct {
		name    string
		st      func(Settings) Settings
		loaded  []Loaded
		want    any
		nowDiff time.Duration
	}{
		{name: "niet geladen: tot het einde van het venster", want: "600s"},
		{name: "al langer geladen (AI-verslag): niet korter", loaded: []Loaded{model(20 * time.Minute)}, want: "1200s"},
		{name: "korter geladen: tot het einde", loaded: []Loaded{model(2 * time.Minute)}, want: "600s"},
		{name: "voor altijd geladen", loaded: []Loaded{model(10 * 365 * 24 * time.Hour)}, want: -1},
		{name: "ander model telt niet", loaded: []Loaded{{Name: "llama3.2:3b", ExpiresAt: now.Add(time.Hour)}}, want: "600s"},
		{name: "venster sluit zo: minstens 30 s", nowDiff: 9*time.Minute + 50*time.Second, want: "30s"},
		{name: "zonder vrijgeven, niet geladen: de standaard van Ollama", st: func(s Settings) Settings { s.ReleaseAtEnd = false; return s }, want: nil},
		{name: "zonder vrijgeven, geladen: 5 min of wat het had", st: func(s Settings) Settings { s.ReleaseAtEnd = false; return s },
			loaded: []Loaded{model(2 * time.Minute)}, want: "300s"},
		{name: "zonder vensters, niet geladen: de standaard", st: func(s Settings) Settings { s.Windows = ""; return s }, want: nil},
	} {
		s := st
		if tc.st != nil {
			s = tc.st(st)
		}
		got := keepAlive(s, Gate{Loaded: tc.loaded}, now.Add(tc.nowDiff))
		if got != tc.want {
			t.Fatalf("%s: %v (%T), wil %v", tc.name, got, got, tc.want)
		}
	}
}

// TestChatRequest: een vraag stuurt het ingestelde model, de context van
// het geladen model, geen denken en een keep_alive; nooit een ander model.
func TestChatRequest(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC)
	s := dbService(t, now)
	f := newFakeOllama(t)
	st := Defaults()
	st.OllamaURL = f.srv.URL
	g := Gate{NumCtx: 16384, Loaded: []Loaded{{Name: "qwen3.5:9b", Context: 16384, ExpiresAt: now.Add(30 * time.Minute)}}}
	resp, err := s.chat(context.Background(), Source{Kind: "assistant"}, st, g, "ask", []Message{{Role: "user", Content: "hallo"}}, nil, 100)
	if err != nil || resp.Message.Content == "" {
		t.Fatalf("chat: %v %+v", err, resp)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.chats) != 1 {
		t.Fatalf("chats: %d", len(f.chats))
	}
	req := f.chats[0]
	if req.Model != "qwen3.5:9b" || req.Options["num_ctx"] != float64(16384) || req.Think == nil || *req.Think || req.Stream {
		t.Fatalf("vraag: %+v", req)
	}
	if req.KeepAlive != "1800s" {
		t.Fatalf("keep_alive: %v", req.KeepAlive)
	}

	// Buiten het venster vraagt chat niets.
	s.Now = func() time.Time { return now.Add(20 * time.Minute) }
	if _, err := s.chat(context.Background(), Source{Kind: "assistant"}, st, g, "ask", nil, nil, 100); !errors.Is(err, errWindowClosed) {
		t.Fatalf("buiten het venster: %v", err)
	}
	if len(f.chats) != 1 {
		t.Fatal("buiten het venster toch gevraagd")
	}
	// Elke vraag aan het model staat in het auditlog, met de tellers.
	entries, err := s.AuditList(context.Background(), 0, 10, nil)
	if err != nil || len(entries) != 1 || entries[0].Kind != "model" || entries[0].Tool != "ask" || !entries[0].OK {
		t.Fatalf("auditlog: %v %+v", err, entries)
	}
}

func TestSnapshotRender(t *testing.T) {
	long := make([]string, 400)
	for i := range long {
		long[i] = strings.Repeat("x", 60)
	}
	sn := Snapshot{Sections: []Section{
		{Title: "Wat moet ik doen", Lines: []string{"rood: web-01 down"}},
		{Title: "Logs", Lines: long, Logs: true},
		{Title: "Versies", Lines: []string{"server 1.2.3"}},
		{Title: "Leeg"},
	}}
	text, dropped := sn.Render(12000)
	if len(text) > 12000 {
		t.Fatalf("te lang: %d", len(text))
	}
	if !strings.Contains(text, "## Wat moet ik doen\nrood: web-01 down") || !strings.Contains(text, "## Versies\nserver 1.2.3") ||
		!strings.Contains(text, "## Leeg\n(niets)") {
		t.Fatalf("tekst:\n%s", text)
	}
	// Eén deel krijgt hoogstens twee vijfden: de logs gaan deels weg, de rest
	// blijft.
	if !slices.Contains(dropped, "Logs (deels)") || !strings.Contains(text, "regels weggelaten") {
		t.Fatalf("weggelaten: %v", dropped)
	}
	// Te weinig plaats: de rest valt weg en staat in dropped.
	_, dropped = sn.Render(500)
	if !slices.Contains(dropped, "Versies") {
		t.Fatalf("klein budget: %v", dropped)
	}
}

func TestSafeLink(t *testing.T) {
	for in, want := range map[string]string{
		"/nodes/detail?id=1":     "/nodes/detail?id=1",
		" /clusters ":            "/clusters",
		"https://evil.example":   "",
		"//evil.example/x":       "",
		"javascript:alert(1)":    "",
		"/x\" onmouseover=\"a()": "",
		"nodes":                  "",
	} {
		if got := safeLink(in); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Catalog {
		if seen[a.Name] || a.Name == "" || a.Label == "" || a.Description == "" || a.Build == nil || !strings.HasPrefix(a.Route, "/") {
			t.Fatalf("actie %+v", a.Name)
		}
		seen[a.Name] = true
		if !slices.Contains([]string{RiskLow, RiskMedium, RiskHigh}, a.Risk) {
			t.Fatalf("%s: risico %q", a.Name, a.Risk)
		}
		params := map[string]bool{}
		for _, p := range a.Params {
			if params[p.Name] || !slices.Contains([]string{"string", "boolean", "integer"}, p.Type) {
				t.Fatalf("%s: parameter %+v", a.Name, p)
			}
			params[p.Name] = true
		}
		for _, f := range a.ConfirmFields {
			if !slices.Contains([]string{"confirm", "password", "totp_code"}, f) {
				t.Fatalf("%s: bevestiging %q", a.Name, f)
			}
		}
		// Een shellcommando is altijd hoog risico.
		if a.Commands && a.Risk != RiskHigh {
			t.Fatalf("%s: commando zonder hoog risico", a.Name)
		}
	}
	spec, _ := FindAction("aandacht_wegzetten")
	if err := spec.checkArgs(Args{"regel": "x", "dagen": float64(7), "reden": "bewust"}); err != nil {
		t.Fatal(err)
	}
	if err := spec.checkArgs(Args{"regel": "x", "dagen": float64(7)}); err == nil {
		t.Fatal("ontbrekende reden aanvaard")
	}
	if err := spec.checkArgs(Args{"regel": "x", "dagen": float64(7), "reden": "a", "rm": "-rf"}); err == nil {
		t.Fatal("onbekende parameter aanvaard")
	}
	// Een boolean die false is, telt als gegeven.
	spec, _ = FindAction("node_onderhoud")
	if err := spec.checkArgs(Args{"node": "web-01", "aan": false}); err != nil {
		t.Fatal(err)
	}
}

func TestFixArgs(t *testing.T) {
	p := proposalJSON{Actie: "drift_controleren", Parameters: Args{"cluster": "web", "reden": "na de update"}}
	fixArgs(&p)
	if p.Reden != "na de update" || p.Parameters["reden"] != nil || p.Parameters["cluster"] != "web" {
		t.Fatalf("%+v", p)
	}
	// Een actie met een eigen parameter reden houdt hem.
	p = proposalJSON{Actie: "node_herstarten", Parameters: Args{"node": "web-01", "reden": "kernel"}}
	fixArgs(&p)
	if p.Parameters["reden"] != "kernel" {
		t.Fatalf("%+v", p)
	}
}

func TestToolDefs(t *testing.T) {
	s := dbService(t, time.Now())
	s.Tools = []ReadTool{
		{Name: "aandacht", Description: "Wat moet ik doen", Scope: ScopeRead},
		{Name: "kube_logs", Description: "Logs", Scope: ScopeLogs, Properties: map[string]any{"pod": map[string]any{"type": "string"}}, Required: []string{"pod"}},
	}
	defs := s.ToolDefs(context.Background(), []string{ScopeRead})
	if len(defs) != 1 || defs[0].Name != "aandacht" || defs[0].Kind != "read" {
		t.Fatalf("alleen lezen: %+v", defs)
	}
	defs = s.ToolDefs(context.Background(), []string{ScopeRead, ScopeLogs, ScopePropose})
	var actions, commands int
	for i, d := range defs {
		if d.Kind == "action" {
			actions++
			if d.Name == "commando_uitvoeren" {
				commands++
			}
			if i < 2 {
				t.Fatal("leestools eerst")
			}
			props := d.Parameters["properties"].(map[string]any)
			if _, ok := props["reden"]; !ok {
				t.Fatalf("%s zonder reden", d.Name)
			}
			if d.Parameters["additionalProperties"] != false {
				t.Fatalf("%s: extra velden toegelaten", d.Name)
			}
		}
	}
	// Commando's staan standaard uit; firewall en SSH (Lockout) nooit.
	lockout := 0
	for _, a := range Catalog {
		if a.Lockout {
			lockout++
		}
	}
	if lockout != 2 || actions != len(Catalog)-1-lockout || commands != 0 {
		t.Fatalf("acties: %d (commando's %d)", actions, commands)
	}
	// Een plugin die uit staat, neemt zijn acties mee.
	s.RouteOff = func(route string) bool { return strings.HasPrefix(route, "/zabbix") }
	for _, d := range s.ToolDefs(context.Background(), []string{ScopePropose}) {
		if strings.HasPrefix(d.Name, "zabbix") {
			t.Fatalf("%s van een uitgezette plugin", d.Name)
		}
	}
	oa := OpenAITools(defs)
	if oa[0]["type"] != "function" || oa[0]["function"].(map[string]any)["name"] != "aandacht" {
		t.Fatalf("openai: %v", oa[0])
	}
	an := AnthropicTools(defs)
	if an[1]["name"] != "kube_logs" || an[1]["input_schema"].(map[string]any)["required"].([]string)[0] != "pod" {
		t.Fatalf("anthropic: %v", an[1])
	}
}

func TestRetryable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{errWindowClosed, true},
		{&OllamaError{Status: 503}, true},
		{&OllamaError{Status: 429}, true},
		{&OllamaError{Status: 400, Msg: "model not found"}, false},
		{ToolError{"x"}, false},
		{ValidationError{"f", "x"}, false},
		{permanent{"x"}, false},
		{errors.New("connection refused"), true},
	} {
		if got := retryable(tc.err); got != tc.want {
			t.Fatalf("%v: %v", tc.err, got)
		}
	}
}

func TestPrompts(t *testing.T) {
	tools := []ReadTool{{Name: "aandacht", Description: "Wat moet ik doen. Rood eerst."}}
	sys := askSystem(tools, Catalog)
	for _, want := range []string{"aandacht", "drift_controleren", "[risico laag]"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("opdracht zonder %q", want)
		}
	}
	// In de laatste ronde kan het model niet meer lezen.
	f := askFormat(tools, Catalog, true)
	reads := f["properties"].(map[string]any)["lezen"].(map[string]any)
	if reads["maxItems"] != 0 {
		t.Fatalf("laatste ronde: %v", reads)
	}
	// Zonder acties (een viewer) geen acties in de vorm.
	f = askFormat(tools, nil, false)
	if f["properties"].(map[string]any)["acties"].(map[string]any)["maxItems"] != 0 {
		t.Fatal("viewer kan acties voorstellen")
	}
	b, err := json.Marshal(scanFormat(Catalog))
	if err != nil || !strings.Contains(string(b), `"kritiek"`) {
		t.Fatalf("scanvorm: %s %v", b, err)
	}
	if budget(12288, 1536) <= 0 {
		t.Fatal("budget")
	}
}

func TestCanAsk(t *testing.T) {
	s := dbService(t, time.Now())
	ctx := context.Background()
	admin, viewer := assistant.Caller{}, assistant.Caller{}
	admin.Principal.User.Role, viewer.Principal.User.Role = "admin", "viewer"
	for _, c := range []assistant.Caller{admin, assistant.SystemCaller()} {
		if err := s.CanAsk(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// Viewers pas als een beheerder ze toelaat.
	if err := s.CanAsk(ctx, viewer); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
	st := Defaults()
	st.ViewerAccess = true
	if _, err := s.SaveSettings(ctx, events.System(), nil, st); err != nil {
		t.Fatal(err)
	}
	if err := s.CanAsk(ctx, viewer); err != nil {
		t.Fatalf("viewer toegelaten: %v", err)
	}
	// Ongeldige instellingen worden niet bewaard.
	st.Windows = "20"
	if _, err := s.SaveSettings(ctx, events.System(), nil, st); err == nil {
		t.Fatal("venster 20 aanvaard")
	}
	got, _ := s.Settings(ctx)
	if got.Windows != DefaultWindows || !got.ViewerAccess {
		t.Fatalf("instellingen: %+v", got)
	}
}

// A long error with a character on the border still lands in the audit log.
func TestAuditLongError(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, slog.New(slog.DiscardHandler))
	s.Audit(ctx, AuditEntry{Kind: "read", Tool: "x", Error: strings.Repeat("a", 999) + "é"})
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ai_audit`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit rows: %d %v", n, err)
	}
}
