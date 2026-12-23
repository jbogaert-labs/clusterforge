package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/Jonasz1996/clusterforge/migrations"
)

var (
	// migrateLockTimeout is how long a migration waits for a table that is
	// in use. An ALTER TABLE that waits also holds up every new query on
	// that table, so it steps aside and tries again.
	migrateLockTimeout = 5 * time.Second
	// migrateLockRetry is the first pause between two attempts; it doubles
	// up to migrateLockRetryMax.
	migrateLockRetry    = 2 * time.Second
	migrateLockRetryMax = 15 * time.Second
	// migrateLockGiveUp is how long the attempts go on.
	migrateLockGiveUp = 10 * time.Minute
)

// migrateSessionSeconds is how long a server waits while another one runs
// the migrations.
const migrateSessionSeconds = 3600

// Migrate brings the schema to the latest version. Servers that start
// together do it one after the other: the second waits and then finds
// nothing left to do.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	wait, giveUp := migrateLockRetry, time.Now().Add(migrateLockGiveUp)
	for {
		err := migrate(ctx, pool)
		if err == nil || !isLockTimeout(err) || time.Now().After(giveUp) {
			return err
		}
		slog.WarnContext(ctx, "a migration waits for a table that is in use; trying again", "over", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait = min(wait*2, migrateLockRetryMax)
	}
}

// isLockTimeout says whether err is a statement that gave up waiting for a
// lock (SQLSTATE 55P03).
func isLockTimeout(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "55P03"
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	// Own connections, so the settings below never end up in the pool.
	lockTimeout := migrateLockTimeout
	set := func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, fmt.Sprintf(`SET lock_timeout = %d`, lockTimeout.Milliseconds()))
		return err
	}
	db := stdlib.OpenDB(*pool.Config().ConnConfig, stdlib.OptionResetSession(set),
		stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
			// The lock against a second server lives as long as this
			// connection: PostgreSQL must notice within a minute when the
			// host of this server is gone, not after two hours.
			if _, err := c.Exec(ctx, `SET tcp_keepalives_idle = 30; SET tcp_keepalives_interval = 10; SET tcp_keepalives_count = 3`); err != nil {
				return err
			}
			return set(ctx, c)
		}))
	defer func() { _ = db.Close() }()

	provider, err := newMigrator(db)
	if err != nil {
		return err
	}
	// Building an index CONCURRENTLY waits for every open transaction but
	// blocks nobody, and giving up leaves an invalid index behind. So
	// migrations without a transaction wait without a limit: apply the
	// pending ones in runs of the same kind.
	for {
		st, err := provider.Status(ctx)
		if err != nil {
			return fmt.Errorf("reading the migrations: %w", err)
		}
		var last int64
		var noTx bool
		for _, m := range st {
			if m.State != goose.StatePending {
				continue
			}
			kind, err := withoutTransaction(m.Source.Path)
			if err != nil {
				return err
			}
			if last != 0 && kind != noTx {
				break
			}
			last, noTx = m.Source.Version, kind
		}
		if last == 0 {
			return nil
		}
		lockTimeout = migrateLockTimeout
		if noTx {
			lockTimeout = 0
		}
		if _, err := provider.UpTo(ctx, last); err != nil {
			return fmt.Errorf("running the migrations: %w", err)
		}
	}
}

func newMigrator(db *sql.DB) (*goose.Provider, error) {
	// Try-locks every second: a blocking lock would keep a snapshot open
	// that CREATE INDEX CONCURRENTLY of the other server waits for.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, migrateSessionSeconds))
	if err != nil {
		return nil, err
	}
	// Migrations of parallel work can land out of order: a database that
	// already has a higher number still gets the lower one.
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithAllowOutofOrder(true), goose.WithSessionLocker(locker))
	if err != nil {
		return nil, fmt.Errorf("loading the migrations: %w", err)
	}
	return p, nil
}

func withoutTransaction(path string) (bool, error) {
	b, err := fs.ReadFile(migrations.FS, path)
	if err != nil {
		return false, err
	}
	return strings.Contains(string(b), "-- +goose NO TRANSACTION"), nil
}
