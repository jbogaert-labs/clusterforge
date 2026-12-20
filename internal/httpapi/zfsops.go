package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/zfsops"
)

// ZFS actions for other programs (plugin zfs): the disk management of media
// asks for scrubs, snapshots, growing a pool, log/cache/special devices,
// datasets and the ARC limit with an API token (cfa_) that has the scope
// "zfs". Outside the OpenAPI, like the pentest routes; see
// docs/zfs-actions.md. Every action is from the fixed list in
// internal/zfsops, checked against the host first; dry_run only checks.
//
// GET  /api/v1/zfs/hosts                   the Proxmox hosts with an agent
// GET  /api/v1/zfs/hosts/{node}            the ZFS state of one host
// POST /api/v1/zfs/hosts/{node}/actions    {action, params, dry_run}

const maxZfsBody = 64 << 10

func (s *Server) zfsOpsReady(w http.ResponseWriter) bool {
	w.Header().Set("Cache-Control", "no-store")
	if s.zfsOps == nil || (s.plugins != nil && !s.plugins.Enabled("zfs")) {
		writeError(w, http.StatusNotFound, "not_found", "the ZFS plugin is off")
		return false
	}
	return true
}

func (s *Server) zfsOpsError(w http.ResponseWriter, r *http.Request, err error, res *zfsops.Result) {
	var fe *zfsops.FieldError
	var he *zfsops.HostError
	var re *zfsops.RunError
	switch {
	case errors.As(err, &fe):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "zfs_" + fe.Code, "message": fe.Msg})
	case errors.Is(err, zfsops.ErrNoHost):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "zfs_no_host", "message": err.Error()})
	case errors.As(err, &he):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "zfs_host", "message": he.Msg})
	case errors.As(err, &re):
		out := map[string]any{"error": "zfs_failed", "message": re.Msg, "output": re.Output}
		if res != nil {
			out["plan"] = res.Plan
		}
		writeJSON(w, http.StatusBadGateway, out)
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) zfsHostsAPI(w http.ResponseWriter, r *http.Request) {
	if !s.zfsOpsReady(w) {
		return
	}
	hosts, err := s.zfsOps.List(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts, "actions": zfsops.Actions})
}

func (s *Server) zfsStateAPI(w http.ResponseWriter, r *http.Request) {
	if !s.zfsOpsReady(w) {
		return
	}
	st, err := s.zfsOps.State(r.Context(), chi.URLParam(r, "node"))
	if err != nil {
		s.zfsOpsError(w, r, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) zfsActionAPI(w http.ResponseWriter, r *http.Request) {
	if !s.zfsOpsReady(w) {
		return
	}
	var in struct {
		Action string        `json:"action"`
		Params zfsops.Params `json:"params"`
		DryRun bool          `json:"dry_run"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxZfsBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "zfs_body", "message": "the body is not valid JSON"})
		return
	}
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	res, err := s.zfsOps.Do(r.Context(), t.Name, chi.URLParam(r, "node"), in.Action, in.Params, in.DryRun)
	if err != nil {
		s.zfsOpsError(w, r, err, &res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
