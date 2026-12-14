-- +goose Up
-- Update-venster met snapshot (backlog 3): het beleid kan voor elke node
-- een Proxmox-snapshot nemen en bij een fout terugdraaien. ClusterForge
-- verwijdert die snapshots nooit vanzelf; update_snapshots houdt ze bij
-- zodat je ze met een knop opruimt.
ALTER TABLE update_policies ADD COLUMN snapshot boolean NOT NULL DEFAULT false;

CREATE TABLE update_snapshots (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id        uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    -- host_node_id is de Proxmox-host met een agent waar de gast op stond.
    host_node_id   uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    guest_type     text NOT NULL,
    vmid           integer NOT NULL,
    name           text NOT NULL,
    job_id         uuid REFERENCES jobs(id) ON DELETE SET NULL,
    taken_at       timestamptz NOT NULL DEFAULT now(),
    rolled_back_at timestamptz,
    deleted_at     timestamptz,
    deleted_by     uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX update_snapshots_open_idx ON update_snapshots (taken_at) WHERE deleted_at IS NULL;

-- +goose Down
DROP TABLE update_snapshots;
ALTER TABLE update_policies DROP COLUMN snapshot;
