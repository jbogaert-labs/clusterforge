-- +goose Up
-- LookForge fetch API (plugin lookforge): LookForge pulls the static files
-- of a website through ClusterForge to build a theme from them. Only
-- directories an administrator approved here can be fetched.
CREATE TABLE lookforge_sources (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    node_id     uuid NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    -- container: empty = path is on the host.
    container   text NOT NULL DEFAULT '',
    path        text NOT NULL,
    public_url  text NOT NULL DEFAULT '',
    approved_by uuid REFERENCES users (id) ON DELETE SET NULL,
    approved_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (node_id, container, path)
);

-- One fetch: status queued, running, done or failed. The bundle (a zip) is
-- kept for 24 hours.
CREATE TABLE lookforge_fetches (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id   uuid NOT NULL REFERENCES lookforge_sources (id) ON DELETE CASCADE,
    token_id    uuid REFERENCES api_tokens (id) ON DELETE SET NULL,
    token_name  text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'queued',
    error       text NOT NULL DEFAULT '',
    files       integer NOT NULL DEFAULT 0,
    skipped     integer NOT NULL DEFAULT 0,
    bytes       bigint NOT NULL DEFAULT 0,
    bundle      bytea,
    created_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    expires_at  timestamptz NOT NULL DEFAULT now() + interval '24 hours'
);
CREATE INDEX lookforge_fetches_token ON lookforge_fetches (token_id, created_at DESC);
CREATE INDEX lookforge_fetches_source ON lookforge_fetches (source_id, created_at DESC);

-- +goose Down
DROP TABLE lookforge_fetches;
DROP TABLE lookforge_sources;
