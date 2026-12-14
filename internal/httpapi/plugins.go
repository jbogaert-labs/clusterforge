package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
)

func pluginOut(p plugins.State) gen.Plugin {
	nz := func(v []string) []string {
		if v == nil {
			return []string{}
		}
		return v
	}
	return gen.Plugin{Key: p.Key, Name: p.Name, Description: p.Description, Enabled: p.Enabled, Default: p.Default,
		Experimental: &p.Experimental,
		Requires:     nz(p.Requires), Containers: nz(p.Containers), Web: nz(p.Web), UpdatedAt: p.UpdatedAt}
}

// ListPlugins: regel Jonas 6/12, elke functie buiten de kern is een plugin.
func (s *Server) ListPlugins(w http.ResponseWriter, r *http.Request) {
	out := []gen.Plugin{}
	if s.plugins != nil {
		list, err := s.plugins.List(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, p := range list {
			out = append(out, pluginOut(p))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out})
}

// SetPlugin zet een plugin aan of uit (admin).
func (s *Server) SetPlugin(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetPluginJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	if s.plugins == nil {
		writeError(w, http.StatusNotFound, "not_found", "plugins staan niet aan op deze server")
		return
	}
	st, err := s.plugins.Set(r.Context(), events.User(p.User.ID), key, in.Enabled)
	var ce *plugins.ConflictError
	switch {
	case errors.Is(err, plugins.ErrUnknown):
		writeError(w, http.StatusNotFound, "not_found", "onbekende plugin")
	case errors.As(err, &ce):
		writeError(w, http.StatusConflict, "conflict", ce.Msg)
	case err != nil:
		s.internalError(w, r, err)
	default:
		// Met de plugin ai mag ClusterForge zelf naar Ollama: de regels
		// meteen bijwerken, niet pas bij de volgende ronde.
		if key == "ai" && s.ollamaAccess != nil {
			s.ollamaAccess.Trigger()
		}
		writeJSON(w, http.StatusOK, pluginOut(st))
	}
}
