package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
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

// AddMonitorDevice adds a device without an agent with its checks.
func (s *Server) AddMonitorDevice(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.DeviceInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.AddDevice(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

// Monitoring scripts: only administrators see and change them, since a
// script runs on the nodes.

func (s *Server) ListMonitorScripts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.Scripts(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorScript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ScriptInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveScript(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorScript(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ScriptInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveScript(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorScript(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteScript(r.Context(), actor, id))
}

func (s *Server) ApproveMonitorScript(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in struct {
		SHA256 string `json:"sha256"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.ApproveScript(r.Context(), actor, id, in.SHA256)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) TestMonitorScript(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	_, ok := s.monitorAdmin(w, r)
	var in struct {
		HostID uuid.UUID `json:"host_id"`
		Args   []string  `json:"args"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.TestScript(r.Context(), id, in.HostID, in.Args)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}
