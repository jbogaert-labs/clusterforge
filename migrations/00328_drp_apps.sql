-- +goose Up
-- Disaster recovery plan (plugin rampenplan): how important an app is. An
-- app is a cluster, or a node without a cluster. The targets of a cluster
-- (how long it may be down, how much data it may lose) stay where they were,
-- in clusters.rto_target_minutes and rpo_target_hours, so the DR rehearsal
-- and the plan compare with the same numbers; a node without a cluster keeps
-- its targets here. A row means an administrator chose; without one the
-- plan shows its proposal.
CREATE TABLE drp_apps (
    cluster_id  uuid UNIQUE REFERENCES clusters (id) ON DELETE CASCADE,
    node_id     uuid UNIQUE REFERENCES nodes (id) ON DELETE CASCADE,
    tier        text NOT NULL CHECK (tier IN ('critical', 'important', 'deferrable')),
    -- Only for a node: minutes it may be down and hours of data it may lose.
    -- Zero is no target.
    rto_minutes integer CHECK (rto_minutes BETWEEN 0 AND 10080),
    rpo_hours   integer CHECK (rpo_hours BETWEEN 0 AND 8760),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((cluster_id IS NULL) <> (node_id IS NULL)),
    CHECK (cluster_id IS NULL OR (rto_minutes IS NULL AND rpo_hours IS NULL))
);

-- +goose Down
DROP TABLE drp_apps;
