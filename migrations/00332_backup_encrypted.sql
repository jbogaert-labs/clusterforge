-- +goose Up
-- Whether a backup on a Proxmox Backup Server was encrypted before it left
-- the Proxmox host, as Proxmox lists it: the fingerprint of the key, '1'
-- when it is encrypted and Proxmox names no fingerprint, and empty when it
-- is not encrypted. NULL for a backup that was read before this column was
-- there: the next read of the backups fills it in. A fingerprint names a
-- key and is not the key. The disaster recovery plan (plugin rampenplan)
-- reads it: a copy off-site only takes backups that are encrypted.
ALTER TABLE proxmox_backups ADD COLUMN encrypted text;

-- +goose Down
ALTER TABLE proxmox_backups DROP COLUMN encrypted;
