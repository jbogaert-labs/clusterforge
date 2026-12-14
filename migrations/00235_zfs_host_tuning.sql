-- +goose Up
-- ZFS-instellingen op de Proxmox-hosts (plugin zfs, bugs 7/12 punt 2): per
-- host een eigen keuze. Geen rij = automatisch: elke Proxmox-host met ZFS
-- krijgt minstens de aangeraden limiet (30 %), nooit lager dan wat er staat.
-- managed = false: ClusterForge meet alleen (en geeft het arc_prune-alarm).
CREATE TABLE zfs_host_tuning (
    node_id             uuid PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    managed             boolean NOT NULL DEFAULT true,
    dnode_limit_percent integer NOT NULL CHECK (dnode_limit_percent BETWEEN 1 AND 100),
    updated_by          uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at          timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE zfs_host_tuning;
