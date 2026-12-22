package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// maxSenderBody bounds a batch of sent values.
const maxSenderBody = 4 << 20

// monitorSenderAPI takes values for trapper items, as the sender protocol
// has them: {"data": [{"host", "key", "value", "clock", "ns"}]}. It needs an
// API token with the scope monitor.send; the answer says how many values
// were kept, as zabbix_sender reports it. A token for some clusters only
// sends values for the hosts of those clusters.
//
// POST /api/v1/monitor/sender
func (s *Server) monitorSenderAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.monitorReady(w) {
		return
	}
	var in struct {
		Data []monitor.TrapValue `json:"data"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSenderBody))
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "validation", "de body is geen geldige JSON (max 4 MB)")
		return
	}
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	res, err := s.monitor.IngestTrap(r.Context(), monitor.TrapBatch{Source: clientIP(r), Values: in.Data, Authenticated: true,
		Scope: monitor.ClusterScope(t.ClusterIds)})
	var ve *monitor.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"response": "success", "info": res.Info(),
		"processed": res.Processed, "failed": res.Failed, "total": res.Total, "errors": res.Errors})
}
