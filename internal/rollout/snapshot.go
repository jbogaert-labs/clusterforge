package rollout

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Snapshot vóór Toepassen (Jonas 1/12, backlog 270): voor ClusterForge een
// bestaande node van een recept wijzigt, neemt het een snapshot van zijn gast
// in Proxmox, net als bij een update met snapshot (backlog 3). Zo kan elke
// wijziging van een recept terug, ook een nieuwe versie die het recept zelf
// bouwt. De snapshot staat bij Updates → Snapshots, met terugzetten en
// verwijderen; na een nieuwe snapshot blijven de nieuwste SnapshotsKept
// staan (7/12).

// Snapshotter neemt de snapshot van de gast achter een node; ok is false als
// de node geen gekoppelde Proxmox-gast heeft. pvehost.UpdateSnapshots doet
// het echte werk.
type Snapshotter interface {
	Take(ctx context.Context, log noderun.Log, nodeID, jobID uuid.UUID, name string) (id uuid.UUID, ok bool, err error)
	// Prune ruimt de oudere snapshots van ClusterForge van de gast op en
	// houdt de nieuwste keep.
	Prune(ctx context.Context, log noderun.Log, nodeID uuid.UUID, keep int) (int, error)
}

// Dumper maakt vóór een update de dumps van de databases van een cluster
// in taak j (plugin veiligheidskopie).
type Dumper interface {
	DumpBeforeUpdate(ctx context.Context, j *jobs.Job, clusterID uuid.UUID) error
}

// SnapshotsKept is hoeveel snapshots van ClusterForge per gast blijven
// staan; oudere ruimt Toepassen op (opdracht Jonas 7/12).
const SnapshotsKept = 3

// snapshotName volgt updates.SnapshotName, zodat de lijst één soort naam
// toont; een nieuwe poging krijgt een nieuwe naam.
func snapshotName(t time.Time) string { return "cfupd" + t.UTC().Format("20060102T1504") }

// snapshotBefore neemt de snapshot van een node vóór Toepassen. Een node
// zonder gast gaat door zonder. Mislukt de snapshot (bv. een opslag of een
// bind mount die geen snapshots kan), dan staat dat luid in de stap en gaat
// Toepassen toch door: anders zou zo'n cluster nooit meer een wijziging
// krijgen. Recepten met een eigen back-up vóór een nieuwe versie (cssthema)
// hebben die dan nog.
func (s *Service) snapshotBefore(ctx context.Context, j *jobs.Job, clusterID uuid.UUID, n *PlanNode, tpl *templates.Template, pre *bool) error {
	if s.Snaps == nil || n.NodeID == uuid.Nil {
		return nil
	}
	if tpl != nil && tpl.NoSnapshot {
		return j.Step(ctx, "Snapshot van "+n.Hostname+" vooraf", func(ctx context.Context, st *jobs.Step) error {
			st.Logf("Geen snapshot: %s %s zet een snapshot vooraf uit (een snapshot bevriest de CT, en een FUSE-mount erin bevriest niet). "+
				"Toepassen gaat door zonder. Oude snapshots van ClusterForge blijven staan; verwijderen kan bij Updates → Snapshots.", tpl.Name, tpl.Version)
			// Bug 8/12 (punt 5): media1 en media2 sloegen over, op media3
			// ruimde dezelfde stap toch snapshots op (pct delsnapshot 255).
			// Geen snapshot vooraf = ClusterForge raakt de snapshots van
			// deze gast bij Toepassen helemaal niet aan.
			return nil
		})
	}
	// Het vinkje Snapshot vooraf bij Bijwerken (plugin veiligheidskopie)
	// beslist; zonder vinkje per cluster uit te zetten (backlog 278), en
	// zonder antwoord: wel.
	if pre != nil {
		if !*pre {
			return nil
		}
	} else {
		on := true
		if err := s.pool.QueryRow(ctx, `SELECT apply_snapshot FROM clusters WHERE id = $1`, clusterID).Scan(&on); err == nil && !on {
			return nil
		}
	}
	return j.Step(ctx, "Snapshot van "+n.Hostname+" vooraf", func(ctx context.Context, st *jobs.Step) error {
		_, ok, err := s.Snaps.Take(ctx, st, n.NodeID, j.ID, snapshotName(time.Now()))
		switch {
		case err != nil:
			st.Logf("GEEN snapshot van %s: %v. Toepassen gaat door zonder; neem zo nodig zelf een back-up in Proxmox.", n.Hostname, err)
			// Backlog 281: zichtbaar in /metrics (clusterforge_apply_snapshot_failed_24h).
			_ = s.ev.Write(ctx, nil, events.Event{
				Actor: events.System(), SubjectType: "node", SubjectID: n.NodeID.String(), ClusterID: &clusterID,
				Action: "cluster.apply_snapshot_failed", Payload: map[string]any{"node": n.Hostname, "job_id": j.ID.String(), "error": err.Error()},
			})
		case !ok:
			st.Logf("%s is niet gekoppeld aan een gast in Proxmox; Toepassen gaat door zonder snapshot.", n.Hostname)
		default:
			st.Logf("Snapshot genomen; terugzetten kan bij Updates → Snapshots.")
		}
		if ok {
			s.pruneSnapshots(ctx, st, n)
		}
		return nil
	})
}

// pruneSnapshots ruimt oude en half afgebroken snapshots van ClusterForge
// op; nooit fataal.
func (s *Service) pruneSnapshots(ctx context.Context, st *jobs.Step, n *PlanNode) {
	cnt, err := s.Snaps.Prune(ctx, st, n.NodeID, SnapshotsKept)
	switch {
	case err != nil:
		st.Logf("Oude snapshots opruimen lukte niet helemaal (%d weg): %v", cnt, err)
	case cnt > 0:
		st.Logf("%d oude of half afgebroken snapshots van ClusterForge opgeruimd; de nieuwste %d gelukte blijven.", cnt, SnapshotsKept)
	}
}
