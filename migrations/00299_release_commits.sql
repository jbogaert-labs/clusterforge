-- +goose Up
-- The commit that a release tag of an app pointed to when ClusterForge
-- first applied it on a cluster. A later apply that sees the same tag on
-- another commit (a tag that was moved or re-created upstream) asks the
-- administrator to confirm before the nodes build it.
CREATE TABLE release_commits (
    cluster_id UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    param      TEXT NOT NULL,
    repo       TEXT NOT NULL,
    tag        TEXT NOT NULL,
    commit_sha TEXT NOT NULL,
    seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, param, tag)
);

-- +goose Down
DROP TABLE release_commits;
