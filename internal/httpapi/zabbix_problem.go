package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// Probleemdetail (backlog 5): de geschiedenis van een Zabbix-probleem en
// wat ClusterForge op dezelfde nodes veranderde in de twee uur ervoor.

const (
	zabbixChangesBefore = 2 * time.Hour
	zabbixChangesAfter  = 15 * time.Minute
)

var eventIDRe = regexp.MustCompile(`^[0-9]{1,20}$`)

type zabbixProblemOut struct {
	zabbixmon.Detail
	// Changes zijn de regels uit het logboek van ClusterForge op de nodes
	// van het probleem, van twee uur ervoor tot een kwartier erna.
	Changes []audit.Entry `json:"changes"`
	From    time.Time     `json:"changes_from"`
	To      time.Time     `json:"changes_to"`
}

func (s *Server) GetZabbixProblem(w http.ResponseWriter, r *http.Request, params gen.GetZabbixProblemParams) {
	id := params.Eventid
	if !eventIDRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, "bad_request", "eventid ontbreekt of is ongeldig")
		return
	}
	if s.zabbixMon == nil {
		writeError(w, http.StatusConflict, "not_configured", "Zabbix is niet ingesteld")
		return
	}
	ctx := r.Context()
	d, err := s.zabbixMon.ProblemDetail(ctx, id)
	switch {
	case errors.Is(err, zabbixmon.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "probleem niet gevonden in Zabbix")
		return
	case errors.Is(err, zabbixagent.ErrNotConfigured):
		writeError(w, http.StatusConflict, "not_configured", "Zabbix is niet ingesteld")
		return
	case err != nil:
		s.zabbixMonError(w, r, err)
		return
	}
	out := zabbixProblemOut{Detail: d, Changes: []audit.Entry{}}
	out.From, out.To = d.Problem.Since.Add(-zabbixChangesBefore), d.Problem.Since.Add(zabbixChangesAfter)
	seen := map[int64]bool{}
	for _, h := range d.Problem.Hosts {
		if h.Node == nil {
			continue
		}
		nid := h.Node.NodeID
		from, to := out.From, out.To
		entries, _, err := s.audit.List(ctx, audit.Filter{Node: &nid, From: &from, To: &to, Limit: 50})
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, e := range entries {
			if seen[e.ID] || strings.HasPrefix(e.Action, "zabbix.") {
				continue
			}
			seen[e.ID] = true
			out.Changes = append(out.Changes, e)
		}
	}
	if !isAdmin(r) {
		outside, err := s.monitorOutside(ctx)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.Changes = logForViewer(out.Changes, hiddenLines(r, outside))
	}
	slices.SortFunc(out.Changes, func(a, b audit.Entry) int { return a.Ts.Compare(b.Ts) })
	writeJSON(w, http.StatusOK, out)
}

// EscalateZabbixProblem geeft een open probleem door (backlog 8): een bericht in
// Zabbix en een melding op alle kanalen. Het scherm vraagt eerst
// bevestiging.
func (s *Server) EscalateZabbixProblem(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.zabbixMon == nil {
		writeError(w, http.StatusConflict, "not_configured", "Zabbix is niet ingesteld")
		return
	}
	var in struct {
		EventID string `json:"eventid"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !eventIDRe.MatchString(in.EventID) {
		writeError(w, http.StatusBadRequest, "invalid", "eventid ontbreekt of is ongeldig")
		return
	}
	prob, _, err := s.zabbixMon.AckPlan(r.Context(), in.EventID)
	if errors.Is(err, zabbixmon.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "dit probleem staat niet (meer) open in Zabbix")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.zabbixMon.Escalate(r.Context(), events.User(p.User.ID), p.User.Username, prob, in.Note); err != nil {
		var fe *zabbixmon.FieldError
		if errors.As(err, &fe) {
			writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
			return
		}
		s.zabbixReadError(w, r, err)
		return
	}
	s.kickZabbixMon()
	w.WriteHeader(http.StatusNoContent)
}
