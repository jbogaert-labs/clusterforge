-- +goose Up
-- Plugin seaweed-controle (8/12): elke week per SeaweedFS-cluster een
-- read-only volume.fsck -findMissingChunksInFiler. Elke run één rij, met de
-- bestanden waarvan chunks ontbreken (pad, volumes, nodes, op alle kopieën
-- of maar op een deel). ClusterForge wist of herstelt nooit zelf iets.
CREATE TABLE seaweed_fsck_runs (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    cluster_id   uuid NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    node_id      uuid REFERENCES nodes (id) ON DELETE SET NULL,
    hostname     text NOT NULL DEFAULT '',
    trigger      text NOT NULL CHECK (trigger IN ('schedule', 'manual', 'mount_restart')),
    state        text NOT NULL CHECK (state IN ('running', 'clean', 'missing', 'failed')),
    started_at   timestamptz NOT NULL,
    finished_at  timestamptz,
    lost         integer NOT NULL DEFAULT 0,
    partial      integer NOT NULL DEFAULT 0,
    files        jsonb NOT NULL DEFAULT '[]',
    error        text NOT NULL DEFAULT '',
    output       text NOT NULL DEFAULT ''
);
CREATE INDEX seaweed_fsck_runs_cluster ON seaweed_fsck_runs (cluster_id, started_at DESC);

-- +goose Down
DROP TABLE seaweed_fsck_runs;
