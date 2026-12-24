package httpapi

import (
	"errors"
	"net/http"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
)

// Centrale meldingen (plugin centrale-meldingen, 8/12; de middleware geeft
// 404 als de plugin uit staat).

func (s *Server) meldcentrumError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *meldcentrum.FieldError
	if errors.As(err, &fe) {
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
		return
	}
	s.internalError(w, r, err)
}

func (s *Server) meldcentrumAvailable(w http.ResponseWriter) bool {
	if s.meldcentrum == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

func (s *Server) GetNotifyCentral(w http.ResponseWriter, r *http.Request) {
	if !s.meldcentrumAvailable(w) {
		return
	}
	st, err := s.meldcentrum.Status(r.Context())
	if err != nil {
		s.meldcentrumError(w, r, err)
		return
	}
	p, _ := principalFrom(r.Context())
	hide, err := s.hiddenEvents(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if hide != nil {
		st.Open, st.Recent = withoutProblems(st.Open, hide), withoutProblems(st.Recent, hide)
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) UpdateNotifyCentral(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.meldcentrumAvailable(w) {
		return
	}
	var in gen.NotifyCentralSettings
	if !decode(w, r, &in) {
		return
	}
	set := meldcentrum.Settings{Topics: in.Topics, Fallback: in.Fallback, MailTo: in.MailTo, MailApp: in.MailApp, MailCritical: in.MailCritical,
		Zabbix: in.Zabbix, ZabbixFrom: in.ZabbixFrom, WatchNtfy: in.WatchNtfy}
	uid := p.User.ID
	if _, err := s.meldcentrum.Save(r.Context(), events.User(uid), &uid, set); err != nil {
		s.meldcentrumError(w, r, err)
		return
	}
	s.GetNotifyCentral(w, r)
}

func (s *Server) TestNotifyCentralMail(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.meldcentrumAvailable(w) {
		return
	}
	if err := s.meldcentrum.TestMail(r.Context()); err != nil {
		s.meldcentrumError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) TestNotifyCentralProblem(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.meldcentrumAvailable(w) {
		return
	}
	var in gen.TestNotifyCentralProblemJSONBody
	if !decode(w, r, &in) {
		return
	}
	cluster := ""
	if in.ClusterId != nil {
		cluster = in.ClusterId.String()
	}
	id, err := s.meldcentrum.TestProblem(r.Context(), cluster)
	if err != nil {
		s.meldcentrumError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (s *Server) ResolveNotifyCentralProblem(w http.ResponseWriter, r *http.Request, problemID string) {
	if _, ok := requireAdmin(w, r); !ok || !s.meldcentrumAvailable(w) {
		return
	}
	if err := s.meldcentrum.Resolve(r.Context(), problemID); err != nil {
		s.meldcentrumError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
