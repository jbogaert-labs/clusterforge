package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

func (s *Server) GetHealth(w http.ResponseWriter, r *http.Request, params gen.GetHealthParams) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	h := gen.Health{Status: gen.HealthStatusOk, Version: s.version, Database: gen.HealthDatabaseOk, Metrics: gen.HealthMetricsOff}
	// Backlog 70: VictoriaMetrics tegelijk met de database, zodat een
	// trage VictoriaMetrics het antwoord niet langer dan 2 s ophoudt.
	vm := make(chan error, 1)
	if s.metrics != nil && s.metrics.Enabled() {
		go func() { vm <- s.metrics.Ping(ctx) }()
	} else {
		close(vm)
	}
	status := http.StatusOK
	if err := s.pool.Ping(ctx); err != nil {
		h.Status, h.Database, status = gen.HealthStatusDegraded, gen.HealthDatabaseUnreachable, http.StatusServiceUnavailable
	} else if s.ro.ReadOnly() {
		// HA 6/12, punt 2: lezen werkt, dus 200 (keepalived houdt het VIP).
		ro, since := true, s.ro.Since()
		h.Status, h.ReadOnly, h.ReadOnlySince = gen.HealthStatusDegraded, &ro, &since
	}
	// Backlog 84: de ingebouwde NATS-server en de eigen verbinding.
	h.Nats = gen.HealthNatsOff
	if b, ok := s.bus.(interface{ Healthy() bool }); ok && s.bus != nil {
		h.Nats = gen.HealthNatsOk
		if !b.Healthy() {
			h.Status, h.Nats = gen.HealthStatusDegraded, gen.HealthNatsUnreachable
		}
	}
	// HA 6/12, punt 3: met ?write=true ook echt schrijven, met een korte
	// grens. Een vastgelopen schijf of database laat het VIP verhuizen.
	if params.Write != nil && *params.Write && h.Database == gen.HealthDatabaseOk {
		wr := gen.HealthWriteOk
		switch {
		case s.ro.ReadOnly():
			wr = gen.HealthWriteSkipped
		default:
			wctx, wcancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			_, err := s.pool.Exec(wctx, `INSERT INTO health_probe (id, host, at) VALUES (1, $1, now())
ON CONFLICT (id) DO UPDATE SET host = EXCLUDED.host, at = EXCLUDED.at`, probeHost())
			wcancel()
			if store.IsReadOnly(err) {
				s.ro.MarkReadOnly()
				wr = gen.HealthWriteSkipped
			} else if err != nil {
				s.log.Warn("health: write test failed", "err", err)
				wr, h.Status, status = gen.HealthWriteFailed, gen.HealthStatusDegraded, http.StatusServiceUnavailable
			}
		}
		h.Write = &wr
	}
	if err, ok := <-vm; ok {
		h.Metrics = gen.HealthMetricsOk
		if err != nil {
			// Zonder metrics werkt ClusterForge verder: degraded, maar 200.
			h.Status, h.Metrics = gen.HealthStatusDegraded, gen.HealthMetricsUnreachable
		}
	}
	writeJSON(w, status, h)
}

func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.loginTimeout)
	defer cancel()
	ip := clientIP(r)
	if !s.loginLimiter.allow(ip) {
		s.throttle.Write(ctx, ip, events.Event{
			Actor: events.System(), SubjectType: "auth", SubjectID: "login", Action: "auth.rate_limited",
			Payload: map[string]any{"ip": ip},
		})
		w.Header().Set("Retry-After", "6")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "te veel inlogpogingen, probeer het straks opnieuw")
		return
	}
	var req gen.LoginRequest
	if !decode(w, r, &req) {
		return
	}
	in := auth.LoginInput{Username: req.Username, Password: req.Password, IP: ip, UserAgent: r.UserAgent()}
	if req.TotpCode != nil {
		in.TOTPCode = *req.TotpCode
	}
	sess, err := s.auth.Login(ctx, in)
	if b, ok := auth.IsLoginBlocked(err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(time.Until(b.Until).Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "login_blocked", b.Error())
		return
	}
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
		return
	case errors.Is(err, auth.ErrTOTPRequired):
		writeError(w, http.StatusUnauthorized, "totp_required", err.Error())
		return
	case errors.Is(err, auth.ErrInvalidTOTP):
		writeError(w, http.StatusUnauthorized, "invalid_totp", err.Error())
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.setSessionCookie(w, r, sess.Token, sess.ExpiresAt)
	writeJSON(w, http.StatusOK, s.withLocale(r.Context(), toMe(auth.Principal{
		User: sess.User, CSRFToken: sess.CSRFToken, ExpiresAt: sess.ExpiresAt, AuthMethod: sess.AuthMethod, MFA: sess.MFA,
	})))
}

func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if err := s.auth.Logout(r.Context(), p); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.clearSessionCookie(w, r)
	var out gen.LogoutResult
	if p.AuthMethod == auth.MethodOIDC {
		if u := s.endSessionURL(r.Context()); u != "" {
			out.EndSessionUrl = &u
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	writeJSON(w, http.StatusOK, s.withLocale(r.Context(), toMe(p)))
}

func toMe(p auth.Principal) gen.Me {
	method := gen.Password
	if p.AuthMethod == auth.MethodOIDC {
		method = gen.Oidc
	}
	return gen.Me{
		User:             toAPIUser(p.User),
		CsrfToken:        p.CSRFToken,
		SessionExpiresAt: p.ExpiresAt,
		AuthMethod:       method,
		Mfa:              p.Has2FA(),
		AuthentikLinked:  ptr(p.User.OidcSubject != nil),
	}
}

func (s *Server) ChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req gen.ChangePasswordRequest
	if !decode(w, r, &req) {
		return
	}
	err := s.auth.ChangePassword(r.Context(), p, req.CurrentPassword, req.NewPassword)
	if s.authError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) BeginTotpSetup(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req gen.TotpSetupRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	secret, url, err := s.auth.BeginTOTPSetup(r.Context(), p, deref(req.Password))
	if s.authError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, gen.TotpSetup{Secret: secret, OtpauthUrl: url})
}

func (s *Server) EnableTotp(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req gen.TotpCodeRequest
	if !decode(w, r, &req) {
		return
	}
	if s.authError(w, r, s.auth.EnableTOTP(r.Context(), p, req.Code)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DisableTotp(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req gen.TotpDisableRequest
	if !decode(w, r, &req) {
		return
	}
	if s.authError(w, r, s.auth.DisableTOTP(r.Context(), p, req.Password, req.Code)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListEvents(w http.ResponseWriter, r *http.Request, params gen.ListEventsParams) {
	p, _ := principalFrom(r.Context())
	if p.User.Role != store.UserRoleAdmin {
		writeError(w, http.StatusForbidden, "forbidden", "alleen voor beheerders")
		return
	}
	limit := 50
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 || limit > 200 {
		writeError(w, http.StatusBadRequest, "bad_request", "limit moet tussen 1 en 200 liggen")
		return
	}
	rows, err := s.q.ListRecentEvents(r.Context(), int32(limit))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]gen.Event, 0, len(rows))
	for _, e := range rows {
		payload := map[string]any{}
		_ = json.Unmarshal(e.Payload, &payload)
		items = append(items, gen.Event{
			Id:          e.ID,
			Ts:          e.Ts,
			ActorType:   gen.EventActorType(e.ActorType),
			ActorId:     e.ActorID,
			SubjectType: e.SubjectType,
			SubjectId:   e.SubjectID,
			ClusterId:   nullableOf(e.ClusterID),
			Action:      e.Action,
			Payload:     payload,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Items []gen.Event `json:"items"`
	}{items})
}

// authError schrijft een passende foutrespons en geeft true terug als err
// niet nil was.
func (s *Server) authError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	var ve auth.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusBadRequest, "invalid_credentials", "huidig wachtwoord klopt niet")
	case errors.Is(err, auth.ErrInvalidTOTP):
		writeError(w, http.StatusBadRequest, "invalid_totp", err.Error())
	case errors.Is(err, auth.ErrReauthRequired):
		writeError(w, http.StatusForbidden, "oidc_reauth_required", err.Error())
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", err.Error())
	case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "totp_already_enabled", err.Error())
	case errors.Is(err, auth.ErrTOTPNotPending):
		writeError(w, http.StatusConflict, "totp_not_pending", err.Error())
	default:
		s.internalError(w, r, err)
	}
	return true
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if clientGone(r) {
		// The browser dropped the request: the page was reloaded or closed,
		// or a newer request replaced this one. Whatever failed after that
		// (a cancelled query, a write that was cut off) is not a fault of the
		// server: no 5xx in the route statistics, no error in the log and
		// nothing for the crash reporter.
		s.log.DebugContext(r.Context(), "request dropped by the client", "path", r.URL.Path, "err", err)
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	if errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil {
		// Eigen time-out van de server, niet een browser die afhaakte.
		s.log.ErrorContext(r.Context(), "interne fout: geen antwoord op tijd (databaseverbindingen bezet of database traag?)", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusServiceUnavailable, "timeout", "de server antwoordt niet op tijd; probeer het straks opnieuw")
		return
	}
	if store.IsReadOnly(err) {
		s.ro.MarkReadOnly()
		writeError(w, http.StatusServiceUnavailable, "read_only", readOnlyMessage)
		return
	}
	s.log.ErrorContext(r.Context(), "interne fout", "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "interne fout")
}

func toAPIUser(u store.User) gen.User {
	return gen.User{
		Id:           u.ID,
		Username:     u.Username,
		Role:         gen.Role(u.Role),
		TotpEnabled:  u.TotpEnabledAt != nil,
		CreatedAt:    u.CreatedAt,
		KubeLearning: u.KubeLearning,

		MustChangePassword: u.MustChangePassword,
		MustSetupTotp:      u.MustSetupTotp,
	}
}
