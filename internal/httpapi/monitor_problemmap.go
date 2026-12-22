package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Problem mapping for the switchover comparison: administrators only, like
// the comparison itself.

func (s *Server) ListMonitorProblemMaps(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ProblemMaps(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorProblemMap(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ProblemMapInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveProblemMap(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorProblemMap(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ProblemMapInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveProblemMap(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorProblemMap(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteProblemMap(r.Context(), actor, id))
}
