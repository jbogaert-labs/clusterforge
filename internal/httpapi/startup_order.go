package httpapi

import (
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Jonasz1996/clusterforge/internal/bootorder"
	"github.com/Jonasz1996/clusterforge/internal/events"
)

// The start order of the guests per Proxmox host (plugin opstartvolgorde):
// ClusterForge proposes it from the dependencies, an administrator applies
// it.

const startupOrderOff = "de opstartvolgorde is niet beschikbaar"

func (s *Server) startupOrderError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *bootorder.FieldError
	var ce *bootorder.ConflictError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
	case errors.As(err, &ce):
		writeError(w, http.StatusConflict, "conflict", ce.Msg)
	case errors.Is(err, bootorder.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetStartupOrder(w http.ResponseWriter, r *http.Request) {
	if s.bootOrder == nil {
		writeError(w, http.StatusNotFound, "not_found", startupOrderOff)
		return
	}
	v, err := s.bootOrder.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetStartupOrderSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.bootOrder == nil {
		writeError(w, http.StatusNotFound, "not_found", startupOrderOff)
		return
	}
	var in struct {
		DelaySeconds *int `json:"delay_seconds"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.DelaySeconds == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef de wachttijd in seconden")
		return
	}
	if err := s.bootOrder.SetDelay(r.Context(), events.User(p.User.ID), *in.DelaySeconds); err != nil {
		s.startupOrderError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) SetStartupOrderPin(w http.ResponseWriter, r *http.Request, connectionId openapi_types.UUID, vmid int) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.bootOrder == nil {
		writeError(w, http.StatusNotFound, "not_found", startupOrderOff)
		return
	}
	var in struct {
		Pin string `json:"pin"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.bootOrder.SetPin(r.Context(), events.User(p.User.ID), connectionId, vmid, in.Pin); err != nil {
		s.startupOrderError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ApplyStartupOrder(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.bootOrder == nil {
		writeError(w, http.StatusNotFound, "not_found", startupOrderOff)
		return
	}
	var in struct {
		ConnectionID openapi_types.UUID `json:"connection_id"`
		Host         string             `json:"host"`
	}
	if !decode(w, r, &in) {
		return
	}
	j, err := s.bootOrder.Apply(r.Context(), events.User(p.User.ID), in.ConnectionID, in.Host)
	if err != nil {
		s.startupOrderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}
