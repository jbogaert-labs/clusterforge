package components

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Dump vooraf (plugin veiligheidskopie, Jonas 7/12): vóór een update met
// een mogelijke databasemigratie een dump van elke database van het
// cluster, met dezelfde dumps als de nachtelijke (zelfde map, zelfde
// controle, zelfde opruimen na de bewaardagen), maar met trigger
// preupdate. Lukt een dump niet, dan begint de update niet.

// preDumpState onthoudt welke onderdelen de taak dumpt, zodat een hervatte
// taak dezelfde stappen doorloopt.
type preDumpState struct {
	Components []uuid.UUID `json:"components"`
}

// DumpBeforeUpdate maakt in taak j de dumps van alle databases van cluster
// clusterID. Zonder database: niets, met een regel in de stap.
func (s *Service) DumpBeforeUpdate(ctx context.Context, j *jobs.Job, clusterID uuid.UUID) error {
	const pick = "Dump vooraf: databases van het cluster"
	var state preDumpState
	if err := j.Step(ctx, pick, func(ctx context.Context, st *jobs.Step) error {
		if st.State(&state) {
			return nil
		}
		rows, err := s.q.ListClusterComponents(ctx, clusterID)
		if err != nil {
			return err
		}
		state.Components = []uuid.UUID{}
		for _, r := range rows {
			c := r.ClusterComponent
			if c.Engine != protocol.DBMariaDB && c.Engine != protocol.DBPostgreSQL {
				continue
			}
			if c.AppliedRevision == nil {
				st.Logf("%s: nog nooit helemaal uitgerold, dus geen dump.", c.Engine)
				continue
			}
			state.Components = append(state.Components, c.ID)
			st.Logf("%s: elke database krijgt een dump vóór de update.", c.Engine)
		}
		if len(state.Components) == 0 {
			st.Logf("Dit cluster heeft geen database van ClusterForge; geen dump nodig.")
		}
		return st.SetState(ctx, state)
	}); err != nil {
		return err
	}
	j.Done(pick, &state)
	for _, id := range state.Components {
		comp, err := s.q.GetClusterComponent(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		spec, err := s.appliedSpec(ctx, comp)
		if err != nil {
			return err
		}
		label := "Dump vooraf (" + comp.Engine + ")"
		if err := s.dumpAllNamed(ctx, j, comp, spec, nil, TriggerPreUpdate, label+": node kiezen", label+": oude dumps opruimen"); err != nil {
			if jobs.Interrupted(ctx) || jobs.Canceled(ctx) {
				return err
			}
			return fmt.Errorf("de dump vooraf mislukte, dus de update begint niet (zet Dump vooraf uit om toch bij te werken): %w", err)
		}
	}
	return nil
}
