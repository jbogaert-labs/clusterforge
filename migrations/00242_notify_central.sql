-- +goose Up
-- Plugin centrale-meldingen (8/12): één centraal meldingsysteem met een
-- ntfy-kanaal per app, een vaste probleem-ID met een Opgelost-bericht, de
-- vaste prioriteitentabel, een mailvangnet en de bewaking van ntfy zelf.
CREATE TABLE notify_central (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    settings    jsonb NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES users (id) ON DELETE SET NULL
);

-- Elk probleem één rij: open zolang resolved_at leeg is. Een herhaling telt
-- (count) in plaats van een nieuwe melding.
CREATE TABLE notify_problems (
    key          text PRIMARY KEY,
    id           text NOT NULL UNIQUE,
    topic        text NOT NULL DEFAULT '',
    title        text NOT NULL,
    body         text NOT NULL DEFAULT '',
    event        text NOT NULL,
    priority     integer NOT NULL CHECK (priority BETWEEN 1 AND 5),
    resolvable   boolean NOT NULL DEFAULT false,
    cluster_id   uuid,
    opened_at    timestamptz NOT NULL,
    last_at      timestamptz NOT NULL,
    sent_at      timestamptz NOT NULL,
    count        integer NOT NULL DEFAULT 1,
    resolved_at  timestamptz,
    mailed_at    timestamptz
);
CREATE INDEX notify_problems_open ON notify_problems (last_at) WHERE resolved_at IS NULL;

-- +goose Down
DROP TABLE notify_problems;
DROP TABLE notify_central;
