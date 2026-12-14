package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/precopy"
)

// Plugin veiligheidskopie (Jonas 7/12): de vinkjes Snapshot vooraf en Dump
// vooraf bij Bijwerken, en de kopieën die genomen zijn.

// precopyOn: de server heeft de veiligheidskopie en de plugin staat aan.
func (s *Server) precopyOn() bool {
	return s.precopy != nil && !s.plugins.Off(precopy.Plugin)
}

func toAPIPreCopyAdvice(a precopy.Advice) *gen.PreCopyAdvice {
	out := &gen.PreCopyAdvice{Migration: a.Migration, Reason: a.Reason, Snapshot: a.Snapshot, Dump: a.Dump, Notes: a.Notes}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	out.Databases = make([]struct {
		Big    bool   `json:"big"`
		Bytes  int64  `json:"bytes"`
		Engine string `json:"engine"`
		Name   string `json:"name"`
	}, 0, len(a.Databases))
	// Een leeg nil-slice wordt null in JSON en liet SpecEdit crashen
	// ("reading 'some'") bij een cluster zonder database, zoals Mailrelay.
	for _, d := range a.Databases {
		out.Databases = append(out.Databases, struct {
			Big    bool   `json:"big"`
			Bytes  int64  `json:"bytes"`
			Engine string `json:"engine"`
			Name   string `json:"name"`
		}{Big: d.Big, Bytes: d.Bytes, Engine: d.Engine, Name: d.Name})
	}
	return out
}

func (s *Server) ListPreCopies(w http.ResponseWriter, r *http.Request, params gen.ListPreCopiesParams) {
	if !s.precopyOn() {
		writeError(w, http.StatusNotFound, "plugin_off", "de plugin veiligheidskopie staat uit")
		return
	}
	list, err := s.precopy.Copies(r.Context(), params.ClusterId)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]gen.PreCopy, 0, len(list))
	for _, c := range list {
		out = append(out, gen.PreCopy{
			Kind: gen.PreCopyKind(c.Kind), Id: c.ID, What: c.What, Name: c.Name, At: c.At, Status: c.Status, Bytes: c.Bytes,
			JobId: c.JobID, ExpiresAt: c.Expires, Href: c.Href, Restore: c.Restore, RolledBack: c.Rollback,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
