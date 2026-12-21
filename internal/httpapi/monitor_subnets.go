package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Discovery per subnet: administrators only, since a rule scans networks
// and can add hosts.

func (s *Server) ListMonitorSubnetRules(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.SubnetRules(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorSubnetRule(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.SubnetRuleInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveSubnetRule(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorSubnetRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.SubnetRuleInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveSubnetRule(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorSubnetRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteSubnetRule(r.Context(), actor, id))
}

func (s *Server) RunMonitorSubnetRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.RunSubnetRule(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorSubnetDevices(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.SubnetDevices(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) AddMonitorSubnetDevice(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.AddSubnetDevice(r.Context(), actor, id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}
