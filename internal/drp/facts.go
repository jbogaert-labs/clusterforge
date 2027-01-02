package drp

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// facts reads what the plan knows about getting a node back. It is what the
// page Backups shows: the backups Proxmox lists, and the backup checks that
// put a node back in the sandbox and timed that. When it cannot be read the
// plan says so instead of calling every node one without a backup.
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

func readFacts(ctx context.Context, q querier) (Facts, error) {
	f := Facts{Nodes: map[uuid.UUID]NodeFacts{}}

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
	// administrator said about that storage.
	rows, err = q.Query(ctx, `SELECT DISTINCT ON (n.id, b.storage, b.pve_node) n.id, b.connection_id, b.storage, b.pve_node, b.ctime, b.size_bytes, b.verify_state,
			coalesce(s.offsite, false), coalesce(s.immutable, false)
		FROM nodes n JOIN proxmox_backups b ON b.connection_id = n.proxmox_id AND b.vmid = n.pve_vmid
		LEFT JOIN drp_storages s ON s.connection_id = b.connection_id AND s.storage = b.storage
		WHERE n.lifecycle <> 'decommissioned'
		ORDER BY n.id, b.storage, b.pve_node, b.ctime DESC`)
	if err != nil {
		return Facts{}, err
	}
	var b Backup
	if _, err := pgx.ForEachRow(rows, []any{&id, &b.Conn, &b.Storage, &b.Host, &b.Time, &b.Size, &b.Verify, &b.Offsite, &b.Immutable}, func() error {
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

	// The last backup check of every node that passed and timed the
	// restore, with the storage it read the backup from.
	rows, err = q.Query(ctx, `SELECT DISTINCT ON (r.node_id) r.node_id, r.finished_at,
			(r.measurements->>'restore_seconds')::float8 + coalesce((r.measurements->>'boot_seconds')::float8, 0),
			coalesce(r.definition->>'backup_storage', '')
		FROM test_runs r
		WHERE r.kind = 'backup.verify' AND r.node_id IS NOT NULL AND r.result IN ('pass', 'warning')
			AND r.finished_at IS NOT NULL AND jsonb_typeof(r.measurements->'restore_seconds') = 'number'
		ORDER BY r.node_id, r.finished_at DESC`)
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
	return f, nil
}
