package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
)

// Scopes van een API-token voor de AI (Instellingen, API-tokens). Een token
// zonder een van deze scopes kan de AI-API niet gebruiken.
const (
	// ScopeRead: alles van ClusterForge lezen (de tools, de toestand en
	// elke GET van de API, zonder geheimen).
	ScopeRead = "ai.read"
	// ScopeLogs: ook de logs van de nodes lezen.
	ScopeLogs = "ai.logs"
	// ScopePropose: acties voorstellen; een beheerder bevestigt ze.
	ScopePropose = "ai.propose"
)

// ReadTool is een tool die alleen leest. De HTTP-server levert ze: de
// tools van de assistent (overzicht, cluster, node, tijdlijn, ...) en die
// van de AI (aandacht, agents, logs, ...).
type ReadTool struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
	// Scope is ScopeRead of ScopeLogs.
	Scope string
	// Admin: in een gesprek alleen voor een beheerder, zoals de pagina.
	Admin bool
	Run   func(ctx context.Context, c assistant.Caller, in json.RawMessage) (any, error)
}

// toolTimeout is hoe lang één tool mag lezen.
const toolTimeout = 20 * time.Second

func (s *Service) readTool(name string) (ReadTool, bool) {
	i := slices.IndexFunc(s.Tools, func(t ReadTool) bool { return t.Name == name })
	if i < 0 {
		return ReadTool{}, false
	}
	return s.Tools[i], true
}

// RunTool voert een leestool uit, met een time-out en een regel in het
// auditlog. Het resultaat is compacte JSON.
func (s *Service) RunTool(ctx context.Context, src Source, c assistant.Caller, name string, input json.RawMessage) (string, error) {
	t, ok := s.readTool(name)
	if !ok {
		return "", ToolError{"onbekende tool " + name}
	}
	if len(strings.TrimSpace(string(input))) == 0 || string(input) == "null" {
		input = json.RawMessage("{}")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return "", ToolError{"de invoer is geen JSON-object"}
	}
	for _, k := range t.Required {
		if _, ok := fields[k]; !ok {
			return "", ToolError{"invoer " + k + " ontbreekt"}
		}
	}
	start := time.Now()
	tctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	out, err := t.Run(tctx, c, input)
	entry := AuditEntry{Source: src.Kind, Kind: "read", Tool: name, Args: input, OK: err == nil, Duration: time.Since(start),
		UserID: src.UserID, TokenID: src.TokenID, TokenName: src.TokenName, JobID: src.JobID, IP: src.IP}
	var te assistant.ToolError
	var ae ToolError
	switch {
	case errors.As(err, &te):
		entry.Error = te.Msg
		s.audit(ctx, entry)
		return "", ToolError{te.Msg}
	case errors.As(err, &ae):
		entry.Error = ae.Msg
		s.audit(ctx, entry)
		return "", ae
	case err != nil:
		entry.Error = "interne fout"
		s.audit(ctx, entry)
		s.log.WarnContext(ctx, "AI-tool mislukt", "tool", name, "err", err)
		return "", ToolError{"interne fout bij het lezen"}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	s.audit(ctx, entry)
	return string(b), nil
}

// ToolError is een fout die de AI (of de client van de API) te zien krijgt.
type ToolError struct{ Msg string }

func (e ToolError) Error() string { return e.Msg }

// clip kapt tekst af op max bytes (niet midden in een teken) en zegt dat.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max - 80
	if cut < 0 {
		cut = 0
	}
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf(" …[afgekapt: %d KB; vraag minder of gebruik een filter]", len(s)/1024)
}

// --- schema's voor een AI-client ---

// paramSchema maakt het JSON-schema van de parameters van een actie.
func paramSchema(params []Param) map[string]any {
	props := map[string]any{}
	req := []string{}
	for _, p := range params {
		sch := map[string]any{"type": p.Type, "description": p.Description}
		if len(p.Enum) > 0 {
			if p.Type == "integer" {
				var ns []int
				for _, e := range p.Enum {
					n, _ := strconv.Atoi(e)
					ns = append(ns, n)
				}
				sch["enum"] = ns
			} else {
				sch["enum"] = p.Enum
			}
		}
		props[p.Name] = sch
		if p.Required {
			req = append(req, p.Name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

func toolSchema(t ReadTool) map[string]any {
	props := t.Properties
	if props == nil {
		props = map[string]any{}
	}
	req := t.Required
	if req == nil {
		req = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

// ToolDef is één tool zoals een AI-client hem krijgt.
type ToolDef struct {
	Name        string         `json:"name"`
	Kind        string         `json:"kind"` // read of action
	Scope       string         `json:"scope"`
	Description string         `json:"description"`
	Risk        string         `json:"risk,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolDefs geeft de tools voor deze scopes: de leestools met ai.read (en
// de logs met ai.logs), de acties met ai.propose. Een actie van een
// uitgezette plugin of een commando zonder toestemming valt weg.
func (s *Service) ToolDefs(ctx context.Context, scopes []string) []ToolDef {
	out := []ToolDef{}
	for _, t := range s.Tools {
		if !slices.Contains(scopes, t.Scope) {
			continue
		}
		out = append(out, ToolDef{Name: t.Name, Kind: "read", Scope: t.Scope, Description: t.Description, Parameters: toolSchema(t)})
	}
	if slices.Contains(scopes, ScopePropose) {
		for _, a := range s.AvailableActions(ctx) {
			params := a.Params
			if !slices.ContainsFunc(params, func(p Param) bool { return p.Name == "reden" }) {
				params = append(slices.Clone(params), Param{Name: "reden", Type: "string", Description: "waarom (komt bij het voorstel)"})
			}
			out = append(out, ToolDef{Name: a.Name, Kind: "action", Scope: ScopePropose, Risk: a.Risk,
				Description: "[Actie, risico " + a.Risk + "; wordt een voorstel dat een beheerder in ClusterForge bevestigt] " + a.Description,
				Parameters:  paramSchema(params)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind == "read" && out[j].Kind != "read" })
	return out
}

// OpenAITools zet de tools in de vorm van OpenAI en Ollama
// ({"type":"function","function":{...}}).
func OpenAITools(defs []ToolDef) []map[string]any {
	out := make([]map[string]any, len(defs))
	for i, d := range defs {
		out[i] = map[string]any{"type": "function", "function": map[string]any{"name": d.Name, "description": d.Description, "parameters": d.Parameters}}
	}
	return out
}

// AnthropicTools zet de tools in de vorm van de Anthropic API.
func AnthropicTools(defs []ToolDef) []map[string]any {
	out := make([]map[string]any, len(defs))
	for i, d := range defs {
		out[i] = map[string]any{"name": d.Name, "description": d.Description, "input_schema": d.Parameters}
	}
	return out
}

// AvailableActions zijn de acties die nu voorgesteld kunnen worden: niet
// van een plugin die uit staat, en commando's alleen met toestemming.
func (s *Service) AvailableActions(ctx context.Context) []ActionSpec {
	st, err := s.Settings(ctx)
	if err != nil {
		st = Defaults()
	}
	out := []ActionSpec{}
	for _, a := range Catalog {
		if a.Commands && !st.AllowCommands {
			continue
		}
		// Firewall en SSH: nooit (vangrail, guard.go).
		if a.Lockout {
			continue
		}
		if s.RouteOff != nil && s.RouteOff(a.Route) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// shortDesc is de eerste zin van een beschrijving, hoogstens n tekens.
func shortDesc(s string, n int) string {
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i+1]
	}
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n-1]) + "…"
	}
	return s
}

// inputNames zijn de velden van een leestool, met een ? voor de optionele.
func inputNames(t ReadTool) string {
	names := make([]string, 0, len(t.Properties))
	for k := range t.Properties {
		names = append(names, k)
	}
	sort.Strings(names)
	for i, k := range names {
		if !slices.Contains(t.Required, k) {
			names[i] = k + "?"
		}
	}
	return "{" + strings.Join(names, ", ") + "}"
}

func paramNames(ps []Param) string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = p.Name
		if !p.Required {
			names[i] += "?"
		}
		if len(p.Enum) > 0 {
			names[i] += "=" + strings.Join(p.Enum, "|")
		}
	}
	return "{" + strings.Join(names, ", ") + "}"
}
