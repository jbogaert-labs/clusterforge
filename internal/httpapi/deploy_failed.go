package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Fase 48 (4.2): een mislukte uitrol opruimen, of opnieuw met andere
// instellingen. In de OpenAPI sinds backlog 169.

func (s *Server) deployFailedError(w http.ResponseWriter, r *http.Request, err error) {
	var ve deploy.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "validation", "message": ve.Msg, "field": optional(ve.Field)})
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "not_found", "taak niet gevonden")
	case errors.Is(err, deploy.ErrNotDeploy):
		writeError(w, http.StatusBadRequest, "validation", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetFailedDeploy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	f, err := s.deploy.FailedDeploy(r.Context(), id)
	if err != nil {
		s.deployFailedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) CleanupFailedDeploy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
		Guests  bool   `json:"guests"`
	}
	if !decode(w, r, &in) {
		return
	}
	j, err := s.deploy.StartCleanup(r.Context(), events.User(p.User.ID), id, deploy.CleanupRequest{Confirm: in.Confirm, Guests: in.Guests})
	if err != nil {
		s.deployFailedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}

// GetDeployNetwork geeft bij een eerste adres VLAN, gateway, DNS, de vrije
// adressen en het publieke adres van de firewall (fase 48, 4.3).
func (s *Server) GetDeployNetwork(w http.ResponseWriter, r *http.Request, params gen.GetDeployNetworkParams) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var fw []protocol.OPNsenseFacts
	if s.opnsense != nil {
		list, err := s.opnsense.Firewalls(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, f := range list {
			if f.Facts != nil {
				fw = append(fw, *f.Facts)
			}
		}
	}
	want, ip := 1, ""
	if params.Want != nil {
		want = *params.Want
	}
	if params.Ip != nil {
		ip = *params.Ip
	}
	h, err := s.deploy.NetworkHint(r.Context(), ip, fw, min(max(want, 1), 64))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}
