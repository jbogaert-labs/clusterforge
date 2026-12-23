-- +goose Up
-- ClusterForge writes a spec revision itself when it keeps a list up to
-- date, such as the trusted proxies of an app (source 'auto').
ALTER TABLE cluster_spec_revisions DROP CONSTRAINT cluster_spec_revisions_source_check;
ALTER TABLE cluster_spec_revisions ADD CONSTRAINT cluster_spec_revisions_source_check
    CHECK (source IN ('ui', 'api', 'git', 'auto'));

-- The addresses that ClusterForge itself added to a parameter of a
-- cluster, so that it can remove them again when they go away, while an
-- address someone typed stays.
CREATE TABLE param_fills (
    cluster_id  uuid NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    param       text NOT NULL,
    added       text[] NOT NULL DEFAULT '{}',
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, param)
);

-- +goose Down
DROP TABLE param_fills;
UPDATE cluster_spec_revisions SET source = 'api' WHERE source = 'auto';
ALTER TABLE cluster_spec_revisions DROP CONSTRAINT cluster_spec_revisions_source_check;
ALTER TABLE cluster_spec_revisions ADD CONSTRAINT cluster_spec_revisions_source_check
    CHECK (source IN ('ui', 'api', 'git'));
