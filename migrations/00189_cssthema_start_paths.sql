-- +goose Up
-- Startpad per host (30/11): een app die niet op / staat (Plex op /web).
-- Sleutel is het domein, waarde het pad.
ALTER TABLE publish_cssthema ADD COLUMN start_paths jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE publish_cssthema DROP COLUMN start_paths;
