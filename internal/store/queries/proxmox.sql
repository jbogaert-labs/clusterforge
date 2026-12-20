-- name: ListProxmoxConnections :many
SELECT * FROM proxmox_connections ORDER BY lower(name);

-- name: GetProxmoxConnection :one
SELECT * FROM proxmox_connections WHERE id = $1;

-- name: LockProxmoxConnection :one
SELECT * FROM proxmox_connections WHERE id = $1 FOR UPDATE;

-- name: CreateProxmoxConnection :one
INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, tls_fingerprint, pve_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: UpdateProxmoxConnection :one
UPDATE proxmox_connections
SET name = $2, api_url = $3, token_id = $4, token_secret_enc = $5, key_id = $6, tls_fingerprint = $7,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteProxmoxConnection :execrows
DELETE FROM proxmox_connections WHERE id = $1;

-- name: UnlinkProxmoxNodes :exec
UPDATE nodes SET proxmox_id = NULL, pve_vmid = NULL, updated_at = now() WHERE proxmox_id = $1;

-- name: SetProxmoxSyncResult :exec
UPDATE proxmox_connections
SET last_sync_at = CASE WHEN @error::text = '' THEN now() ELSE last_sync_at END,
    last_error = @error::text,
    pve_version = CASE WHEN @pve_version::text = '' THEN pve_version ELSE @pve_version::text END
WHERE id = @id;

-- name: UpsertProxmoxResource :batchexec
INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, template, data, synced_at, lock_since)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, CASE WHEN coalesce($9::jsonb->>'lock', '') = '' THEN NULL ELSE $10::timestamptz END)
ON CONFLICT (connection_id, pve_id) DO UPDATE
SET type = EXCLUDED.type, pve_node = EXCLUDED.pve_node, vmid = EXCLUDED.vmid, name = EXCLUDED.name,
    status = EXCLUDED.status, template = EXCLUDED.template, data = EXCLUDED.data, synced_at = EXCLUDED.synced_at,
    status_since = CASE WHEN proxmox_resources.status = EXCLUDED.status THEN proxmox_resources.status_since ELSE EXCLUDED.synced_at END,
    -- Hetzelfde slot houdt zijn begintijd; een ander slot begint opnieuw.
    lock_since = CASE
        WHEN coalesce(EXCLUDED.data->>'lock', '') = '' THEN NULL
        WHEN coalesce(proxmox_resources.data->>'lock', '') = EXCLUDED.data->>'lock' AND proxmox_resources.lock_since IS NOT NULL THEN proxmox_resources.lock_since
        ELSE EXCLUDED.synced_at END;

-- name: ListHangingLocks :many
-- VM's en containers die al lang een slot hebben: een back-uplock sinds
-- before_backup, een ander slot sinds before_other.
SELECT r.connection_id, c.name AS connection_name, r.vmid, r.type, r.name, r.pve_node,
       (r.data->>'lock')::text AS lock, r.lock_since::timestamptz AS lock_since
FROM proxmox_resources r
JOIN proxmox_connections c ON c.id = r.connection_id
WHERE r.type IN ('qemu', 'lxc') AND r.lock_since IS NOT NULL
  AND r.lock_since < CASE WHEN r.data->>'lock' = 'backup' THEN sqlc.arg('before_backup')::timestamptz ELSE sqlc.arg('before_other')::timestamptz END
ORDER BY r.lock_since, c.name, r.vmid;

-- name: ListStoppedOnbootGuests :many
-- VM's en containers die bij het opstarten van de host horen te starten
-- (onboot=1) maar sinds before uit staan. Nodes in onderhoud of afbouw staan
-- bewust uit en tellen niet.
SELECT r.connection_id, c.name AS connection_name, r.vmid, r.type, r.name, r.pve_node, r.status_since,
       n.id AS node_id, n.hostname AS node_hostname, cl.id AS cluster_id, cl.name AS cluster_name, cl.environment AS cluster_env
FROM proxmox_resources r
JOIN proxmox_guest_config g ON g.connection_id = r.connection_id AND g.vmid = r.vmid
JOIN proxmox_connections c ON c.id = r.connection_id
LEFT JOIN nodes n ON n.proxmox_id = r.connection_id AND n.pve_vmid = r.vmid
LEFT JOIN clusters cl ON cl.id = n.cluster_id
WHERE r.type IN ('qemu', 'lxc') AND r.status = 'stopped' AND NOT r.template AND g.onboot
  AND r.status_since < sqlc.arg('before')::timestamptz
  AND (n.id IS NULL OR n.lifecycle = 'active')
  -- Spelmodus: bewust uitgezet tot de spelmodus eindigt.
  AND NOT EXISTS (SELECT 1 FROM game_modes gm WHERE gm.ended_at IS NULL AND gm.connection_id = r.connection_id
                  AND gm.pve_node = r.pve_node AND r.vmid = ANY(gm.vmids))
ORDER BY c.name, r.vmid;

-- name: DeleteStaleProxmoxResources :exec
DELETE FROM proxmox_resources WHERE connection_id = $1 AND synced_at < $2;

-- name: ListProxmoxResources :many
SELECT sqlc.embed(r), n.id AS node_id, n.hostname AS node_hostname
FROM proxmox_resources r
LEFT JOIN nodes n ON n.proxmox_id = r.connection_id AND n.pve_vmid = r.vmid AND r.type IN ('qemu', 'lxc')
WHERE r.connection_id = $1
ORDER BY r.type, r.vmid NULLS FIRST, r.pve_node, r.name;

-- name: GetProxmoxGuest :one
SELECT * FROM proxmox_resources
WHERE connection_id = $1 AND vmid = $2 AND type IN ('qemu', 'lxc');

-- name: ListLinkedGuests :many
-- Gekoppelde VM's van een omgeving met hun toestand van de vorige sync.
SELECT n.id AS node_id, n.hostname, n.cluster_id, n.pve_vmid::integer AS vmid,
       r.status, r.pve_node
FROM nodes n
LEFT JOIN proxmox_resources r ON r.connection_id = n.proxmox_id AND r.vmid = n.pve_vmid AND r.type IN ('qemu', 'lxc')
WHERE n.proxmox_id = $1;

-- name: CountProxmoxResources :many
SELECT connection_id, type, count(*)::integer AS count
FROM proxmox_resources
WHERE NOT template
GROUP BY connection_id, type;

-- name: GetNodeByGuest :one
SELECT id, hostname, cluster_id FROM nodes WHERE proxmox_id = $1 AND pve_vmid = $2;

-- name: ListGuestVMIDs :many
-- Testronde 30/11, punt 8: de VMID's van alle gasten in alle gekoppelde
-- Proxmox-omgevingen, om verweesde back-ups te vinden.
SELECT DISTINCT vmid::int AS vmid FROM proxmox_resources WHERE type IN ('qemu', 'lxc') AND vmid IS NOT NULL;

-- name: CountProxmoxConnections :one
SELECT count(*) FROM proxmox_connections;

-- name: ListStuckNodes :many
-- Testronde 30/11, punt 10 en 11: nodes waarvan de agent vastzittende
-- processen of FUSE-mounts meldt, uit facts van na since.
SELECT n.id, n.hostname, cl.name AS cluster_name, cl.environment AS cluster_env, (f.facts->'stuck')::jsonb AS stuck,
       (f.facts->'proxmox' IS NOT NULL)::boolean AS pve_host
FROM node_facts f
JOIN nodes n ON n.id = f.node_id
LEFT JOIN clusters cl ON cl.id = n.cluster_id
WHERE f.facts ? 'stuck' AND f.collected_at > sqlc.arg('since')::timestamptz AND n.lifecycle = 'active'
ORDER BY n.hostname;

-- name: ListServiceDownMutes :many
-- Regels van Dienst plat die gedempt zijn (opgeslagen als weggezette regel
-- met id servicedown:<key>).
SELECT substr(item_id, length('servicedown:') + 1)::text AS key FROM attention_snoozes
WHERE item_id LIKE 'servicedown:%' AND until > now();
