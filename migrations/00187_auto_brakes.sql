-- +goose Up
-- Testronde 30/11, punt 2: een automatische actie die blijft mislukken of
-- in een lus loopt, stopt voor die node tot een beheerder ze weer aanzet.
CREATE TABLE auto_brakes (
    kind        text        NOT NULL,
    target_id   uuid        NOT NULL,
    target_name text        NOT NULL DEFAULT '',
    reason      text        NOT NULL,
    job_id      uuid,
    stopped_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, target_id)
);

-- +goose Down
DROP TABLE auto_brakes;
