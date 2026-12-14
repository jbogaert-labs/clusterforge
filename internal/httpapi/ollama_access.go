package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/ollamaaccess"
)

// Toegang tot Ollama (plugin ollama-toegang, Jonas 7/12): de media-nodes en
// ClusterForge mogen naar de Ollama-poort van de AI-machine, de rest niet.
// ClusterForge zet daarvoor alleen eigen firewallregels; Ollama zelf beheert
// het niet.

func (s *Server) ollamaAccessReady(w http.ResponseWriter) bool {
	if s.ollamaAccess == nil {
		writeError(w, http.StatusNotFound, "not_found", "Toegang tot Ollama staat niet aan op deze server")
		return false
	}
	return true
}

func (s *Server) ollamaAccessError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	var fe *ollamaaccess.FieldError
	if errors.As(err, &fe) {
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
		return true
	}
	s.internalError(w, r, err)
	return true
}

func (s *Server) GetOllamaAccess(w http.ResponseWriter, r *http.Request) {
	if !s.ollamaAccessReady(w) {
		return
	}
	ov, err := s.ollamaAccess.Plan(r.Context())
	if s.ollamaAccessError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) UpdateOllamaAccess(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.ollamaAccessReady(w) {
		return
	}
	var in gen.UpdateOllamaAccessJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	if _, err := s.ollamaAccess.SaveSettings(r.Context(), events.User(uid), &uid,
		ollamaaccess.Settings{ExtraSources: in.ExtraSources, OnlyAllowed: in.OnlyAllowed}); s.ollamaAccessError(w, r, err) {
		return
	}
	ov, err := s.ollamaAccess.Sync(r.Context())
	if s.ollamaAccessError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) SyncOllamaAccess(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.ollamaAccessReady(w) {
		return
	}
	ov, err := s.ollamaAccess.Sync(r.Context())
	if s.ollamaAccessError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ov)
}
