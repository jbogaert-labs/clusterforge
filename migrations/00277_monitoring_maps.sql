-- +goose Up
-- Network maps of the monitoring plugin: hosts, clusters, services, other
-- maps and labels placed on a canvas, with links between them. The state of
-- each element (worst open problem) is computed when the map is read.
CREATE TABLE mon_maps (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    width       integer NOT NULL DEFAULT 1200 CHECK (width BETWEEN 200 AND 8000),
    height      integer NOT NULL DEFAULT 800 CHECK (height BETWEEN 200 AND 8000),
    elements    jsonb NOT NULL DEFAULT '[]',
    links       jsonb NOT NULL DEFAULT '[]',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE mon_maps;
