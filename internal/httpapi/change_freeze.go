package httpapi

import (
	"errors"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
)

// The change freeze (plugin wijzigingsstop): a period in which ClusterForge
// starts no planned change by itself.

func (s *Server) changeFreezeError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *freeze.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
	case errors.Is(err, freeze.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, freeze.ErrOver):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// GetChangeFreeze is for every signed-in user: the bar at the top of each
// page reads it.
func (s *Server) GetChangeFreeze(w http.ResponseWriter, r *http.Request) {
	if s.freeze == nil {
		writeError(w, http.StatusNotFound, "not_found", "wijzigingsstop is niet beschikbaar")
		return
	}
	ov, err := s.freeze.Overview(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) PlanChangeFreeze(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.freeze == nil {
		writeError(w, http.StatusNotFound, "not_found", "wijzigingsstop is niet beschikbaar")
		return
	}
	var in struct {
		StartsAt *time.Time `json:"starts_at"`
		EndsAt   time.Time  `json:"ends_at"`
		Reason   string     `json:"reason"`
		// Left out: the kinds that go by default. An empty list: nothing
		// goes.
		Allow *[]string `json:"allow"`
	}
	if !decode(w, r, &in) {
		return
	}
	plan := freeze.Input{StartsAt: in.StartsAt, EndsAt: in.EndsAt, Reason: in.Reason}
	if in.Allow != nil {
		plan.Allow = append([]string{}, *in.Allow...)
	}
	f, err := s.freeze.Plan(r.Context(), events.User(p.User.ID), plan)
	if err != nil {
		s.changeFreezeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) EndChangeFreeze(w http.ResponseWriter, r *http.Request, id openapi_types.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.freeze == nil {
		writeError(w, http.StatusNotFound, "not_found", "wijzigingsstop is niet beschikbaar")
		return
	}
	f, err := s.freeze.End(r.Context(), events.User(p.User.ID), id)
	if err != nil {
		s.changeFreezeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}
