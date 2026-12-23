package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/eventarchive"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

func (s *Server) archiveOff(w http.ResponseWriter) bool {
	if s.archive == nil {
		writeError(w, http.StatusNotFound, "not_found", "het logboekarchief staat uit op deze server")
		return true
	}
	return false
}

func (s *Server) GetAuditArchive(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || s.archiveOff(w) {
		return
	}
	st, err := s.archive.Settings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, archiveOut(st))
}

func (s *Server) UpdateAuditArchive(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.archiveOff(w) {
		return
	}
	var in gen.AuditArchiveInput
	if !decode(w, r, &in) {
		return
	}
	st, err := s.archive.Update(r.Context(), p.User.ID, in.KeepMonths)
	if errors.Is(err, eventarchive.ErrMonths) {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, archiveOut(st))
}

func (s *Server) DownloadAuditArchive(w http.ResponseWriter, r *http.Request, month string) {
	p, ok := requireAdmin(w, r)
	if !ok || s.archiveOff(w) {
		return
	}
	m, err := time.Parse("2006-01", month)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "maand moet JJJJ-MM zijn")
		return
	}
	data, meta, err := s.archive.Download(r.Context(), m)
	if errors.Is(err, eventarchive.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	allowSlowDownload(w)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="clusterforge-logboek-`+month+`.ndjson.gz"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-SHA256", meta.SHA256)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	_ = s.ev.Write(r.Context(), nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "audit", Action: "audit.exported",
		Payload: map[string]any{"format": "archive", "month": month, "count": meta.Rows, "complete": true},
	})
}

func archiveOut(st eventarchive.Settings) gen.AuditArchive {
	out := gen.AuditArchive{KeepMonths: st.KeepMonths, MinMonths: eventarchive.MinMonths, MaxMonths: eventarchive.MaxMonths,
		Events: st.Events, Oldest: st.Oldest, Months: []gen.AuditArchiveMonth{}}
	for _, m := range st.Months {
		out.Months = append(out.Months, gen.AuditArchiveMonth{Month: m.Month.Format("2006-01"), FirstId: m.FirstID, LastId: m.LastID,
			Rows: m.Rows, Bytes: m.Bytes, Sha256: m.SHA256, CreatedAt: m.CreatedAt})
	}
	return out
}
