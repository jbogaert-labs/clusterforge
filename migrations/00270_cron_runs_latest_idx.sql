-- +goose NO TRANSACTION
-- +goose Up
-- The incident detector asks for the latest finished run of every managed
-- cron job on every node, after every status round (every few seconds).
-- Without a matching index PostgreSQL sorted the whole cron_runs table each
-- time (hundreds of thousands of rows, an external merge sort on disk), which
-- kept one CPU core of the database primary busy around the clock.
-- This partial index holds exactly the runs that count as "finished", so the
-- lookup per job and node is a single index probe.
-- CONCURRENTLY does not block agents writing new runs while it is built.
CREATE INDEX CONCURRENTLY IF NOT EXISTS cron_runs_latest_finished_idx
    ON cron_runs (job_id, node_id, started_at DESC)
    WHERE result IN ('ok', 'failed', 'timeout') OR (result = 'skipped' AND exit_code IS NOT NULL);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS cron_runs_latest_finished_idx;
