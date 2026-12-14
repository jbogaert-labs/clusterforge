-- name: InsertGameMode :one
INSERT INTO game_modes (node_id, connection_id, pve_node, vmids, started_by, remind_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ActiveGameMode :one
SELECT * FROM game_modes WHERE node_id = $1 AND ended_at IS NULL;

-- name: LastGameMode :one
-- De vorige spelmodus van een host, om dezelfde keuze voor te stellen.
SELECT * FROM game_modes WHERE node_id = $1 ORDER BY started_at DESC LIMIT 1;

-- name: ListActiveGameModes :many
SELECT g.*, n.hostname
FROM game_modes g JOIN nodes n ON n.id = g.node_id
WHERE g.ended_at IS NULL
ORDER BY g.started_at;

-- name: EndGameMode :one
UPDATE game_modes SET ended_at = now(), ended_by = $2
WHERE id = $1 AND ended_at IS NULL
RETURNING *;

-- name: DueGameModes :many
-- Spelmodi waarvan de herinnering nu vervalt; elke maar één keer (ook met
-- twee servers).
UPDATE game_modes g SET reminded_at = now()
FROM nodes n
WHERE n.id = g.node_id AND g.ended_at IS NULL AND g.reminded_at IS NULL AND g.remind_at <= sqlc.arg('now')::timestamptz
RETURNING g.id, g.node_id, g.vmids, g.started_at, n.hostname;

-- name: ListGuestClusterMembers :many
-- De gasten van een Proxmox-koppeling die node van een cluster zijn, met
-- hoeveel leden het cluster heeft en hoeveel er nu draaien.
SELECT n.pve_vmid::integer AS vmid, n.hostname, cl.id AS cluster_id, cl.name AS cluster_name, cl.environment AS cluster_env,
       (SELECT count(*) FROM nodes m WHERE m.cluster_id = cl.id AND m.lifecycle = 'active')::integer AS members,
       (SELECT count(*) FROM nodes m
          LEFT JOIN proxmox_resources r ON r.connection_id = m.proxmox_id AND r.vmid = m.pve_vmid AND r.type IN ('lxc', 'qemu')
          WHERE m.cluster_id = cl.id AND m.lifecycle = 'active' AND coalesce(r.status, 'running') = 'running')::integer AS running
FROM nodes n
JOIN clusters cl ON cl.id = n.cluster_id
WHERE n.proxmox_id = $1 AND n.pve_vmid IS NOT NULL AND n.lifecycle = 'active';
