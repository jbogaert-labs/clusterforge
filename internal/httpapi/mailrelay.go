package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Testlijst 3, N30: de Postfix-relay op de pagina van het cluster.

func (s *Server) mailrelayError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *mailrelay.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.Is(err, mailrelay.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) mailrelayAvailable(w http.ResponseWriter) bool {
	if s.mailrelay == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

func (s *Server) GetMailRelayStatus(w http.ResponseWriter, r *http.Request, id uuid.UUID, params gen.GetMailRelayStatusParams) {
	if !s.mailrelayAvailable(w) {
		return
	}
	fresh := params.Fresh != nil && string(*params.Fresh) == "1"
	st, err := s.mailrelay.Status(r.Context(), id, fresh)
	if err != nil {
		s.mailrelayError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": st})
}

func (s *Server) SendMailRelayTestMail(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if !s.mailrelayAvailable(w) {
		return
	}
	var in struct {
		To string `json:"to"`
	}
	if !decode(w, r, &in) {
		return
	}
	j, err := s.mailrelay.TestMail(r.Context(), events.User(p.User.ID), id, in.To)
	if err != nil {
		s.mailrelayError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": j.ID})
}

// ntfy op de Postfix-relay (plugin ntfy; de middleware geeft 404 als hij
// uit staat).

func (s *Server) GetNtfyInfo(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.mailrelayAvailable(w) {
		return
	}
	info, err := s.mailrelay.NtfyInfo(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, deploy.ErrNoSpec) {
		err = mailrelay.ErrNotFound
	}
	if err != nil {
		s.mailrelayError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) UseNtfyForNotify(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if !s.mailrelayAvailable(w) {
		return
	}
	var in gen.UseNtfyForNotifyJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	res, err := s.mailrelay.UseNtfy(r.Context(), events.User(p.User.ID), &p.User.ID, id, in.Replace)
	var fe *notify.FieldError
	switch {
	case errors.Is(err, pgx.ErrNoRows) || errors.Is(err, deploy.ErrNoSpec):
		err = mailrelay.ErrNotFound
	case errors.As(err, &fe):
		err = &mailrelay.FieldError{Msg: fe.Msg}
	}
	if err != nil {
		s.mailrelayError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) ntfyError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, deploy.ErrNoSpec) {
		err = mailrelay.ErrNotFound
	}
	s.mailrelayError(w, r, err)
}

func (s *Server) DistributeNtfyEnv(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if !s.mailrelayAvailable(w) {
		return
	}
	if _, err := s.mailrelay.NtfyInfo(r.Context(), id); err != nil {
		s.ntfyError(w, r, err)
		return
	}
	res, err := s.mailrelay.DistributeEnv(r.Context())
	if err != nil {
		s.ntfyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) RevealNtfyAppToken(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if !s.mailrelayAvailable(w) {
		return
	}
	var in gen.RevealNtfyAppTokenJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	// Eerst nakijken of de app bestaat, dan pas om bevestiging vragen.
	if _, err := s.mailrelay.NtfyInfo(ctx, id); err != nil {
		s.ntfyError(w, r, err)
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "ntfy_token")) {
		return
	}
	tok, err := s.mailrelay.NtfyAppToken(ctx, id, in.App, deref(in.Read))
	if err != nil {
		s.ntfyError(w, r, err)
		return
	}
	if err := s.ev.Write(ctx, s.q, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "cluster", SubjectID: id.String(), ClusterID: &id,
		Action: "ntfy.token_revealed", Payload: map[string]any{"app": in.App, "read": deref(in.Read)},
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, tok)
}

func (s *Server) RevealNtfyAdminPassword(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if !s.mailrelayAvailable(w) {
		return
	}
	var in gen.RevealNtfyAdminPasswordJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if _, err := s.mailrelay.NtfyInfo(ctx, id); err != nil {
		s.ntfyError(w, r, err)
		return
	}
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "ntfy_password")) {
		return
	}
	pw, err := s.mailrelay.NtfyAdminPassword(ctx, id)
	if err != nil {
		s.ntfyError(w, r, err)
		return
	}
	if err := s.ev.Write(ctx, s.q, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "cluster", SubjectID: id.String(), ClusterID: &id,
		Action: "ntfy.password_revealed", Payload: map[string]any{"user": pw.User},
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, pw)
}
