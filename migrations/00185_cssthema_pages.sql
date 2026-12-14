-- +goose Up
-- Pagina's van de apps naar cssthema (30/11): de koppeling (één rij, de
-- API-key versleuteld) en de stand per proxy host.
CREATE TABLE publish_cssthema (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled     boolean NOT NULL DEFAULT false,
    url         text NOT NULL DEFAULT '',
    api_key     bytea,
    api_key_key text NOT NULL DEFAULT '',
    skip        text[] NOT NULL DEFAULT '{}',
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE publish_cssthema_pages (
    host_id     integer PRIMARY KEY,
    domain      text NOT NULL,
    node_id     uuid REFERENCES nodes(id) ON DELETE SET NULL,
    node        text NOT NULL DEFAULT '',
    app         text NOT NULL DEFAULT '',
    version     text NOT NULL DEFAULT '',
    path        text NOT NULL DEFAULT '/',
    status      text NOT NULL DEFAULT '',
    detail      text NOT NULL DEFAULT '',
    snapshot_id text NOT NULL DEFAULT '',
    sha256      text NOT NULL DEFAULT '',
    checked_at  timestamptz,
    sent_at     timestamptz
);

-- +goose Down
DROP TABLE publish_cssthema_pages;
DROP TABLE publish_cssthema;
