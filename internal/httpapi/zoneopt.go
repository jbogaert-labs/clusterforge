package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/zoneopt"
)

// Zone optimisation (plugin zone-optimalisatie); the page is
// web/src/app/(app)/publicatie/zone-optimalisatie.

func (s *Server) zoneoptOff(w http.ResponseWriter) bool {
	if s.zoneopt == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return true
	}
	return false
}

func (s *Server) zoneoptError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *zoneopt.FieldError
	var ae *cloudflare.APIError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.Is(err, zoneopt.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.As(err, &ae):
		writeError(w, http.StatusBadGateway, "provider", "provider: "+ae.Msg)
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetZoneOpt(w http.ResponseWriter, r *http.Request) {
	if s.zoneoptOff(w) {
		return
	}
	v, err := s.zoneopt.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetZoneOptSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.zoneoptOff(w) {
		return
	}
	var in zoneopt.SettingsInput
	if !decode(w, r, &in) {
		return
	}
	id := p.User.ID
	if _, err := s.zoneopt.SaveSettings(r.Context(), events.User(p.User.ID), &id, in); err != nil {
		s.zoneoptError(w, r, err)
		return
	}
	s.GetZoneOpt(w, r)
}

// ScanZoneOpt reads the zone now (read only).
func (s *Server) ScanZoneOpt(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || s.zoneoptOff(w) {
		return
	}
	if _, err := s.zoneopt.Scan(r.Context()); err != nil {
		s.zoneoptError(w, r, err)
		return
	}
	s.GetZoneOpt(w, r)
}

// ApplyZoneOptItem applies one item after the administrator approved it.
func (s *Server) ApplyZoneOptItem(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok || s.zoneoptOff(w) {
		return
	}
	var in gen.ApplyZoneOptItemJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	if _, err := s.zoneopt.Apply(r.Context(), p.User.ID, key, in.Proposed); err != nil {
		s.zoneoptError(w, r, err)
		return
	}
	s.GetZoneOpt(w, r)
}

// RevertZoneOptChange undoes an applied change.
func (s *Server) RevertZoneOptChange(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.zoneoptOff(w) {
		return
	}
	if _, err := s.zoneopt.Revert(r.Context(), p.User.ID, id); err != nil {
		s.zoneoptError(w, r, err)
		return
	}
	s.GetZoneOpt(w, r)
}

// VerifyZoneOptChange checks an applied change again from the outside.
func (s *Server) VerifyZoneOptChange(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok || s.zoneoptOff(w) {
		return
	}
	if _, err := s.zoneopt.Verify(r.Context(), id); err != nil {
		s.zoneoptError(w, r, err)
		return
	}
	s.GetZoneOpt(w, r)
}
