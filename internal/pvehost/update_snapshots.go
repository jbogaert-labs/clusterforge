package pvehost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Snapshots voor het update-venster (backlog 3): updates.Snapshotter. De
// gast van een node vindt ClusterForge via de Proxmox-koppeling van de node
// (proxmox_id en pve_vmid); de snapshot loopt via de agent op de host waar
// hij nu staat.

// UpdateSnapshots is de Snapshotter van updates.
type UpdateSnapshots struct{ S *Service }

// nodeGuest zoekt de host en de gast achter een ClusterForge-node. ok is
// false als de node niet aan een gast gekoppeld is.
func (s *Service) nodeGuest(ctx context.Context, nodeID uuid.UUID) (uuid.UUID, protocol.PVEGuest, bool, error) {
	var conn *uuid.UUID
	var vmid *int32
	err := s.pool.QueryRow(ctx, `SELECT proxmox_id, pve_vmid FROM nodes WHERE id = $1`, nodeID).Scan(&conn, &vmid)
	if err == nil && (conn == nil || vmid == nil) {
		// Bug 8/12 (punt 6): zelf de gast zoeken en koppelen.
		if ok, _, lerr := s.LinkNode(ctx, nodeID); lerr == nil && ok {
			err = s.pool.QueryRow(ctx, `SELECT proxmox_id, pve_vmid FROM nodes WHERE id = $1`, nodeID).Scan(&conn, &vmid)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (conn == nil || vmid == nil)) {
		return uuid.Nil, protocol.PVEGuest{}, false, nil
	}
	if err != nil {
		return uuid.Nil, protocol.PVEGuest{}, false, err
	}
	host, _, g, err := s.FindGuest(ctx, *conn, int(*vmid))
	if err != nil {
		return uuid.Nil, protocol.PVEGuest{}, false, err
	}
	return host, g, true, nil
}

// Take neemt de snapshot en bewaart hem in update_snapshots.
func (u UpdateSnapshots) Take(ctx context.Context, log noderun.Log, nodeID, jobID uuid.UUID, name string) (uuid.UUID, bool, error) {
	s := u.S
	host, g, ok, err := s.nodeGuest(ctx, nodeID)
	if err != nil || !ok {
		return uuid.Nil, ok, err
	}
	op := protocol.PVERun{Action: protocol.PVESnapshot, Type: g.Type, VMID: g.VMID, Snapshot: name,
		Description: "ClusterForge: voor de update; verwijder met Updates → Snapshots",
		// Een CT met een FUSE-mount (SeaweedFS) kan niet bevriezen: de
		// agent zet hem dan kort af voor de snapshot (productie 19/12).
		Offline: g.Type == "lxc"}
	log.Logf("snapshot %s van %s (%d) nemen", name, g.Name, g.VMID)
	if _, err := s.Do(ctx, log, &memState{}, host, op, "Snapshot "+name+" van "+g.Name); err != nil {
		return uuid.Nil, true, err
	}
	var jid *uuid.UUID
	if jobID != uuid.Nil {
		jid = &jobID
	}
	row, err := s.q.InsertUpdateSnapshot(ctx, store.InsertUpdateSnapshotParams{
		NodeID: nodeID, HostNodeID: host, GuestType: g.Type, Vmid: int32(g.VMID), Name: name, JobID: jid,
	})
	if err != nil {
		return uuid.Nil, true, err
	}
	return row.ID, true, nil
}

// Rollback zet de gast terug naar de snapshot en start hem weer.
func (u UpdateSnapshots) Rollback(ctx context.Context, log noderun.Log, id uuid.UUID) error {
	s := u.S
	sn, err := s.q.GetUpdateSnapshot(ctx, id)
	if err != nil {
		return err
	}
	host, g, ok, err := s.nodeGuest(ctx, sn.NodeID)
	switch {
	case err != nil:
		return err
	case !ok || g.VMID != int(sn.Vmid):
		return fmt.Errorf("de gast %d is niet meer aan de node gekoppeld", sn.Vmid)
	}
	op := protocol.PVERun{Action: protocol.PVERollback, Type: g.Type, VMID: g.VMID, Snapshot: sn.Name}
	if _, err := s.Do(ctx, log, &memState{}, host, op, "Terug naar snapshot "+sn.Name); err != nil {
		return err
	}
	if err := s.q.SetUpdateSnapshotRolledBack(ctx, id); err != nil {
		return err
	}
	start := protocol.PVERun{Action: protocol.PVEStart, Type: g.Type, VMID: g.VMID}
	if _, err := s.Do(ctx, log, &memState{}, host, start, "Starten na terugdraaien"); err != nil && !strings.Contains(err.Error(), "running") {
		return err
	}
	return nil
}

// DeleteUpdateSnapshot zet het verwijderen van een update-snapshot in de
// wachtrij. Alleen met de hand: ClusterForge ruimt ze nooit vanzelf op.
func (s *Service) DeleteUpdateSnapshot(ctx context.Context, actor events.Actor, user *uuid.UUID, id uuid.UUID) (store.Job, error) {
	sn, err := s.q.GetUpdateSnapshot(ctx, id)
	if err != nil {
		return store.Job{}, err
	}
	host, g, ok, err := s.nodeGuest(ctx, sn.NodeID)
	switch {
	case err != nil:
		return store.Job{}, err
	case !ok || g.VMID != int(sn.Vmid):
		return store.Job{}, ValidationError{fmt.Sprintf("de gast %d is niet meer aan de node gekoppeld; verwijder de snapshot in Proxmox", sn.Vmid)}
	}
	found := false
	for _, x := range g.Snapshots {
		found = found || x.Name == sn.Name
	}
	if !found && len(g.Snapshots) > 0 {
		// Al weg in Proxmox: alleen de lijst bijwerken.
		return store.Job{}, s.q.SetUpdateSnapshotDeleted(ctx, store.SetUpdateSnapshotDeletedParams{ID: id, DeletedBy: user})
	}
	j, err := s.Start(ctx, actor, Request{NodeID: host, Op: protocol.PVERun{Action: protocol.PVEDelSnapshot, Type: g.Type, VMID: g.VMID, Snapshot: sn.Name}})
	if err != nil {
		return store.Job{}, err
	}
	return j, s.q.SetUpdateSnapshotDeleted(ctx, store.SetUpdateSnapshotDeletedParams{ID: id, DeletedBy: user})
}

// StartSnapshotRollback zet een update-snapshot met de hand terug (Jonas
// 1/12, backlog 270): de gast gaat terug naar de snapshot en start weer. De
// bevestiging vraagt het scherm; de snapshot blijft staan.
func (s *Service) StartSnapshotRollback(ctx context.Context, actor events.Actor, id uuid.UUID) (store.Job, error) {
	sn, err := s.q.GetUpdateSnapshot(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Job{}, ValidationError{"die snapshot bestaat niet"}
	}
	if err != nil {
		return store.Job{}, err
	}
	if sn.DeletedAt != nil {
		return store.Job{}, ValidationError{"die snapshot is verwijderd"}
	}
	host, g, ok, err := s.nodeGuest(ctx, sn.NodeID)
	switch {
	case err != nil:
		return store.Job{}, err
	case !ok || g.VMID != int(sn.Vmid):
		return store.Job{}, ValidationError{fmt.Sprintf("de gast %d is niet meer aan de node gekoppeld; zet hem terug in Proxmox", sn.Vmid)}
	}
	h, err := s.Host(ctx, host)
	if err != nil {
		return store.Job{}, err
	}
	if why := h.Ready(); why != "" {
		return store.Job{}, ValidationError{why}
	}
	nodeID := sn.NodeID
	spec := jobs.Spec{
		Kind: Kind, Title: fmt.Sprintf("%s terug naar snapshot %s", g.Name, sn.Name), Actor: actor, NodeID: &nodeID, ProxmoxID: h.ConnectionID,
		Params: params{NodeID: host, PVENode: h.PVENode, ConnID: h.ConnectionID, SnapRollback: &id},
	}
	j, err := s.jobs.Enqueue(ctx, spec)
	if err != nil {
		return store.Job{}, err
	}
	s.audit(ctx, actor, h, "pvehost.snapshot_rollback_requested", map[string]any{
		"snapshot": sn.Name, "vmid": sn.Vmid, "guest": g.Name, "node_id": sn.NodeID.String(), "job_id": j.ID.String(),
	})
	s.jobs.Kick()
	return j, nil
}

// Prune ruimt oude snapshots van ClusterForge (cfupd…) van de gast achter een
// node op en houdt de nieuwste keep (opdracht Jonas 7/12: CT 148 had er 12
// sinds 1/12, plus een half-afgebroken). Eén voor één, via de agent op de
// host; een snapshot die al weg is, telt als opgeruimd. Geeft hoeveel er weg
// zijn.
func (u UpdateSnapshots) Prune(ctx context.Context, log noderun.Log, nodeID uuid.UUID, keep int) (int, error) {
	s := u.S
	host, g, ok, err := s.nodeGuest(ctx, nodeID)
	if err != nil || !ok {
		return 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT name FROM update_snapshots WHERE node_id = $1 AND deleted_at IS NULL`, nodeID)
	if err != nil {
		return 0, err
	}
	tracked, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	old := pruneNames(g.Snapshots, tracked, keep)
	done := 0
	for _, name := range old {
		op := protocol.PVERun{Action: protocol.PVEDelSnapshot, Type: g.Type, VMID: g.VMID, Snapshot: name}
		if _, err := s.Do(ctx, log, &memState{}, host, op, "Oude snapshot "+name+" van "+g.Name+" weg"); err != nil {
			return done, fmt.Errorf("snapshot %s verwijderen: %w", name, err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE update_snapshots SET deleted_at = now() WHERE node_id = $1 AND name = $2 AND deleted_at IS NULL`, nodeID, name); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// pruneNames zijn de snapshots cfupd… die weg mogen: elke die ClusterForge
// niet als gelukt kent (half afgebroken), en van de rest alles buiten de
// nieuwste keep (de naam bevat de tijd, dus op naam sorteren is op tijd).
func pruneNames(snaps []protocol.PVESnapshotInfo, tracked []string, keep int) []string {
	var good, out []string
	for _, x := range snaps {
		switch {
		case !strings.HasPrefix(x.Name, "cfupd"):
		case slices.Contains(tracked, x.Name):
			good = append(good, x.Name)
		default:
			out = append(out, x.Name)
		}
	}
	slices.Sort(good)
	if len(good) > keep {
		out = append(out, good[:len(good)-keep]...)
	}
	slices.Sort(out)
	return out
}
