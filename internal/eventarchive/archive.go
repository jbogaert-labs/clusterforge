// Package eventarchive houdt het logboek klein zonder iets weg te gooien:
// maanden ouder dan de bewaartermijn gaan gecomprimeerd (gzip, één event per
// regel als JSON) naar events_archive en verdwijnen uit events. Het archief
// zit in dezelfde database, dus ook in elke back-up van ClusterForge, en is
// per maand te downloaden. Standaard staat het uit.
package eventarchive

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Grenzen van de bewaartermijn in maanden; 0 is uit. De database weigert
// zelf alles wat jonger is dan MinMonths.
const (
	MinMonths = 12
	MaxMonths = 120
)

// lockKey is het advisory lock: met twee servers archiveert er één.
const lockKey = 0x63666172 // "cfar"

// keep zijn events die nooit uit het logboek gaan: het logboek haalt er de
// naam van verwijderde clusters en nodes uit.
var keep = []string{"cluster.deleted", "node.deleted"}

// Settings is de instelling met wat er al in het archief zit.
type Settings struct {
	KeepMonths int
	UpdatedAt  time.Time
	Months     []Month
	// Oldest is het oudste event dat nog in het logboek staat.
	Oldest *time.Time
	Events int64
}

// Month is één gearchiveerde maand.
type Month struct {
	Month     time.Time
	FirstID   int64
	LastID    int64
	Rows      int
	Bytes     int
	SHA256    string
	CreatedAt time.Time
}

type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	// Every is hoe vaak de lus kijkt.
	Every time.Duration
	// Now is de klok, voor tests.
	Now func() time.Time
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, log: log, Every: 6 * time.Hour, Now: time.Now}
}

// ErrMonths is een bewaartermijn buiten de grenzen.
var ErrMonths = fmt.Errorf("bewaartermijn moet 0 (uit) of tussen %d en %d maanden zijn", MinMonths, MaxMonths)

// ErrNotFound is een maand die niet in het archief zit.
var ErrNotFound = errors.New("die maand zit niet in het archief")

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	if err := s.pool.QueryRow(ctx, `SELECT keep_months, updated_at FROM events_archive_settings WHERE id = 1`).
		Scan(&st.KeepMonths, &st.UpdatedAt); err != nil {
		return st, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT min(ts), count(*) FROM events`).Scan(&st.Oldest, &st.Events); err != nil {
		return st, err
	}
	rows, err := s.pool.Query(ctx, `SELECT month, first_id, last_id, rows, bytes, sha256, created_at
		FROM events_archive ORDER BY month DESC`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Month
		if err := rows.Scan(&m.Month, &m.FirstID, &m.LastID, &m.Rows, &m.Bytes, &m.SHA256, &m.CreatedAt); err != nil {
			return st, err
		}
		st.Months = append(st.Months, m)
	}
	return st, rows.Err()
}

// Update zet de bewaartermijn.
func (s *Service) Update(ctx context.Context, user uuid.UUID, months int) (Settings, error) {
	if months != 0 && (months < MinMonths || months > MaxMonths) {
		return Settings{}, ErrMonths
	}
	var old int
	if err := s.pool.QueryRow(ctx, `SELECT keep_months FROM events_archive_settings WHERE id = 1`).Scan(&old); err != nil {
		return Settings{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE events_archive_settings SET keep_months = $1, updated_at = now(), updated_by = $2 WHERE id = 1`,
		months, user); err != nil {
		return Settings{}, err
	}
	if old != months {
		if err := s.ev.Write(ctx, nil, events.Event{Actor: events.User(user), SubjectType: "settings", SubjectID: "events_archive",
			Action: "audit.archive_changed", Payload: map[string]any{"keep_months": months, "was": old}}); err != nil {
			return Settings{}, err
		}
	}
	return s.Settings(ctx)
}

// Download geeft de gecomprimeerde maand (gzip, JSON per regel).
func (s *Service) Download(ctx context.Context, month time.Time) ([]byte, Month, error) {
	var m Month
	var data []byte
	err := s.pool.QueryRow(ctx, `SELECT month, first_id, last_id, rows, bytes, sha256, created_at, data
		FROM events_archive WHERE month = $1`, monthStart(month)).
		Scan(&m.Month, &m.FirstID, &m.LastID, &m.Rows, &m.Bytes, &m.SHA256, &m.CreatedAt, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, m, ErrNotFound
	}
	return data, m, err
}

func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(s.Every)
	defer t.Stop()
	for {
		if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("audit log archive: round failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick archiveert hoogstens enkele maanden per ronde, oudste eerst, en
// geeft terug hoeveel.
func (s *Service) Tick(ctx context.Context) (int, error) {
	var keepMonths int
	if err := s.pool.QueryRow(ctx, `SELECT keep_months FROM events_archive_settings WHERE id = 1`).Scan(&keepMonths); err != nil {
		return 0, err
	}
	if keepMonths == 0 {
		return 0, nil
	}
	cutoff := Cutoff(s.Now(), keepMonths)
	done := 0
	for range 3 {
		ok, err := s.archiveOldest(ctx, cutoff)
		if err != nil || !ok {
			return done, err
		}
		done++
	}
	return done, nil
}

// Cutoff is het begin van de eerste maand die blijft staan: alles ervoor
// mag naar het archief. Maanden in UTC, net als de database.
func Cutoff(now time.Time, keepMonths int) time.Time {
	return monthStart(now).AddDate(0, -keepMonths, 0)
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

type line struct {
	ID          int64           `json:"id"`
	TS          time.Time       `json:"ts"`
	ActorType   string          `json:"actor_type"`
	ActorID     string          `json:"actor_id"`
	SubjectType string          `json:"subject_type"`
	SubjectID   string          `json:"subject_id"`
	ClusterID   *uuid.UUID      `json:"cluster_id,omitempty"`
	Action      string          `json:"action"`
	Payload     json.RawMessage `json:"payload"`
}

// archiveOldest zet de oudste maand voor cutoff in het archief, in één
// transactie: lukt iets niet, dan blijft alles in het logboek.
func (s *Service) archiveOldest(ctx context.Context, cutoff time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var got bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, lockKey).Scan(&got); err != nil || !got {
		return false, err
	}
	var oldest *time.Time
	if err := tx.QueryRow(ctx, `SELECT min(ts) FROM events WHERE ts < $1 AND action <> ALL($2)`, cutoff, keep).Scan(&oldest); err != nil {
		return false, err
	}
	if oldest == nil {
		return false, nil
	}
	from := monthStart(*oldest)
	to := from.AddDate(0, 1, 0)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events_archive WHERE month = $1)`, from).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		// Kan alleen als iemand de vlag met de hand zette; niet raden.
		return false, fmt.Errorf("maand %s staat al in het archief maar nog in het logboek", from.Format("2006-01"))
	}
	rows, err := tx.Query(ctx, `SELECT id, ts, actor_type::text, actor_id, subject_type, subject_id, cluster_id, action, payload
		FROM events WHERE ts >= $1 AND ts < $2 AND action <> ALL($3) ORDER BY id`, from, to, keep)
	if err != nil {
		return false, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	enc := json.NewEncoder(zw)
	var first, last int64
	n := 0
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.ID, &l.TS, &l.ActorType, &l.ActorID, &l.SubjectType, &l.SubjectID, &l.ClusterID, &l.Action, &l.Payload); err != nil {
			rows.Close()
			return false, err
		}
		if n == 0 {
			first = l.ID
		}
		last = l.ID
		n++
		if err := enc.Encode(l); err != nil {
			rows.Close()
			return false, err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	if err := zw.Close(); err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	sum := sha256.Sum256(buf.Bytes())
	if _, err := tx.Exec(ctx, `INSERT INTO events_archive (month, first_id, last_id, rows, bytes, sha256, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, from, first, last, n, buf.Len(), hex.EncodeToString(sum[:]), buf.Bytes()); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL cf.events_archive = 'on'`); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM events WHERE ts >= $1 AND ts < $2 AND id BETWEEN $3 AND $4 AND action <> ALL($5)`,
		from, to, first, last, keep)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() != int64(n) {
		return false, fmt.Errorf("maand %s: %d regels gearchiveerd maar %d verwijderd", from.Format("2006-01"), n, tag.RowsAffected())
	}
	if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "settings", SubjectID: "events_archive",
		Action: "audit.archived", Payload: map[string]any{"month": from.Format("2006-01"), "rows": n, "bytes": buf.Len()}}); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	s.log.Info("logboek: maand gearchiveerd", "month", from.Format("2006-01"), "rules", n, "bytes", buf.Len())
	return true, nil
}
