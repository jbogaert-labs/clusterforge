// Package branding is the house style of an installation: an accent colour,
// a logo and a background image. An administrator sets it under Settings and
// it applies to everyone, on the sign-in page too. Without any choice
// ClusterForge looks as it always did.
//
// Everything is kept in the database, so every node of a ClusterForge
// cluster shows the same and a backup includes it. Uploads are PNG, JPEG or
// WebP, recognised by their first bytes; SVG is refused because it can carry
// script.
package branding

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Part is an image of the house style.
type Part string

const (
	Logo       Part = "logo"
	Background Part = "background"
)

// MaxSize is the largest upload per part.
var MaxSize = map[Part]int{Logo: 1 << 20, Background: 5 << 20}

// ValidationError is a mistake in what the administrator sent.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// View is what every browser gets, signed in or not.
type View struct {
	Accent       *string  `json:"accent"`
	Palette      *Palette `json:"palette"`
	Logo         bool     `json:"logo"`
	Background   bool     `json:"background"`
	BackgroundOn bool     `json:"background_on"`
	// Version changes with every change, for the image addresses.
	Version   string     `json:"version"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// Service reads and writes the house style.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, log: log}
}

// Get gives the house style; without a row the default.
func (s *Service) Get(ctx context.Context) (View, error) {
	var v View
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT accent, logo IS NOT NULL, background IS NOT NULL, background_on, updated_at
		FROM branding WHERE id`).Scan(&v.Accent, &v.Logo, &v.Background, &v.BackgroundOn, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return View{Version: "0"}, nil
	}
	if err != nil {
		return v, err
	}
	v.UpdatedAt = &at
	v.Version = strconv.FormatInt(at.UnixMilli(), 36)
	if v.Accent != nil {
		p, err := NewPalette(*v.Accent)
		if err != nil {
			return v, err
		}
		v.Palette = &p
	}
	// A background that is switched off is not shown, but stays stored.
	return v, nil
}

// Image gives an uploaded image and its content type; ok is false without one.
func (s *Service) Image(ctx context.Context, part Part) (data []byte, contentType string, at time.Time, ok bool, err error) {
	col, typ, err := columns(part)
	if err != nil {
		return nil, "", at, false, err
	}
	var ct *string
	err = s.pool.QueryRow(ctx, `SELECT `+col+`, `+typ+`, updated_at FROM branding WHERE id`).Scan(&data, &ct, &at)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (data == nil || ct == nil)) {
		return nil, "", at, false, nil
	}
	if err != nil {
		return nil, "", at, false, err
	}
	return data, *ct, at, true, nil
}

// Settings are the accent colour and the background switch. An empty accent
// is the default colour.
type Settings struct {
	Accent       string `json:"accent"`
	BackgroundOn bool   `json:"background_on"`
}

// Save sets the accent colour and the background switch.
func (s *Service) Save(ctx context.Context, actor events.Actor, by *uuid.UUID, in Settings) (View, error) {
	var accent *string
	if in.Accent != "" {
		a, err := NormalizeAccent(in.Accent)
		if err != nil {
			return View{}, err
		}
		accent = &a
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO branding (id, accent, background_on, updated_by, updated_at)
		VALUES (true, $1, $2, $3, now())
		ON CONFLICT (id) DO UPDATE SET accent = $1, background_on = $2, updated_by = $3, updated_at = now()`,
		accent, in.BackgroundOn, by); err != nil {
		return View{}, err
	}
	s.event(ctx, actor, map[string]any{"what": "settings", "accent": in.Accent, "background_on": in.BackgroundOn})
	return s.Get(ctx)
}

// SetImage stores an upload after checking its type and size. A new
// background is switched on at once.
func (s *Service) SetImage(ctx context.Context, actor events.Actor, by *uuid.UUID, part Part, data []byte) (View, error) {
	col, typ, err := columns(part)
	if err != nil {
		return View{}, err
	}
	ct, err := Sniff(part, data)
	if err != nil {
		return View{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO branding (id, `+col+`, `+typ+`, background_on, updated_by, updated_at)
		VALUES (true, $1, $2, $3, $4, now())
		ON CONFLICT (id) DO UPDATE SET `+col+` = $1, `+typ+` = $2, background_on = branding.background_on OR $3,
			updated_by = $4, updated_at = now()`,
		data, ct, part == Background, by); err != nil {
		return View{}, err
	}
	s.event(ctx, actor, map[string]any{"what": string(part), "type": ct, "bytes": len(data)})
	return s.Get(ctx)
}

// Reset puts one part back to the default: "accent", "logo" or
// "background". Removing the background also switches it off.
func (s *Service) Reset(ctx context.Context, actor events.Actor, by *uuid.UUID, what string) (View, error) {
	var set string
	switch what {
	case "accent":
		set = "accent = NULL"
	case string(Logo):
		set = "logo = NULL, logo_type = NULL"
	case string(Background):
		set = "background = NULL, background_type = NULL, background_on = false"
	default:
		return View{}, &ValidationError{fmt.Sprintf("onbekend onderdeel %q", what)}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE branding SET `+set+`, updated_by = $1, updated_at = now() WHERE id`, by); err != nil {
		return View{}, err
	}
	s.event(ctx, actor, map[string]any{"what": what, "reset": true})
	return s.Get(ctx)
}

func columns(part Part) (string, string, error) {
	switch part {
	case Logo:
		return "logo", "logo_type", nil
	case Background:
		return "background", "background_type", nil
	}
	return "", "", &ValidationError{fmt.Sprintf("onbekend onderdeel %q", part)}
}

// Sniff checks an upload by its first bytes and gives its content type. Only
// PNG, JPEG and WebP pass; everything else, SVG included, is refused.
func Sniff(part Part, data []byte) (string, error) {
	max, ok := MaxSize[part]
	if !ok {
		return "", &ValidationError{fmt.Sprintf("onbekend onderdeel %q", part)}
	}
	if len(data) == 0 {
		return "", &ValidationError{"leeg bestand"}
	}
	if len(data) > max {
		return "", &ValidationError{fmt.Sprintf("bestand te groot: hoogstens %d MB", max>>20)}
	}
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg", nil
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp", nil
	}
	return "", &ValidationError{"alleen PNG, JPEG of WebP (geen SVG)"}
}

func (s *Service) event(ctx context.Context, actor events.Actor, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(context.WithoutCancel(ctx), nil, events.Event{
		Actor: actor, SubjectType: "server", SubjectID: "clusterforge", Action: "branding.changed", Payload: payload,
	}); err != nil {
		s.log.Warn("writing the audit log failed", "err", err)
	}
}
