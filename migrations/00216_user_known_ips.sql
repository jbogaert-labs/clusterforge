-- +goose Up
-- Backlog 128: adressen waarvandaan een gebruiker al inlogde (hoogstens 20),
-- zoals bij API-tokens (00206).
ALTER TABLE users ADD COLUMN known_ips text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE users DROP COLUMN known_ips;
