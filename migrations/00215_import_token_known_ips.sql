-- +goose Up
-- Backlog 118: adressen waarvandaan een importsleutel al kwam (hoogstens 20),
-- zoals bij API-tokens (00206).
ALTER TABLE security_import_tokens ADD COLUMN known_ips text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE security_import_tokens DROP COLUMN known_ips;
