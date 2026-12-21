package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The monitoring agent (cf-monagent) for machines without the ClusterForge
// agent, such as Windows. Administrators make a key per host; the agent
// signs in with it on the two routes below, which are outside the session
// API: GET /monitor/agent/config and POST /monitor/agent/values.

func (s *Server) GetMonitorAgentKey(w http.ResponseWriter, r *http.Request, hostID uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	k, err := s.monitor.AgentKeyOf(r.Context(), hostID)
	s.monitorWrite(w, r, http.StatusOK, map[string]any{"key": k}, err)
}

func (s *Server) CreateMonitorAgentKey(w http.ResponseWriter, r *http.Request, hostID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	k, err := s.monitor.CreateAgentKey(r.Context(), actor, hostID)
	s.monitorWrite(w, r, http.StatusCreated, k, err)
}

func (s *Server) DeleteMonitorAgentKey(w http.ResponseWriter, r *http.Request, hostID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteAgentKey(r.Context(), actor, hostID))
}

// monAgentHost checks the key of the monitoring agent and gives its host.
func (s *Server) monAgentHost(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.monitorReady(w) {
		return uuid.Nil, false
	}
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	key = strings.TrimSpace(key)
	ip := clientIP(r)
	if key == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "sleutel ontbreekt (Authorization: Bearer cfm_…)")
		return uuid.Nil, false
	}
	id, err := s.monitor.AgentKeyHost(r.Context(), key)
	switch {
	case errors.Is(err, monitor.ErrBadAgentKey):
		if !s.badTokenLimiter.allow(ip) {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "te veel foute sleutels; probeer het straks opnieuw")
			return uuid.Nil, false
		}
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return uuid.Nil, false
	case err != nil:
		s.internalError(w, r, err)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) monitorAgentConfigAPI(w http.ResponseWriter, r *http.Request) {
	id, ok := s.monAgentHost(w, r)
	if !ok {
		return
	}
	cfg, err := s.monitor.MonAgentConfig(r.Context(), id)
	s.monAgentWrite(w, r, cfg, err)
}

func (s *Server) monitorAgentValuesAPI(w http.ResponseWriter, r *http.Request) {
	id, ok := s.monAgentHost(w, r)
	if !ok {
		return
	}
	var in protocol.MonAgentValues
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSenderBody)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "validation", "de body is geen geldige JSON (max 4 MB)")
		return
	}
	res, err := s.monitor.MonAgentValues(r.Context(), id, clientIP(r), in)
	s.monAgentWrite(w, r, res, err)
}

func (s *Server) monAgentWrite(w http.ResponseWriter, r *http.Request, v any, err error) {
	var ve *monitor.ValidationError
	switch {
	case errors.Is(err, monitor.ErrBadAgentKey):
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, v)
	}
}
