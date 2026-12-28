-- +goose Up
-- Change freeze (plugin wijzigingsstop): periods in which ClusterForge starts
-- no planned change by itself, such as an automatic update or a failover
-- test. What a person starts by hand, self-healing and monitoring go on.
CREATE TABLE change_freezes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    starts_at    timestamptz NOT NULL,
    ends_at      timestamptz NOT NULL,
    reason       text NOT NULL DEFAULT '',
    -- The kinds of automatic change that still go during this freeze.
    allow        text[] NOT NULL DEFAULT '{}',
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- Set when someone ends the freeze before its end. At or before
    -- starts_at: the freeze was withdrawn before it started.
    ended_at     timestamptz,
    ended_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    -- The lines in the log for the start and for running out are written
    -- once, also with two servers.
    start_logged boolean NOT NULL DEFAULT false,
    end_logged   boolean NOT NULL DEFAULT false,
    CHECK (ends_at > starts_at)
);
CREATE INDEX change_freezes_ends ON change_freezes (ends_at);

-- What a freeze held back: one row per kind of change and target (a cluster,
-- a node, a test), with the first and the last time it waited.
CREATE TABLE change_freeze_held (
    freeze_id uuid NOT NULL REFERENCES change_freezes (id) ON DELETE CASCADE,
    what      text NOT NULL,
    target    text NOT NULL DEFAULT '',
    first_at  timestamptz NOT NULL,
    last_at   timestamptz NOT NULL,
    PRIMARY KEY (freeze_id, what, target)
);

-- +goose Down
DROP TABLE change_freeze_held;
DROP TABLE change_freezes;
