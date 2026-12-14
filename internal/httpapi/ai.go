package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// De AI met het lokale model (plugin ai, Jonas 7/12): de assistent bij
// "Wat moet ik doen", de AI-scan, de voorstellen en het auditlog. Het werk
// zelf zit in internal/aiops; hier de webinterface en het uitvoeren van een
// bevestigde actie (aiExecute).

func (s *Server) aiReady(w http.ResponseWriter) bool {
	if s.ai == nil {
		writeError(w, http.StatusNotFound, "not_found", "de AI staat niet aan op deze server")
		return false
	}
	return true
}

// aiError schrijft een passende fout en geeft true als err niet nil was.
func (s *Server) aiError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	var ve aiops.ValidationError
	var ae aiops.ArgError
	var te aiops.ToolError
	var ate assistant.ToolError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
	case errors.As(err, &ae):
		writeError(w, http.StatusBadRequest, "validation", ae.Msg)
	case errors.As(err, &te):
		writeError(w, http.StatusBadRequest, "validation", te.Msg)
	case errors.As(err, &ate):
		writeError(w, http.StatusBadRequest, "validation", ate.Msg)
	case errors.Is(err, aiops.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
	case errors.Is(err, aiops.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, aiops.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, aiops.ErrQueueFull):
		writeError(w, http.StatusTooManyRequests, "queue_full", err.Error())
	case errors.Is(err, aiops.ErrNotPending):
		writeError(w, http.StatusConflict, "not_pending", err.Error())
	case errors.Is(err, aiops.ErrKilled):
		writeError(w, http.StatusConflict, "killed", err.Error())
	case errors.As(err, new(aiops.GuardError)):
		var ge aiops.GuardError
		errors.As(err, &ge)
		writeError(w, http.StatusConflict, ge.Code, ge.Msg)
	default:
		s.internalError(w, r, err)
	}
	return true
}

// --- omzetten naar de API ---

func nullTime(t *time.Time) nullable.Nullable[time.Time] {
	if t == nil || t.IsZero() {
		return nullable.NewNullNullable[time.Time]()
	}
	return nullable.NewNullableWithValue(*t)
}

func nullTimeV(t time.Time) nullable.Nullable[time.Time] { return nullTime(&t) }

func nullUUID(id *uuid.UUID) nullable.Nullable[uuid.UUID] {
	if id == nil {
		return nullable.NewNullNullable[uuid.UUID]()
	}
	return nullable.NewNullableWithValue(*id)
}

func aiSettingsOut(st aiops.Settings) gen.AiSettings {
	return gen.AiSettings{
		OllamaUrl: st.OllamaURL, Model: st.Model, NumCtx: st.NumCtx, Windows: st.Windows, WindowsLabel: st.ParsedWindows().Label(),
		RequestTimeoutSeconds: int(st.RequestTimeout / time.Second), MaxWaitMinutes: int(st.MaxWait / time.Minute),
		ReleaseAtEnd: st.ReleaseAtEnd, AllowCommands: st.AllowCommands, ViewerAccess: st.ViewerAccess, UpdatedAt: nullTime(st.UpdatedAt),
		Provider: gen.AiSettingsProvider(st.Provider), CloudModel: st.CloudModel, CloudKeySet: st.CloudKeySet, CloudKeyLast4: st.CloudKeyLast4,
		KillSwitch: st.Killed(), KillSwitchEnv: st.KillSwitchEnv, KillSwitchAt: nullTime(st.KillSwitchAt), KillSwitchBy: st.KillSwitchByName, CveNightly: st.CVENightly, CveHour: st.CVEHour,
	}
}

func aiGateOut(g aiops.Gate) gen.AiGate {
	out := gen.AiGate{
		Ok: g.OK, Why: g.Why, CheckedAt: nullTimeV(g.Checked), Reachable: g.Reachable, Version: g.Version, ModelPresent: g.ModelPresent,
		NumCtx: g.NumCtx, WindowOpen: g.WindowOpen, ClosesAt: nullTimeV(g.Closes), NextOpenAt: nullTimeV(g.NextOpen),
		Models: []gen.AiModel{}, Loaded: []gen.AiLoadedModel{},
	}
	for _, m := range g.Models {
		mm := gen.AiModel{Name: m.Name, Size: m.Size}
		if m.Family != "" {
			mm.Family = &m.Family
		}
		if m.Params != "" {
			mm.ParameterSize = &m.Params
		}
		if m.Quant != "" {
			mm.QuantizationLevel = &m.Quant
		}
		out.Models = append(out.Models, mm)
	}
	for _, l := range g.Loaded {
		out.Loaded = append(out.Loaded, gen.AiLoadedModel{Name: l.Name, SizeVram: l.SizeVRAM, ContextLength: l.Context, ExpiresAt: nullTimeV(l.ExpiresAt)})
	}
	return out
}

func aiJobOut(j aiops.Job) gen.AiJob {
	reading := j.Progress.Reading
	if reading == nil {
		reading = []string{}
	}
	return gen.AiJob{
		Id: j.ID, Kind: gen.AiJobKind(j.Kind), Status: gen.AiJobStatus(j.Status), Attempts: j.Attempts, Error: j.Error,
		ResultId: nullUUID(j.ResultID), CreatedAt: j.CreatedAt, Deadline: j.Deadline, StartedAt: nullTime(j.StartedAt),
		FinishedAt: nullTime(j.FinishedAt), Position: j.Position, Waiting: j.Waiting,
		Progress: gen.AiProgress{Phase: j.Progress.Phase, Round: j.Progress.Round, Reading: reading},
	}
}

func rawObject(b json.RawMessage) map[string]any {
	if len(b) == 0 {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func rawAny(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	return v
}

func aiActionOut(a aiops.Action) gen.AiAction {
	args := rawObject(a.Args)
	if args == nil {
		args = map[string]any{}
	}
	body := nullable.NewNullNullable[map[string]any]()
	if m := rawObject(a.Body); m != nil {
		body = nullable.NewNullableWithValue(m)
	}
	label := a.Tool
	if spec, ok := aiops.FindAction(a.Tool); ok {
		label = spec.Label
	}
	cf := a.ConfirmFields
	if cf == nil {
		cf = []string{}
	}
	out := gen.AiAction{
		Id: a.ID, Source: gen.AiActionSource(a.Source), Tool: a.Tool, Label: label, Title: a.Title, Reason: a.Reason,
		Risk: gen.AiActionRisk(a.Risk), Args: args, Method: a.Method, Path: a.Path, Body: body, ConfirmFields: cf,
		Status: gen.AiActionStatus(a.Status), CreatedAt: a.CreatedAt, ExpiresAt: a.ExpiresAt, DecidedBy: a.DecidedByName,
		DecidedAt: nullTime(a.DecidedAt), Result: rawAny(a.Result), JobId: nullUUID(a.JobID), ConversationId: nullUUID(a.ConversationID),
		ScanId: nullUUID(a.ScanID), ResultStatus: nullable.NewNullNullable[int](),
		Disruptive: &a.Disruptive, Lockout: &a.Lockout,
	}
	if len(a.Backup) > 0 {
		out.Backup = rawAny(a.Backup)
	}
	if a.ResultStatus != nil {
		out.ResultStatus = nullable.NewNullableWithValue(int(*a.ResultStatus))
	}
	if a.TokenName != "" {
		out.TokenName = &a.TokenName
	}
	return out
}

func aiActionsOut(as []aiops.Action) []gen.AiAction {
	out := make([]gen.AiAction, 0, len(as))
	for _, a := range as {
		out = append(out, aiActionOut(a))
	}
	return out
}

func aiConversationOut(cv aiops.Conversation) gen.AiConversationDetail {
	out := gen.AiConversationDetail{Id: cv.ID, Title: cv.Title, CreatedAt: cv.CreatedAt, UpdatedAt: cv.UpdatedAt,
		Messages: []gen.AiMessage{}, Actions: aiActionsOut(cv.Actions), Job: nullable.NewNullNullable[gen.AiJob]()}
	if cv.Job != nil {
		out.Job = nullable.NewNullableWithValue(aiJobOut(*cv.Job))
	}
	for _, m := range cv.Messages {
		meta := gen.AiMessageMeta{}
		if m.Meta.Model != "" {
			meta.Model = &m.Meta.Model
		}
		if m.Meta.Rounds > 0 {
			meta.Rounds = &m.Meta.Rounds
		}
		if m.Meta.Seconds > 0 {
			sec := float32(m.Meta.Seconds)
			meta.Seconds = &sec
		}
		if len(m.Meta.Actions) > 0 {
			meta.Actions = &m.Meta.Actions
		}
		if len(m.Meta.Notes) > 0 {
			meta.Notes = &m.Meta.Notes
		}
		if len(m.Meta.Reads) > 0 {
			reads := make([]gen.AiRead, 0, len(m.Meta.Reads))
			for _, rd := range m.Meta.Reads {
				x := gen.AiRead{Tool: rd.Tool, Ok: rd.OK}
				if in := rawObject(rd.Input); in != nil {
					x.Input = &in
				}
				if rd.Error != "" {
					x.Error = &rd.Error
				}
				reads = append(reads, x)
			}
			meta.Reads = &reads
		}
		out.Messages = append(out.Messages, gen.AiMessage{Id: m.ID, Role: gen.AiMessageRole(m.Role), Content: m.Content, Meta: meta, CreatedAt: m.CreatedAt})
	}
	return out
}

func aiScanOut(sc aiops.Scan) gen.AiScan {
	kind := sc.Kind
	if kind == "" {
		kind = "scan"
	}
	out := gen.AiScan{Id: sc.ID, Kind: gen.AiScanKind(kind), CreatedAt: sc.CreatedAt, Model: sc.Model, Summary: sc.Summary, InputChars: sc.InputChars,
		Dropped: sc.Dropped, Findings: []gen.AiFinding{}, Actions: aiActionsOut(sc.Actions)}
	if out.Dropped == nil {
		out.Dropped = []string{}
	}
	for _, f := range sc.Findings {
		acts, notes := f.Actions, f.Notes
		if acts == nil {
			acts = []string{}
		}
		if notes == nil {
			notes = []string{}
		}
		fo := gen.AiFinding{Title: f.Title, Severity: gen.AiFindingSeverity(f.Severity), Impact: f.Impact,
			Cause: f.Cause, Fix: f.Fix, Link: f.Link, Actions: acts, Notes: notes}
		if f.Command != "" {
			fo.Command = &f.Command
		}
		out.Findings = append(out.Findings, fo)
	}
	return out
}

func aiAuditOut(e aiops.AuditEntry) gen.AiAuditEntry {
	var args any
	if raw, ok := e.Args.(json.RawMessage); ok {
		args = rawAny(raw)
	}
	return gen.AiAuditEntry{Id: e.ID, At: e.At, Source: gen.AiAuditEntrySource(e.Source), Kind: gen.AiAuditEntryKind(e.Kind), Tool: e.Tool,
		Args: args, Ok: e.OK, Status: e.Status, Error: e.Error, DurationMs: int(e.Duration / time.Millisecond), Username: e.Username,
		TokenName: e.TokenName, JobId: nullUUID(e.JobID), ActionId: nullUUID(e.ActionID), Ip: e.IP}
}

// --- de stand en de instellingen ---

func (s *Server) GetAiStatus(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w) {
		return
	}
	ctx := r.Context()
	c := caller(r)
	st, err := s.ai.Settings(ctx)
	if s.aiError(w, r, err) {
		return
	}
	g, err := s.ai.GateNow(ctx, 30*time.Second)
	if s.aiError(w, r, err) {
		return
	}
	queued, running, err := s.ai.QueueStats(ctx)
	if s.aiError(w, r, err) {
		return
	}
	out := gen.AiStatus{Settings: aiSettingsOut(st), Gate: aiGateOut(g), Queued: queued, Running: running,
		CanAsk: s.ai.CanAsk(ctx, c) == nil, CanAct: c.Principal.User.Role == "admin",
		LastScan: nullable.NewNullNullable[gen.AiScan](), ScanJob: nullable.NewNullNullable[gen.AiJob]()}
	if out.CanAct {
		if out.PendingActions, err = s.ai.PendingCount(ctx); s.aiError(w, r, err) {
			return
		}
		scans, err := s.ai.Scans(ctx, 1)
		if s.aiError(w, r, err) {
			return
		}
		if len(scans) > 0 {
			out.LastScan = nullable.NewNullableWithValue(aiScanOut(scans[0]))
		}
		j, err := s.ai.ScanJob(ctx)
		if s.aiError(w, r, err) {
			return
		}
		if j != nil {
			out.ScanJob = nullable.NewNullableWithValue(aiJobOut(*j))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetAiSettings(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w) {
		return
	}
	st, err := s.ai.Settings(r.Context())
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiSettingsOut(st))
}

func (s *Server) UpdateAiSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aiReady(w) {
		return
	}
	var in gen.AiSettingsInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cur, err := s.ai.Settings(ctx)
	if s.aiError(w, r, err) {
		return
	}
	next := aiops.Settings{OllamaURL: in.OllamaUrl, Model: in.Model, NumCtx: in.NumCtx, Windows: in.Windows,
		RequestTimeout: time.Duration(in.RequestTimeoutSeconds) * time.Second, MaxWait: time.Duration(in.MaxWaitMinutes) * time.Minute,
		ReleaseAtEnd: in.ReleaseAtEnd, AllowCommands: in.AllowCommands, ViewerAccess: in.ViewerAccess,
		Provider: cur.Provider, CloudModel: cur.CloudModel, CloudKey: deref(in.CloudKey), ClearCloudKey: deref(in.ClearCloudKey),
		CVENightly: cur.CVENightly, CVEHour: cur.CVEHour}
	if in.CveNightly != nil {
		next.CVENightly = *in.CveNightly
	}
	if in.CveHour != nil {
		next.CVEHour = *in.CveHour
	}
	if in.Provider != nil {
		next.Provider = string(*in.Provider)
	}
	if in.CloudModel != nil {
		next.CloudModel = *in.CloudModel
	}
	if err := next.Validate(); s.aiError(w, r, err) {
		return
	}
	// Waar de gegevens heen gaan (het adres, de cloud, een sleutel),
	// commando's toelaten en viewers toelaten vragen wie je bent.
	if next.OllamaURL != cur.OllamaURL || (next.AllowCommands && !cur.AllowCommands) || (next.ViewerAccess && !cur.ViewerAccess) ||
		next.Provider != cur.Provider || next.CloudKey != "" || (next.Cloud() && next.CloudModel != cur.CloudModel) {
		if s.confirmMissing(w, r, p, deref(in.Password), deref(in.TotpCode),
			"een ander adres van Ollama, het cloudmodel, een API-sleutel, commando's of viewers toelaten: bevestig met je wachtwoord (of de code van je tweestapsverificatie)") {
			return
		}
		if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "ai_settings")) {
			return
		}
	}
	uid := p.User.ID
	st, err := s.ai.SaveSettings(ctx, events.User(uid), &uid, next)
	if s.aiError(w, r, err) {
		return
	}
	if s.ollamaAccess != nil {
		s.ollamaAccess.Trigger()
	}
	writeJSON(w, http.StatusOK, aiSettingsOut(st))
}

func (s *Server) TestAi(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	var in gen.TestAiJSONBody
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	st, err := s.ai.Settings(ctx)
	if s.aiError(w, r, err) {
		return
	}
	custom := false
	if u := strings.TrimSpace(deref(in.OllamaUrl)); u != "" {
		v, err := aiops.ValidURL(u)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", err.Error())
			return
		}
		st.OllamaURL, custom = v, v != st.OllamaURL
	}
	if m := strings.TrimSpace(deref(in.Model)); m != "" {
		custom = custom || m != st.Model
		st.Model = m
	}
	g := s.ai.Check(ctx, st)
	if !custom {
		s.ai.SetGate(g)
	}
	writeJSON(w, http.StatusOK, aiGateOut(g))
}

// --- gesprekken ---

func (s *Server) ListAiConversations(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w) {
		return
	}
	c := caller(r)
	if s.aiError(w, r, s.ai.CanAsk(r.Context(), c)) {
		return
	}
	cvs, err := s.ai.Conversations(r.Context(), c)
	if s.aiError(w, r, err) {
		return
	}
	items := make([]gen.AiConversation, 0, len(cvs))
	for _, cv := range cvs {
		items = append(items, gen.AiConversation{Id: cv.ID, Title: cv.Title, CreatedAt: cv.CreatedAt, UpdatedAt: cv.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) AskAi(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w) {
		return
	}
	var in gen.AskAiJSONBody
	if !decode(w, r, &in) {
		return
	}
	var conv *uuid.UUID
	if id, err := in.ConversationId.Get(); err == nil {
		conv = &id
	}
	cv, err := s.ai.Ask(r.Context(), caller(r), conv, in.Question)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, aiConversationOut(cv))
}

func (s *Server) GetAiConversation(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.aiReady(w) {
		return
	}
	cv, err := s.ai.Conversation(r.Context(), caller(r), id)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiConversationOut(cv))
}

func (s *Server) DeleteAiConversation(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.aiReady(w) {
		return
	}
	if s.aiError(w, r, s.ai.DeleteConversation(r.Context(), caller(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- de wachtrij ---

func (s *Server) GetAiJob(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.aiReady(w) {
		return
	}
	j, err := s.ai.Job(r.Context(), id)
	if s.aiError(w, r, err) {
		return
	}
	p, _ := principalFrom(r.Context())
	if p.User.Role != "admin" && (j.UserID == nil || *j.UserID != p.User.ID) {
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
		return
	}
	writeJSON(w, http.StatusOK, aiJobOut(j))
}

func (s *Server) CancelAiJob(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.aiReady(w) {
		return
	}
	j, err := s.ai.CancelJob(r.Context(), caller(r), id)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiJobOut(j))
}

// --- scans ---

func (s *Server) ListAiScans(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	ctx := r.Context()
	scans, err := s.ai.Scans(ctx, 20)
	if s.aiError(w, r, err) {
		return
	}
	items := make([]gen.AiScan, 0, len(scans))
	for _, sc := range scans {
		items = append(items, aiScanOut(sc))
	}
	job := nullable.NewNullNullable[gen.AiJob]()
	j, err := s.ai.ScanJob(ctx)
	if s.aiError(w, r, err) {
		return
	}
	if j != nil {
		job = nullable.NewNullableWithValue(aiJobOut(*j))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "job": job})
}

func (s *Server) StartAiScan(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	j, err := s.ai.StartScan(r.Context(), caller(r))
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, aiJobOut(j))
}

func (s *Server) GetAiScan(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	sc, err := s.ai.ScanByID(r.Context(), id)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiScanOut(sc))
}

// --- voorstellen ---

func (s *Server) ListAiActions(w http.ResponseWriter, r *http.Request, params gen.ListAiActionsParams) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	f := aiops.ActionFilter{Limit: deref(params.Limit)}
	if params.Status != nil {
		f.Status = string(*params.Status)
	}
	items, err := s.ai.Actions(r.Context(), f)
	if s.aiError(w, r, err) {
		return
	}
	pending, err := s.ai.PendingCount(r.Context())
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": aiActionsOut(items), "pending": pending})
}

func (s *Server) GetAiAction(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	a, err := s.ai.Action(r.Context(), id)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiActionOut(a))
}

func (s *Server) RejectAiAction(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aiReady(w) {
		return
	}
	var in gen.RejectAiActionJSONBody
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	a, err := s.ai.RejectAction(r.Context(), aiops.Source{Kind: "gui", IP: clientIP(r)}, p.User.ID, id, deref(in.Reason))
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiActionOut(a))
}

// confirmationCodes zijn de antwoorden waarmee een knop nog een
// bevestiging vraagt: de actie blijft dan wachten.
var confirmationCodes = map[string]bool{
	"needs_confirmation": true, "totp_required": true, "oidc_reauth_required": true, "invalid_totp": true, "invalid_credentials": true,
}

func (s *Server) ExecuteAiAction(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aiReady(w) {
		return
	}
	var in gen.AiExecuteInput
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	a, err := s.ai.Action(ctx, id)
	if s.aiError(w, r, err) {
		return
	}
	if a.Status != "pending" {
		writeError(w, http.StatusConflict, "not_pending", aiops.ErrNotPending.Error())
		return
	}
	spec, known := aiops.FindAction(a.Tool)
	if !known {
		writeError(w, http.StatusConflict, "unsupported", "deze actie bestaat niet meer in deze versie van ClusterForge")
		return
	}
	// Een actie met hoog risico vraagt wie je bent, zoals andere gevoelige
	// acties (een sessie via Authentik die net bevestigd is, mag door).
	if a.Risk == aiops.RiskHigh {
		if s.confirmMissing(w, r, p, deref(in.Password), deref(in.TotpCode),
			"een actie met hoog risico: bevestig met je wachtwoord (of de code van je tweestapsverificatie)") {
			return
		}
		if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "ai_action")) {
			return
		}
	}
	// De vangrails (kill-switch, firewall en SSH, nooit twee clusterleden
	// tegelijk), vlak voor het uitvoeren met de stand van nu.
	src := aiops.Source{Kind: "gui", IP: clientIP(r)}
	uid := p.User.ID
	if err := s.ai.CheckAction(ctx, src, &uid, a); err != nil {
		var ge aiops.GuardError
		if errors.As(err, &ge) {
			writeError(w, http.StatusConflict, ge.Code, ge.Msg)
			return
		}
		s.internalError(w, r, err)
		return
	}
	claimed, err := s.ai.ClaimAction(ctx, id, p.User.ID)
	if s.aiError(w, r, err) {
		return
	}
	// Eerst een snapshot (een storende fix). Een snapshot die bij een
	// eerdere poging al genomen werd (de knop vroeg toen nog de slug), telt.
	snapName := ""
	if prev := rawObject(a.Backup); prev != nil && prev["snapshot"] != nil {
		snapName, _ = prev["snapshot"].(string)
	} else {
		name, info, ok := s.aiBackup(w, r, claimed, deref(in.NoBackup))
		if !ok {
			if err := s.ai.ReleaseAction(context.WithoutCancel(ctx), id); err != nil {
				s.log.Warn("AI: actie terugzetten", "err", err)
			}
			return
		}
		snapName = name
		if info != nil {
			s.ai.SetBackup(context.WithoutCancel(ctx), id, info)
			claimed.Backup, _ = json.Marshal(info)
		}
	}
	body := map[string]any(nil)
	if m := rawObject(claimed.Body); m != nil {
		body = m
	}
	// De bevestigingen die de knop zelf vraagt (de slug van een prodcluster,
	// de code voor Zabbix): alleen de velden die de aanroep kent.
	for _, f := range spec.ConfirmFields {
		var v string
		switch f {
		case "confirm":
			v = deref(in.Confirm)
		case "password":
			v = deref(in.Password)
		case "totp_code":
			v = deref(in.TotpCode)
		}
		if v != "" {
			if body == nil {
				body = map[string]any{}
			}
			body[f] = v
		}
	}
	start := time.Now()
	status, result, _ := s.runInner(ctx, p, claimed.Method, claimed.Path, body)
	if status >= 400 && confirmationCodes[errorCode(result)] {
		if err := s.ai.ReleaseAction(context.WithoutCancel(ctx), id); err != nil {
			s.log.Warn("AI: actie terugzetten", "err", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(result)
		return
	}
	okRun := status >= 200 && status < 300
	var job *uuid.UUID
	if okRun {
		job = jobIDOf(result)
	}
	msg := ""
	if !okRun {
		var e gen.Error
		_ = json.Unmarshal(result, &e)
		msg = cmpOr(e.Message, http.StatusText(status))
	}
	out, err := s.ai.FinishAction(context.WithoutCancel(ctx), aiops.Source{Kind: "gui", IP: clientIP(r)}, p.User.ID, claimed, okRun, status, result, job, msg,
		time.Since(start))
	if s.aiError(w, r, err) {
		return
	}
	res := gen.AiExecuteResult{Action: aiActionOut(out), Status: status, Result: rawAny(result)}
	if snapName != "" {
		res.Backup = &snapName
	}
	writeJSON(w, http.StatusOK, res)
}

// jobIDOf haalt de taak uit het antwoord van een knop: een Job ({"id"}),
// {"job_id"} of een lijst jobs.
func jobIDOf(b json.RawMessage) *uuid.UUID {
	var v struct {
		ID    string `json:"id"`
		JobID string `json:"job_id"`
		Kind  string `json:"kind"`
		Jobs  []struct {
			ID string `json:"id"`
		} `json:"jobs"`
	}
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	for _, s := range []string{v.JobID, func() string {
		if v.Kind != "" {
			return v.ID
		}
		return ""
	}()} {
		if id, err := uuid.Parse(s); err == nil {
			return &id
		}
	}
	if len(v.Jobs) == 1 {
		if id, err := uuid.Parse(v.Jobs[0].ID); err == nil {
			return &id
		}
	}
	return nil
}

// runInner voert een aanroep van de API uit als p, door dezelfde router en
// controles als de webinterface (plugins, rechten, prod), zonder cookie. Het
// geeft de status, het antwoord en zijn Content-Type.
func (s *Server) runInner(ctx context.Context, p auth.Principal, method, path string, body map[string]any) (int, json.RawMessage, string) {
	const jsonType = "application/json"
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	target := "/api/v1" + path
	var req *http.Request
	var err error
	if rd != nil {
		req, err = http.NewRequestWithContext(ctx, method, target, rd)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, target, http.NoBody)
	}
	if err != nil {
		b, _ := json.Marshal(gen.Error{Code: "bad_request", Message: err.Error()})
		return http.StatusBadRequest, b, jsonType
	}
	if rd != nil {
		req.Header.Set("Content-Type", jsonType)
	}
	// Een lege chi-routecontext: anders routeert de binnenste router verder
	// op de route van de aanvraag waarin hij draait.
	ictx := context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, (*chi.Context)(nil)), principalKey, p)
	req = req.WithContext(ictx)
	rec := &innerRecorder{header: http.Header{}, max: aiReadMax}
	if !s.serveInner(rec, req) {
		b, _ := json.Marshal(gen.Error{Code: "internal", Message: "interne fout"})
		return http.StatusInternalServerError, b, jsonType
	}
	if rec.over {
		b, _ := json.Marshal(gen.Error{Code: "too_large", Message: "het antwoord is groter dan 8 MB; vraag minder (bijvoorbeeld met limit)"})
		return http.StatusRequestEntityTooLarge, b, jsonType
	}
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	out := rec.body.Bytes()
	if len(out) == 0 {
		return rec.status, json.RawMessage("null"), jsonType
	}
	return rec.status, json.RawMessage(out), rec.header.Get("Content-Type")
}

// serveInner draait de binnenste router. Een panic in een handler wordt
// een fout (false): zo blijft een bevestigde actie niet op "lopend" staan
// en blijft de AI-API antwoorden.
func (s *Server) serveInner(w http.ResponseWriter, r *http.Request) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			s.log.ErrorContext(r.Context(), "AI: panic in een aanroep van de API", "method", r.Method, "path", r.URL.Path, "panic", v,
				"stack", string(debug.Stack()))
			ok = false
		}
	}()
	s.innerAPI().ServeHTTP(w, r)
	return true
}

// errInnerTooLarge stopt een handler die meer schrijft dan runInner bewaart.
var errInnerTooLarge = errors.New("antwoord te groot")

// innerRecorder bewaart het antwoord van een aanroep binnen de server,
// hoogstens max bytes: een groot antwoord (een download) vult het geheugen
// niet.
type innerRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	max    int
	over   bool
}

func (r *innerRecorder) Header() http.Header { return r.header }

func (r *innerRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}

func (r *innerRecorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if r.over || r.body.Len()+len(b) > r.max {
		r.over = true
		return 0, errInnerTooLarge
	}
	return r.body.Write(b)
}

// --- auditlog en tools ---

func (s *Server) ListAiAudit(w http.ResponseWriter, r *http.Request, params gen.ListAiAuditParams) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	items, err := s.ai.AuditList(r.Context(), deref(params.Before), deref(params.Limit), nil)
	if s.aiError(w, r, err) {
		return
	}
	out := make([]gen.AiAuditEntry, 0, len(items))
	for _, e := range items {
		out = append(out, aiAuditOut(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// aiScopes zijn de scopes van de AI-API met hun uitleg.
var aiScopes = []struct{ Scope, Description string }{
	{aiops.ScopeRead, "Alles van ClusterForge lezen: de leestools, de toestand (/state) en elke GET van de API via /read, zonder geheimen."},
	{aiops.ScopeLogs, "Ook de logs van de nodes lezen (de tool logs). Logregels kunnen gevoelig zijn."},
	{aiops.ScopePropose, "Acties voorstellen. Ze gebeuren pas als een beheerder ze in ClusterForge bevestigt (AI-assistent → Voorstellen)."},
}

func aiToolsOut(defs []aiops.ToolDef) []gen.AiToolDef {
	out := make([]gen.AiToolDef, 0, len(defs))
	for _, d := range defs {
		t := gen.AiToolDef{Name: d.Name, Kind: gen.AiToolDefKind(d.Kind), Scope: d.Scope, Description: d.Description, Parameters: d.Parameters}
		if d.Risk != "" {
			risk := d.Risk
			t.Risk = &risk
		}
		out = append(out, t)
	}
	return out
}

func (s *Server) ListAiTools(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w) {
		return
	}
	defs := s.ai.ToolDefs(r.Context(), []string{aiops.ScopeRead, aiops.ScopeLogs, aiops.ScopePropose})
	scopes := make([]map[string]string, 0, len(aiScopes))
	for _, sc := range aiScopes {
		scopes = append(scopes, map[string]string{"scope": sc.Scope, "description": sc.Description})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": aiToolsOut(defs), "scopes": scopes})
}

// errorCode leest de foutcode uit een antwoord van de API: "code", of
// "error" bij de plugin-middleware.
func errorCode(body []byte) string {
	var e struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return cmpOr(e.Code, e.Error)
}
