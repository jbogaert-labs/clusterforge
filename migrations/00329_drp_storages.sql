-- +goose Up
-- Disaster recovery plan (plugin rampenplan): what an administrator said
-- about a storage that holds backups. A storage is named as Proxmox names
-- it, per connection.
--   offsite:   it stands somewhere else, so its backups survive what takes
--              this site, such as a fire or a theft.
--   immutable: no server on this site can delete or overwrite its backups,
--              so they survive ransomware.
-- Without a row a storage counts as standing here and within reach.
CREATE TABLE drp_storages (
    connection_id uuid NOT NULL REFERENCES proxmox_connections (id) ON DELETE CASCADE,
    storage       text NOT NULL CHECK (storage <> '' AND length(storage) <= 100),
    offsite       boolean NOT NULL DEFAULT false,
    immutable     boolean NOT NULL DEFAULT false,
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, storage)
);

-- +goose Down
DROP TABLE drp_storages;
