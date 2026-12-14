package updates

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
)

// Update-venster met snapshot (backlog 3, idee van Jonas): vóór de update
// van een node neemt ClusterForge een snapshot van zijn gast in Proxmox
// (CT of VM). Mislukt de update of komt de node niet gezond terug, dan
// draait de taak die node terug naar de snapshot en start hem weer; de
// nodes erna komen niet aan de beurt. De snapshot blijft staan, ook na een
// geslaagde update: opruimen gaat met een knop (Updates → Snapshots).

// Snapshotter neemt en herstelt de snapshot van de gast achter een node;
// pvehost doet het echte werk.
type Snapshotter interface {
	// Take neemt een snapshot; ok is false als de node geen gekoppelde
	// Proxmox-gast heeft (dan gaat de update door zonder).
	Take(ctx context.Context, log noderun.Log, nodeID, jobID uuid.UUID, name string) (id uuid.UUID, ok bool, err error)
	// Rollback zet de gast terug naar de snapshot en start hem.
	Rollback(ctx context.Context, log noderun.Log, id uuid.UUID) error
}

// snapState is de state van de stap "snapshot vooraf".
type snapState struct {
	ID uuid.UUID `json:"id"`
	OK bool      `json:"ok"`
}

// SnapshotName is de naam van een update-snapshot: cfupd plus de tijd, zodat
// een nieuwe poging een nieuwe naam krijgt.
func SnapshotName(t time.Time) string { return "cfupd" + t.UTC().Format("20060102T1504") }

func (s *Service) snapshotStep(ctx context.Context, j *jobs.Job, p params, _ int, name string, n jobNode) (snapState, error) {
	var snap snapState
	if !p.Snapshot {
		return snap, nil
	}
	step := name + ": snapshot vooraf"
	if j.Done(step, &snap) {
		return snap, nil
	}
	err := j.Step(ctx, step, func(ctx context.Context, st *jobs.Step) error {
		if s.Snaps == nil {
			return fmt.Errorf("snapshots zijn niet beschikbaar in deze server")
		}
		id, ok, err := s.Snaps.Take(ctx, st, n.ID, j.ID, SnapshotName(s.Now()))
		if err != nil {
			return fmt.Errorf("snapshot van %s mislukt, de update begint niet: %w", n.Hostname, err)
		}
		if !ok {
			st.Logf("%s is niet gekoppeld aan een gast in Proxmox; de update gaat door zonder snapshot", n.Hostname)
		}
		snap = snapState{ID: id, OK: ok}
		return st.SetState(ctx, snap)
	})
	return snap, err
}

// rollbackStep draait een node terug na een mislukte update. Een fout bij
// het terugdraaien staat in de stap; de taak faalt toch al.
func (s *Service) rollbackStep(ctx context.Context, j *jobs.Job, name string, n jobNode, snap snapState) {
	_ = j.Step(ctx, name+": terugdraaien naar de snapshot", func(ctx context.Context, st *jobs.Step) error {
		st.Logf("de update van %s mislukte; ClusterForge zet de gast terug naar de snapshot van vóór de update en start hem", n.Hostname)
		_ = st.Flush(ctx)
		if err := s.Snaps.Rollback(ctx, st, snap.ID); err != nil {
			return fmt.Errorf("terugdraaien mislukt: %w", err)
		}
		if err := s.waitAgent(ctx, n); err != nil {
			return err
		}
		st.Logf("%s draait weer op de snapshot; de snapshot blijft staan", n.Hostname)
		return nil
	})
}
