-- +goose Up
-- Spelmodus (testronde 30/11, punt 13): gasten op een Proxmox-host
-- tijdelijk uitzetten om de host vrij te maken (bv. gamen op I9), met een
-- herinnering na een aantal uur. Zolang de spelmodus loopt, tellen die
-- gasten niet als "dienst plat".
CREATE TABLE game_modes (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id       uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    connection_id uuid REFERENCES proxmox_connections(id) ON DELETE SET NULL,
    pve_node      text NOT NULL,
    vmids         integer[] NOT NULL,
    started_at    timestamptz NOT NULL DEFAULT now(),
    started_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    remind_at     timestamptz NOT NULL,
    reminded_at   timestamptz,
    ended_at      timestamptz,
    ended_by      uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX game_modes_active ON game_modes (node_id) WHERE ended_at IS NULL;

-- +goose Down
DROP TABLE game_modes;
