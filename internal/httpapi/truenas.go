package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/truenas"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TrueNAS met een agent (fase 37). Sinds backlog 159 in de OpenAPI; de
// antwoorden zijn de structs van internal/truenas.

func (s *Server) trueNASError(w http.ResponseWriter, err error) {
	var ve truenas.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, truenas.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.log.Warn("TrueNAS", "err", err)
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
	}
}

func (s *Server) ListTrueNAS(w http.ResponseWriter, r *http.Request) {
	list, err := s.truenas.Servers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "protocol": protocol.TrueNASSince})
}

func (s *Server) GetTrueNASOverview(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	o, err := s.truenas.Overview(r.Context(), id)
	if err != nil {
		s.trueNASError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) GetTrueNASApi(w http.ResponseWriter, r *http.Request, id uuid.UUID, params gen.GetTrueNASApiParams) {
	p, _ := principalFrom(r.Context())
	var args json.RawMessage
	if params.Args != nil && *params.Args != "" {
		args = json.RawMessage(*params.Args)
	}
	data, err := s.truenas.Get(r.Context(), id, params.Method, args, p.User.Role == store.UserRoleAdmin)
	if err != nil {
		s.trueNASError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) CallTrueNAS(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in truenas.Call
	if !decode(w, r, &in) {
		return
	}
	j, err := s.truenas.StartCall(r.Context(), events.User(p.User.ID), id, in)
	if err != nil {
		s.trueNASError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}
