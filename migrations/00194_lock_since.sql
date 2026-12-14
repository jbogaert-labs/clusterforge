-- +goose Up
-- Hangende sloten (testronde 30/11, punt 12): sinds wanneer een VM of
-- container zijn huidige lock (backup, migrate, snapshot, ...) heeft. NULL
-- zonder lock. Bestaande locks tellen vanaf nu.
ALTER TABLE proxmox_resources ADD COLUMN lock_since timestamptz;
UPDATE proxmox_resources SET lock_since = now() WHERE coalesce(data->>'lock', '') <> '';

-- +goose Down
ALTER TABLE proxmox_resources DROP COLUMN lock_since;
