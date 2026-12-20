-- +goose Up
-- Plugin monitoring, phase 1 PR 5: noise management.

-- A mute silences the alerts of a trigger, a host or a cluster (or a
-- combination: all given must match) until a moment. Problems are still
-- recorded, with the reason.
CREATE TABLE mon_mutes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    trigger_id uuid REFERENCES mon_triggers (id) ON DELETE CASCADE,
    host_id    uuid REFERENCES mon_hosts (id) ON DELETE CASCADE,
    cluster_id uuid REFERENCES clusters (id) ON DELETE CASCADE,
    until      timestamptz NOT NULL,
    reason     text NOT NULL DEFAULT '',
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(trigger_id, host_id, cluster_id) >= 1)
);
CREATE INDEX mon_mutes_until ON mon_mutes (until);

-- Settings of the plugin (autoclose, grouping, last noise report).
CREATE TABLE mon_settings (
    key   text PRIMARY KEY,
    value jsonb NOT NULL
);

-- When the last value of an open problem last changed (autoclose), and why
-- a problem was closed when that was not the trigger recovering.
ALTER TABLE mon_problems
    ADD COLUMN value_changed_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN closed_reason text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE mon_problems DROP COLUMN closed_reason, DROP COLUMN value_changed_at;
DROP TABLE mon_settings;
DROP TABLE mon_mutes;
