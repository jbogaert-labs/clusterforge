-- +goose Up
-- Disaster recovery plan (plugin rampenplan): how a Proxmox Backup Server
-- elsewhere fetches the backups of a storage here. ClusterForge does not
-- manage that server: it writes a script an administrator runs there, and
-- this table keeps the settings of that script, one row per storage of a
-- Proxmox connection. Nothing in it is a secret: the token the server
-- elsewhere reads with is named in auth_id, its secret is never kept.
--   host, port:       where the server elsewhere reaches the backup server
--                     here; port 0 is the usual one.
--   fingerprint:      of the certificate of the backup server here; empty
--                     when a public authority signed it.
--   datastore, namespace:
--                     where the storage keeps its backups on the backup
--                     server here; an empty namespace is the root.
--   target_datastore, target_namespace:
--                     where the server elsewhere keeps the copy. The
--                     namespace is the copy's own, so that pruning the copy
--                     never touches another backup in that datastore.
--   sync_at:          when it fetches, every day, as HH:MM.
--   keep_*:           how many backups of a guest it keeps; 0 leaves that
--                     rule out.
--   rate_kbit:        how fast it fetches at most, in kbit/s; 0 is no limit.
CREATE TABLE drp_offsite_copies (
    connection_id    uuid NOT NULL REFERENCES proxmox_connections (id) ON DELETE CASCADE,
    storage          text NOT NULL CHECK (storage <> '' AND length(storage) <= 100),
    host             text NOT NULL CHECK (host <> ''),
    port             integer NOT NULL DEFAULT 0 CHECK (port BETWEEN 0 AND 65535),
    fingerprint      text NOT NULL DEFAULT '',
    datastore        text NOT NULL CHECK (datastore <> ''),
    namespace        text NOT NULL DEFAULT '',
    auth_id          text NOT NULL CHECK (auth_id <> ''),
    target_datastore text NOT NULL CHECK (target_datastore <> ''),
    target_namespace text NOT NULL CHECK (target_namespace <> ''),
    sync_at          text NOT NULL,
    keep_daily       integer NOT NULL DEFAULT 0 CHECK (keep_daily BETWEEN 0 AND 999),
    keep_weekly      integer NOT NULL DEFAULT 0 CHECK (keep_weekly BETWEEN 0 AND 999),
    keep_monthly     integer NOT NULL DEFAULT 0 CHECK (keep_monthly BETWEEN 0 AND 999),
    rate_kbit        integer NOT NULL DEFAULT 0 CHECK (rate_kbit BETWEEN 0 AND 100000000),
    updated_by       uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, storage),
    -- Two copies in one namespace would mix the backups of two storages.
    UNIQUE (target_datastore, target_namespace)
);

-- +goose Down
DROP TABLE drp_offsite_copies;
