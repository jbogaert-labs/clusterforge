-- +goose Up
-- Missed runs of scheduled tasks (plugin takenbewaking). The rows of
-- node_crons are replaced at every read of a node, so what the server has to
-- remember between two reads is carried over with them:
--   seen_run_at    the latest run of the task ever reported,
--   watched_since  since when the task is watched without a break: a run
--                  that was due before it does not count, because the task
--                  can have been off then, or not there at all,
--   due_at         for a timer: the next run systemd promised, until that
--                  moment has passed and was judged,
--   missed_at      the run that did not happen; NULL when the task is fine.
ALTER TABLE node_crons
    ADD COLUMN seen_run_at   timestamptz,
    ADD COLUMN watched_since timestamptz,
    ADD COLUMN due_at        timestamptz,
    ADD COLUMN missed_at     timestamptz;

-- The same for a managed job: the scheduled moment at which no node started
-- it. The screen works this out for itself; this column is what alerts.
ALTER TABLE cron_jobs ADD COLUMN missed_run_at timestamptz;

-- +goose Down
ALTER TABLE cron_jobs DROP COLUMN missed_run_at;
ALTER TABLE node_crons
    DROP COLUMN missed_at,
    DROP COLUMN due_at,
    DROP COLUMN watched_since,
    DROP COLUMN seen_run_at;
