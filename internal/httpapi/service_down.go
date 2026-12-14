package httpapi

import (
	"net/http"
	"time"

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
