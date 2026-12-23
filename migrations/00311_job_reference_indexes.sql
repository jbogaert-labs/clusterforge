-- +goose NO TRANSACTION
-- +goose Up
-- Removing an old task looks up every row that points to it. Without an
-- index on job_id PostgreSQL read these tables in full for every task.
-- An index of 00301 whose build was interrupted stayed behind invalid and
-- unused; it is built again here. IF NOT EXISTS skips the valid ones.
-- CONCURRENTLY blocks nobody while an index is built.
-- +goose StatementBegin
DO $$
DECLARE idx regclass;
BEGIN
    PERFORM set_config('lock_timeout', '5s', true);
    FOR idx IN SELECT i.indexrelid::regclass FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
        WHERE NOT i.indisvalid AND c.relnamespace = current_schema()::regnamespace AND c.relname IN
            ('jobs_id_text_idx', 'events_action_ts_idx', 'events_node_lifecycle_idx',
             'jobs_active_kind_idx', 'jobs_failed_idx', 'test_runs_job_id_idx',
             'git_changes_job_id_idx', 'db_dumps_job_id_idx', 'update_auto_runs_job_id_idx',
             'docker_update_reports_job_id_idx', 'publish_changes_job_id_idx', 'update_snapshots_job_id_idx',
             'security_update_runs_job_id_idx', 'mon_remedy_runs_job_id_idx') LOOP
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
CREATE INDEX CONCURRENTLY IF NOT EXISTS test_runs_job_id_idx ON test_runs (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS git_changes_job_id_idx ON git_changes (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS db_dumps_job_id_idx ON db_dumps (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS update_auto_runs_job_id_idx ON update_auto_runs (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS docker_update_reports_job_id_idx ON docker_update_reports (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS publish_changes_job_id_idx ON publish_changes (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS update_snapshots_job_id_idx ON update_snapshots (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS security_update_runs_job_id_idx ON security_update_runs (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS mon_remedy_runs_job_id_idx ON mon_remedy_runs (job_id) WHERE job_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS mon_remedy_runs_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS security_update_runs_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS update_snapshots_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS publish_changes_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS docker_update_reports_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS update_auto_runs_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS db_dumps_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS git_changes_job_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS test_runs_job_id_idx;
