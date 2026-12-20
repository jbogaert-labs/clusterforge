-- +goose Up
-- The mode a host had before the last bulk switch, so it can be undone.
ALTER TABLE mon_hosts ADD COLUMN mode_before text, ADD COLUMN mode_changed_at timestamptz;

-- +goose Down
ALTER TABLE mon_hosts DROP COLUMN mode_before, DROP COLUMN mode_changed_at;
