package drp

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/pvehost"
)

// facts reads what the plan knows about getting a node back: the backups
// Proxmox lists, as the page Backups shows them, and the restores that were
// timed: a backup check that put a node back in the sandbox, or a restore
// test of one of its backups from the Proxmox page. When it cannot be read
// the plan says so instead of calling every node one without a backup.
//
// A plan is opened when things are broken, and then the last read of the
// backups may well have failed. What was read before is kept, so the plan
// still says which backup to put back, and that the list may be behind.
func (s *Service) facts(ctx context.Context) Facts {
	f, err := readFacts(ctx, s.pool)
	if err != nil {
		s.log.Warn("drp: de back-ups waren niet te lezen", "err", err)
		return Facts{Unread: true}
	}
	return f
}

// archiveGuest finds the guest a backup is of in the name Proxmox gives the
// backup: pbs:backup/ct/102/2026-12-30T01:00:00Z on a backup server, and
// local:backup/vzdump-qemu-100-2026_12_30-01_00_00.vma.zst elsewhere.
const archiveGuest = `(?:backup/(?:vm|ct)/|/vzdump-(?:qemu|lxc)-)([0-9]{1,9})[/-]`

func readFacts(ctx context.Context, q querier) (Facts, error) {
	f := Facts{Nodes: map[uuid.UUID]NodeFacts{}, LeftOut: map[string]bool{}}

	// The nodes of a connection whose backups were never read, or not the
	// last time. Never read: no backup in the list proves nothing. Not the
	// last time: the list is what was read before.
	rows, err := q.Query(ctx, `SELECT n.id, c.backup_checked_at IS NULL FROM nodes n JOIN proxmox_connections c ON c.id = n.proxmox_id
		WHERE n.lifecycle <> 'decommissioned' AND (c.backup_checked_at IS NULL OR c.backup_error <> '')`)
	if err != nil {
		return Facts{}, err
	}
	var id uuid.UUID
	var never bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &never}, func() error {
		f.Nodes[id] = NodeFacts{Unread: never, Stale: !never}
		return nil
	}); err != nil {
		return Facts{}, err
	}

	// The newest backup of every node per place: a storage, and for a
	// storage that is not shared the host it stands on. With it what an
	// administrator said about that storage, whether it is a backup on a
	// backup server, and whether it is encrypted (NULL while not read yet).
	rows, err = q.Query(ctx, `SELECT DISTINCT ON (n.id, b.storage, b.pve_node) n.id, b.connection_id, b.storage, b.pve_node, b.ctime, b.size_bytes, b.verify_state,
			coalesce(s.offsite, false), coalesce(s.immutable, false), b.volid ~ $1, b.encrypted <> ''
		FROM nodes n JOIN proxmox_backups b ON b.connection_id = n.proxmox_id AND b.vmid = n.pve_vmid
		LEFT JOIN drp_storages s ON s.connection_id = b.connection_id AND s.storage = b.storage
		WHERE n.lifecycle <> 'decommissioned'
		ORDER BY n.id, b.storage, b.pve_node, b.ctime DESC`, serverArchive)
	if err != nil {
		return Facts{}, err
	}
	var b Backup
	if _, err := pgx.ForEachRow(rows, []any{&id, &b.Conn, &b.Storage, &b.Host, &b.Time, &b.Size, &b.Verify, &b.Offsite, &b.Immutable, &b.Server, &b.Encrypted}, func() error {
		nf := f.Nodes[id]
		nf.Backups = append(nf.Backups, b)
		f.Nodes[id] = nf
		return nil
	}); err != nil {
		return Facts{}, err
	}
	for id, nf := range f.Nodes {
		slices.SortStableFunc(nf.Backups, func(x, y Backup) int { return y.Time.Compare(x.Time) })
		// Nothing was read before the read that failed: whether the node has
		// a backup, the plan cannot say.
		if nf.Stale && len(nf.Backups) == 0 {
			nf.Unread, nf.Stale = true, false
		}
		f.Nodes[id] = nf
	}

	// The last restore of every node that passed and was timed, with the
	// storage it read the backup from. A backup check times the restore and
	// the boot itself. A restore test from the Proxmox page is a task: its
	// time runs from the start of the step that puts the backup back to the
	// end of the step that sees the guest run. A container cannot go into
	// the sandbox, so the restore test is the only one that times it.
	rows, err = q.Query(ctx, `SELECT DISTINCT ON (t.node_id) t.node_id, t.at, t.seconds, t.storage
		FROM (
			SELECT r.node_id, r.finished_at AS at,
				(r.measurements->>'restore_seconds')::float8 + coalesce((r.measurements->>'boot_seconds')::float8, 0) AS seconds,
				coalesce(r.definition->>'backup_storage', '') AS storage
			FROM test_runs r
			WHERE r.kind = 'backup.verify' AND r.node_id IS NOT NULL AND r.result IN ('pass', 'warning')
				AND r.finished_at IS NOT NULL AND jsonb_typeof(r.measurements->'restore_seconds') = 'number'
			UNION ALL
			SELECT n.id, j.finished_at, extract(epoch FROM s.done - s.begun)::float8,
				split_part(j.params->'restore_test'->>'archive', ':', 1)
			FROM jobs j
			JOIN nodes n ON n.proxmox_id = j.proxmox_id
				AND n.pve_vmid::text = substring(j.params->'restore_test'->>'archive' from $1)
			CROSS JOIN LATERAL (SELECT min(started_at) FILTER (WHERE name = $3) AS begun, max(finished_at) FILTER (WHERE name = $4) AS done
				FROM job_steps WHERE job_id = j.id AND status = 'succeeded') s
			WHERE j.kind = $2 AND jsonb_typeof(j.params->'restore_test') = 'object' AND j.finished_at IS NOT NULL
				AND j.status = 'succeeded' AND s.done > s.begun
		) t
		ORDER BY t.node_id, t.at DESC`, archiveGuest, pvehost.Kind, pvehost.StepRestore, pvehost.StepCheck)
	if err != nil {
		return Facts{}, err
	}
	var at time.Time
	var seconds float64
	var storage string
	if _, err := pgx.ForEachRow(rows, []any{&id, &at, &seconds, &storage}, func() error {
		nf := f.Nodes[id]
		nf.Check = &Timing{At: at, Seconds: seconds, Storage: storage}
		f.Nodes[id] = nf
		return nil
	}); err != nil {
		return Facts{}, err
	}

	// Whether anything was said about a storage at all.
	rows, err = q.Query(ctx, `SELECT EXISTS (SELECT 1 FROM drp_storages WHERE offsite OR immutable)`)
	if err != nil {
		return Facts{}, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&f.Marked}, func() error { return nil }); err != nil {
		return Facts{}, err
	}

	// The apps that were left out of the copy off-site.
	rows, err = q.Query(ctx, `SELECT cluster_id, node_id FROM drp_offsite_excluded`)
	if err != nil {
		return Facts{}, err
	}
	var cluster, node *uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&cluster, &node}, func() error {
		switch {
		case cluster != nil:
			f.LeftOut[Key(KindCluster, *cluster)] = true
		case node != nil:
			f.LeftOut[Key(KindNode, *node)] = true
		}
		return nil
	}); err != nil {
		return Facts{}, err
	}

	// When the newest backups of every node were made, each moment once: a
	// copy on another storage keeps the moment of the backup it was made
	// from.
	rows, err = q.Query(ctx, `SELECT t.id, array_agg(t.ctime ORDER BY t.ctime DESC)
		FROM (SELECT n.id, b.ctime, row_number() OVER (PARTITION BY n.id ORDER BY b.ctime DESC) AS nr
			FROM nodes n JOIN (SELECT DISTINCT connection_id, vmid, ctime FROM proxmox_backups) b
				ON b.connection_id = n.proxmox_id AND b.vmid = n.pve_vmid
			WHERE n.lifecycle <> 'decommissioned') t
		WHERE t.nr <= $1
		GROUP BY t.id`, rhythmBackups)
	if err != nil {
		return Facts{}, err
	}
	var times []time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &times}, func() error {
		nf := f.Nodes[id]
		nf.Times = slices.Clone(times)
		f.Nodes[id] = nf
		return nil
	}); err != nil {
		return Facts{}, err
	}

	// The last restore of every node that passed and the last that failed:
	// a backup check of the node, a DR rehearsal that put it back, or a
	// restore test of one of its backups from the Proxmox page. A run that
	// broke, was skipped or was cancelled proves nothing either way. A
	// restore test is a task, which only says whether it succeeded: one
	// that failed counts as a restore that failed, whatever the reason.
	rows, err = q.Query(ctx, `SELECT t.node_id, max(t.finished_at) FILTER (WHERE t.passed), max(t.finished_at) FILTER (WHERE NOT t.passed)
		FROM (
			SELECT r.node_id, r.finished_at, r.result <> 'fail' AS passed
			FROM test_runs r
			WHERE r.kind = 'backup.verify' AND r.node_id IS NOT NULL AND r.finished_at IS NOT NULL
				AND r.result IN ('pass', 'warning', 'fail')
			UNION ALL
			SELECT (n.value->>'node_id')::uuid, r.finished_at, r.result <> 'fail'
			FROM test_runs r
			CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(r.definition->'nodes') = 'array'
				THEN r.definition->'nodes' ELSE '[]'::jsonb END) n
			WHERE r.kind = 'dr.rehearsal' AND r.finished_at IS NOT NULL AND r.result IN ('pass', 'warning', 'fail')
				AND n.value->>'node_id' ~ '^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$'
			UNION ALL
			SELECT n.id, j.finished_at, j.status = 'succeeded'
			FROM jobs j
			JOIN nodes n ON n.proxmox_id = j.proxmox_id
				AND n.pve_vmid::text = substring(j.params->'restore_test'->>'archive' from $1)
			WHERE j.kind = $2 AND jsonb_typeof(j.params->'restore_test') = 'object' AND j.finished_at IS NOT NULL
				AND j.status IN ('succeeded', 'failed')
		) t
		JOIN nodes n ON n.id = t.node_id AND n.lifecycle <> 'decommissioned'
		GROUP BY t.node_id`, archiveGuest, pvehost.Kind)
	if err != nil {
		return Facts{}, err
	}
	var tested, failed *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &tested, &failed}, func() error {
		nf := f.Nodes[id]
		nf.Tested, nf.Failed = tested, failed
		f.Nodes[id] = nf
		return nil
	}); err != nil {
		return Facts{}, err
	}
	return f, nil
}
