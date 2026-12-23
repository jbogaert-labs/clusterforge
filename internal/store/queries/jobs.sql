-- name: CreateJob :one
INSERT INTO jobs (kind, title, params, cluster_id, node_id, proxmox_id, requested_by, cluster_slot, slot_clusters)
VALUES (@kind, @title, @params, @cluster_id, @node_id, @proxmox_id, @requested_by, @cluster_slot, coalesce(@slot_clusters::uuid[], '{}'))
RETURNING *;

-- name: LockClusterForJob :one
-- Vergrendelt de clusterrij, zodat twee aanvragen het slot niet tegelijk
-- vrij zien.
SELECT name FROM clusters WHERE id = $1 FOR UPDATE;

-- name: GetClusterSlotJob :one
-- De wachtende of lopende schrijvende taak in een cluster, ook een taak op
-- een node van dat cluster of een die het cluster in slot_clusters houdt.
SELECT j.id, j.title FROM jobs j
WHERE j.cluster_slot AND j.status IN ('queued', 'running')
  AND (j.cluster_id = @cluster_id::uuid OR @cluster_id::uuid = ANY(j.slot_clusters)
       OR j.node_id IN (SELECT n.id FROM nodes n WHERE n.cluster_id = @cluster_id::uuid))
ORDER BY j.created_at
LIMIT 1;

-- name: ClaimJob :one
-- Neemt de oudste wachtende taak; SKIP LOCKED laat meerdere workers naast
-- elkaar claimen zonder op elkaar te wachten.
UPDATE jobs
SET status = 'running', attempts = attempts + 1, started_at = coalesce(started_at, now()), heartbeat_at = now()
WHERE id = (
    SELECT j.id FROM jobs j WHERE j.status = 'queued' ORDER BY j.created_at FOR UPDATE SKIP LOCKED LIMIT 1
)
RETURNING *;

-- name: ClaimJobByID :one
-- Neemt precies deze taak als ze nog wacht, voor de taak die op haar wacht.
UPDATE jobs
SET status = 'running', attempts = attempts + 1, started_at = coalesce(started_at, now()), heartbeat_at = now()
WHERE id = (
    SELECT j.id FROM jobs j WHERE j.id = @id AND j.status = 'queued' FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: UnclaimJob :exec
-- Undoes a claim that came in as the server stopped: the task waits again
-- as if it was never taken, so the attempt does not count.
UPDATE jobs
SET status = 'queued', attempts = attempts - 1,
    started_at = CASE WHEN attempts = 1 THEN NULL ELSE started_at END
WHERE id = @id AND attempts = @attempts AND status = 'running';

-- name: JobHeartbeat :one
-- attempts is het slot: een poging die is overgenomen, ziet geen rij meer.
UPDATE jobs SET heartbeat_at = now() WHERE id = @id AND attempts = @attempts AND status = 'running' RETURNING cancel_requested;

-- name: RequeueStaleJobs :many
-- Taken waarvan de heartbeat stilstaat, horen bij een gestopte server; de
-- taken die deze server zelf nog uitvoert niet.
UPDATE jobs SET status = 'queued'
WHERE status = 'running' AND heartbeat_at < now() - make_interval(secs => @stale_seconds::float8)
  AND NOT (id = ANY(@running::uuid[]))
RETURNING id;

-- name: RequeueJob :exec
-- Een nette hervatting (de server stopt): resumes telt mee, zodat ze niet
-- als onderbreking telt (bug 7/12, homepage b6eec42).
UPDATE jobs SET status = 'queued', resumes = resumes + 1 WHERE id = @id AND attempts = @attempts AND status = 'running';

-- name: SkipJobGates :one
-- "Toch doorgaan": de load-gate laat de rest van de taak door.
UPDATE jobs SET gates_skipped_by = @user_id, gates_skipped_at = now()
WHERE id = @id AND gates_skipped_at IS NULL AND status IN ('queued', 'running', 'failed', 'canceled')
RETURNING *;

-- name: JobGatesSkipped :one
SELECT (gates_skipped_at IS NOT NULL)::boolean AS skipped FROM jobs WHERE id = $1;

-- name: FinishJob :one
UPDATE jobs SET status = @status, error = @error, finished_at = now()
WHERE id = @id AND attempts = @attempts AND status = 'running'
RETURNING *;

-- name: RequestJobCancel :one
UPDATE jobs SET cancel_requested = true WHERE id = $1 AND status = 'running' RETURNING *;

-- name: GetJob :one
SELECT sqlc.embed(j), u.username AS requested_by_name
FROM jobs j LEFT JOIN users u ON u.id = j.requested_by
WHERE j.id = $1;

-- name: ListJobs :many
SELECT sqlc.embed(j), u.username AS requested_by_name
FROM jobs j LEFT JOIN users u ON u.id = j.requested_by
WHERE (sqlc.narg(node_id)::uuid IS NULL OR j.node_id = sqlc.narg(node_id))
  AND (sqlc.narg(proxmox_id)::uuid IS NULL OR j.proxmox_id = sqlc.narg(proxmox_id))
  AND (sqlc.narg(cluster_id)::uuid IS NULL OR j.cluster_id = sqlc.narg(cluster_id))
  AND (sqlc.narg(requested_by)::uuid IS NULL OR j.requested_by = sqlc.narg(requested_by))
  AND (NOT @people_only::boolean OR j.requested_by IS NOT NULL)
  AND (sqlc.narg(status)::text IS NULL OR j.status::text = sqlc.narg(status))
  AND (sqlc.narg(kind)::text IS NULL OR j.kind = sqlc.narg(kind))
ORDER BY j.created_at DESC
LIMIT @max_rows;

-- name: ListJobSteps :many
SELECT * FROM job_steps WHERE job_id = $1 ORDER BY seq;

-- name: SaveJobStep :execrows
-- Alleen de poging die de taak nog heeft, schrijft zijn stappen weg; geen rij
-- betekent dat een andere poging hem heeft.
INSERT INTO job_steps (job_id, seq, name, status, finished_at, state, log, error)
SELECT @job_id, @seq, @name, @status, @finished_at, @state, @log, @error
WHERE EXISTS (SELECT 1 FROM jobs WHERE id = @job_id AND attempts = @attempts)
ON CONFLICT (job_id, seq) DO UPDATE
SET name = EXCLUDED.name, status = EXCLUDED.status, finished_at = EXCLUDED.finished_at,
    state = EXCLUDED.state, log = EXCLUDED.log, error = EXCLUDED.error;

-- name: CancelQueuedJob :one
UPDATE jobs SET status = 'canceled', finished_at = now() WHERE id = $1 AND status = 'queued' RETURNING *;
