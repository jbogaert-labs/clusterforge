// Package auth regelt gebruikers, wachtwoorden, TOTP en sessies.
package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
)

var (
	ErrInvalidCredentials = errors.New("onjuiste gebruikersnaam of wachtwoord")
	ErrTOTPRequired       = errors.New("TOTP-code vereist")
	ErrInvalidTOTP        = errors.New("onjuiste TOTP-code")
	ErrTOTPAlreadyEnabled = errors.New("TOTP staat al aan")
	ErrTOTPNotPending     = errors.New("start eerst de TOTP-instelling")
	ErrNoSession          = errors.New("geen geldige sessie")
	ErrUsernameTaken      = errors.New("gebruikersnaam bestaat al")
	// ErrReauthRequired: een sessie via Authentik bevestigt een gevoelige
	// wijziging door opnieuw aan te melden bij Authentik.
	ErrReauthRequired = errors.New("bevestig opnieuw via Authentik")
)

// Hoe een sessie ontstond.
const (
	MethodPassword = "password"
	MethodOIDC     = "oidc"
)

// ReauthWindow: zo lang na het aanmelden (of opnieuw bevestigen) bij
// Authentik telt een sessie als net bevestigd.
const ReauthWindow = 5 * time.Minute

// ValidationError is een fout in invoer van de gebruiker.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,64}$`)

// touchInterval bepaalt hoe vaak een actieve sessie in de database wordt
// bijgewerkt; elke request schrijven is onnodig.
const touchInterval = time.Minute

type Service struct {
	q   *store.Queries
	ev  *events.Writer
	ttl time.Duration
	// maxAge is de absolute levensduur van een sessie; 0 = geen grens.
	maxAge time.Duration
	now    func() time.Time
	// dummyHash wordt gecontroleerd bij een onbekende gebruiker, zodat de
	// responstijd niet verraadt of een gebruikersnaam bestaat.
	dummyHash string
	reauth    reauthLimiter
	guard     guardBackend
	// mem: sessies als de database alleen lezen toelaat (HA 6/12, punt 2).
	mem memSessions
	// box seals TOTP secrets with the master key (security review CF-12);
	// nil keeps them as before.
	box *secrets.Box
}

func NewService(q *store.Queries, ev *events.Writer, sessionTTL time.Duration) (*Service, error) {
	h, err := HashPassword(context.Background(), "clusterforge-dummy-password")
	if err != nil {
		return nil, err
	}
	s := &Service{q: q, ev: ev, ttl: sessionTTL, now: time.Now, dummyHash: h, guard: &loginGuard{}}
	if q != nil {
		s.guard = &dbGuard{q: q}
	}
	return s, nil
}

// SetMaxAge zet de absolute levensduur van een sessie: hoe vaak ze ook
// gebruikt wordt, na maxAge sinds het inloggen is ze verlopen.
func (s *Service) SetMaxAge(d time.Duration) { s.maxAge = d }

// capExpiry houdt een vervaldatum binnen de absolute levensduur.
func (s *Service) capExpiry(created, expires time.Time) time.Time {
	if s.maxAge > 0 {
		if limit := created.Add(s.maxAge); expires.After(limit) {
			return limit
		}
	}
	return expires
}

// Session is een net aangemaakte sessie. Token gaat in de cookie en wordt
// nergens opgeslagen.
type Session struct {
	Token      string
	CSRFToken  string
	ExpiresAt  time.Time
	User       store.User
	AuthMethod string
	MFA        bool
}

// Principal is de ingelogde gebruiker achter een request.
type Principal struct {
	User      store.User
	SessionID []byte
	CSRFToken string
	// csrfStored is what the database keeps of the CSRF token.
	csrfStored string
	ExpiresAt  time.Time
	// Refreshed is true als de sessie bij deze request verlengd is; de
	// cookie moet dan ook een nieuwe vervaldatum krijgen.
	Refreshed bool
	// AuthMethod is MethodPassword of MethodOIDC.
	AuthMethod string
	// MFA: bij een sessie via Authentik meldde Authentik een tweede factor.
	MFA       bool
	CreatedAt time.Time
	ReauthAt  *time.Time
}

// Has2FA zegt of deze sessie als tweestapsverificatie telt: lokaal met TOTP
// op het account, via Authentik als Authentik MFA meldde.
func (p Principal) Has2FA() bool {
	if p.AuthMethod == MethodOIDC {
		return p.MFA
	}
	return p.User.TotpEnabledAt != nil
}

// FreshOIDC: een sessie via Authentik die net aangemeld of opnieuw
// bevestigd is.
func (p Principal) FreshOIDC(now time.Time) bool {
	if p.AuthMethod != MethodOIDC {
		return false
	}
	last := p.CreatedAt
	if p.ReauthAt != nil && p.ReauthAt.After(last) {
		last = *p.ReauthAt
	}
	return now.Sub(last) < ReauthWindow
}

type LoginInput struct {
	Username  string
	Password  string
	TOTPCode  string
	IP        string
	UserAgent string
}

func (s *Service) Login(ctx context.Context, in LoginInput) (Session, error) {
	if b, ok := s.guard.blocked(ctx, s.now(), in.Username, in.IP); ok {
		return Session{}, b
	}
	user, err := s.q.GetUserByUsername(ctx, in.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = VerifyPassword(ctx, in.Password, s.dummyHash)
		s.loginFailed(ctx, nil, in, "unknown_user")
		return Session{}, ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, err
	}
	ok, err := VerifyPassword(ctx, in.Password, user.PasswordHash)
	if err != nil {
		return Session{}, fmt.Errorf("wachtwoord controleren: %w", err)
	}
	if !ok {
		s.loginFailed(ctx, &user, in, "bad_password")
		return Session{}, ErrInvalidCredentials
	}
	if user.DisabledAt != nil {
		s.loginFailed(ctx, &user, in, "disabled")
		return Session{}, ErrInvalidCredentials
	}
	if user.MustChangePassword {
		// Een tijdelijk wachtwoord uit `user reset`: één keer, en niet na
		// de vervaldatum.
		if err := s.useTempPassword(ctx, user); err != nil {
			if errors.Is(err, errTempPasswordStale) {
				s.loginFailed(ctx, &user, in, "temp_password_stale")
				return Session{}, ErrInvalidCredentials
			}
			return Session{}, err
		}
	}
	if user.TotpEnabledAt != nil {
		if in.TOTPCode == "" {
			return Session{}, ErrTOTPRequired
		}
		if err := s.useTOTP(ctx, user, in.TOTPCode); err != nil {
			if errors.Is(err, ErrInvalidTOTP) {
				s.loginFailed(ctx, &user, in, "bad_totp")
			}
			return Session{}, err
		}
	}

	s.guard.success(ctx, in.Username)
	return s.newSession(ctx, user, in.IP, in.UserAgent, MethodPassword, false, nil)
}

// LoginOIDC maakt een sessie voor een gebruiker die zich bij Authentik
// aanmeldde; de handler heeft het ID-token al gecontroleerd en de gebruiker
// opgezocht. mfa: Authentik meldde een tweede factor.
func (s *Service) LoginOIDC(ctx context.Context, user store.User, ip, userAgent string, mfa bool, extra map[string]any) (Session, error) {
	if user.DisabledAt != nil {
		return Session{}, ErrInvalidCredentials
	}
	return s.newSession(ctx, user, ip, userAgent, MethodOIDC, mfa, extra)
}

func (s *Service) newSession(ctx context.Context, user store.User, ip, userAgent, method string, mfa bool, extra map[string]any) (Session, error) {
	token, err := newToken()
	if err != nil {
		return Session{}, err
	}
	csrf := csrfToken(token)
	now := s.now()
	expires := s.capExpiry(now, now.Add(s.ttl))
	err = s.q.CreateSessionWithMethod(ctx, store.CreateSessionWithMethodParams{
		ID:         hashToken(token),
		UserID:     user.ID,
		CsrfToken:  csrfStored(csrf),
		Ip:         ip,
		UserAgent:  truncate(userAgent, 512),
		ExpiresAt:  expires,
		AuthMethod: method,
		Mfa:        mfa,
	})
	if store.IsReadOnly(err) {
		// Alleen lezen: de sessie blijft in het geheugen van deze server.
		s.mem.put(hashToken(token), memSession{
			user: user, csrf: csrfStored(csrf), ip: ip, userAgent: truncate(userAgent, 512),
			created: now, expires: expires, method: method, mfa: mfa,
		})
		return Session{Token: token, CSRFToken: csrf, ExpiresAt: expires, User: user, AuthMethod: method, MFA: mfa}, nil
	}
	if err != nil {
		return Session{}, fmt.Errorf("sessie aanmaken: %w", err)
	}
	payload := map[string]any{"ip": ip, "user_agent": truncate(userAgent, 200)}
	if method != MethodPassword {
		payload["method"] = method
		payload["mfa"] = mfa
	}
	for k, v := range extra {
		payload[k] = v
	}
	// Backlog 128: een adres waarvandaan deze gebruiker nog niet inlogde,
	// geeft een eigen regel in het logboek, vlak voor de login zelf.
	if ip != "" {
		if n, err := s.q.AddUserLoginIP(ctx, store.AddUserLoginIPParams{ID: user.ID, Ip: ip}); err == nil {
			_ = s.ev.Write(events.WithRequest(ctx, ip, hashToken(token)), nil, events.Event{
				Actor:       events.User(user.ID),
				SubjectType: "user",
				SubjectID:   user.ID.String(),
				Action:      "auth.login_new_ip",
				Payload:     map[string]any{"username": user.Username, "ip": ip, "first": n == 1},
			})
		}
	}
	// De login hoort al bij de nieuwe sessie.
	_ = s.ev.Write(events.WithRequest(ctx, ip, hashToken(token)), nil, events.Event{
		Actor:       events.User(user.ID),
		SubjectType: "user",
		SubjectID:   user.ID.String(),
		Action:      "auth.login",
		Payload:     payload,
	})
	if user.BreakGlass {
		// Backlog 327: de noodweg valt op; altijd een kritieke melding.
		_ = s.ev.Write(events.WithRequest(ctx, ip, hashToken(token)), nil, events.Event{
			Actor:       events.User(user.ID),
			SubjectType: "user",
			SubjectID:   user.ID.String(),
			Action:      "auth.break_glass_login",
			Payload:     map[string]any{"username": user.Username, "ip": ip},
		})
	}
	return Session{Token: token, CSRFToken: csrf, ExpiresAt: expires, User: user, AuthMethod: method, MFA: mfa}, nil
}

// loginFailed legt een mislukte poging vast. Wat er getypt werd, komt er
// nooit in: in het naamveld staat soms per ongeluk een wachtwoord.
func (s *Service) loginFailed(ctx context.Context, user *store.User, in LoginInput, reason string) {
	subject := "onbekend"
	if user != nil {
		subject = user.ID.String()
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor:       events.System(),
		SubjectType: "user",
		SubjectID:   subject,
		Action:      "auth.login_failed",
		Payload:     map[string]any{"ip": in.IP, "reason": reason},
	})
	s.guardFail(ctx, in)
}

// Authenticate zoekt de sessie achter een token op en verlengt hem.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrNoSession
	}
	p, lastSeen, err := s.session(ctx, hashToken(token))
	if err != nil {
		return Principal{}, err
	}
	p.CSRFToken = csrfToken(token)
	if now := s.now(); !lastSeen.IsZero() && now.Sub(lastSeen) > touchInterval {
		until := s.capExpiry(p.CreatedAt, now.Add(s.ttl))
		// Alleen lezen: de sessie geldt nog tot de oude vervaldatum.
		if err := s.q.TouchSession(ctx, store.TouchSessionParams{ID: p.SessionID, ExpiresAt: until}); err == nil {
			p.ExpiresAt, p.Refreshed = until, true
		} else if !store.IsReadOnly(err) {
			return Principal{}, err
		}
	}
	return p, nil
}

// Current looks up the session behind p again without extending it, for a
// connection that stays open long after its request, such as a console.
// ErrNoSession: the session ended or expired, or the account is disabled.
func (s *Service) Current(ctx context.Context, p Principal) (Principal, error) {
	cur, _, err := s.session(ctx, p.SessionID)
	if err != nil {
		return Principal{}, err
	}
	cur.CSRFToken = p.CSRFToken
	return cur, nil
}

// session looks up a session by the hash of its token. lastSeen is when it
// was last extended, and zero for one that is only in memory.
func (s *Service) session(ctx context.Context, id []byte) (p Principal, lastSeen time.Time, err error) {
	row, err := s.q.GetSessionWithUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		m, stored, merr := s.memSession(ctx, id)
		if merr != nil {
			return Principal{}, lastSeen, merr
		}
		if !stored {
			return Principal{User: m.user, SessionID: id, ExpiresAt: m.expires, AuthMethod: m.method, MFA: m.mfa, CreatedAt: m.created}, lastSeen, nil
		}
		if row, err = s.q.GetSessionWithUser(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			// Ended after it moved to the database.
			s.mem.drop(id)
			return Principal{}, lastSeen, ErrNoSession
		}
	}
	if err != nil {
		return Principal{}, lastSeen, err
	}
	now := s.now()
	if !now.Before(row.Session.ExpiresAt) || (s.maxAge > 0 && !now.Before(row.Session.CreatedAt.Add(s.maxAge))) {
		return Principal{}, lastSeen, ErrNoSession
	}
	return Principal{
		User: row.User, SessionID: id, csrfStored: row.Session.CsrfToken, ExpiresAt: row.Session.ExpiresAt,
		AuthMethod: row.Session.AuthMethod, MFA: row.Session.Mfa, CreatedAt: row.Session.CreatedAt, ReauthAt: row.Session.ReauthAt,
	}, row.Session.LastSeenAt, nil
}

func (s *Service) Logout(ctx context.Context, p Principal) error {
	if s.logoutMem(p.SessionID) {
		return nil
	}
	if err := s.q.DeleteSession(ctx, p.SessionID); err != nil {
		return err
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor:       events.User(p.User.ID),
		SubjectType: "user",
		SubjectID:   p.User.ID.String(),
		Action:      "auth.logout",
	})
}

// CreateUser maakt een gebruiker aan. actor is wie het doet; voor de eerste
// beheerder via de CLI is dat het systeem.
func (s *Service) CreateUser(ctx context.Context, actor events.Actor, username, password string, role store.UserRole) (store.User, error) {
	if !usernameRe.MatchString(username) {
		return store.User{}, ValidationError{"gebruikersnaam: 2 tot 64 tekens, letters, cijfers, punt, streepje of underscore"}
	}
	if err := checkPassword(password); err != nil {
		return store.User{}, err
	}
	if role != store.UserRoleAdmin && role != store.UserRoleViewer {
		return store.User{}, ValidationError{"rol moet admin of viewer zijn"}
	}
	hash, err := HashPassword(ctx, password)
	if err != nil {
		return store.User{}, err
	}
	user, err := s.q.CreateUser(ctx, store.CreateUserParams{Username: username, PasswordHash: hash, Role: role})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return store.User{}, ErrUsernameTaken
	}
	if err != nil {
		return store.User{}, err
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor:       actor,
		SubjectType: "user",
		SubjectID:   user.ID.String(),
		Action:      "user.created",
		Payload:     map[string]any{"username": user.Username, "role": string(user.Role)},
	})
	return user, nil
}

// ChangePassword vervangt het wachtwoord en beëindigt alle andere sessies.
func (s *Service) ChangePassword(ctx context.Context, p Principal, current, next string) error {
	if err := s.reauth.allowed(p.User.ID, s.now()); err != nil {
		return err
	}
	ok, err := VerifyPassword(ctx, current, p.User.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		s.reauthFailed(ctx, p.User, "password_change", "bad_password")
		return ErrInvalidCredentials
	}
	s.reauth.succeeded(p.User.ID)
	if err := checkPassword(next); err != nil {
		return err
	}
	hash, err := HashPassword(ctx, next)
	if err != nil {
		return err
	}
	if err := s.q.SetUserPassword(ctx, store.SetUserPasswordParams{ID: p.User.ID, PasswordHash: hash}); err != nil {
		return err
	}
	if err := s.q.DeleteUserSessionsExcept(ctx, store.DeleteUserSessionsExceptParams{UserID: p.User.ID, ID: p.SessionID}); err != nil {
		return err
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.password_changed",
	})
}

// BeginTOTPSetup makes a new secret that becomes active with a valid code
// (EnableTOTP). From then on that code confirms every sensitive change, so
// the user first confirms who they are; a session alone is not enough. After
// a reset the session can do nothing else yet and the password was only just
// chosen, so it is not asked again.
func (s *Service) BeginTOTPSetup(ctx context.Context, p Principal, password string) (secret, otpauthURL string, err error) {
	if p.User.TotpEnabledAt != nil {
		return "", "", ErrTOTPAlreadyEnabled
	}
	if p.AuthMethod == MethodOIDC || !p.User.MustSetupTotp {
		if err := s.Confirm(ctx, p, password, "", "totp_setup"); err != nil {
			return "", "", err
		}
	}
	key, err := newTOTPKey(p.User.Username)
	if err != nil {
		return "", "", err
	}
	sec := key.Secret()
	stored := s.sealTOTP(p.User.ID, sec)
	n, err := s.q.SetPendingTOTPSecret(ctx, store.SetPendingTOTPSecretParams{ID: p.User.ID, TotpSecret: &stored})
	if err != nil {
		return "", "", err
	}
	if n == 0 {
		return "", "", ErrTOTPAlreadyEnabled
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.totp_setup_started",
	})
	return sec, key.URL(), nil
}

// EnableTOTP turns the second factor on with a code of the new secret. The
// other sessions of the user end: they signed in without it.
func (s *Service) EnableTOTP(ctx context.Context, p Principal, code string) error {
	user, err := s.q.GetUserByID(ctx, p.User.ID)
	if err != nil {
		return err
	}
	if user.TotpEnabledAt != nil {
		return ErrTOTPAlreadyEnabled
	}
	if user.TotpSecret == nil {
		return ErrTOTPNotPending
	}
	if err := s.reauth.allowed(user.ID, s.now()); err != nil {
		return err
	}
	if err := s.useTOTP(ctx, user, code); err != nil {
		if errors.Is(err, ErrInvalidTOTP) {
			s.reauthFailed(ctx, user, "totp_enable", "bad_totp")
		}
		return err
	}
	s.reauth.succeeded(user.ID)
	if err := s.q.EnableTOTP(ctx, user.ID); err != nil {
		return err
	}
	if err := s.q.DeleteUserSessionsExcept(ctx, store.DeleteUserSessionsExceptParams{UserID: user.ID, ID: p.SessionID}); err != nil {
		return err
	}
	var payload map[string]any
	if user.MustSetupTotp {
		if err := s.q.ClearMustSetupTOTP(ctx, user.ID); err != nil {
			return err
		}
		payload = map[string]any{"na_reset": true}
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(user.ID), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "auth.totp_enabled", Payload: payload,
	})
}

// DisableTOTP vraagt wachtwoord én een geldige code, zodat een gestolen
// sessie de tweede factor niet kan uitzetten.
func (s *Service) DisableTOTP(ctx context.Context, p Principal, password, code string) error {
	user, err := s.q.GetUserByID(ctx, p.User.ID)
	if err != nil {
		return err
	}
	if err := s.reauth.allowed(user.ID, s.now()); err != nil {
		return err
	}
	ok, err := VerifyPassword(ctx, password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		s.reauthFailed(ctx, user, "totp_disable", "bad_password")
		return ErrInvalidCredentials
	}
	if user.TotpEnabledAt == nil || user.TotpSecret == nil {
		return nil
	}
	if err := s.useTOTP(ctx, user, code); err != nil {
		if errors.Is(err, ErrInvalidTOTP) {
			s.reauthFailed(ctx, user, "totp_disable", "bad_totp")
		}
		return err
	}
	s.reauth.succeeded(user.ID)
	if err := s.q.DisableTOTP(ctx, user.ID); err != nil {
		return err
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(user.ID), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "auth.totp_disabled",
	})
}

// Confirm bevestigt een gevoelige wijziging door wie al ingelogd is: met
// tweestapsverificatie de code, anders het wachtwoord. Een gestolen sessie
// alleen is dan niet genoeg. what zegt welke wijziging, voor het logboek.
//
// Een sessie via Authentik bevestigt door opnieuw aan te melden bij
// Authentik (ReauthWindow); wie het lokale wachtwoord of de lokale code
// toch invult, kan dat nog steeds.
func (s *Service) Confirm(ctx context.Context, p Principal, password, code, what string) error {
	if p.AuthMethod == MethodOIDC && password == "" && code == "" {
		if p.FreshOIDC(s.now()) {
			return nil
		}
		return ErrReauthRequired
	}
	user, err := s.q.GetUserByID(ctx, p.User.ID)
	if err != nil {
		return err
	}
	if err := s.reauth.allowed(user.ID, s.now()); err != nil {
		return err
	}
	if user.TotpEnabledAt != nil && user.TotpSecret != nil {
		if err := s.useTOTP(ctx, user, code); err != nil {
			if errors.Is(err, ErrInvalidTOTP) {
				s.reauthFailed(ctx, user, what, "bad_totp")
			}
			return err
		}
		s.reauth.succeeded(user.ID)
		return nil
	}
	ok, err := VerifyPassword(ctx, password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		s.reauthFailed(ctx, user, what, "bad_password")
		return ErrInvalidCredentials
	}
	s.reauth.succeeded(user.ID)
	return nil
}

// reauthFailed legt vast dat een ingelogde gebruiker zijn wachtwoord of code
// fout invulde bij een gevoelige wijziging. what zegt welke.
func (s *Service) reauthFailed(ctx context.Context, user store.User, what, reason string) {
	s.reauth.failed(user.ID, s.now())
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(user.ID), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "auth.reauth_failed", Payload: map[string]any{"what": what, "reason": reason},
	})
}

// useTOTP controleert een code en markeert zijn periode als gebruikt. Een
// code die al eens gebruikt is, of ouder is dan de laatst gebruikte, wordt
// geweigerd.
func (s *Service) useTOTP(ctx context.Context, user store.User, code string) error {
	if user.TotpSecret == nil {
		return ErrInvalidTOTP
	}
	sec, err := s.openTOTP(user.ID, *user.TotpSecret)
	if err != nil {
		slog.ErrorContext(ctx, "TOTP-geheim openen", "user", user.Username, "err", err)
		return ErrInvalidTOTP
	}
	step, ok := matchTOTP(code, sec, s.now())
	if !ok || s.mem.usedTOTP(user.ID, step) {
		return ErrInvalidTOTP
	}
	n, err := s.q.UseTOTPStep(ctx, store.UseTOTPStepParams{ID: user.ID, TotpLastStep: &step})
	if store.IsReadOnly(err) {
		// Alleen lezen: de laatst gebruikte stap in het geheugen.
		if !s.mem.useTOTP(user.ID, user.TotpLastStep, step) {
			return ErrInvalidTOTP
		}
		return nil
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrInvalidTOTP
	}
	return nil
}

// CleanupSessions verwijdert verlopen sessies.
func (s *Service) CleanupSessions(ctx context.Context) (int64, error) {
	// Oude herstelcodes van de loginpagina gaan mee.
	if _, err := s.q.DeleteOldResetRequests(ctx); err != nil {
		return 0, err
	}
	return s.q.DeleteExpiredSessions(ctx)
}

func checkPassword(pw string) error {
	if len([]rune(pw)) < MinPasswordLength {
		return ValidationError{fmt.Sprintf("wachtwoord moet minstens %d tekens hebben", MinPasswordLength)}
	}
	if len(pw) > 1024 {
		return ValidationError{"wachtwoord is te lang"}
	}
	return nil
}

func truncate(s string, n int) string { return textcut.At(s, n) }

// SessionInfo is een actieve sessie van een gebruiker, voor Instellingen →
// Sessies. ID is de hash van het token (niet het token zelf).
type SessionInfo struct {
	ID         []byte
	IP         string
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	Current    bool
}

// Sessions geeft de actieve sessies van de ingelogde gebruiker, de nieuwste
// activiteit eerst.
func (s *Service) Sessions(ctx context.Context, p Principal) ([]SessionInfo, error) {
	rows, err := s.q.ListUserSessions(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(rows))
	for _, r := range rows {
		if s.maxAge > 0 && !s.now().Before(r.CreatedAt.Add(s.maxAge)) {
			continue
		}
		out = append(out, SessionInfo{
			ID: r.ID, IP: r.Ip, UserAgent: r.UserAgent, CreatedAt: r.CreatedAt, LastSeenAt: r.LastSeenAt,
			ExpiresAt: s.capExpiry(r.CreatedAt, r.ExpiresAt), Current: string(r.ID) == string(p.SessionID),
		})
	}
	return out, nil
}

// UserSessions geeft de actieve sessies van een ander account (backlog
// 347, voor een beheerder). current is altijd false.
func (s *Service) UserSessions(ctx context.Context, userID uuid.UUID) ([]SessionInfo, error) {
	return s.Sessions(ctx, Principal{User: store.User{ID: userID}})
}

// EndUserSession meldt één sessie van een ander account af (backlog 347).
// Het account blijft werken. Geeft false als de sessie niet (meer) bestaat.
func (s *Service) EndUserSession(ctx context.Context, actor Principal, userID uuid.UUID, id []byte) (bool, error) {
	if string(id) == string(actor.SessionID) {
		return false, ValidationError{Msg: "dit is je huidige sessie; gebruik Uitloggen"}
	}
	n, err := s.q.DeleteUserSession(ctx, store.DeleteUserSessionParams{UserID: userID, ID: id})
	if err != nil || n == 0 {
		return false, err
	}
	return true, s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(actor.User.ID), SubjectType: "user", SubjectID: userID.String(),
		Action: "auth.session_ended", Payload: map[string]any{"sessies": 1, "door_beheerder": true},
	})
}

// EndSession beëindigt één eigen sessie (niet de huidige: daarvoor is
// uitloggen). Geeft false als ze niet (meer) bestaat.
func (s *Service) EndSession(ctx context.Context, p Principal, id []byte) (bool, error) {
	if string(id) == string(p.SessionID) {
		return false, ValidationError{Msg: "dit is je huidige sessie; gebruik Uitloggen"}
	}
	n, err := s.q.DeleteUserSession(ctx, store.DeleteUserSessionParams{UserID: p.User.ID, ID: id})
	if err != nil || n == 0 {
		return false, err
	}
	return true, s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.session_ended", Payload: map[string]any{"sessies": 1},
	})
}

// EndOtherSessions beëindigt alle sessies van de gebruiker behalve de
// huidige, bv. na inloggen op een vreemde pc.
func (s *Service) EndOtherSessions(ctx context.Context, p Principal) (int64, error) {
	n, err := s.q.DeleteUserOtherSessions(ctx, store.DeleteUserOtherSessionsParams{UserID: p.User.ID, ID: p.SessionID})
	if err != nil {
		return n, err
	}
	if n += s.mem.dropOthers(p.User.ID, p.SessionID); n == 0 {
		return 0, nil
	}
	return n, s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.session_ended", Payload: map[string]any{"sessies": n, "andere": true},
	})
}

// ClearKnownIPs wist de gekende loginadressen van de gebruiker zelf (backlog
// 137). De volgende login geldt dan weer als eerste, zonder melding.
func (s *Service) ClearKnownIPs(ctx context.Context, p Principal) (int32, error) {
	n, err := s.q.ClearUserLoginIPs(ctx, p.User.ID)
	if err != nil || n == 0 {
		return n, err
	}
	return n, s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(p.User.ID), SubjectType: "user", SubjectID: p.User.ID.String(),
		Action: "auth.known_ips_cleared", Payload: map[string]any{"username": p.User.Username, "adressen": n},
	})
}

// totpSealPrefix marks a TOTP secret sealed with the master key:
// "cfbox1:<key id>:<base64 of the sealed secret>".
const totpSealPrefix = "cfbox1:"

// SetBox lets the service seal TOTP secrets with the master key (security
// review CF-12). Without a box they stay as they are.
func (s *Service) SetBox(b *secrets.Box) { s.box = b }

func totpAAD(user uuid.UUID) []byte { return []byte("totp:" + user.String()) }

// sealTOTP is the stored form of a TOTP secret: sealed when there is a box.
func (s *Service) sealTOTP(user uuid.UUID, secret string) string {
	if s.box == nil {
		return secret
	}
	return totpSealPrefix + s.box.KeyID + ":" + base64.StdEncoding.EncodeToString(s.box.Seal([]byte(secret), totpAAD(user)))
}

// openTOTP gives the secret back from its stored form; a plain (older)
// value passes unchanged.
func (s *Service) openTOTP(user uuid.UUID, stored string) (string, error) {
	rest, ok := strings.CutPrefix(stored, totpSealPrefix)
	if !ok {
		return stored, nil
	}
	if s.box == nil {
		return "", errors.New("het TOTP-geheim is versleuteld, maar de server heeft geen masterkey (CF_MASTER_KEY)")
	}
	keyID, b64, ok := strings.Cut(rest, ":")
	if !ok {
		return "", errors.New("TOTP-geheim is beschadigd")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", errors.New("TOTP-geheim is beschadigd")
	}
	out, err := s.box.Open(raw, totpAAD(user), keyID)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// SealTOTPSecrets seals the TOTP secrets that are still stored plainly,
// once at start-up when a master key is present (security review CF-12).
func (s *Service) SealTOTPSecrets(ctx context.Context) (int, error) {
	if s.box == nil {
		return 0, nil
	}
	rows, err := s.q.ListPlainTOTPSecrets(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if r.TotpSecret == nil {
			continue
		}
		c, err := s.q.ReplaceTOTPSecret(ctx, store.ReplaceTOTPSecretParams{ID: r.ID, Plain: *r.TotpSecret, Sealed: s.sealTOTP(r.ID, *r.TotpSecret)})
		if err != nil {
			return n, err
		}
		n += int(c)
	}
	return n, nil
}
