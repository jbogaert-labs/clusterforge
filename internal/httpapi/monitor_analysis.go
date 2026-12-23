package httpapi

import (
	"context"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Data analysis: read-only, within the hosts the user may see.

func (s *Server) AnalyzeMonitor(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	var in monitor.AnalysisInput
	if !decode(w, r, &in) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.Analyze(monitorCaller(r), sc, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CorrelateMonitor(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	var in monitor.CorrelationInput
	if !decode(w, r, &in) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.Correlate(monitorCaller(r), sc, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorRelatedProblems(w http.ResponseWriter, r *http.Request, params gen.ListMonitorRelatedProblemsParams) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	rng, window := "", 0
	if params.Range != nil {
		rng = string(*params.Range)
	}
	if params.Window != nil {
		window = *params.Window
	}
	v, err := s.monitor.RelatedProblems(monitorCaller(r), sc, rng, window)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorMap3D(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.Map3D(r.Context(), sc)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// monitorCaller tags the request with the signed-in user, so heavy reads
// are limited per user.
func monitorCaller(r *http.Request) context.Context {
	p, _ := principalFrom(r.Context())
	return monitor.WithCaller(r.Context(), "user:"+p.User.ID.String())
}
