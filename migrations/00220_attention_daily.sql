-- +goose Up
-- Backlog 267: Wat moet ik doen per dag en kleur, voor /api/v1/data/
-- attention_daily (is het rustiger geworden?). Bij elke berekening van de
-- lijst: het hoogste aantal regels die dag en het laatste.
CREATE TABLE attention_daily (
    day        date NOT NULL,
    tone       text NOT NULL,
    max_count  integer NOT NULL,
    last_count integer NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (day, tone)
);

-- +goose Down
DROP TABLE attention_daily;
