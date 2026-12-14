-- name: UpsertDiskWear :one
-- Geeft de drempels die al gemeld waren, zodat de aanroeper weet wat nieuw is.
INSERT INTO disk_wear (node_id, disk_key, devpath, model, serial, disk_type, size_bytes, health, used_pct, read_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (node_id, disk_key) DO UPDATE
SET devpath = EXCLUDED.devpath, model = EXCLUDED.model, serial = EXCLUDED.serial, disk_type = EXCLUDED.disk_type,
    size_bytes = EXCLUDED.size_bytes, health = EXCLUDED.health, used_pct = EXCLUDED.used_pct, read_at = EXCLUDED.read_at
RETURNING alerted_pct, health_alerted;

-- name: SetDiskWearAlerted :exec
UPDATE disk_wear SET alerted_pct = $3, health_alerted = $4 WHERE node_id = $1 AND disk_key = $2;

-- name: UpsertDiskWearDay :exec
INSERT INTO disk_wear_history (node_id, disk_key, day, used_pct) VALUES ($1, $2, $3, $4)
ON CONFLICT (node_id, disk_key, day) DO UPDATE SET used_pct = EXCLUDED.used_pct;

-- name: DeleteStaleDiskWear :exec
-- Schijven die bij deze lezing niet meer op de host zaten.
DELETE FROM disk_wear WHERE node_id = $1 AND read_at < $2;

-- name: ListDiskWear :many
SELECT w.*, n.hostname
FROM disk_wear w JOIN nodes n ON n.id = w.node_id
ORDER BY coalesce(w.used_pct, -1) DESC, n.hostname, w.devpath;

-- name: ListDiskWearHistory :many
SELECT node_id, disk_key, day, used_pct FROM disk_wear_history
WHERE day >= sqlc.arg('since')::date
ORDER BY node_id, disk_key, day;
