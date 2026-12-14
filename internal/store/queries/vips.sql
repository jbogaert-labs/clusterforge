-- name: ListVIPsByCluster :many
SELECT sqlc.embed(v), n.hostname AS owner_hostname
FROM vips v LEFT JOIN nodes n ON n.id = v.owner_node_id
WHERE v.cluster_id = $1
ORDER BY v.address;

-- name: GetVIP :one
SELECT * FROM vips WHERE id = $1;

-- name: CreateVIP :one
INSERT INTO vips (cluster_id, address, interface, vrid, description)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateVIP :one
UPDATE vips
SET address = $2, interface = $3, vrid = $4, description = $5, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteVIP :execrows
DELETE FROM vips WHERE id = $1;

-- name: LockVIP :one
SELECT * FROM vips WHERE id = $1 FOR UPDATE;

-- name: ListVIPOwners :many
SELECT v.cluster_id, v.address, n.hostname AS owner_hostname
FROM vips v LEFT JOIN nodes n ON n.id = v.owner_node_id
ORDER BY v.address;

-- name: VIPOwnerChangesSince :one
-- Backlog 42: hoe vaak een VIP van eigenaar wisselde sinds since.
SELECT count(*)::int FROM events
WHERE subject_type = 'vip' AND subject_id = @vip_id::text AND action = 'vip.owner_changed' AND ts >= @since::timestamptz;

-- name: FlappingVIPs :many
-- Backlog 42: VIP's die sinds since minstens min_changes keer wisselden.
SELECT e.subject_id::text AS vip_id, coalesce(max(e.payload ->> 'address'), '')::text AS address, count(*)::int AS changes,
       coalesce(max(c.name), '')::text AS cluster_name, coalesce(max(c.id::text), '')::text AS cluster_id
FROM events e LEFT JOIN clusters c ON c.id = e.cluster_id
WHERE e.subject_type = 'vip' AND e.action = 'vip.owner_changed' AND e.ts >= @since::timestamptz
GROUP BY e.subject_id
HAVING count(*) >= @min_changes::int
ORDER BY count(*) DESC, 2;
