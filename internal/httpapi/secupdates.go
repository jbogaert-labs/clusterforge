package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/secupdates"
)

// Plugin beveiligingsupdates (13/12).

func (s *Server) secUpdatesReady(w http.ResponseWriter) bool {
	if s.secUpdates == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "De beveiligingsupdates zijn niet beschikbaar.")
		return false
	}
	return true
}

func (s *Server) GetSecurityUpdates(w http.ResponseWriter, r *http.Request) {
	if !s.secUpdatesReady(w) {
		return
	}
	o, err := s.secUpdates.Plan(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) SetSecurityUpdates(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.secUpdatesReady(w) {
		return
	}
	var in gen.SecurityUpdatesInput
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	if _, err := s.secUpdates.SetSettings(r.Context(), events.User(uid), &uid, secupdates.Settings{KEVNow: in.KevNow, DockerMedia: in.DockerMedia}); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.GetSecurityUpdates(w, r)
}

func (s *Server) RunSecurityUpdates(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.secUpdatesReady(w) {
		return
	}
	var in gen.SecurityUpdatesRunInput
	if !decode(w, r, &in) {
		return
	}
	id, err := s.secUpdates.RunNow(r.Context(), events.User(p.User.ID), in.Group)
	var fe *secupdates.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
		return
	case err != nil:
		s.updateError(w, r, err)
		return
	}
	out := map[string]any{"started": id != nil}
	if id != nil {
		out["job_id"] = id.String()
	}
	writeJSON(w, http.StatusAccepted, out)
}
