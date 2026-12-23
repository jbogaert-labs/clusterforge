package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Extern publiceren via Cloudflare (plugin cloudflare, Jonas 13/12); de
// pagina is web/src/app/(app)/publicatie/cloudflare.

func (s *Server) cloudflareOff(w http.ResponseWriter) bool {
	if s.cloudflare == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return true
	}
	return false
}

func (s *Server) cloudflareError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *cloudflare.FieldError
	var ae *cloudflare.APIError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.As(err, &ae):
		writeError(w, http.StatusBadGateway, "cloudflare", ae.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetCloudflare(w http.ResponseWriter, r *http.Request) {
	if s.cloudflareOff(w) {
		return
	}
	v, err := s.cloudflare.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetCloudflareSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cloudflareOff(w) {
		return
	}
	var in cloudflare.SettingsInput
	if !decode(w, r, &in) {
		return
	}
	id := p.User.ID
	if _, err := s.cloudflare.SaveSettings(r.Context(), events.User(p.User.ID), &id, in); err != nil {
		s.cloudflareError(w, r, err)
		return
	}
	s.GetCloudflare(w, r)
}

// RefreshCloudflare haalt de reeksen opnieuw op, zet de real_ip op alle
// NPM-nodes en kijkt de records na (alleen lezen).
func (s *Server) RefreshCloudflare(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || s.cloudflareOff(w) {
		return
	}
	s.cloudflare.Tick(r.Context(), true)
	s.GetCloudflare(w, r)
}

// FixCloudflareRecords zet de oranje wolk aan op elke gepubliceerde naam
// die hem mist en maakt ontbrekende records.
func (s *Server) FixCloudflareRecords(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cloudflareOff(w) {
		return
	}
	if _, err := s.cloudflare.CheckRecords(r.Context(), events.User(p.User.ID), true); err != nil {
		s.cloudflareError(w, r, err)
		return
	}
	s.GetCloudflare(w, r)
}

// cloudflareAttention: namen zonder oranje wolk of zonder record, real_ip
// die niet lukt, een token dat ontbreekt.
func (s *Server) cloudflareAttention(ctx context.Context) []gen.AttentionItem {
	if s.cloudflare == nil || (s.plugins != nil && !s.plugins.Enabled(cloudflare.Plugin)) {
		return nil
	}
	help := ptr("Met deze plugin gaat een app alleen online via een proxied naam in Cloudflare (oranje wolk), en haalt NPM het echte client-IP uit CF-Connecting-IP. Laat de firewall WAN 80/443 naar NPM dan alleen toe vanaf de reeksen van Cloudflare.")
	var out []gen.AttentionItem
	for _, n := range s.cloudflare.Notices(ctx) {
		tone := gen.AttentionItemToneAmber
		if n.Red {
			tone = gen.AttentionItemToneRed
		}
		count := len(n.Names)
		if count == 0 {
			count = 1
		}
		detail := n.Detail
		if len(n.Names) > 0 {
			detail = names(n.Names)
			if n.Detail != "" {
				detail = n.Detail + " " + detail
			}
		}
		out = append(out, gen.AttentionItem{Id: n.ID, Tone: tone, Count: count, Href: "/publicatie/cloudflare", Title: n.Title, Detail: detail, Help: help})
	}
	return out
}
