-- +goose Up
-- Backlog 97: de rem per importsleutel, zoals bij API-tokens (00204).
ALTER TABLE security_import_tokens ADD COLUMN rate text NOT NULL DEFAULT 'normal' CHECK (rate IN ('normal', 'high'));

-- +goose Down
ALTER TABLE security_import_tokens DROP COLUMN rate;
