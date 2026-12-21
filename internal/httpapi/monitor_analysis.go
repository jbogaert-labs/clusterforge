package httpapi

import (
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
	v, err := s.monitor.Analyze(r.Context(), sc, in)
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
	v, err := s.monitor.Correlate(r.Context(), sc, in)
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
	v, err := s.monitor.RelatedProblems(r.Context(), sc, rng, window)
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
