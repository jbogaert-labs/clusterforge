package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/google/uuid"
)

// SendMonitorAlertTest sends a test alarm through the channels of an alert
// action.
func (s *Server) SendMonitorAlertTest(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.SendAlertTest(r.Context(), actor, id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// GetMonitorAlertDeliveries tells what happened to an alarm. The log is not
// split by host group, so a limited viewer does not get it.
func (s *Server) GetMonitorAlertDeliveries(w http.ResponseWriter, r *http.Request, params gen.GetMonitorAlertDeliveriesParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.AlertDeliveriesFor(r.Context(), params.Ref)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}
