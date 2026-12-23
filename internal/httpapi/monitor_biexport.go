package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// Scheduled CSV/Parquet exports of the monitoring BI tables. Managing and
// downloading them is for admins, as the files hold every host; a BI tool
// reads the newest file of an export with a monitor.bi token through
// GET /api/v1/monitor/bi-files/{exportId}.

func (s *Server) ListMonitorBIExports(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.BIExports(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorBIExport(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.BIExportInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveBIExport(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorBIExport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.BIExportInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveBIExport(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorBIExport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteBIExport(r.Context(), actor, id))
}

// RunMonitorBIExport writes a file now; a failed run is reported in
// last_error of the answer.
func (s *Server) RunMonitorBIExport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	if err := s.monitor.RunBIExport(r.Context(), id, time.Now()); errors.Is(err, monitor.ErrNotFound) {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.BIExport(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DownloadMonitorBIExportFile(w http.ResponseWriter, r *http.Request, id, file uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	s.sendBIFile(w, r, id, &file)
}

// monitorBIFile gives the newest file of an export to a BI tool, with a
// monitor.bi token (Bearer or Basic, like the OData feed).
//
// GET /api/v1/monitor/bi-files/{exportId}
func (s *Server) monitorBIFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.monitorReady(w) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "exportId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "onbekende export")
		return
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A file is written once for every host.
		if t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken); len(t.ClusterIds) > 0 {
			writeError(w, http.StatusForbidden, "forbidden", "een export bevat alle hosts; maak er een token voor alle clusters voor")
			return
		}
		s.sendBIFile(w, r, id, nil)
	})
	odataAuth(s.apiToken(false)(s.requireScope("monitor.bi", false)(next))).ServeHTTP(w, r)
}

func (s *Server) sendBIFile(w http.ResponseWriter, r *http.Request, id uuid.UUID, file *uuid.UUID) {
	name, format, content, err := s.monitor.BIExportFileContent(r.Context(), id, file)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	ctype := "text/csv; charset=utf-8"
	if format == "parquet" {
		ctype = "application/vnd.apache.parquet"
	}
	allowSlowDownload(w)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// ServeContent also answers Range and HEAD requests, which some BI
	// tools use for large files.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
}
