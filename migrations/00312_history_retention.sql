-- +goose Up
-- History that nothing removed until now (closed problems and incidents,
-- finished scans, tests and changes) is kept for a number of days, default
-- 365. As with the tasks, an installation that is already in use waits 14
-- days after the update, so the page can announce it first.
ALTER TABLE job_retention_settings
    ADD COLUMN history_keep_days integer NOT NULL DEFAULT 365 CHECK (history_keep_days = 0 OR history_keep_days BETWEEN 90 AND 3650),
    ADD COLUMN history_start_after timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN history_last_run_at timestamptz,
    ADD COLUMN history_last_removed bigint NOT NULL DEFAULT 0;
UPDATE job_retention_settings SET history_start_after = now() + interval '14 days'
WHERE id = 1 AND EXISTS (SELECT 1 FROM users);

-- +goose Down
ALTER TABLE job_retention_settings
    DROP COLUMN history_keep_days,
    DROP COLUMN history_start_after,
    DROP COLUMN history_last_run_at,
    DROP COLUMN history_last_removed;
