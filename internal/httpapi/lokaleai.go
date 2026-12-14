package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/lokaleai"
)

// Lokale AI op één host (plugin lokale-ai, Jonas 13/12): de geheimen, zoals
// het OIDC client secret. De waarde gaat er alleen in; terug komen de naam
// en de laatste 4 tekens. De pagina is web/src/app/(app)/apps/lokale-ai.

func (s *Server) lokaleAIError(w http.ResponseWriter, r *http.Request, err error) {
	var ie *lokaleai.InputError
	switch {
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, "invalid", ie.Msg)
	case errors.Is(err, lokaleai.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetLokaleAI(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.lokaleai == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	hosts, err := s.lokaleai.Hosts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if hosts == nil {
		hosts = []lokaleai.Host{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": hosts})
}

func (s *Server) SetLokaleAISecret(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID, name string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.lokaleai == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in gen.LokaleAISecretInput
	if !decode(w, r, &in) {
		return
	}
	if err := s.lokaleai.Set(r.Context(), events.User(p.User.ID), &p.User.ID, clusterID, name, in.Value); err != nil {
		s.lokaleAIError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DeleteLokaleAISecret(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID, name string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.lokaleai == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	if err := s.lokaleai.Delete(r.Context(), events.User(p.User.ID), clusterID, name); err != nil {
		s.lokaleAIError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) PushLokaleAISecrets(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.lokaleai == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	if _, err := s.lokaleai.Cluster(r.Context(), clusterID); err != nil {
		s.lokaleAIError(w, r, err)
		return
	}
	if err := s.lokaleai.Push(r.Context(), clusterID); err != nil {
		writeError(w, http.StatusBadGateway, "push_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
