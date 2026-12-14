-- +goose Up
-- De laatste ronde naar cssthema (1/12): wanneer, hoe lang en hoeveel pagina's per stand.
ALTER TABLE publish_cssthema
    ADD COLUMN last_round_at timestamptz,
    ADD COLUMN last_round_ms integer NOT NULL DEFAULT 0,
    ADD COLUMN last_round jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE publish_cssthema
    DROP COLUMN last_round_at,
    DROP COLUMN last_round_ms,
    DROP COLUMN last_round;
