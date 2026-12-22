package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/about"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// Instellingen → Over & updates (plugin over-updates, Jonas 13/12) en de
// taal (meertaligheid, 13/12).

func (s *Server) aboutReady(w http.ResponseWriter) bool {
	if s.about == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

func (s *Server) GetAbout(w http.ResponseWriter, r *http.Request) {
	if !s.aboutReady(w) {
		return
	}
	out, err := s.about.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CheckAboutReleases(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aboutReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// Een fout staat in check_error; de pagina toont ze.
	_ = s.about.Check(ctx)
	out, err := s.about.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) PutAboutSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aboutReady(w) {
		return
	}
	var in about.Settings
	if !decode(w, r, &in) {
		return
	}
	out, err := s.about.Save(r.Context(), events.User(p.User.ID), &p.User.ID, in)
	var ve *about.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) UpdateToRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aboutReady(w) {
		return
	}
	var in struct {
		Tag      string     `json:"tag"`
		Host     *uuid.UUID `json:"host_node_id"`
		TotpCode string     `json:"totp_code"`
		Password string     `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	img, err := s.about.UpdateImage(r.Context(), in.Tag)
	var ve *about.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if s.selfHost == nil {
		writeError(w, http.StatusConflict, "conflict", "zelfupdate is hier niet beschikbaar")
		return
	}
	if img, err = s.selfHost.NormalizeImage(img); err != nil {
		writeError(w, http.StatusBadRequest, "validation", err.Error())
		return
	}
	host := in.Host
	if host == nil && s.selfHost.Mode() == "compose" {
		info, err := s.selfHost.Info(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		host = info.Host
	}
	if !s.confirmSelf(w, r, in.Password, in.TotpCode, "clusterforge_update") {
		return
	}
	j, err := s.selfHost.StartUpdate(r.Context(), events.User(p.User.ID), img, host)
	if err != nil {
		s.selfError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}

func (s *Server) localeSettings(ctx context.Context) gen.LocaleSettings {
	def := locale.Fallback
	if s.locale != nil {
		def = s.locale.Default(ctx)
	}
	return gen.LocaleSettings{DefaultLocale: def, Available: locale.Available}
}

func (s *Server) GetLocale(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.localeSettings(r.Context()))
}

func (s *Server) PutLocale(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Default string `json:"default_locale"`
	}
	if !decode(w, r, &in) {
		return
	}
	if s.locale == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	if err := s.locale.SetDefault(r.Context(), in.Default); errors.Is(err, locale.ErrUnknown) {
		writeError(w, http.StatusBadRequest, "validation", "onbekende taal")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.ev.Write(r.Context(), nil, events.Event{Actor: events.User(p.User.ID), SubjectType: "server", SubjectID: "clusterforge",
		Action: "locale.default_changed", Payload: map[string]any{"default_locale": in.Default}}); err != nil {
		s.log.Warn("writing the audit log failed", "err", err)
	}
	writeJSON(w, http.StatusOK, s.localeSettings(r.Context()))
}

func (s *Server) PutMyLocale(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in struct {
		Locale *string `json:"locale"`
	}
	if !decode(w, r, &in) {
		return
	}
	if s.locale == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	l := ""
	if in.Locale != nil {
		l = *in.Locale
	}
	if err := s.locale.SetUser(r.Context(), p.User.ID, l); errors.Is(err, locale.ErrUnknown) {
		writeError(w, http.StatusBadRequest, "validation", "onbekende taal")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// withLocale vult de taal in bij Me.
func (s *Server) withLocale(ctx context.Context, m gen.Me) gen.Me {
	ls := s.localeSettings(ctx)
	m.DefaultLocale = &ls.DefaultLocale
	if s.locale != nil {
		if l, err := s.locale.User(ctx, m.User.Id); err == nil && l != "" {
			m.Locale = &l
		}
	}
	return m
}
