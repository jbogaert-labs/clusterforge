package gitops

import (
	"context"
	"maps"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// SpecSourceAuto is the source of a spec revision that ClusterForge wrote
// itself, such as a list of trusted proxies it keeps up to date.
const SpecSourceAuto = "auto"

// AutoParams writes a new revision of the spec of a cluster with the given
// parameter values, as ClusterForge itself, without applying it. The
// cluster then shows the revision as not applied, and Apply shows the
// change in its plan like any other. A cluster that follows Git or does not
// come from a template is refused (ConflictError); so is a value that the
// template does not accept (ValidationError).
func (s *Service) AutoParams(ctx context.Context, clusterID uuid.UUID, params map[string]any) (int32, error) {
	c, cl, err := s.editable(ctx, clusterID)
	if err != nil {
		return 0, err
	}
	ch, err := s.checkEdit(cl, Edit{Params: params})
	if err != nil {
		return 0, err
	}
	next := *cl.Spec
	next.Params = maps.Clone(ch.Params)
	actor := events.System()
	var rev int32
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		cur, err := q.LockCluster(ctx, c.ID)
		if err != nil {
			return err
		}
		if cur.SpecRevision != c.SpecRevision || cur.GitRepoID != nil {
			return &ConflictError{Code: "plan_changed", Msg: "het cluster veranderde intussen; bekijk het nieuwe plan"}
		}
		src := specSource{Source: SpecSourceAuto}
		if rev, err = s.writeSpec(ctx, q, actor, c.ID, c.Name, next, ch.Template, nil, src); err != nil {
			return err
		}
		return s.specChanged(ctx, q, actor, c.ID, c.Name, rev, c.SpecRevision, next, src)
	})
	return rev, err
}
