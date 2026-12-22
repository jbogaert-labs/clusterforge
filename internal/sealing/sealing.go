// Package sealing keeps the secrets in the database sealed with the master
// key. A sealed value is text:
//
//	cfbox1:<key id>:<base64 of the sealed value>
//
// so it fits where the plain value was, in a text column or in JSON. A plain
// value from before is still read. Existing values are sealed by the sweeps,
// a day after the first start of this version: until then nothing is written
// sealed on an installation that already existed, so going back to the
// previous version keeps working for that day. A new installation seals from
// the first value.
package sealing

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/secrets"
)

// Prefix marks a sealed value.
const Prefix = "cfbox1:"

// Grace is how long an existing installation keeps writing plain values
// after the update.
const Grace = 24 * time.Hour

// startKey is the row in server_secrets that keeps when sealing starts; it
// is not a secret itself.
const startKey = "sealing_from"

// Sealer seals and opens values. A nil Sealer, or one without a master key,
// seals nothing and opens plain values only.
type Sealer struct {
	box *secrets.Box
	on  atomic.Bool

	mu     sync.Mutex
	sweeps []sweep
}

type sweep struct {
	name string
	fn   func(ctx context.Context) (int, error)
}

// New makes a sealer that seals right away; box may be nil.
func New(box *secrets.Box) *Sealer {
	s := &Sealer{box: box}
	s.on.Store(true)
	return s
}

// Sealed says whether v is a sealed value.
func Sealed(v string) bool { return strings.HasPrefix(v, Prefix) }

// Active says whether new values are sealed.
func (s *Sealer) Active() bool { return s != nil && s.box != nil && s.on.Load() }

// Seal gives the form to store. An empty or already sealed value stays as it
// is. aad binds the value to its place, as in secrets.Box.
func (s *Sealer) Seal(v, aad string) string {
	if !s.Active() || v == "" || Sealed(v) {
		return v
	}
	return Prefix + s.box.KeyID + ":" + base64.StdEncoding.EncodeToString(s.box.Seal([]byte(v), []byte(aad)))
}

// Open gives the value back; a plain value passes unchanged.
func (s *Sealer) Open(v, aad string) (string, error) {
	rest, ok := strings.CutPrefix(v, Prefix)
	if !ok {
		return v, nil
	}
	if s == nil || s.box == nil {
		return "", errors.New("het geheim is versleuteld, maar de server heeft geen masterkey (CF_MASTER_KEY)")
	}
	keyID, b64, _ := strings.Cut(rest, ":")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", errors.New("geheim is beschadigd")
	}
	out, err := s.box.Open(raw, []byte(aad), keyID)
	return string(out), err
}

// AddSweep adds what seals the plain values that are already stored; it
// gives how many it sealed.
func (s *Sealer) AddSweep(name string, fn func(ctx context.Context) (int, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweeps = append(s.sweeps, sweep{name, fn})
}

// Begin decides when sealing starts. Call it before anything else writes to
// server_secrets: an empty table means a new installation.
func (s *Sealer) Begin(ctx context.Context, pool *pgxpool.Pool) error {
	if s.box == nil {
		return nil
	}
	s.on.Store(false)
	from, err := s.from(ctx, pool)
	if err != nil {
		return err
	}
	s.on.Store(!time.Now().Before(from))
	return nil
}

func (s *Sealer) from(ctx context.Context, pool *pgxpool.Pool) (time.Time, error) {
	if _, err := pool.Exec(ctx, `INSERT INTO server_secrets (name, value)
		SELECT $1, convert_to(to_char((now() + CASE WHEN EXISTS (SELECT 1 FROM server_secrets) THEN $2::interval ELSE '0' END) AT TIME ZONE 'UTC',
			'YYYY-MM-DD"T"HH24:MI:SS"Z"'), 'UTF8')
		ON CONFLICT (name) DO NOTHING`, startKey, Grace.String()); err != nil {
		return time.Time{}, err
	}
	var v []byte
	if err := pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, startKey).Scan(&v); err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, string(v))
}

// Sweep seals what is still stored plainly, once sealing has started.
func (s *Sealer) Sweep(ctx context.Context, log *slog.Logger) {
	if !s.Active() {
		return
	}
	s.mu.Lock()
	sweeps := s.sweeps
	s.mu.Unlock()
	for _, w := range sweeps {
		n, err := w.fn(ctx)
		if err != nil && ctx.Err() == nil {
			log.Warn("geheimen in de database versleutelen", "what", w.name, "err", err)
		} else if n > 0 {
			log.Info("geheimen in de database versleuteld met de masterkey", "what", w.name, "count", n)
		}
	}
}

// Run starts sealing at the right moment and sweeps now and every hour, so
// that a value an older server wrote in between is sealed too.
func (s *Sealer) Run(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) {
	if s.box == nil {
		return
	}
	for {
		wait := time.Hour
		if !s.on.Load() {
			if from, err := s.from(ctx, pool); err != nil {
				log.Warn("begin van het versleutelen lezen", "err", err)
			} else if d := time.Until(from); d > 0 {
				wait = min(wait, d+time.Second)
			} else {
				s.on.Store(true)
			}
		}
		s.Sweep(ctx, log)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// ServerSecretAAD binds a value in server_secrets to its name.
func ServerSecretAAD(name string) string { return "server_secrets:" + name }

// SweepServerSecrets seals the named rows of server_secrets.
func (s *Sealer) SweepServerSecrets(pool *pgxpool.Pool, names ...string) func(ctx context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		n := 0
		for _, name := range names {
			var v []byte
			err := pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1 AND NOT starts_with(encode(value, 'escape'), $2)`, name, Prefix).Scan(&v)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return n, err
			}
			tag, err := pool.Exec(ctx, `UPDATE server_secrets SET value = $2 WHERE name = $1 AND value = $3`,
				name, []byte(s.Seal(string(v), ServerSecretAAD(name))), v)
			if err != nil {
				return n, err
			}
			n += int(tag.RowsAffected())
		}
		return n, nil
	}
}
