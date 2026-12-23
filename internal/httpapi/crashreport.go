package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/crashreport"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/locale"
)

// Instellingen → Crashreporter (Jonas 19/12): de fouten en panics van de
// server bekijken, de reporter instellen, een rapport exporteren en een
// bug melden op GitHub. Alleen beheerders: de meldingen kunnen namen en
// paden uit de omgeving bevatten.

func (s *Server) crashReady(w http.ResponseWriter) bool {
	if s.crash == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

type crashStatus struct {
	Settings     crashreport.Settings `json:"settings"`
	Entries      []crashreport.Entry  `json:"entries"`
	FromMemory   bool                 `json:"from_memory"`
	FatalCapture bool                 `json:"fatal_capture"`
	Host         string               `json:"host"`
	Version      string               `json:"version"`
	StartedAt    time.Time            `json:"started_at"`
}

func (s *Server) crashStatus(r *http.Request) (crashStatus, error) {
	st, err := s.crash.Settings(r.Context())
	if err != nil {
		return crashStatus{}, err
	}
	list, mem, err := s.crash.List(r.Context(), 500)
	if err != nil {
		return crashStatus{}, err
	}
	if list == nil {
		list = []crashreport.Entry{}
	}
	// De melding in de taal van de gebruiker; detail en stack blijven ruw
	// (de export ook).
	if lang := requestLang(r); lang != "" && lang != "nl" {
		for i := range list {
			list[i].Message = locale.Translate(lang, list[i].Message)
		}
	}
	fatal, _ := s.crash.FatalCapture()
	return crashStatus{Settings: st, Entries: list, FromMemory: mem, FatalCapture: fatal,
		Host: s.crash.Host, Version: s.crash.Version, StartedAt: s.crash.Started()}, nil
}

func (s *Server) GetCrashReports(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.crashReady(w) {
		return
	}
	// Een andere server van het cluster kan de instellingen gewijzigd hebben.
	s.crash.Refresh(r.Context())
	out, err := s.crashStatus(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// writeData: meldingen en stacks zijn ruwe gegevens, niet vertalen.
	writeData(w, http.StatusOK, out)
}

func (s *Server) PutCrashReportSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.crashReady(w) {
		return
	}
	var in crashreport.Settings
	if !decode(w, r, &in) {
		return
	}
	out, err := s.crash.Save(r.Context(), &p.User.ID, in)
	var ve *crashreport.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.crashEvent(r, events.User(p.User.ID), "crashreport.settings_changed", map[string]any{
		"enabled": out.Enabled, "min_level": out.MinLevel, "keep": out.Keep, "redact_addresses": out.RedactAddresses})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ClearCrashReports(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.crashReady(w) {
		return
	}
	n, err := s.crash.Clear(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.crashEvent(r, events.User(p.User.ID), "crashreport.cleared", map[string]any{"deleted": n})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (s *Server) TestCrashReport(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.crashReady(w) {
		return
	}
	// Rechtstreeks in de reporter, ook als hij uit staat: de beheerder
	// wil zien dat bewaren en tonen werkt.
	s.crash.Record(crashreport.Entry{Level: crashreport.LevelError, Source: "test",
		Message: "testmelding van de crashreporter", Detail: "user=" + p.User.Username, Stack: string(debug.Stack())})
	// De schrijver bewaart asynchroon; even wachten zodat de lijst hem toont.
	time.Sleep(300 * time.Millisecond)
	out, err := s.crashStatus(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, out)
}

func (s *Server) ExportCrashReports(w http.ResponseWriter, r *http.Request, params gen.ExportCrashReportsParams) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.crashReady(w) {
		return
	}
	m := crashreport.Meta{}
	if s.about != nil {
		b := s.about.Build
		m.Commit, m.BuildDate, m.Image = b.Commit, b.BuildDate, b.Image
		if st, err := s.about.Status(r.Context()); err == nil {
			m.Mode = st.Mode
		}
	}
	rep, err := s.crash.Build(r.Context(), m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	stamp := rep.Generated.Format("20060102-150405")
	format := "md"
	if params.Format != nil {
		format = string(*params.Format)
	}
	var out gen.CrashReportExport
	switch format {
	case "json":
		b, err := rep.JSON()
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = gen.CrashReportExport{Filename: "clusterforge-crashreport-" + stamp + ".json", ContentType: "application/json", Content: string(b)}
	default:
		out = gen.CrashReportExport{Filename: "clusterforge-crashreport-" + stamp + ".md", ContentType: "text/markdown", Content: rep.Markdown()}
	}
	s.crashEvent(r, events.User(p.User.ID), "crashreport.exported", map[string]any{"format": format, "entries": len(rep.Entries)})
	// writeData: de inhoud is een rapport in het Engels, niet vertalen.
	writeData(w, http.StatusOK, out)
}

func (s *Server) crashEvent(r *http.Request, actor events.Actor, action string, payload map[string]any) {
	if err := s.ev.Write(r.Context(), nil, events.Event{Actor: actor, SubjectType: "server", SubjectID: "clusterforge",
		Action: action, Payload: payload}); err != nil {
		s.log.Warn("writing the audit log failed", "err", err)
	}
}

// recoverPanics vangt een panic in een verzoek op (in plaats van chi's
// Recoverer, die alleen naar stderr schrijft): het serverlog en de
// crashreporter krijgen hem met de stack, de browser een nette fout.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p)
			}
			s.log.ErrorContext(r.Context(), "panic in HTTP-verzoek", "component", "http", "method", r.Method,
				"path", r.URL.Path, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			if !strings.EqualFold(r.Header.Get("Connection"), "upgrade") {
				writeError(w, http.StatusInternalServerError, "internal", "interne fout")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
