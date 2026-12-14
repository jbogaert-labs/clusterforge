package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/autobrake"
	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Testronde 30/11, punt 2: automatische acties die stilstaan na herhaalde
// pogingen, en ze weer aanzetten (met bevestiging in de webinterface).

func (s *Server) ListAutoBrakes(w http.ResponseWriter, r *http.Request) {
	items, err := autobrake.New(s.pool, s.ev).List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) ResumeAutoBrake(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind     string    `json:"kind"`
		TargetID uuid.UUID `json:"target_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	err := autobrake.New(s.pool, s.ev).Resume(r.Context(), events.User(p.User.ID), in.Kind, in.TargetID)
	switch {
	case errors.Is(err, autobrake.ErrNotStopped):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
