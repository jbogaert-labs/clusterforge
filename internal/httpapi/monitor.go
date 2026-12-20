package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Monitoring plugin (plan 20/12): templates, items, triggers, links, hosts
// and problems. The pages are web/src/app/(app)/monitor. The plugin
// middleware already answers 404 plugin_off when the plugin is off.

func (s *Server) monitorError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *monitor.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, monitor.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
	case errors.Is(err, monitor.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "die naam of sleutel bestaat al")
	case errors.Is(err, monitor.ErrBuiltin):
		writeError(w, http.StatusConflict, "builtin", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// monitorReady answers 404 when the service is not there (tests, old setup).
func (s *Server) monitorReady(w http.ResponseWriter) bool {
	if s.monitor == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

// monitorAdmin is monitorReady plus an admin check; it gives the actor.
func (s *Server) monitorAdmin(w http.ResponseWriter, r *http.Request) (events.Actor, bool) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return events.Actor{}, false
	}
	return events.User(p.User.ID), true
}

func (s *Server) monitorWrite(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	if v == nil {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, v)
}

func (s *Server) ListMonitorTemplates(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListTemplates(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorTemplate(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TemplateInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateTemplate(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) GetMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.GetTemplate(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) UpdateMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TemplateInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateTemplate(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteTemplate(r.Context(), actor, id))
}

func (s *Server) CreateMonitorItem(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ItemInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateItem(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorItem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ItemInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateItem(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorItem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteItem(r.Context(), actor, id))
}

func (s *Server) CreateMonitorTrigger(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TriggerInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateTrigger(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorTrigger(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TriggerInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateTrigger(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorTrigger(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteTrigger(r.Context(), actor, id))
}

func (s *Server) CreateMonitorLink(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.LinkInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateLink(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) DeleteMonitorLink(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteLink(r.Context(), actor, id))
}

func (s *Server) ListMonitorHosts(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListHosts(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorHost(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.HostInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateHost(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.HostInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateHost(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteHost(r.Context(), actor, id))
}

func (s *Server) ListMonitorProblems(w http.ResponseWriter, r *http.Request, params gen.ListMonitorProblemsParams) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListProblems(r.Context(), params.Resolved != nil && *params.Resolved, 0)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CheckMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	_, ok := s.monitorAdmin(w, r)
	var in struct {
		Key string `json:"key"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.Check(r.Context(), id, in.Key)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorProxies(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListProxies(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorProxy(w http.ResponseWriter, r *http.Request, name string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteProxy(r.Context(), actor, name))
}

func (s *Server) AckMonitorProblem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return
	}
	var in struct {
		Message string `json:"message"`
		Close   bool   `json:"close"`
	}
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	v, err := s.monitor.AckProblem(r.Context(), events.User(uid), &uid, p.User.Username, id, in.Message, in.Close)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorHostValues(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.LatestValues(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorSettings(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.Settings(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.Settings
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveSettings(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorMutes(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListMutes(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorMute(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return
	}
	var in monitor.MuteInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateMute(r.Context(), events.User(p.User.ID), p.User.Username, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) DeleteMonitorMute(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteMute(r.Context(), actor, id))
}

func (s *Server) GetMonitorNoise(w http.ResponseWriter, r *http.Request, params gen.GetMonitorNoiseParams) {
	if !s.monitorReady(w) {
		return
	}
	days := 7
	if params.Days != nil {
		days = *params.Days
	}
	v, err := s.monitor.Noise(r.Context(), days)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorImportPacks(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, monitor.Packs())
}

// maxImportBody leaves room for a 4 MiB export with JSON escaping.
const maxImportBody = 6 << 20

func (s *Server) ImportMonitorTemplates(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.ImportInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxImportBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "ongeldige JSON: "+err.Error())
		return
	}
	if len(in.Content) > 4<<20 {
		writeError(w, http.StatusBadRequest, "invalid", "de export is te groot (hoogstens 4 MB)")
		return
	}
	rep, err := s.monitor.Import(r.Context(), actor, in)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	// The reasons in the report in the language of the user.
	if lang := requestLang(r); lang != "" && lang != "nl" {
		for i := range rep.Templates {
			t := &rep.Templates[i]
			t.Reason = locale.Translate(lang, t.Reason)
			t.ReadableHint = locale.Translate(lang, t.ReadableHint)
			for j := range t.Skipped {
				t.Skipped[j].Reason = locale.Translate(lang, t.Skipped[j].Reason)
			}
		}
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) TestMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	_, ok := s.monitorAdmin(w, r)
	var in struct {
		HostID uuid.UUID `json:"host_id"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	run, err := s.monitor.TestTemplate(r.Context(), id, in.HostID)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	if lang := requestLang(r); lang != "" && lang != "nl" {
		for i := range run.Items {
			run.Items[i].Error = locale.Translate(lang, run.Items[i].Error)
		}
	}
	writeJSON(w, http.StatusOK, run)
}
