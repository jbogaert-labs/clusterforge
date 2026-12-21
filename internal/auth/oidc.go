package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// CreateOIDCUser maakt een account voor iemand die zich voor het eerst via
// Authentik aanmeldt. Het lokale wachtwoord is willekeurig en onbekend:
// lokaal inloggen kan pas na `clusterforge-server user reset`.
func (s *Service) CreateOIDCUser(ctx context.Context, username string, role store.UserRole, issuer, subject string) (store.User, error) {
	if !usernameRe.MatchString(username) {
		return store.User{}, ValidationError{"gebruikersnaam uit Authentik past niet: 2 tot 64 tekens, letters, cijfers, punt, streepje of underscore"}
	}
	pw, err := newToken()
	if err != nil {
		return store.User{}, err
	}
	hash, err := HashPassword(ctx, pw)
	if err != nil {
		return store.User{}, err
	}
	user, err := s.q.CreateOIDCUser(ctx, store.CreateOIDCUserParams{
		Username: username, PasswordHash: hash, Role: role, OidcIssuer: &issuer, OidcSubject: &subject,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return store.User{}, ErrUsernameTaken
	}
	if err != nil {
		return store.User{}, err
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "user", SubjectID: user.ID.String(),
		Action:  "user.created",
		Payload: map[string]any{"username": user.Username, "role": string(user.Role), "via": "authentik"},
	})
	return user, nil
}

// UnlinkOIDC haalt de koppeling met Authentik weg (backlog 288). Het
// lokale wachtwoord moet kloppen: zo kan wie ontkoppelt daarna zeker nog
// lokaal aanmelden (een account dat Authentik maakte, heeft een onbekend
// wachtwoord tot `clusterforge-server user reset`).
func (s *Service) UnlinkOIDC(ctx context.Context, p Principal, password string) error {
	user, err := s.q.GetUserByID(ctx, p.User.ID)
	if err != nil {
		return err
	}
	if user.OidcSubject == nil {
		return ValidationError{"dit account is niet aan Authentik gekoppeld"}
	}
	if err := s.reauth.allowed(user.ID, s.now()); err != nil {
		return err
	}
	ok, err := VerifyPassword(ctx, password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		s.reauthFailed(ctx, user, "oidc_unlink", "bad_password")
		return ErrInvalidCredentials
	}
	s.reauth.succeeded(user.ID)
	if err := s.q.LinkUserOIDC(ctx, store.LinkUserOIDCParams{ID: user.ID}); err != nil {
		return err
	}
	// Sessies via Authentik van dit account horen er niet meer bij.
	if err := s.q.DeleteUserSessionsExcept(ctx, store.DeleteUserSessionsExceptParams{UserID: user.ID, ID: p.SessionID}); err != nil {
		return err
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(user.ID), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "user.oidc_unlinked", Payload: map[string]any{"username": user.Username},
	})
}

// ErrUserNotFound: het account bestaat niet.
var ErrUserNotFound = errors.New("account niet gevonden")

// AdminUnlinkOIDC ontkoppelt een ander account van Authentik (backlog 293).
// De beheerder bevestigt met zijn eigen wachtwoord; het lokale wachtwoord en
// de 2FA van dat account blijven, zijn sessies worden beëindigd (behalve de
// huidige als het je eigen account is).
func (s *Service) AdminUnlinkOIDC(ctx context.Context, p Principal, target uuid.UUID, password string) error {
	admin, err := s.q.GetUserByID(ctx, p.User.ID)
	if err != nil {
		return err
	}
	if err := s.reauth.allowed(admin.ID, s.now()); err != nil {
		return err
	}
	ok, err := VerifyPassword(ctx, password, admin.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		s.reauthFailed(ctx, admin, "oidc_unlink_other", "bad_password")
		return ErrInvalidCredentials
	}
	s.reauth.succeeded(admin.ID)
	user, err := s.q.GetUserByID(ctx, target)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if user.OidcSubject == nil {
		return ValidationError{"dit account is niet aan Authentik gekoppeld"}
	}
	if err := s.q.LinkUserOIDC(ctx, store.LinkUserOIDCParams{ID: user.ID}); err != nil {
		return err
	}
	keep := []byte{} // niet nil: "id <> NULL" verwijdert niets
	if user.ID == admin.ID {
		keep = p.SessionID
	}
	if err := s.q.DeleteUserSessionsExcept(ctx, store.DeleteUserSessionsExceptParams{UserID: user.ID, ID: keep}); err != nil {
		return err
	}
	return s.ev.Write(ctx, nil, events.Event{
		Actor: events.User(admin.ID), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "user.oidc_unlinked", Payload: map[string]any{"username": user.Username, "by_admin": admin.Username},
	})
}

// ConfirmPassword checks the local password of the signed-in user before a
// sensitive step, with the same throttling and audit as unlinking. Linking
// an Authentik identity uses it (security review CF-09).
func (s *Service) ConfirmPassword(ctx context.Context, p Principal, password, action string) error {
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
		s.reauthFailed(ctx, user, action, "bad_password")
		return ErrInvalidCredentials
	}
	s.reauth.succeeded(user.ID)
	return nil
}
