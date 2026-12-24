package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/publish"
)

// Publicatie via NPM en Authentik (fase 35). De antwoorden zijn de structs
// van internal/publish; de webinterface typt ze in web/src/lib/publish.ts.

func (s *Server) publishError(w http.ResponseWriter, err error) {
	var ve publish.ValidationError
	var busy jobs.BusyError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, publish.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.As(err, &busy):
		writeError(w, http.StatusConflict, "busy", "er loopt al een publicatietaak: "+busy.Title)
	default:
		s.log.Warn("Publicatie", "err", err)
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
	}
}

func (s *Server) GetPublishSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.publish.Settings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !isAdmin(r) {
		st = st.ForViewer()
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) SavePublishSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in publish.SettingsInput
	if !decode(w, r, &in) {
		return
	}
	st, err := s.publish.SaveSettings(r.Context(), events.User(p.User.ID), &p.User.ID, in)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) TestPublishLink(w http.ResponseWriter, r *http.Request, what string) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	out, err := s.publish.Test(r.Context(), what)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetPublishOverview(w http.ResponseWriter, r *http.Request) {
	o, err := s.publish.Overview(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !isAdmin(r) {
		writeJSON(w, http.StatusOK, o.ForViewer())
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) RefreshPublish(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	s.publish.Refresh(r.Context())
	s.GetPublishOverview(w, r)
}

func (s *Server) PlanPublish(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in publish.Action
	if !decode(w, r, &in) {
		return
	}
	pl, err := s.publish.Plan(r.Context(), in)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) StartPublish(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in publish.Action
	if !decode(w, r, &in) {
		return
	}
	j, pl, err := s.publish.Start(r.Context(), events.User(p.User.ID), in)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": toAPIJob(j, &p.User.Username), "plan": pl})
}

func (s *Server) GetPublishChanges(w http.ResponseWriter, r *http.Request, params gen.GetPublishChangesParams) {
	hours := 24
	if params.Hours != nil {
		hours = *params.Hours
	}
	out, err := s.publish.Changes(r.Context(), hours)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !isAdmin(r) {
		for i, c := range out {
			out[i] = c.ForViewer()
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) AdoptPublishHosts(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []int `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	n, err := s.publish.Adopt(r.Context(), events.User(p.User.ID), &p.User.ID, in.IDs)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"adopted": n})
}

func (s *Server) AcceptPublishDrift(w http.ResponseWriter, r *http.Request, hostId int) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if err := s.publish.Accept(r.Context(), events.User(p.User.ID), hostId); err != nil {
		s.publishError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ReleasePublishHost(w http.ResponseWriter, r *http.Request, hostId int) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if err := s.publish.Release(r.Context(), events.User(p.User.ID), hostId); err != nil {
		s.publishError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func windowParam[T ~string](w *T) string {
	if w == nil {
		return ""
	}
	return string(*w)
}

// GetPublishTraffic: verkeer van NPM (fase 39). Kijkers mogen het zien;
// de IP's van bezoekers zijn er ook voor kijkers, zoals bij CrowdSec.
func (s *Server) GetPublishTraffic(w http.ResponseWriter, r *http.Request, params gen.GetPublishTrafficParams) {
	v, err := s.publish.Traffic(r.Context(), windowParam(params.Window))
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GetPublishLogins: logins en mislukte logins in Authentik (fase 39). Alleen
// voor een beheerder: hier staat per gebruiker wanneer en waarvandaan die
// aanmeldde.
func (s *Server) GetPublishLogins(w http.ResponseWriter, r *http.Request, params gen.GetPublishLoginsParams) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	v, err := s.publish.Logins(r.Context(), windowParam(params.Window))
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GetPublishTheme: the template with the own nginx text for the hosts, for
// whoever edits it.
func (s *Server) GetPublishTheme(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	t, err := s.publish.Theme(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) SavePublishTheme(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in publish.ThemeInput
	if !decode(w, r, &in) {
		return
	}
	t, err := s.publish.SaveTheme(r.Context(), events.User(p.User.ID), in)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) SetPublishHostCss(w http.ResponseWriter, r *http.Request, hostID int) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		CSS string `json:"css"`
	}
	if !decode(w, r, &in) {
		return
	}
	t, err := s.publish.SetHostCSS(r.Context(), events.User(p.User.ID), hostID, in.CSS)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) GetPublishCssthema(w http.ResponseWriter, r *http.Request) {
	v, err := s.publish.CssthemaOverview(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SavePublishCssthema(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in publish.CssthemaInput
	if !decode(w, r, &in) {
		return
	}
	if _, err := s.publish.SaveCssthema(r.Context(), events.User(p.User.ID), in); err != nil {
		s.publishError(w, err)
		return
	}
	s.GetPublishCssthema(w, r)
}

func (s *Server) SyncPublishCssthema(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		HostIDs []int `json:"host_ids"`
		// Page: alleen deze pagina (start, login…) van die hosts.
		Page string `json:"page"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	round, err := s.publish.SyncCssthema(r.Context(), true, in.HostIDs, in.Page)
	if err != nil {
		s.publishError(w, err)
		return
	}
	v, err := s.publish.CssthemaOverview(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if round == nil {
		round = map[string]int{}
	}
	v.Round = round
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) TestPublishCssthema(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in publish.CssthemaInput
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	out, err := s.publish.TestCssthema(r.Context(), in)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ReachPublishHost tests the target of a host from every NPM node.
func (s *Server) ReachPublishHost(w http.ResponseWriter, r *http.Request, hostId int) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	res, err := s.publish.ReachHost(r.Context(), hostId)
	if err != nil {
		s.publishError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
