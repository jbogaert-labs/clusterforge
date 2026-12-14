package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/pbs"
)

// Testronde 30/11, punt 8: verweesde back-ups op de PBS'en (backlog 147:
// nu in de OpenAPI). Alleen voorstellen; verwijderen is aanvinken en
// bevestigen.

func (s *Server) ListPbsOrphans(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	o, err := s.pbs.Orphans(r.Context())
	if err != nil {
		s.pbsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) DeletePbsOrphans(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Items []pbs.OrphanRef `json:"items"`
	}
	if !decode(w, r, &in) {
		return
	}
	jobs, err := s.pbs.DeleteOrphans(r.Context(), events.User(p.User.ID), in.Items)
	if err != nil {
		s.pbsError(w, err)
		return
	}
	ids := make([]string, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID.String()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_ids": ids})
}
