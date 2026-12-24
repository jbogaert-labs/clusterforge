package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/lookforge"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// LookForge fetch API (plugin lookforge). The administrator routes are in
// the OpenAPI; the routes for LookForge itself use an API token (cfa_) with
// only the scope lookforge.fetch and are outside it, like the ZFS actions.
// See docs/lookforge-fetch.md.
//
// GET    /api/v1/lookforge/apps                       approved apps
// POST   /api/v1/lookforge/apps/{appId}/fetch         start a fetch (202)
// GET    /api/v1/lookforge/fetches/{fetchId}          status of a fetch
// GET    /api/v1/lookforge/fetches/{fetchId}/bundle   the zip when done
// DELETE /api/v1/lookforge/fetches/{fetchId}          remove it now

func (s *Server) lookforgeOff(w http.ResponseWriter) bool {
	if s.lookforge == nil || (s.plugins != nil && !s.plugins.Enabled(lookforge.Plugin)) {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return true
	}
	return false
}

func (s *Server) lookforgeError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *lookforge.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.Is(err, lookforge.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, lookforge.ErrRunning):
		writeError(w, http.StatusConflict, "fetch_running", err.Error())
	case errors.Is(err, lookforge.ErrRateLimited):
		w.Header().Set("Retry-After", "600")
		writeError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.Is(err, lookforge.ErrNotReady):
		writeError(w, http.StatusConflict, "not_ready", err.Error())
	case errors.Is(err, lookforge.ErrAgentTooOld):
		writeError(w, http.StatusConflict, "agent_outdated", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// --- Administrators --------------------------------------------------------

func (s *Server) GetLookForge(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	v, err := s.lookforge.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !isAdmin(r) {
		// Which keys there are is for administrators.
		for i := range v.Fetches {
			v.Fetches[i].TokenName = ""
		}
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) PreviewLookForgeSource(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || s.lookforgeOff(w) {
		return
	}
	var in lookforge.SourceInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.lookforge.Preview(r.Context(), in)
	if err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) AddLookForgeSource(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.lookforgeOff(w) {
		return
	}
	var in lookforge.SourceInput
	if !decode(w, r, &in) {
		return
	}
	if _, err := s.lookforge.AddSource(r.Context(), p.User.ID, in); err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	s.GetLookForge(w, r)
}

func (s *Server) RemoveLookForgeSource(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.lookforgeOff(w) {
		return
	}
	if err := s.lookforge.RemoveSource(r.Context(), p.User.ID, id); err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	s.GetLookForge(w, r)
}

func (s *Server) SuggestLookForgeRoots(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || s.lookforgeOff(w) {
		return
	}
	var in struct {
		NodeID uuid.UUID `json:"node_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	sg, err := s.lookforge.Suggest(r.Context(), in.NodeID)
	if err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": sg})
}

// --- LookForge itself ------------------------------------------------------

// lookforgeAuth checks the key and renames the generic token errors to the codes of the fetch
// API: a missing, unknown or revoked key is invalid_key, a key without the
// scope is missing_scope.
//
// Only the token check writes through the renaming writer; the handlers
// themselves answer on the original one.
func (s *Server) lookforgeAuth(next http.Handler) http.Handler {
	check := chi.Chain(s.apiToken(true), s.requireScope("lookforge.fetch", false), requireAllClusters)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var passed *http.Request
		check.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r2 *http.Request) {
			passed = r2
		})).ServeHTTP(&codeWriter{ResponseWriter: w}, r)
		if passed != nil {
			next.ServeHTTP(w, passed)
		}
	})
}

type codeWriter struct {
	http.ResponseWriter
	status int
}

func (c *codeWriter) WriteHeader(status int) {
	c.status = status
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		c.ResponseWriter.WriteHeader(status)
	}
}

func (c *codeWriter) Write(b []byte) (int, error) {
	if c.status != http.StatusUnauthorized && c.status != http.StatusForbidden {
		return c.ResponseWriter.Write(b)
	}
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(b), &e) == nil {
		switch e.Code {
		case "unauthenticated":
			e.Code = "invalid_key"
		case "forbidden":
			e.Code = "missing_scope"
		}
		nb, _ := json.Marshal(e)
		b = append(nb, '\n')
	} else {
		b = []byte(`{"code":"invalid_key","message":""}` + "\n")
	}
	// The body is always a JSON error object; say so explicitly so that no
	// client can read it as HTML.
	h := c.ResponseWriter.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	c.ResponseWriter.WriteHeader(c.status)
	c.status = 0
	return c.ResponseWriter.Write(b)
}

func lookforgeToken(r *http.Request) lookforge.Token {
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	return lookforge.Token{ID: t.ID, Name: t.Name}
}

func (s *Server) lookforgeAppsAPI(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	apps, err := s.lookforge.Apps(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
		return id, false
	}
	return id, true
}

func (s *Server) lookforgeFetchAPI(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	id, ok := pathUUID(w, r, "appId")
	if !ok {
		return
	}
	f, err := s.lookforge.Start(r.Context(), lookforgeToken(r), id)
	if err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, f)
}

func (s *Server) lookforgeFetchStatusAPI(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	id, ok := pathUUID(w, r, "fetchId")
	if !ok {
		return
	}
	f, err := s.lookforge.Get(r.Context(), lookforgeToken(r), id)
	if err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) lookforgeBundleAPI(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	id, ok := pathUUID(w, r, "fetchId")
	if !ok {
		return
	}
	f, b, err := s.lookforge.Bundle(r.Context(), lookforgeToken(r), id)
	if err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	name := "lookforge-" + f.ID.String() + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, f.CreatedAt, bytes.NewReader(b))
}

func (s *Server) lookforgeDeleteAPI(w http.ResponseWriter, r *http.Request) {
	if s.lookforgeOff(w) {
		return
	}
	id, ok := pathUUID(w, r, "fetchId")
	if !ok {
		return
	}
	if err := s.lookforge.Delete(r.Context(), lookforgeToken(r), id); err != nil {
		s.lookforgeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
