package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/netreqs"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
)

// Firewall-vereisten per rol (plugin firewallvereisten, 7/12); de pagina is
// web/src/app/(app)/opnsense/vereisten en de kaart op de clusterpagina.

func (s *Server) netreqsError(w http.ResponseWriter, err error) {
	var fe *netreqs.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.Is(err, netreqs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.opnError(w, err)
	}
}

func (s *Server) netreqsOff(w http.ResponseWriter) bool {
	if s.netreqs == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return true
	}
	return false
}

func (s *Server) GetFirewallRequirementsSettings(w http.ResponseWriter, r *http.Request) {
	if s.netreqsOff(w) {
		return
	}
	st, err := s.netreqs.Settings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) SetFirewallRequirementsSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.netreqsOff(w) {
		return
	}
	var in netreqs.Settings
	if !decode(w, r, &in) {
		return
	}
	id := p.User.ID
	st, err := s.netreqs.SetSettings(r.Context(), events.User(p.User.ID), &id, in)
	if err != nil {
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) IgnoreFirewallRequirement(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.netreqsOff(w) {
		return
	}
	var in struct {
		Key    string `json:"key"`
		Ignore bool   `json:"ignore"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.netreqs.Ignore(r.Context(), events.User(p.User.ID), in.Key, in.Ignore); err != nil {
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": in.Key, "ignore": in.Ignore})
}

func (s *Server) GetClusterFirewallRequirements(w http.ResponseWriter, r *http.Request, clusterId uuid.UUID) {
	if s.netreqsOff(w) {
		return
	}
	v, err := s.netreqs.Cluster(r.Context(), clusterId)
	if err != nil {
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetClusterFirewallRequirements(w http.ResponseWriter, r *http.Request, clusterId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.netreqsOff(w) {
		return
	}
	var in struct {
		Extra string `json:"extra"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := p.User.ID
	v, err := s.netreqs.SetExtra(r.Context(), events.User(p.User.ID), &id, clusterId, in.Extra)
	if err != nil {
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) GetFirewallRequirements(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	if s.netreqsOff(w) {
		return
	}
	v, err := s.netreqs.Firewall(r.Context(), nodeId)
	if err != nil {
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) ApplyFirewallRequirements(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.netreqsOff(w) {
		return
	}
	var in struct {
		Keys    []string `json:"keys"`
		Confirm string   `json:"confirm"`
		opnConfirmInput
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Keys) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_input", "te veel punten tegelijk")
		return
	}
	if !s.opnConfirm(w, r, p, nodeId, in.Password, in.TotpCode, "netreqs_apply", false) {
		return
	}
	j, err := s.netreqs.Apply(r.Context(), events.User(p.User.ID), nodeId, in.Keys, in.Confirm)
	if err != nil {
		var ve opnsense.ValidationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
			return
		}
		s.netreqsError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}

// netreqsAttention: per firewall de clusters waarvoor vereisten ontbreken.
func (s *Server) netreqsAttention(ctx context.Context) []gen.AttentionItem {
	if s.netreqs == nil || (s.plugins != nil && (!s.plugins.Enabled("firewallvereisten") || !s.plugins.Enabled("opnsense"))) {
		return nil
	}
	help := ptr("Elke rol van een cluster zegt in zijn template (network:) of in de extra vereisten wat hij op de firewall nodig heeft. OPNsense → Vereisten toont wat ontbreekt als voorbeeld en checklist; Toepassen zet het als aliassen en regels met herstelpunt en terugdraaitimer. Niet nodig? Negeer het punt of zet de melding uit in de instellingen van die pagina.")
	var out []gen.AttentionItem
	for _, n := range s.netreqs.Notices(ctx) {
		out = append(out, gen.AttentionItem{Id: n.ID, Tone: gen.AttentionItemToneAmber, Count: n.Count, Href: n.Href, Title: n.Title, Detail: names(n.Names), Help: help})
	}
	return out
}
