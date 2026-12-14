package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/seaweedcheck"
)

// Kapotte bestanden in SeaweedFS (plugin seaweed-controle, Jonas 8/12); de
// pagina is web/src/app/(app)/back-ups/seaweed.

func (s *Server) GetSeaweedCheck(w http.ResponseWriter, r *http.Request) {
	if s.seaweedCheck == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	v, err := s.seaweedCheck.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) RunSeaweedFsck(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.seaweedCheck == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	id, err := s.seaweedCheck.Check(r.Context(), events.User(p.User.ID), clusterID)
	switch {
	case errors.Is(err, seaweedcheck.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "geen SeaweedFS-cluster met die id")
	case errors.Is(err, seaweedcheck.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusAccepted, gen.SeaweedFsckStarted{Id: id})
	}
}

func (s *Server) GetSeaweedFsckRun(w http.ResponseWriter, r *http.Request, runID uuid.UUID) {
	if s.seaweedCheck == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	run, err := s.seaweedCheck.GetRun(r.Context(), runID)
	switch {
	case errors.Is(err, seaweedcheck.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "geen controle met die id")
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, run)
	}
}

// seaweedCheckAttention: bestanden met chunks die op alle kopieën ontbreken
// of een 404-storm van weed mount (rood); gedeeltelijk ontbrekend, een
// mislukte controle of verschillende versies (oranje).
func (s *Server) seaweedCheckAttention(ctx context.Context) []gen.AttentionItem {
	if s.seaweedCheck == nil || (s.plugins != nil && !s.plugins.Enabled(seaweedcheck.Plugin)) {
		return nil
	}
	var red, amber []string
	for _, n := range s.seaweedCheck.Notices(ctx) {
		if n.Level == "crit" {
			red = append(red, n.Text)
		} else {
			amber = append(amber, n.Text)
		}
	}
	help := ptr("ClusterForge zoekt elke week met een read-only volume.fsck naar bestanden in SeaweedFS waarvan chunks in de volumes ontbreken, en leest elke 5 min het journal van weed mount. ClusterForge wist of herstelt nooit zelf iets: laat de app de bestanden opnieuw maken of zet ze terug uit een back-up.")
	var out []gen.AttentionItem
	if len(red) > 0 {
		out = append(out, gen.AttentionItem{Id: "seaweed-missing", Tone: gen.AttentionItemToneRed, Count: len(red), Href: "/back-ups/seaweed",
			Title: plural(len(red), "SeaweedFS: kapotte bestanden", "SeaweedFS: kapotte bestanden"), Detail: names(red), Help: help})
	}
	if len(amber) > 0 {
		out = append(out, gen.AttentionItem{Id: "seaweed-warn", Tone: gen.AttentionItemToneAmber, Count: len(amber), Href: "/back-ups/seaweed",
			Title: plural(len(amber), "SeaweedFS vraagt aandacht", "SeaweedFS vraagt aandacht"), Detail: names(amber), Help: help})
	}
	return out
}
