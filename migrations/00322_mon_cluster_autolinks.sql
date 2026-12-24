-- +goose Up
-- The monitoring templates that ClusterForge linked to a cluster because the
-- cluster template of that cluster names them (plugin sjabloonmonitoring).
-- One row per cluster and template, kept when the link itself is removed:
-- a link that an administrator took away must not come back by itself.
CREATE TABLE mon_cluster_autolinks (
    cluster_id  uuid NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    template_id uuid NOT NULL REFERENCES mon_templates (id) ON DELETE CASCADE,
    linked_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, template_id)
);

-- +goose Down
DROP TABLE mon_cluster_autolinks;
