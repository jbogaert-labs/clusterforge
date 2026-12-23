package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
)

func (s *Server) GetStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	st, err := s.retention.Storage(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) SetStorage(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.StorageInput
	if !decode(w, r, &in) {
		return
	}
	st, err := s.retention.SetKeepDays(r.Context(), p.User.ID, in.KeepDays)
	if errors.Is(err, jobs.ErrKeepDays) {
		writeError(w, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
