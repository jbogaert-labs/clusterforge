package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// The weekly drill of the alert chain (plugin meldoefening). Only
// administrators: the drill sends alerts to people.

// GetMonitorDrill gives the settings of the drill and how the last drills
// went.
func (s *Server) GetMonitorDrill(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.Drill(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// PutMonitorDrill changes when the drill runs and how.
func (s *Server) PutMonitorDrill(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.DrillSettings
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveDrillSettings(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// StartMonitorDrill starts a drill now, next to the weekly ones.
func (s *Server) StartMonitorDrill(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.StartDrill(r.Context(), actor)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}
