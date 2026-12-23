-- +goose NO TRANSACTION
-- +goose Up
-- The audit log and the overview took 2.5 to 5 seconds, sometimes a minute,
-- on a database with a long history. The audit query joins jobs on the text
-- form of the id, and the overview looks up the latest events per action and
-- the queued, running and failed jobs; none of that had an index.
-- CONCURRENTLY does not block writing events or jobs while the index is built.
-- An interrupted CONCURRENTLY build leaves an invalid index behind that
-- IF NOT EXISTS would accept on the next attempt: drop it first.
-- +goose StatementBegin
DO $$
DECLARE idx regclass;
BEGIN
    FOR idx IN SELECT i.indexrelid::regclass FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
        WHERE NOT i.indisvalid AND c.relnamespace = current_schema()::regnamespace AND c.relname IN
            ('jobs_id_text_idx', 'events_action_ts_idx', 'events_node_lifecycle_idx', 'jobs_active_kind_idx', 'jobs_failed_idx') LOOP
        EXECUTE format('DROP INDEX %s', idx);
    END LOOP;
END
$$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_id_text_idx ON jobs ((id::text));
CREATE INDEX CONCURRENTLY IF NOT EXISTS events_action_ts_idx ON events (action, ts DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS events_node_lifecycle_idx ON events (subject_id, ts DESC)
    WHERE action IN ('node.lifecycle_changed', 'node.updated');
CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_active_kind_idx ON jobs (kind, created_at)
    WHERE status IN ('queued', 'running');
CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_failed_idx ON jobs (finished_at)
    WHERE status = 'failed';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS jobs_failed_idx;
DROP INDEX CONCURRENTLY IF EXISTS jobs_active_kind_idx;
DROP INDEX CONCURRENTLY IF EXISTS events_node_lifecycle_idx;
DROP INDEX CONCURRENTLY IF EXISTS events_action_ts_idx;
DROP INDEX CONCURRENTLY IF EXISTS jobs_id_text_idx;
