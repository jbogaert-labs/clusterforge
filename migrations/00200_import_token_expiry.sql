-- +goose Up
-- Backlog 16: importsleutels (cfi_) met een vervaldatum en vernieuwen.
-- NULL = verloopt niet (zoals de bestaande sleutels).
ALTER TABLE security_import_tokens
    ADD COLUMN expires_at timestamptz,
    ADD COLUMN rotated_at timestamptz;

-- +goose Down
ALTER TABLE security_import_tokens DROP COLUMN rotated_at, DROP COLUMN expires_at;
