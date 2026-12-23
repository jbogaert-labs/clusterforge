package events

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

const (
	// settleWait is how long Settled waits for transactions that are still
	// writing events.
	settleWait = 2 * time.Second
	// settlePoll is the time between two looks.
	settlePoll = 50 * time.Millisecond
	// settleMaxAge is the age from which a writing transaction no longer
	// holds up the readers: a forgotten transaction must not stop every
	// notification.
	settleMaxAge = 10 * time.Minute
	// settleGapRows bounds the rows read to find the first gap.
	settleGapRows = 20000
)

// Settled gives the highest event id up to which no event can still appear,
// for a reader that has read up to after. It is never lower than after.
//
// An event takes its number before its transaction commits, so a higher
// number can become visible first. A reader that moves its cursor to the
// highest visible number then never sees the lower one. Every transaction
// that wrote an event holds a lock on the table from before it took the
// number until it is visible. So once every transaction that held that lock
// after the highest number was read is gone, nothing below it is missing.
//
// When such a transaction takes longer than settleWait, the answer is the
// last number before the first gap; the rest follows in a later round.
func Settled(ctx context.Context, db store.DBTX, after int64) (int64, error) {
	var last int64
	if err := db.QueryRow(ctx, `SELECT coalesce(max(id), 0)::bigint FROM events`).Scan(&last); err != nil {
		return after, err
	}
	if last <= after {
		return after, nil
	}
	writers, err := eventWriters(ctx, db, nil)
	if err != nil {
		return after, err
	}
	deadline := time.Now().Add(settleWait)
	for len(writers) > 0 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return after, ctx.Err()
		case <-time.After(settlePoll):
		}
		if writers, err = eventWriters(ctx, db, writers); err != nil {
			return after, err
		}
	}
	if len(writers) == 0 {
		return last, nil
	}
	rows, err := db.Query(ctx, `SELECT id FROM events WHERE id > $1 AND id <= $2 ORDER BY id LIMIT $3`, after, last, settleGapRows)
	if err != nil {
		return after, err
	}
	defer rows.Close()
	safe := after
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return after, err
		}
		if id != safe+1 {
			break
		}
		safe = id
	}
	rows.Close()
	return safe, rows.Err()
}

// eventWriters gives the open transactions that write to events; with only
// set, just those of them that are still open.
func eventWriters(ctx context.Context, db store.DBTX, only []string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT DISTINCT l.virtualtransaction FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'relation' AND l.relation = 'events'::regclass AND l.mode = 'RowExclusiveLock' AND l.granted
		  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND l.pid <> pg_backend_pid()
		  AND coalesce(a.xact_start, now()) > now() - make_interval(secs => $1)
		  AND ($2::text[] IS NULL OR l.virtualtransaction = ANY($2::text[]))`, settleMaxAge.Seconds(), only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
