-- +goose Up
-- Outside watch: nodes that are not part of ClusterForge look whether it
-- still answers and raise the alarm themselves when it does not.
CREATE TABLE mon_watch_nodes (
    node_id   uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    -- Removed, but the agent did not confirm yet that it stopped.
    removed   boolean NOT NULL DEFAULT false,
    -- The configuration the node has, its last answer and what went wrong.
    hash      text NOT NULL DEFAULT '',
    status    jsonb,
    answer_at timestamptz,
    error     text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE mon_watch_nodes;
