package store

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IsReadOnly zegt of err komt van een database die alleen lezen toelaat
// (SQLSTATE 25006: een replica, of default_transaction_read_only).
func IsReadOnly(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "25006"
}

// ReadOnlyMonitor houdt bij of de database alleen lezen toelaat (HA 6/12,
// punt 2). In het eigen cluster wijst CF_DATABASE_URL eerst naar het VIP
// van de primary en daarna naar PostgreSQL op de eigen node. Valt de
// meerderheid van het cluster weg, dan zet Patroni de primary terug naar
// alleen lezen en verdwijnt het VIP: de server leest dan uit de eigen
// replica en weigert wijzigingen. Komt de primary terug, dan gooit de
// monitor de verbindingen weg zodat nieuwe naar de primary gaan, en draait
// OnWritable (bv. migraties die bij de start niet konden).
type ReadOnlyMonitor struct {
	pool  *pgxpool.Pool
	log   *slog.Logger
	ro    atomic.Bool
	since atomic.Int64

	mu         sync.Mutex
	onWritable []func(context.Context)

	// probe opent een nieuwe verbinding en zegt of die kan schrijven; de
	// tests vervangen hem.
	probe func(ctx context.Context) (bool, error)
}

// NewReadOnlyMonitor maakt een monitor voor pool.
func NewReadOnlyMonitor(pool *pgxpool.Pool, log *slog.Logger) *ReadOnlyMonitor {
	m := &ReadOnlyMonitor{pool: pool, log: log}
	m.probe = m.probeFresh
	return m
}

// ReadOnly zegt of de database nu alleen lezen toelaat. Zonder monitor:
// nee.
func (m *ReadOnlyMonitor) ReadOnly() bool { return m != nil && m.ro.Load() }

// Since is sinds wanneer de database alleen lezen toelaat (nul als ze kan
// schrijven).
func (m *ReadOnlyMonitor) Since() time.Time {
	if m == nil || !m.ro.Load() {
		return time.Time{}
	}
	return time.Unix(m.since.Load(), 0)
}

// OnWritable laat f draaien telkens de database weer kan schrijven.
func (m *ReadOnlyMonitor) OnWritable(f func(context.Context)) {
	m.mu.Lock()
	m.onWritable = append(m.onWritable, f)
	m.mu.Unlock()
}

// MarkReadOnly zet de monitor op alleen lezen, bv. na een fout 25006 bij
// een schrijfactie, zonder op de volgende controle te wachten.
func (m *ReadOnlyMonitor) MarkReadOnly() {
	if m != nil && !m.ro.Swap(true) {
		m.since.Store(time.Now().Unix())
		m.log.Warn("database is read-only: ClusterForge refuses changes until the primary is back")
	}
}

// writableSince is when the pool last saw a connection to a database that can
// write. A connection that was opened before that and only reads hangs on
// the replica of a takeover that is over.
type writableSince struct{ at atomic.Int64 }

func (w *writableSince) mark() { w.at.Store(time.Now().UnixNano()) }

// readOnlyConn is the key in the custom data of a connection for when it was
// opened, when it only reads.
const readOnlyConn = "cf.read_only_since"

// watchReadOnly notes for every new connection whether it can write, and
// drops one that cannot as soon as another one can: the pool then opens a
// new connection, first to the address of the primary. Without this, part of
// the pool kept reading old data from the replica after a takeover.
func watchReadOnly(cfg *pgxpool.Config) {
	w := &writableSince{}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		var ro bool
		if err := c.QueryRow(ctx, readOnlyQuery).Scan(&ro); err != nil {
			return err
		}
		if ro {
			c.PgConn().CustomData()[readOnlyConn] = time.Now().UnixNano()
		} else {
			w.mark()
		}
		return nil
	}
	cfg.PrepareConn = func(_ context.Context, c *pgx.Conn) (bool, error) {
		opened, ro := c.PgConn().CustomData()[readOnlyConn].(int64)
		return !ro || w.at.Load() <= opened, nil
	}
}

const readOnlyQuery = `SELECT pg_is_in_recovery() OR current_setting('transaction_read_only') = 'on'`

// Check kijkt nu of de database kan schrijven en past de stand aan.
func (m *ReadOnlyMonitor) Check(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var ro bool
	if err := m.pool.QueryRow(ctx, readOnlyQuery).Scan(&ro); err != nil {
		// Geen antwoord: niets veranderen; de health zegt dat de database
		// onbereikbaar is.
		return
	}
	if ro {
		// Misschien is de primary al terug en hangen de verbindingen nog
		// aan de replica: een nieuwe verbinding proberen.
		if ok, err := m.probe(ctx); err == nil && ok {
			m.pool.Reset()
			if err := m.pool.QueryRow(ctx, readOnlyQuery).Scan(&ro); err != nil {
				return
			}
		}
	}
	if ro {
		m.MarkReadOnly()
		return
	}
	if m.ro.Swap(false) {
		m.log.Info("database can write again: ClusterForge accepts changes again", "na", time.Since(time.Unix(m.since.Load(), 0)).Round(time.Second).String())
		m.mu.Lock()
		fs := append([]func(context.Context){}, m.onWritable...)
		m.mu.Unlock()
		// The callbacks get the context of the caller, not the 5 seconds
		// of this check: a migration can take longer.
		for _, f := range fs {
			f(parent)
		}
	}
}

// probeFresh opent een nieuwe verbinding met de instellingen van de pool,
// alleen naar het eerste adres (het VIP van de primary), en zegt of ze kan
// schrijven.
func (m *ReadOnlyMonitor) probeFresh(ctx context.Context) (bool, error) {
	cfg := m.pool.Config().ConnConfig.Copy()
	cfg.Fallbacks = nil
	cfg.ValidateConnect = nil
	cfg.ConnectTimeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.Close(context.Background()) }()
	var ro bool
	if err := c.QueryRow(ctx, readOnlyQuery).Scan(&ro); err != nil {
		return false, err
	}
	return !ro, nil
}

// Run controleert elke interval tot ctx afloopt.
func (m *ReadOnlyMonitor) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.Check(ctx)
		}
	}
}
