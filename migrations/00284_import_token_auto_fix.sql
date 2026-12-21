-- +goose Up
-- Automatic fixes after an upload (blocking an exposed .git directory, a new
-- SNMP community on TrueNAS) become a permission per import key, off by
-- default, also for existing keys: a key that is meant to report should not
-- change configuration unless an administrator allowed it (security review
-- CF-21).
ALTER TABLE security_import_tokens ADD COLUMN auto_fix boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE security_import_tokens DROP COLUMN auto_fix;
