-- +goose Up
-- Monitoring access per host group for read-only users
-- (internal/monitor/access.go). No row = the user sees every host.
CREATE TABLE mon_user_access (
    user_id     uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    host_tags   jsonb NOT NULL DEFAULT '[]',
    cluster_ids uuid[] NOT NULL DEFAULT '{}',
    can_ack     boolean NOT NULL DEFAULT false,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_user_access;
