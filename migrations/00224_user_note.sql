-- +goose Up
-- Backlog 346: een notitie per account (waarvoor, van wie). Geen geheimen.
ALTER TABLE users ADD COLUMN note text NOT NULL DEFAULT '' CHECK (length(note) <= 500);

-- +goose Down
ALTER TABLE users DROP COLUMN IF EXISTS note;
