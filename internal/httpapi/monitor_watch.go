package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// The outside watch: administrators only, the nodes get the secrets of the
// notification channels.

func (s *Server) GetMonitorWatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.Watch(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorWatch(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.WatchInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveWatch(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) TestMonitorWatch(w http.ResponseWriter, r *http.Request, nodeID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.TestWatch(r.Context(), actor, nodeID)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// GetMonitoringHealth needs no session: the watching nodes read it. It says
// no more than whether the monitoring runs.
func (s *Server) GetMonitoringHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	state, err := "off", s.pool.Ping(ctx)
	if err == nil && s.monitor != nil {
		state, err = s.monitor.MonitoringState(ctx)
	}
	if err != nil {
		state = "error"
	}
	status := http.StatusOK
	if state == "error" || state == "stalled" {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, gen.MonitoringHealth{Monitoring: gen.MonitoringHealthMonitoring(state)})
}
