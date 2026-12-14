// Package locale houdt de taal bij (meertaligheid, Jonas 13/12): de
// standaardtaal van de installatie en per gebruiker een eigen keuze. De
// teksten zelf staan in de vertaalbestanden van de webinterface
// (web/src/locales/<taal>.json); een taal erbij is een bestand erbij en
// een code in Available.
package locale

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Available zijn de talen met een vertaalbestand.
var Available = []string{"en", "nl"}

// Fallback is de taal zonder instelling: Engels voor een nieuwe
// installatie (publieke release). Een bestaande installatie kreeg bij de
// migratie Nederlands.
const Fallback = "en"

// ErrUnknown: geen vertaalbestand voor die taal.
var ErrUnknown = errors.New("onbekende taal")

// Valid zegt of l een beschikbare taal is.
func Valid(l string) bool { return slices.Contains(Available, l) }

// Service leest en bewaart.
type Service struct {
	pool     *pgxpool.Pool
	watching atomic.Bool
}

// NewService maakt de dienst.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Default is de standaardtaal: de instelling, anders CF_DEFAULT_LANGUAGE,
// anders Engels.
func (s *Service) Default(ctx context.Context) string {
	var l string
	err := s.pool.QueryRow(ctx, "SELECT default_locale FROM locale_settings WHERE id").Scan(&l)
	if err == nil && Valid(l) {
		s.publish(l)
		return l
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && s.watching.Load() {
		// De database even niet bereikbaar: de laatst gekende taal.
		if l, ok := serverLang.Load().(string); ok && l != "" {
			return l
		}
	}
	if env := os.Getenv("CF_DEFAULT_LANGUAGE"); Valid(env) {
		s.publish(env)
		return env
	}
	s.publish(Fallback)
	return Fallback
}

// publish zet de taal van de server (Server), maar alleen voor de service
// die Watch draait: zo verandert een test of een losse lezing de taal van
// meldingen niet.
func (s *Service) publish(l string) {
	if s.watching.Load() {
		setServer(l)
	}
}

// Watch leest de standaardtaal meteen en daarna elke minuut, voor de
// meldingen en e-mails van de server (Server). Loopt tot ctx stopt.
func (s *Service) Watch(ctx context.Context) {
	s.watching.Store(true)
	for {
		s.Default(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// SetDefault bewaart de standaardtaal.
func (s *Service) SetDefault(ctx context.Context, l string) error {
	if !Valid(l) {
		return ErrUnknown
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO locale_settings (id, default_locale) VALUES (true, $1)
		ON CONFLICT (id) DO UPDATE SET default_locale = $1, updated_at = now()`, l)
	if err == nil {
		s.publish(l)
	}
	return err
}

// User is de eigen taal van een gebruiker, of "" voor de standaard.
func (s *Service) User(ctx context.Context, id uuid.UUID) (string, error) {
	var l *string
	err := s.pool.QueryRow(ctx, "SELECT locale FROM user_prefs WHERE user_id = $1", id).Scan(&l)
	if errors.Is(err, pgx.ErrNoRows) || l == nil {
		return "", nil
	}
	return *l, err
}

// SetUser bewaart de eigen taal; "" is terug naar de standaard.
func (s *Service) SetUser(ctx context.Context, id uuid.UUID, l string) error {
	if l != "" && !Valid(l) {
		return ErrUnknown
	}
	var v *string
	if l != "" {
		v = &l
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO user_prefs (user_id, locale) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET locale = $2, updated_at = now()`, id, v)
	return err
}
