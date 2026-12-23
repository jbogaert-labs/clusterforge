-- +goose Up
-- When the alert of a problem went out: the escalation steps count from
-- here. A problem that was suppressed first (by a dependency, a mute or
-- maintenance) alerts only when the suppression is lifted, and its steps
-- should not all fire at once because the problem is older. Existing runs
-- keep counting from the opening of their problem.
ALTER TABLE mon_action_runs ADD COLUMN started_at timestamptz;

-- +goose Down
ALTER TABLE mon_action_runs DROP COLUMN started_at;
