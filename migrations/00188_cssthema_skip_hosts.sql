-- +goose Up
-- Per proxy host de pagina's naar cssthema uitzetten (30/11), naast de
-- skipwoorden.
ALTER TABLE publish_cssthema ADD COLUMN skip_hosts integer[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE publish_cssthema DROP COLUMN skip_hosts;
