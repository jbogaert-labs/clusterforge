package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// De AI-API ("clusterforge api zal daarvoor serieus moeten
// uitgebreid worden"): een AI buiten ClusterForge leest alles en stelt
// acties voor, met een API-token (cfa_) met de scopes ai.read, ai.logs en
// ai.propose. Lezen gebeurt als alleen-lezen gebruiker en zonder geheimen;
// een actie wordt altijd een voorstel dat een beheerder in ClusterForge
// bevestigt. Alles komt in het auditlog van de AI.
const aiAPIBase = "/api/ai/v1"

// aiReadTimeout begrenst één lezing via /read.
const aiReadTimeout = 30 * time.Second

// aiReadMax is het grootste antwoord dat /read doorgeeft.
const aiReadMax = 8 << 20

// aiAllScopes zijn de scopes van de AI-API.
var aiAllScopes = []string{aiops.ScopeRead, aiops.ScopeLogs, aiops.ScopePropose}

func (s *Server) aiAPIRoutes(api chi.Router) {
	api.Use(s.aiAPIOn)
	api.Use(s.apiToken(true))
	api.Use(aiAPIGuard)
	api.Get("/", s.aiAPIIndex)
	api.Get("/tools", s.aiAPITools)
	api.Post("/tools/{name}", s.aiAPICall)
	api.Get("/state", s.aiAPIState)
	api.Get("/read/*", s.aiAPIRead)
	api.Get("/actions", s.aiAPIActions)
	api.Get("/actions/{actionId}", s.aiAPIAction)
	api.Delete("/actions/{actionId}", s.aiAPIWithdraw)
	api.Get("/audit", s.aiAPIAudit)
	api.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "onbekend endpoint; GET "+aiAPIBase+"/ geeft de lijst")
	})
	api.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "methode niet toegestaan")
	})
}

// aiAPIOn: met de plugin ai uit bestaat de AI-API niet.
func (s *Server) aiAPIOn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.ai == nil || s.plugins.Off("ai") {
			writeError(w, http.StatusNotFound, "plugin_off", "de plugin AI-assistent en AI-scan staat uit (Instellingen → Plugins)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// aiAPIGuard laat alleen tokens met een AI-scope door, en geen token dat
// tot clusters beperkt is: de AI leest heel ClusterForge, en die beperking
// kan de AI-API niet voor elke weergave afdwingen.
func aiAPIGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := aiToken(r)
		if len(aiScopesOf(t)) == 0 {
			writeError(w, http.StatusForbidden, "forbidden", "het token heeft geen AI-scope (ai.read, ai.logs of ai.propose)")
			return
		}
		if len(t.ClusterIds) > 0 {
			writeError(w, http.StatusForbidden, "forbidden", "een token voor de AI-API mag niet tot clusters beperkt zijn")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func aiToken(r *http.Request) store.ApiToken {
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	return t
}

// aiScopesOf zijn de AI-scopes van een token.
func aiScopesOf(t store.ApiToken) []string {
	out := []string{}
	for _, sc := range aiAllScopes {
		if slices.Contains(t.Scopes, sc) {
			out = append(out, sc)
		}
	}
	return out
}

// aiScopeClusterMsg: een token met een AI-scope geldt voor heel
// ClusterForge.
const aiScopeClusterMsg = "een token met een AI-scope (ai.read, ai.logs, ai.propose) geldt voor heel ClusterForge; laat de clusters leeg"

// hasAIScopes zegt of de lijst een AI-scope heeft.
func hasAIScopes(scopes []string) bool {
	return slices.ContainsFunc(scopes, func(sc string) bool { return slices.Contains(aiAllScopes, sc) })
}

// aiNeed schrijft 403 als het token de scope mist.
func aiNeed(w http.ResponseWriter, t store.ApiToken, scope string) bool {
	if slices.Contains(t.Scopes, scope) {
		return true
	}
	writeError(w, http.StatusForbidden, "forbidden", "token mist de scope '"+scope+"'")
	return false
}

// aiAPICaller is wie de AI-API leest: een alleen-lezen gebruiker die niet
// bestaat. Zo gelden dezelfde rechten als voor een kijker in de
// webinterface, en kan geen enkele weergave via dit token schrijven.
func aiAPICaller(t store.ApiToken) assistant.Caller {
	return assistant.Caller{Principal: auth.Principal{User: store.User{Username: "API-token " + t.Name, Role: store.UserRoleViewer}}}
}

func aiAPISource(r *http.Request, t store.ApiToken) aiops.Source {
	id := t.ID
	return aiops.Source{Kind: "api", TokenID: &id, TokenName: t.Name, IP: clientIP(r)}
}

// aiEndpoint beschrijft een endpoint in de index.
type aiEndpoint struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Scope       string `json:"scope"`
	Description string `json:"description"`
}

var aiEndpoints = []aiEndpoint{
	{"GET", aiAPIBase + "/tools", "elke AI-scope", "De tools die dit token mag gebruiken, met hun JSON-schema. ?format=openai (ook voor Ollama), anthropic of clusterforge (standaard)."},
	{"POST", aiAPIBase + "/tools/{naam}", "ai.read, ai.logs of ai.propose", "Een tool uitvoeren; de body is het JSON-object met de parameters. Een leestool geeft meteen het resultaat; een actie wordt een voorstel (202) dat een beheerder in ClusterForge bevestigt."},
	{"GET", aiAPIBase + "/state", "ai.read", "De toestand van ClusterForge in delen, zoals de AI-scan ze leest. ?format=text&max=60000 geeft tekst; de logs alleen met ai.logs."},
	{"GET", aiAPIBase + "/read/{pad}", "ai.read", "Elke GET van de API (/api/v1/{pad}, met de query) als alleen-lezen gebruiker, zonder geheimen. De beschrijving van de API: /read/openapi.yaml. Niet: gebruikers, logins, sleutels, wachtwoorden en tokens, consoles, exports en downloads, de assistenten. Paden met logs alleen met ai.logs."},
	{"GET", aiAPIBase + "/actions", "ai.propose", "De voorstellen van dit token, nieuwste eerst; ?status=pending|done|failed|rejected|expired."},
	{"GET", aiAPIBase + "/actions/{id}", "ai.propose", "Eén voorstel van dit token, met het resultaat zodra het uitgevoerd is."},
	{"DELETE", aiAPIBase + "/actions/{id}", "ai.propose", "Een wachtend voorstel van dit token intrekken."},
	{"GET", aiAPIBase + "/audit", "elke AI-scope", "Wat dit token deed (auditlog), nieuwste eerst; ?before=id&limit=100."},
}

func (s *Server) aiAPIIndex(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	scopes := []map[string]string{}
	for _, sc := range aiScopes {
		if slices.Contains(t.Scopes, sc.Scope) {
			scopes = append(scopes, map[string]string{"scope": sc.Scope, "description": sc.Description})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":      "ClusterForge AI-API",
		"version":   "1",
		"server":    s.version,
		"token":     map[string]any{"name": t.Name, "scopes": aiScopesOf(t)},
		"scopes":    scopes,
		"endpoints": aiEndpoints,
		"rules": []string{
			"Alles wat dit token doet, staat in het auditlog van de AI in ClusterForge.",
			"Een actie gebeurt nooit meteen: ze wordt een voorstel dat een beheerder in ClusterForge bevestigt; bij hoog risico ook met wachtwoord of TOTP.",
			"Geheimen (wachtwoorden, sleutels, tokens) staan niet in de antwoorden.",
			"ClusterForge werkt ook zonder AI; deze API is een toevoeging.",
		},
	})
}

func (s *Server) aiAPITools(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	defs := s.ai.ToolDefs(r.Context(), aiScopesOf(t))
	switch r.URL.Query().Get("format") {
	case "openai", "ollama":
		writeJSON(w, http.StatusOK, map[string]any{"tools": aiops.OpenAITools(defs)})
	case "anthropic":
		writeJSON(w, http.StatusOK, map[string]any{"tools": aiops.AnthropicTools(defs)})
	case "", "clusterforge":
		writeJSON(w, http.StatusOK, map[string]any{"tools": aiToolsOut(defs)})
	default:
		writeError(w, http.StatusBadRequest, "validation", "format is openai, ollama, anthropic of clusterforge")
	}
}

// aiAPICall voert een tool uit: een leestool meteen, een actie als voorstel.
func (s *Server) aiAPICall(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	name := chi.URLParam(r, "name")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "de body is te groot of onleesbaar")
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, "bad_request", "de body is geen geldige JSON")
		return
	}
	src, caller := aiAPISource(r, t), aiAPICaller(t)
	if i := slices.IndexFunc(s.ai.Tools, func(x aiops.ReadTool) bool { return x.Name == name }); i >= 0 {
		tool := s.ai.Tools[i]
		if !aiNeed(w, t, tool.Scope) {
			return
		}
		out, err := s.ai.RunTool(r.Context(), src, caller, name, body)
		if s.aiError(w, r, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tool": name, "kind": "read", "result": json.RawMessage(out)})
		return
	}
	if spec, ok := aiops.FindAction(name); ok {
		if !aiNeed(w, t, aiops.ScopePropose) {
			return
		}
		a, err := s.ai.ProposeInput(r.Context(), src, caller, spec.Name, body)
		if s.aiError(w, r, err) {
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"tool": name, "kind": "action", "action": aiActionOut(a),
			"message": "Voorstel gemaakt. Het gebeurt pas als een beheerder het in ClusterForge bevestigt (AI-assistent → Voorstellen)."})
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "onbekende tool "+name+"; GET "+aiAPIBase+"/tools geeft de lijst")
}

func (s *Server) aiAPIState(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	if !aiNeed(w, t, aiops.ScopeRead) {
		return
	}
	start := time.Now()
	snap, err := s.aiSnapshotAs(r.Context(), aiAPICaller(t))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !slices.Contains(t.Scopes, aiops.ScopeLogs) {
		snap.Sections = slices.DeleteFunc(snap.Sections, func(sec aiops.Section) bool { return sec.Logs })
	}
	src := aiAPISource(r, t)
	q := r.URL.Query()
	s.ai.Audit(r.Context(), aiops.AuditEntry{Source: src.Kind, Kind: "read", Tool: "toestand", Args: map[string]string{"format": q.Get("format")},
		OK: true, Status: http.StatusOK, Duration: time.Since(start), TokenID: src.TokenID, TokenName: src.TokenName, IP: src.IP})
	switch q.Get("format") {
	case "text":
		budget := 60000
		if v, err := strconv.Atoi(q.Get("max")); err == nil {
			budget = min(max(v, 2000), 400000)
		}
		text, dropped := snap.Render(budget)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if len(dropped) > 0 {
			w.Header().Set("X-Dropped-Sections", url.QueryEscape(strings.Join(dropped, "; ")))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, text)
	case "", "json":
		type section struct {
			Title string   `json:"title"`
			Lines []string `json:"lines"`
		}
		out := make([]section, 0, len(snap.Sections))
		for _, sec := range snap.Sections {
			lines := sec.Lines
			if lines == nil {
				lines = []string{}
			}
			out = append(out, section{Title: sec.Title, Lines: lines})
		}
		writeJSON(w, http.StatusOK, map[string]any{"taken_at": snap.Taken.UTC(), "sections": out})
	default:
		writeError(w, http.StatusBadRequest, "validation", "format is json of text")
	}
}

// aiReadAllow are the parts of the API (the first path segment after
// /api/v1) that a token with ai.read may read, as a read-only user. Every
// other part is denied, so a route added later is not readable by an AI
// tool until someone decides it should be (security review CF-19).
// TestAIReadDecisions fails when a GET route has no decision.
var aiReadAllow = []string{
	"about", "agent-endpoints", "agent-upgrades", "agents", "aiverslag", "attention", "auto-brakes", "auto-changes",
	"backup-plan", "backup-sandboxes", "backups", "blueprints", "capacity", "certificates", "cloudflare", "clusters",
	"component-templates", "cron-jobs", "cron-runs", "cronjobs", "crowdsec", "databases", "dependencies",
	"dependency-graph", "deploy", "deployments", "disaster-scenarios", "disk", "disk-wear", "docker", "docker-subnets",
	"docs", "drift-ignores", "failover-tests", "firewall", "firewall-requirements", "game-mode", "game-modes", "gitops",
	"heal", "health", "home-apps", "impact", "incidents", "info", "jobs", "kubernetes", "locale", "logs", "lookforge", "map",
	"monitor", "nav", "node-links", "nodes", "notify", "notify-central", "ntfy", "ollama-access", "openapi.yaml",
	"opnsense", "pbs", "pbs-orphans", "plugins", "precopies", "proxmox", "publish", "pve", "pve-hosts", "recipes",
	"replacements", "reports", "resources", "risk", "runbook-steps", "seaweed-check", "security", "self-location",
	"service-down", "services", "settings", "soc", "stacks", "templates", "test-runs", "truenas", "update-snapshots",
	"updates", "upkeep", "vip-advice", "vips", "week", "week-report", "zabbix", "zabbix-agents", "zabbix-problem",
	"zabbix-templates", "zfs", "zoneopt",
}

// aiReadDeny zijn de delen van de API die de AI niet leest: wie er
// inlogt en hoe, sleutels en tokens, exports en downloads, de assistenten
// zelf en de live stream. They are checked before aiReadAllow, so a deeper
// path below an allowed part can still be denied.
var aiReadDeny = []string{
	"/auth", "/users", "/enrollment-tokens", "/api-tokens", "/security/import-tokens", "/security/oidc",
	"/audit", "/docs/download", "/publish/logins", "/ai", "/assistant", "/stream",
	// De geheimen van ModLab (naam en laatste 4 tekens; plugin modlab).
	"/modlab",
	// De geheimen van Lokale AI (plugin lokale-ai).
	"/lokale-ai",
	// The content of node configuration files and backups (CF-01), saved
	// scripts (CF-20), the database console, crash reports with stack
	// traces and the self-hosting move.
	"/config-files", "/config-backups", "/commands", "/database-console", "/crash-reports", "/self",
}

// aiReadDenySegments: een deel van een pad dat een console, een download
// of een geheim is, waar het ook staat (zoals /opnsense/backups/{id}/download
// of /pbs/servers/{id}/tokens).
var aiReadDenySegments = []string{"console", "download", "export", "archive", "key", "keys", "token", "tokens", "password", "passwords",
	"secret", "secrets", "kubeconfig"}

// aiReadDenied zegt of path (zonder query, na /api/v1) verboden is.
func aiReadDenied(p string) bool {
	for _, d := range aiReadDeny {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	for _, seg := range strings.Split(p, "/") {
		seg = strings.ToLower(seg)
		if strings.Contains(seg, "reveal") || slices.Contains(aiReadDenySegments, seg) {
			return true
		}
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	return !slices.Contains(aiReadAllow, first)
}

// aiReadLogs: een pad met logs (zoals /kubernetes/clusters/{id}/logs of
// /logs/nodes) vraagt ook de scope ai.logs, zoals de tools logs en
// kube_logs. So do the logs of a host or firewall that come through the
// read route to its own API, in which passed is the path there.
func aiReadLogs(p, passed string) bool {
	for _, seg := range strings.Split(p, "/") {
		switch strings.ToLower(seg) {
		case "logs", "log-sources", "firewall-logs":
			return true
		}
	}
	if strings.Contains(passed, "/tasks/") {
		return false
	}
	for _, seg := range strings.Split(passed, "/") {
		switch seg {
		case "journal", "syslog", "log":
			return true
		}
	}
	return false
}

// aiAPIRead geeft een GET van de API door, als alleen-lezen gebruiker en
// zonder geheime velden.
func (s *Server) aiAPIRead(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	if !aiNeed(w, t, aiops.ScopeRead) {
		return
	}
	p := "/" + chi.URLParam(r, "*")
	// A decoded ? would start the parameters, unseen by the checks below.
	if p == "/" || path.Clean(p) != p || strings.ContainsAny(p, "?#") {
		writeError(w, http.StatusBadRequest, "bad_request", "geef een pad zonder . of .., zoals /read/clusters")
		return
	}
	src := aiAPISource(r, t)
	args := map[string]any{}
	for k, v := range r.URL.Query() {
		args[k] = strings.Join(v, ",")
	}
	if aiReadDenied(p) {
		s.ai.Audit(r.Context(), aiops.AuditEntry{Source: src.Kind, Kind: "read", Tool: "GET /api/v1" + p, Args: args, Status: http.StatusForbidden,
			Error: "niet beschikbaar voor de AI", TokenID: src.TokenID, TokenName: src.TokenName, IP: src.IP})
		writeError(w, http.StatusForbidden, "forbidden", "dit deel van de API is niet beschikbaar voor de AI (gebruikers, logins, sleutels, wachtwoorden en tokens, consoles, exports en downloads)")
		return
	}
	if aiReadLogs(p, r.URL.Query().Get("path")) && !slices.Contains(t.Scopes, aiops.ScopeLogs) {
		s.ai.Audit(r.Context(), aiops.AuditEntry{Source: src.Kind, Kind: "read", Tool: "GET /api/v1" + p, Args: args, Status: http.StatusForbidden,
			Error: "logs vragen de scope ai.logs", TokenID: src.TokenID, TokenName: src.TokenName, IP: src.IP})
		writeError(w, http.StatusForbidden, "forbidden", "logs lezen vraagt de scope ai.logs")
		return
	}
	target := p
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	ctx, cancel := context.WithTimeout(r.Context(), aiReadTimeout)
	defer cancel()
	start := time.Now()
	status, body, ctype := s.runInner(ctx, aiAPICaller(t).Principal, http.MethodGet, target, nil)
	entry := aiops.AuditEntry{Source: src.Kind, Kind: "read", Tool: "GET /api/v1" + p, Args: args, OK: status < 400, Status: status,
		Duration: time.Since(start), TokenID: src.TokenID, TokenName: src.TokenName, IP: src.IP}
	if status >= 400 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		entry.Error = cmpOr(e.Message, http.StatusText(status))
	}
	mt, _, _ := mime.ParseMediaType(ctype)
	isJSON := mt == "" || mt == "application/json"
	switch {
	case status < 400 && !isJSON && !slices.Contains(aiReadTypes, mt):
		// Een bestand (zip, gzip, XML): niet voor de AI.
		entry.OK, entry.Status, entry.Error = false, http.StatusUnsupportedMediaType, "geen tekst of JSON ("+mt+")"
		s.ai.Audit(r.Context(), entry)
		writeError(w, http.StatusUnsupportedMediaType, "unsupported", "dit antwoord is een bestand ("+mt+"), geen tekst of JSON; de AI leest het niet")
		return
	case status < 400 && isJSON:
		// Geheime velden eruit. Lukt dat niet, dan niets: liever geen
		// antwoord dan een geheim.
		masked, ok := maskJSON(body)
		if !ok {
			entry.OK, entry.Status, entry.Error = false, http.StatusBadGateway, "antwoord niet te lezen als JSON"
			s.ai.Audit(r.Context(), entry)
			writeError(w, http.StatusBadGateway, "bad_gateway", "het antwoord was geen geldige JSON")
			return
		}
		body, ctype = masked, "application/json"
	case status >= 400:
		ctype = "application/json"
	}
	s.ai.Audit(r.Context(), entry)
	w.Header().Set("Content-Type", ctype)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// aiReadTypes: wat /read buiten JSON doorgeeft (de beschrijving van de API,
// het weekrapport als CSV).
var aiReadTypes = []string{"text/plain", "text/csv", "application/yaml"}

// maskJSON haalt geheime velden (zie hiddenKey) uit een JSON-antwoord;
// getallen blijven zoals ze waren.
func maskJSON(b []byte) ([]byte, bool) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var x any
	if err := d.Decode(&x); err != nil {
		return nil, false
	}
	out, err := json.Marshal(maskHidden(x))
	if err != nil {
		return nil, false
	}
	return out, true
}

func maskHidden(x any) any {
	switch v := x.(type) {
	case map[string]any:
		for k, e := range v {
			if hiddenKey(k) || aiExtraHidden[k] {
				delete(v, k)
				continue
			}
			v[k] = maskHidden(e)
		}
		return v
	case []any:
		for i, e := range v {
			v[i] = maskHidden(e)
		}
		return v
	}
	return x
}

// aiExtraHidden: velden die de AI-API ook weglaat, bovenop die van de
// assistent.
var aiExtraHidden = map[string]bool{"kubeconfig": true, "private_key": true, "otpauth_url": true, "recovery_codes": true, "full_tokenid": true}

func (s *Server) aiAPIActions(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	if !aiNeed(w, t, aiops.ScopePropose) {
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "pending", "running", "done", "failed", "rejected", "expired":
	default:
		writeError(w, http.StatusBadRequest, "validation", "onbekende status")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	id := t.ID
	items, err := s.ai.Actions(r.Context(), aiops.ActionFilter{Status: status, TokenID: &id, Limit: limit})
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": aiActionsOut(items)})
}

// aiTokenAction leest een voorstel van dit token; een ander voorstel
// bestaat voor het token niet.
func (s *Server) aiTokenAction(w http.ResponseWriter, r *http.Request, t store.ApiToken) (aiops.Action, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "actionId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "ongeldig id")
		return aiops.Action{}, false
	}
	a, err := s.ai.Action(r.Context(), id)
	if errors.Is(err, aiops.ErrNotFound) || (err == nil && (a.TokenID == nil || *a.TokenID != t.ID)) {
		writeError(w, http.StatusNotFound, "not_found", "geen voorstel van dit token met dat id")
		return aiops.Action{}, false
	}
	if s.aiError(w, r, err) {
		return aiops.Action{}, false
	}
	return a, true
}

func (s *Server) aiAPIAction(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	if !aiNeed(w, t, aiops.ScopePropose) {
		return
	}
	if a, ok := s.aiTokenAction(w, r, t); ok {
		writeJSON(w, http.StatusOK, aiActionOut(a))
	}
}

func (s *Server) aiAPIWithdraw(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	if !aiNeed(w, t, aiops.ScopePropose) {
		return
	}
	a, ok := s.aiTokenAction(w, r, t)
	if !ok {
		return
	}
	out, err := s.ai.WithdrawAction(r.Context(), aiAPISource(r, t), a.ID)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiActionOut(out))
}

func (s *Server) aiAPIAudit(w http.ResponseWriter, r *http.Request) {
	t := aiToken(r)
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	id := t.ID
	items, err := s.ai.AuditList(r.Context(), before, limit, &id)
	if s.aiError(w, r, err) {
		return
	}
	out := make([]any, 0, len(items))
	for _, e := range items {
		out = append(out, aiAuditOut(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
