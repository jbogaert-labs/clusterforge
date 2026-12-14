-- +goose Up
-- Backlog 36: sinds wanneer elke regel van Wat moet ik doen er staat. Een
-- regel die verdwijnt, verliest zijn rij; komt hij terug, dan begint hij
-- opnieuw.
CREATE TABLE attention_seen (
    id text PRIMARY KEY,
    first_seen timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE attention_seen;
