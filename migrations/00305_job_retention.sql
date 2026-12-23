-- +goose Up
-- Finished tasks are removed after a number of days (default 90). Running
-- and queued tasks are never removed. On an existing installation (one that
-- already has a user) the first cleanup waits 14 days after the update, so
-- the page can announce it first.
CREATE TABLE job_retention_settings (
    id          integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    keep_days   integer NOT NULL DEFAULT 90 CHECK (keep_days = 0 OR keep_days BETWEEN 7 AND 3650),
    start_after timestamptz NOT NULL DEFAULT now(),
    last_run_at timestamptz,
    last_removed bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL
);
INSERT INTO job_retention_settings (id, start_after)
SELECT 1, CASE WHEN EXISTS (SELECT 1 FROM users) THEN now() + interval '14 days' ELSE now() END;

CREATE INDEX IF NOT EXISTS jobs_finished_idx ON jobs (finished_at) WHERE status IN ('succeeded', 'failed', 'canceled');

-- A new installation archives the audit log after 12 months; an existing
-- one keeps its choice.
UPDATE events_archive_settings SET keep_months = 12
WHERE id = 1 AND keep_months = 0 AND NOT EXISTS (SELECT 1 FROM users);

-- +goose Down
DROP INDEX IF EXISTS jobs_finished_idx;
DROP TABLE job_retention_settings;
