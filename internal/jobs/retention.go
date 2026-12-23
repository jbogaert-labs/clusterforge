package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Retention removes finished tasks after a number of days, so the database
// does not grow without end. Queued and running tasks are never removed.
type Retention struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	now  func() time.Time
}

// RetentionBatch is how many tasks one statement removes; a round goes on
// until nothing is left, with a short pause between batches.
const RetentionBatch = 2000

// ErrKeepDays: a number of days outside the allowed range.
var ErrKeepDays = errors.New("bewaar taken 0 (altijd) of tussen 7 en 3650 dagen")

// RetentionSettings is the setting and the last round.
type RetentionSettings struct {
	KeepDays    int        `json:"keep_days"`
	StartAfter  time.Time  `json:"start_after"`
	LastRunAt   *time.Time `json:"last_run_at"`
	LastRemoved int64      `json:"last_removed"`
	// Due is how many finished tasks the next round would remove.
	Due int64 `json:"due"`
}

// TableSize is one of the largest tables.
type TableSize struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Rows  int64  `json:"rows"`
}

// Storage is the size of the database and its largest tables.
type Storage struct {
	DatabaseBytes int64             `json:"database_bytes"`
	Tables        []TableSize       `json:"tables"`
	Jobs          RetentionSettings `json:"jobs"`
}

func NewRetention(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Retention {
	return &Retention{pool: pool, ev: ev, log: log, now: time.Now}
}

func (r *Retention) settings(ctx context.Context) (RetentionSettings, error) {
	var st RetentionSettings
	err := r.pool.QueryRow(ctx, `SELECT keep_days, start_after, last_run_at, last_removed FROM job_retention_settings WHERE id = 1`).
		Scan(&st.KeepDays, &st.StartAfter, &st.LastRunAt, &st.LastRemoved)
	if err != nil {
		return st, err
	}
	if st.KeepDays > 0 {
		err = r.pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE status IN ('succeeded', 'failed', 'canceled')
			AND finished_at < $1`, r.now().AddDate(0, 0, -st.KeepDays)).Scan(&st.Due)
	}
	return st, err
}

// Storage reads the sizes and the setting.
func (r *Retention) Storage(ctx context.Context) (Storage, error) {
	var out Storage
	if err := r.pool.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&out.DatabaseBytes); err != nil {
		return out, err
	}
	rows, err := r.pool.Query(ctx, `SELECT c.relname, pg_total_relation_size(c.oid), greatest(c.reltuples, 0)::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p') AND n.nspname = current_schema()
		ORDER BY 2 DESC LIMIT 8`)
	if err != nil {
		return out, err
	}
	out.Tables, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (TableSize, error) {
		var t TableSize
		return t, row.Scan(&t.Name, &t.Bytes, &t.Rows)
	})
	if err != nil {
		return out, err
	}
	out.Jobs, err = r.settings(ctx)
	return out, err
}

// SetKeepDays changes the setting; 0 keeps every task.
func (r *Retention) SetKeepDays(ctx context.Context, user uuid.UUID, days int) (Storage, error) {
	if days != 0 && (days < 7 || days > 3650) {
		return Storage{}, ErrKeepDays
	}
	var old int
	if err := r.pool.QueryRow(ctx, `SELECT keep_days FROM job_retention_settings WHERE id = 1`).Scan(&old); err != nil {
		return Storage{}, err
	}
	if old != days {
		if _, err := r.pool.Exec(ctx, `UPDATE job_retention_settings SET keep_days = $1, updated_at = now(), updated_by = $2 WHERE id = 1`,
			days, user); err != nil {
			return Storage{}, err
		}
		if err := r.ev.Write(ctx, nil, events.Event{Actor: events.User(user), SubjectType: "settings", SubjectID: "job_retention",
			Action: "jobs.retention_changed", Payload: map[string]any{"keep_days": days, "was": old}}); err != nil {
			return Storage{}, err
		}
	}
	return r.Storage(ctx)
}

// Loop runs a round every 6 hours.
func (r *Retention) Loop(ctx context.Context) {
	t := time.NewTimer(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := r.Tick(ctx); err != nil {
			r.log.Warn("removing old tasks", "err", err)
		} else if n > 0 {
			r.log.Info("old tasks removed", "count", n)
		}
		t.Reset(6 * time.Hour)
	}
}

// Tick removes finished tasks older than the setting, in batches. With two
// servers only one does it (advisory lock).
func (r *Retention) Tick(ctx context.Context) (int64, error) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('cf.job_retention'))`).Scan(&got); err != nil || !got {
		return 0, err
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('cf.job_retention'))`)
	}()
	var keep int
	var start time.Time
	if err := conn.QueryRow(ctx, `SELECT keep_days, start_after FROM job_retention_settings WHERE id = 1`).Scan(&keep, &start); err != nil {
		return 0, err
	}
	now := r.now()
	if keep == 0 || now.Before(start) {
		return 0, nil
	}
	cutoff := now.AddDate(0, 0, -keep)
	var total int64
	for {
		tag, err := conn.Exec(ctx, `DELETE FROM jobs WHERE id IN (SELECT id FROM jobs
			WHERE status IN ('succeeded', 'failed', 'canceled') AND finished_at < $1 LIMIT $2)`, cutoff, RetentionBatch)
		if err != nil {
			return total, fmt.Errorf("taken opruimen: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < RetentionBatch {
			break
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if _, err := conn.Exec(ctx, `UPDATE job_retention_settings SET last_run_at = $1, last_removed = $2 WHERE id = 1`, now, total); err != nil {
		return total, err
	}
	if total > 0 {
		if err := r.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "settings", SubjectID: "job_retention",
			Action: "jobs.cleaned", Payload: map[string]any{"removed": total, "keep_days": keep}}); err != nil {
			return total, err
		}
	}
	return total, nil
}
