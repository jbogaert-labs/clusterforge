package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/modlab"
)

// ModLab op één host (plugin modlab, Jonas 13/12): de geheimen van de .env.
// De waarde gaat er alleen in; terug komen de naam en de laatste 4 tekens.
// De pagina is web/src/app/(app)/apps/modlab.

func (s *Server) modlabError(w http.ResponseWriter, r *http.Request, err error) {
	var ie *modlab.InputError
	switch {
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, "invalid", ie.Msg)
	case errors.Is(err, modlab.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetModlab(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.modlab == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	hosts, err := s.modlab.Hosts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if hosts == nil {
		hosts = []modlab.Host{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": hosts})
}

func (s *Server) SetModlabSecret(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID, name string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.modlab == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in gen.ModlabSecretInput
	if !decode(w, r, &in) {
		return
	}
	if err := s.modlab.Set(r.Context(), events.User(p.User.ID), &p.User.ID, clusterID, name, in.Value); err != nil {
		s.modlabError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DeleteModlabSecret(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID, name string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.modlab == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	if err := s.modlab.Delete(r.Context(), events.User(p.User.ID), clusterID, name); err != nil {
		s.modlabError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) PushModlabSecrets(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.modlab == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	if _, err := s.modlab.Cluster(r.Context(), clusterID); err != nil {
		s.modlabError(w, r, err)
		return
	}
	if err := s.modlab.Push(r.Context(), clusterID); err != nil {
		writeError(w, http.StatusBadGateway, "push_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
