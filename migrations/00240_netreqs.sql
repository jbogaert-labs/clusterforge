-- +goose Up
-- Plugin firewall-vereisten (7/12): instellingen, extra vereisten per
-- cluster (YAML, rol -> network-blok) en de laatste controle per firewall
-- (voor Aandacht nodig).
CREATE TABLE netreqs_settings (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    settings    jsonb NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL
);

CREATE TABLE netreqs_clusters (
    cluster_id  uuid PRIMARY KEY REFERENCES clusters (id) ON DELETE CASCADE,
    extra       text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL
);

CREATE TABLE netreqs_status (
    firewall_key  text PRIMARY KEY,
    firewall      text NOT NULL DEFAULT '',
    checked_at    timestamptz NOT NULL DEFAULT now(),
    pending       integer NOT NULL DEFAULT 0,
    per_cluster   jsonb NOT NULL DEFAULT '{}'::jsonb,
    error         text NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE netreqs_status;
DROP TABLE netreqs_clusters;
DROP TABLE netreqs_settings;
