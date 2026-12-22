package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// maxCompatBody bounds a request to the compatible monitoring API.
const maxCompatBody = 1 << 20

// maxCompatBatch bounds the calls in one batch request.
const maxCompatBatch = 50

type compatRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	ID      json.RawMessage `json:"id"`
	// Auth is the token in the body, as older clients send it.
	Auth *string `json:"auth"`
}

type compatResponse struct {
	JSONRPC string               `json:"jsonrpc"`
	Result  any                  `json:"result,omitempty"`
	Error   *monitor.CompatError `json:"error,omitempty"`
	ID      json.RawMessage      `json:"id"`
}

// monitorCompatAPI is the compatible JSON-RPC API of the monitoring plugin
// (see monitor.CompatCall). It needs an API token with the scope
// monitor.api, sent as "Authorization: Bearer" or, for older clients, in
// the "auth" member of the request; acknowledging problems also needs the
// scope monitor.ack. A token for some clusters only sees the hosts of those
// clusters. apiinfo.version answers without a token, as clients
// call it before they sign in.
//
// POST /api/v1/monitor/jsonrpc (also POST /api_jsonrpc.php)
func (s *Server) monitorCompatAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.monitorReady(w) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCompatBody))
	if err != nil {
		writeCompat(w, compatResponse{JSONRPC: "2.0", Error: &monitor.CompatError{Code: monitor.CompatInvalidRequest, Message: "Invalid request.", Data: "the body is larger than 1 MB"}, ID: json.RawMessage("null")})
		return
	}
	reqs, batch, perr := parseCompat(body)
	if perr != nil {
		writeCompat(w, compatResponse{JSONRPC: "2.0", Error: perr, ID: json.RawMessage("null")})
		return
	}
	anonymous := !slices.ContainsFunc(reqs, func(q compatRequest) bool { return q.Method != "apiinfo.version" })
	if anonymous {
		s.answerCompat(w, r, reqs, batch, monitor.CompatCaller{})
		return
	}
	if r.Header.Get("Authorization") == "" && r.Header.Get("X-API-Key") == "" {
		for _, q := range reqs {
			if q.Auth != nil && *q.Auth != "" {
				r.Header.Set("Authorization", "Bearer "+*q.Auth)
				break
			}
		}
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
		caller := monitor.CompatCaller{
			Actor:  events.Actor{Type: store.ActorTypeSystem, ID: "api_token:" + t.ID.String()},
			Name:   "API token " + t.Name,
			CanAck: slices.Contains(t.Scopes, "monitor.ack"),
			Scope:  monitor.ClusterScope(t.ClusterIds),
		}
		s.answerCompat(w, r, reqs, batch, caller)
	})
	s.apiToken(true)(s.requireScope("monitor.api", false)(next)).ServeHTTP(w, r)
}

func parseCompat(body []byte) ([]compatRequest, bool, *monitor.CompatError) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, false, &monitor.CompatError{Code: monitor.CompatInvalidRequest, Message: "Invalid request.", Data: "empty body"}
	}
	var reqs []compatRequest
	batch := trimmed[0] == '['
	if batch {
		if err := json.Unmarshal(trimmed, &reqs); err != nil {
			return nil, true, &monitor.CompatError{Code: monitor.CompatParseError, Message: "Parse error.", Data: "invalid JSON"}
		}
		if len(reqs) == 0 || len(reqs) > maxCompatBatch {
			return nil, true, &monitor.CompatError{Code: monitor.CompatInvalidRequest, Message: "Invalid request.", Data: "a batch holds 1 to 50 calls"}
		}
	} else {
		var one compatRequest
		if err := json.Unmarshal(trimmed, &one); err != nil {
			return nil, false, &monitor.CompatError{Code: monitor.CompatParseError, Message: "Parse error.", Data: "invalid JSON"}
		}
		reqs = []compatRequest{one}
	}
	return reqs, batch, nil
}

func (s *Server) answerCompat(w http.ResponseWriter, r *http.Request, reqs []compatRequest, batch bool, caller monitor.CompatCaller) {
	out := make([]compatResponse, 0, len(reqs))
	for _, q := range reqs {
		resp := compatResponse{JSONRPC: "2.0", ID: q.ID}
		if len(resp.ID) == 0 {
			resp.ID = json.RawMessage("null")
		}
		if q.JSONRPC != "2.0" || strings.TrimSpace(q.Method) == "" {
			resp.Error = &monitor.CompatError{Code: monitor.CompatInvalidRequest, Message: "Invalid request.", Data: "jsonrpc must be \"2.0\" and method is required"}
			out = append(out, resp)
			continue
		}
		res, err := s.monitor.CompatCall(r.Context(), caller, q.Method, q.Params)
		var ce *monitor.CompatError
		switch {
		case errors.As(err, &ce):
			resp.Error = ce
		case err != nil:
			s.log.Error("compatible monitoring API", "method", q.Method, "err", err)
			resp.Error = &monitor.CompatError{Code: monitor.CompatAppError, Message: "Application error.", Data: "internal error"}
		default:
			resp.Result = res
			if res == nil {
				resp.Result = []any{}
			}
		}
		out = append(out, resp)
	}
	if batch {
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeCompat(w, out[0])
}

func writeCompat(w http.ResponseWriter, resp compatResponse) {
	writeJSON(w, http.StatusOK, resp)
}

// compatPluginOn answers 404 when the monitoring plugin is off, for the
// alias of the compatible API outside /api/v1.
func (s *Server) compatPluginOn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.plugins != nil && !s.plugins.Enabled(monitor.Plugin) {
			writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
			return
		}
		next.ServeHTTP(w, r)
	})
}
