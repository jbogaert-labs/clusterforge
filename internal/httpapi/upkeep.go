package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/upkeep"
)

// Automatisch onderhoud door de agents (fase 46). Sinds backlog 156 in de
// OpenAPI.

func (s *Server) upkeepError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *upkeep.FieldError
	var ce *upkeep.ConflictError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.As(err, &ce):
		writeError(w, http.StatusConflict, "conflict", ce.Msg)
	case errors.Is(err, upkeep.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "dit beleid bestaat niet")
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetUpkeep(w http.ResponseWriter, r *http.Request) {
	if s.upkeep == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	scopes, err := s.upkeep.Overview(r.Context())
	if err != nil {
		s.upkeepError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"timezone": time.Local.String(), "defaults": upkeep.DefaultPolicy, "scopes": scopes,
	})
}

func (s *Server) ListUpkeepHistory(w http.ResponseWriter, r *http.Request, params gen.ListUpkeepHistoryParams) {
	if s.upkeep == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	limit := 0
	if params.Limit != nil {
		limit = *params.Limit
	}
	rows, err := s.upkeep.History(r.Context(), params.Node, params.Cluster, limit)
	if err != nil {
		s.upkeepError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": rows})
}

func (s *Server) SetUpkeepPolicy(w http.ResponseWriter, r *http.Request, scope string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.upkeep == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in struct {
		Mode   string        `json:"mode"`
		Policy upkeep.Policy `json:"policy"`
	}
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	if err := s.upkeep.SetPolicy(r.Context(), events.User(uid), &uid, upkeepScope(scope), in.Mode, in.Policy); err != nil {
		s.upkeepError(w, r, err)
		return
	}
	s.GetUpkeep(w, r)
}

func (s *Server) StartUpkeep(w http.ResponseWriter, r *http.Request, scope string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.upkeep == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in struct {
		Preview bool `json:"preview"`
	}
	if !decode(w, r, &in) {
		return
	}
	mode := upkeep.ModeRun
	if in.Preview {
		mode = upkeep.ModePreview
	}
	id, err := s.upkeep.Start(r.Context(), events.User(p.User.ID), upkeepScope(scope), mode, false)
	if err != nil {
		s.upkeepError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": id})
}

// upkeepScope decodeert de scope uit het pad nog eens: env%3Alab moet
// env:lab worden (testlijst 3, N1: "dit beleid bestaat niet"). Een scope
// bevat zelf nooit een %, dus twee keer decoderen kan geen kwaad.
func upkeepScope(raw string) string {
	if v, err := url.PathUnescape(raw); err == nil {
		return v
	}
	return raw
}
