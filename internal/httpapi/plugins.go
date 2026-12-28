package httpapi

import (
	"errors"
	"net/http"
	"slices"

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
	out := gen.Plugin{Key: p.Key, Name: p.Name, Description: p.Description, Enabled: p.Enabled, Default: p.Default,
		Experimental: &p.Experimental, Group: p.Group, New: p.New,
		Requires: nz(p.Requires), Containers: nz(p.Containers), Web: nz(p.Web), UpdatedAt: p.UpdatedAt}
	if p.AddedAt != nil {
		out.AddedAt = p.AddedAt
		if p.AddedIn != "" {
			out.AddedIn = &p.AddedIn
		}
	}
	return out
}

// ListPlugins: elke functie buiten de kern is een plugin.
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
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out, "groups": plugins.Groups})
}

// MarkPluginsSeen: the plugins that came with an update are not new any
// more (admin).
func (s *Server) MarkPluginsSeen(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.plugins != nil {
		if err := s.plugins.MarkSeen(r.Context()); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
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
	var st plugins.State
	var err error
	// The plugins that changed: the plugin itself and, with cascade, the
	// ones that went on or off with it.
	changed := []string{key}
	if in.Cascade != nil && *in.Cascade {
		var all []plugins.State
		if all, err = s.plugins.SetWith(r.Context(), events.User(p.User.ID), key, in.Enabled); err == nil {
			st = all[len(all)-1]
			changed = changed[:0]
			for _, c := range all {
				changed = append(changed, c.Key)
			}
		}
	} else {
		st, err = s.plugins.Set(r.Context(), events.User(p.User.ID), key, in.Enabled)
	}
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
		if slices.Contains(changed, "ai") && s.ollamaAccess != nil {
			s.ollamaAccess.Trigger()
		}
		writeJSON(w, http.StatusOK, pluginOut(st))
	}
}
