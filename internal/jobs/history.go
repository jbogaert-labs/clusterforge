package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// ErrHistoryDays: a number of days outside the allowed range. The reports
// and overviews look back up to 90 days.
var ErrHistoryDays = errors.New("bewaar geschiedenis 0 (altijd) of tussen 90 en 3650 dagen")

// historyTable is a table with history that nothing else removes.
type historyTable struct {
	name string
	// key is the column that names a row.
	key string
	// at is when a row became history; NULL keeps it.
	at string
	// where is which rows are over; what is open or running stays.
	where string
	// newest are the columns for which the last row always stays, however
	// old: overviews and schedules read the state from it.
	newest string
}

// historyTables are the tables that grow with time. Tables with one row for
// each cluster, group or project (update_auto_runs, security_update_runs,
// docker_update_reports) are not here, and neither are the seals of the
// audit log: those have to stay to prove that nothing was changed.
var historyTables = []historyTable{
	// The runs of actions go along with their problem.
	{name: "mon_problems", key: "id", at: "resolved_at", where: "resolved_at IS NOT NULL"},
	{name: "mon_remedy_runs", key: "id", at: "finished_at", where: "status <> 'running'", newest: "remedy_id"},
	// The subjects go along with their incident.
	{name: "incidents", key: "id", at: "resolved_at", where: "status = 'resolved'"},
	{name: "security_scan_runs", key: "id", at: "finished_at", where: "status <> 'bezig'", newest: "scan_id, status"},
	{name: "security_findings", key: "id", at: "resolved_at", where: "status = 'opgelost'"},
	{name: "security_fix_runs", key: "id", at: "created_at", where: "true", newest: "node_id"},
	{name: "git_changes", key: "id", at: "updated_at", where: "status NOT IN ('pending', 'applying')", newest: "slug, status"},
	{name: "test_runs", key: "id", at: "finished_at",
		where:  "result IS NOT NULL AND restored IS DISTINCT FROM false AND NOT EXISTS (SELECT 1 FROM backup_sandboxes b WHERE b.run_id = t.id)",
		newest: "kind, cluster_id, node_id, test_id, scenario_id, result"},
	{name: "publish_changes", key: "id", at: "changed_at", where: "true", newest: "npm_host_id"},
	{name: "import_findings", key: "run_id", at: "received_at", where: "true"},
	{name: "seaweed_fsck_runs", key: "id", at: "finished_at", where: "state <> 'running'", newest: "cluster_id, state"},
}

// old selects the rows that are over since before $1.
func (h historyTable) old() string {
	if h.newest == "" {
		return fmt.Sprintf("SELECT t.%s AS key FROM %s t WHERE %s AND t.%s < $1", h.key, h.name, h.where, h.at)
	}
	return fmt.Sprintf(`SELECT key FROM (SELECT t.%[1]s AS key, t.%[2]s AS at,
			row_number() OVER (PARTITION BY %[3]s ORDER BY t.%[2]s DESC NULLS LAST, t.%[1]s) AS nr
		FROM %[4]s t WHERE %[5]s) x WHERE nr > 1 AND at < $1`, h.key, h.at, h.newest, h.name, h.where)
}

func (r *Retention) historySettings(ctx context.Context) (RetentionSettings, error) {
	var st RetentionSettings
	err := r.pool.QueryRow(ctx, `SELECT history_keep_days, history_start_after, history_last_run_at, history_last_removed
		FROM job_retention_settings WHERE id = 1`).Scan(&st.KeepDays, &st.StartAfter, &st.LastRunAt, &st.LastRemoved)
	if err != nil || st.KeepDays == 0 {
		return st, err
	}
	cutoff := r.now().AddDate(0, 0, -st.KeepDays)
	for _, h := range historyTables {
		var n int64
		if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM (`+h.old()+`) o`, cutoff).Scan(&n); err != nil {
			return st, fmt.Errorf("%s: %w", h.name, err)
		}
		st.Due += n
	}
	return st, nil
}

// SetHistoryDays changes how long history is kept; 0 keeps everything.
func (r *Retention) SetHistoryDays(ctx context.Context, user uuid.UUID, days int) error {
	if days != 0 && (days < 90 || days > 3650) {
		return ErrHistoryDays
	}
	return r.setDays(ctx, user, days, "history_keep_days", "history_retention", "history.retention_changed")
}

// setDays writes a number of days and its event together.
func (r *Retention) setDays(ctx context.Context, user uuid.UUID, days int, column, subject, action string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var old int
		if err := tx.QueryRow(ctx, `SELECT `+column+` FROM job_retention_settings WHERE id = 1 FOR UPDATE`).Scan(&old); err != nil || old == days {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE job_retention_settings SET `+column+` = $1, updated_at = now(), updated_by = $2 WHERE id = 1`,
			days, user); err != nil {
			return err
		}
		return r.ev.Write(ctx, store.New(tx), events.Event{Actor: events.User(user), SubjectType: "settings", SubjectID: subject,
			Action: action, Payload: map[string]any{"keep_days": days, "was": old}})
	})
}

// historyTick removes old history in batches. The caller holds the lock of
// the cleanup. A table that fails does not stop the others.
func (r *Retention) historyTick(ctx context.Context) (int64, error) {
	var keep int
	var start time.Time
	if err := r.pool.QueryRow(ctx, `SELECT history_keep_days, history_start_after FROM job_retention_settings WHERE id = 1`).Scan(&keep, &start); err != nil {
		return 0, err
	}
	now := r.now()
	if keep == 0 || now.Before(start) {
		return 0, nil
	}
	cutoff := now.AddDate(0, 0, -keep)
	var total int64
	var failed error
	removed := map[string]int64{}
	for _, h := range historyTables {
		n, err := r.deleteBatches(ctx, `DELETE FROM `+h.name+` WHERE `+h.key+` IN (`+h.old()+` LIMIT $2)`, cutoff)
		if n > 0 {
			removed[h.name] = n
			total += n
		}
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", h.name, err))
		}
	}
	if _, err := r.pool.Exec(ctx, `UPDATE job_retention_settings SET history_last_run_at = $1, history_last_removed = $2 WHERE id = 1`, now, total); err != nil {
		return total, errors.Join(failed, err)
	}
	if total > 0 {
		if err := r.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "settings", SubjectID: "history_retention",
			Action: "history.cleaned", Payload: map[string]any{"removed": total, "keep_days": keep, "tables": removed}}); err != nil {
			return total, errors.Join(failed, err)
		}
	}
	return total, failed
}

// deleteBatches runs del (cutoff, batch size) until nothing is left, with a
// short pause between batches.
func (r *Retention) deleteBatches(ctx context.Context, del string, cutoff time.Time) (int64, error) {
	var total int64
	for {
		tag, err := r.pool.Exec(ctx, del, cutoff, RetentionBatch)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < RetentionBatch {
			return total, nil
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
