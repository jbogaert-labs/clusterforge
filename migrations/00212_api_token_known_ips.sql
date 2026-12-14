-- +goose Up
-- Backlog 95: de adressen waarvandaan een API-token al gebruikt werd (de
-- laatste 20). Een nieuw adres geeft één regel in het logboek.
ALTER TABLE api_tokens ADD COLUMN known_ips text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE api_tokens DROP COLUMN known_ips;
