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
	var err error
	if in.KeepDays != nil {
		_, err = s.retention.SetKeepDays(r.Context(), p.User.ID, *in.KeepDays)
	}
	if err == nil && in.HistoryKeepDays != nil {
		err = s.retention.SetHistoryDays(r.Context(), p.User.ID, *in.HistoryKeepDays)
	}
	if errors.Is(err, jobs.ErrKeepDays) || errors.Is(err, jobs.ErrHistoryDays) {
		writeError(w, http.StatusBadRequest, "validation", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st, err := s.retention.Storage(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
