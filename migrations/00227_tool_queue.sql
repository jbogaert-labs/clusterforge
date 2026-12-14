-- +goose Up
-- HA 6/12, punt 6: zware toolacties (installeren, draaien, basislijn) op
-- veel nodes tegelijk legden 2/12 alle Proxmox-hosts en ClusterForge plat.
-- Ze wachten hier en ClusterForge start ze gespreid: hoogstens 5 tegelijk,
-- 2 per Proxmox-host, 1 per cluster, AIDE-basislijnen 's nachts en één per
-- host, de nodes van ClusterForge zelf als laatste.
CREATE TABLE tool_queue (
    node_id uuid NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    tool text NOT NULL,
    action text NOT NULL,
    requested_by uuid REFERENCES users (id) ON DELETE SET NULL,
    queued_at timestamptz NOT NULL DEFAULT now(),
    -- Gestart: de agent kreeg de opdracht; de rij gaat weg als de tool
    -- niet meer draait.
    started_at timestamptz,
    PRIMARY KEY (node_id, tool)
);

-- +goose Down
DROP TABLE tool_queue;
