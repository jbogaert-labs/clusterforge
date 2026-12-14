package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// SetBreakGlassByCLI (backlog 338) zet of haalt break-glass van een account
// zonder de webinterface: de noodweg als niemand meer als beheerder in de
// GUI kan. Dezelfde regels als in de GUI: alleen een beheerder die niet aan
// Authentik gekoppeld is.
func (s *Service) SetBreakGlassByCLI(ctx context.Context, username string, on bool) (store.User, error) {
	user, err := s.q.GetUserByUsername(ctx, strings.TrimSpace(username))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, ErrUnknownUser
	}
	if err != nil {
		return store.User{}, err
	}
	if user.BreakGlass == on {
		return user, nil
	}
	if on && user.Role != store.UserRoleAdmin {
		return store.User{}, ValidationError{Msg: user.Username + " is geen beheerder; een break-glass-account is altijd beheerder"}
	}
	if on && user.OidcSubject != nil {
		return store.User{}, ValidationError{Msg: user.Username + " is aan Authentik gekoppeld; een break-glass-account is altijd lokaal"}
	}
	if err := s.q.SetUserBreakGlass(ctx, store.SetUserBreakGlassParams{ID: user.ID, BreakGlass: on}); err != nil {
		return store.User{}, err
	}
	_ = s.ev.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "user", SubjectID: user.ID.String(),
		Action: "user.break_glass_changed", Payload: map[string]any{"username": user.Username, "break_glass": on, "via": "cli"},
	})
	user.BreakGlass = on
	return user, nil
}
