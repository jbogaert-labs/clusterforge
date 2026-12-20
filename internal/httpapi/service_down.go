package httpapi

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/servicedown"
)

// GetServiceDown geeft wat nu plat ligt, voor de rode balk bovenaan het
// overzicht.
func (s *Server) GetServiceDown(w http.ResponseWriter, r *http.Request) {
	items, err := servicedown.List(r.Context(), s.q, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]gen.ServiceDownItem, 0, len(items))
	for _, it := range items {
		g := gen.ServiceDownItem{Key: it.Key, Kind: gen.ServiceDownItemKind(it.Kind), Title: it.Title, Detail: it.Detail,
			Href: it.Href, Lab: it.Lab, Since: it.Since}
		if it.Guest != nil {
			g.Guest = &gen.ServiceDownGuest{ConnectionId: it.Guest.ConnectionID, Connection: it.Guest.Connection, Vmid: it.Guest.VMID,
				Type: it.Guest.Type, Name: it.Guest.Name, Host: it.Guest.Host}
		}
		if m := it.Mount; m != nil {
			g.Mount = &gen.ServiceDownMount{NodeId: m.NodeID, Hostname: m.Hostname, Path: m.Path, Unit: m.Unit, Container: m.Container,
				Waiting: append([]string{}, m.Waiting...)}
		}
		out = append(out, g)
	}
	writeJSON(w, http.StatusOK, list[gen.ServiceDownItem]{out})
}

// muteMax is how far ahead a Service down item can be muted.
const muteMax = 30 * 24 * time.Hour

// MuteServiceDown mutes an item of Service down until a set time (review
// 20/12: "Dempen tot"). It is stored as a snoozed attention line with id
// servicedown:<key>, so it shows and can be undone with the other snoozes.
func (s *Server) MuteServiceDown(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.MuteServiceDownJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	now := time.Now()
	switch {
	case !in.Until.After(now):
		writeError(w, http.StatusBadRequest, "validation", "kies een tijdstip in de toekomst")
		return
	case in.Until.After(now.Add(muteMax)):
		writeError(w, http.StatusBadRequest, "validation", "dempen kan hoogstens 30 dagen")
		return
	case in.Reason == "":
		writeError(w, http.StatusBadRequest, "validation", "geef een reden, zodat anderen weten waarom de regel gedempt is")
		return
	case len(in.Reason) > 200:
		writeError(w, http.StatusBadRequest, "validation", "de reden is te lang (hoogstens 200 tekens)")
		return
	}
	ctx := r.Context()
	items, err := servicedown.ListAll(ctx, s.q, now)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	i := slices.IndexFunc(items, func(it servicedown.Item) bool { return it.Key == in.Key })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found", "deze regel staat niet (meer) bij Dienst plat")
		return
	}
	id := "servicedown:" + in.Key
	if _, err := s.pool.Exec(ctx, `INSERT INTO attention_snoozes (item_id, title, count, reason, until, created_by) VALUES ($1, $2, 1, $3, $4, $5)
		ON CONFLICT (item_id) DO UPDATE SET title = $2, count = 1, reason = $3, until = $4, created_by = $5, created_at = now()`,
		id, items[i].Title, in.Reason, in.Until, p.User.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{Actor: events.User(p.User.ID), SubjectType: "attention", SubjectID: id, Action: "attention.snoozed",
		Payload: map[string]any{"title": items[i].Title, "until": in.Until, "reason": in.Reason, "service_down": true}})
	s.attnCache.clear()
	w.WriteHeader(http.StatusNoContent)
}
