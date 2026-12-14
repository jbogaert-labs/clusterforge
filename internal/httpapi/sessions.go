package httpapi

import (
	"context"
	"encoding/base64"
	"github.com/google/uuid"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Sessies van de ingelogde gebruiker (Instellingen → Sessies): zien waar je
// ingelogd bent en een vergeten sessie, bv. op een andere pc, beëindigen.
// Het kenmerk is de hash van het token, dus niet bruikbaar als cookie.

func (s *Server) ListMySessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	rows, err := s.auth.Sessions(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// Backlog 146: adressen die de laatste week nieuw waren voor deze
	// gebruiker; een sessie van zo'n adres krijgt een label.
	fresh := map[string]bool{}
	if ips, err := s.recentNewLoginIPs(r.Context(), p.User.ID.String()); err == nil {
		for _, ip := range ips {
			fresh[ip] = true
		}
	} else {
		s.log.WarnContext(r.Context(), "sessies: nieuwe adressen", "err", err)
	}
	items := make([]gen.UserSession, 0, len(rows))
	for _, x := range rows {
		var newIP *bool
		if fresh[x.IP] {
			newIP = ptr(true)
		}
		items = append(items, gen.UserSession{
			Id: base64.RawURLEncoding.EncodeToString(x.ID), Ip: x.IP, UserAgent: x.UserAgent,
			CreatedAt: x.CreatedAt, LastSeenAt: x.LastSeenAt, ExpiresAt: x.ExpiresAt, Current: x.Current, NewIp: newIP,
		})
	}
	ips := p.User.KnownIps
	if ips == nil {
		ips = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "max_age_hours": int(s.cfg.SessionMaxAge.Hours()), "known_ips": ips})
}

// recentNewLoginIPs: de adressen waarvan deze gebruiker de laatste 7 dagen
// voor het eerst inlogde, zonder de allereerste login.
func (s *Server) recentNewLoginIPs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT payload->>'ip' FROM events
		WHERE action = 'auth.login_new_ip' AND subject_type = 'user' AND subject_id = $1 AND ts >= now() - interval '7 days'
			AND coalesce(payload->>'first', '') <> 'true' AND payload->>'ip' IS NOT NULL`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Server) EndMySession(w http.ResponseWriter, r *http.Request, id string) {
	p, _ := principalFrom(r.Context())
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(raw) != 32 {
		writeError(w, http.StatusNotFound, "not_found", "sessie niet gevonden")
		return
	}
	ok, err := s.auth.EndSession(r.Context(), p, raw)
	if s.authError(w, r, err) {
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "sessie niet gevonden of al beëindigd")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) EndOtherSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	n, err := s.auth.EndOtherSessions(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"ended": n})
}

func (s *Server) ClearMyKnownIps(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	n, err := s.auth.ClearKnownIPs(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int32{"cleared": n})
}

// ListAccountSessions: de actieve sessies van een account (backlog 347).
func (s *Server) ListAccountSessions(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		s.internalError(w, r, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "not_found", "account niet gevonden")
		return
	}
	rows, err := s.auth.UserSessions(ctx, userID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]gen.UserSession, 0, len(rows))
	for _, x := range rows {
		items = append(items, gen.UserSession{
			Id: base64.RawURLEncoding.EncodeToString(x.ID), Ip: x.IP, UserAgent: x.UserAgent,
			CreatedAt: x.CreatedAt, LastSeenAt: x.LastSeenAt, ExpiresAt: x.ExpiresAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// EndAccountSession meldt één sessie van een account af, bevestigd met het
// wachtwoord of de code van de beheerder (backlog 347).
func (s *Server) EndAccountSession(w http.ResponseWriter, r *http.Request, userID uuid.UUID, id string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.EndAccountSessionJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(raw) != 32 {
		writeError(w, http.StatusNotFound, "not_found", "sessie niet gevonden")
		return
	}
	ctx := r.Context()
	if s.authError(w, r, s.auth.Confirm(ctx, p, deref(in.Password), deref(in.TotpCode), "account_session_ended")) {
		return
	}
	done, err := s.auth.EndUserSession(ctx, p, userID, raw)
	if s.authError(w, r, err) {
		return
	}
	if !done {
		writeError(w, http.StatusNotFound, "not_found", "sessie niet gevonden of al beëindigd")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
