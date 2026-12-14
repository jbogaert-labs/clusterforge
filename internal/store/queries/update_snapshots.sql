-- name: InsertUpdateSnapshot :one
INSERT INTO update_snapshots (node_id, host_node_id, guest_type, vmid, name, job_id)
VALUES (@node_id, @host_node_id, @guest_type, @vmid, @name, @job_id)
RETURNING *;

-- name: SetUpdateSnapshotRolledBack :exec
UPDATE update_snapshots SET rolled_back_at = now() WHERE id = @id;

-- name: ListUpdateSnapshots :many
-- De snapshots die ClusterForge voor een update nam en die nog bestaan.
SELECT s.*, n.hostname, h.hostname AS host_hostname, coalesce(c.name, '')::text AS cluster_name
FROM update_snapshots s
JOIN nodes n ON n.id = s.node_id
JOIN nodes h ON h.id = s.host_node_id
LEFT JOIN clusters c ON c.id = n.cluster_id
WHERE s.deleted_at IS NULL
ORDER BY s.taken_at DESC;

-- name: GetUpdateSnapshot :one
SELECT * FROM update_snapshots WHERE id = @id AND deleted_at IS NULL;

-- name: SetUpdateSnapshotDeleted :exec
UPDATE update_snapshots SET deleted_at = now(), deleted_by = @deleted_by WHERE id = @id AND deleted_at IS NULL;
