-- +goose Up
-- Blocking by the real visitor address behind a CDN: the active bans of
-- CrowdSec go to a block file that Nginx Proxy Manager reads on each of
-- its nodes. Off by default; edge_enabled false is also the emergency
-- switch, which empties the file on every node.
ALTER TABLE crowdsec_settings ADD COLUMN edge_enabled boolean NOT NULL DEFAULT false;

-- The last outcome per node with Nginx Proxy Manager.
CREATE TABLE crowdsec_edge_nodes (
    node_id    uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    state      text NOT NULL,
    detail     text NOT NULL DEFAULT '',
    ready      boolean NOT NULL DEFAULT false,
    own        integer NOT NULL DEFAULT 0,
    lists      integer NOT NULL DEFAULT 0,
    dropped    integer NOT NULL DEFAULT 0,
    written_at timestamptz,
    checked_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE crowdsec_edge_nodes;
ALTER TABLE crowdsec_settings DROP COLUMN edge_enabled;
