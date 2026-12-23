package zabbixagent

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// RemoveKind is the task that takes the Zabbix agent off a node.
const RemoveKind = "zabbixagent.remove"

type removeParams struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
}

// Remove starts the task that removes zabbix-agent2 from the node: the
// package, its package source, /etc/zabbix, the zabbix user in the docker
// group and the collectors of the Zabbix templates per application. From
// the request on, automatic apply leaves the node alone; applying the
// agent by hand undoes that. The host in Zabbix itself stays.
func (s *Service) Remove(ctx context.Context, actor events.Actor, id uuid.UUID) (uuid.UUID, error) {
	n, err := s.Node(ctx, id)
	if err != nil {
		return uuid.Nil, err
	}
	switch {
	case !n.Supported:
		return uuid.Nil, &FieldError{n.Hostname + ": " + n.Unsupported}
	case !n.Online:
		return uuid.Nil, &FieldError{n.Hostname + " is offline"}
	case n.ApplyRunning || n.RemoveRunning:
		return uuid.Nil, &FieldError{"op " + n.Hostname + " loopt al een Zabbix-agent-taak"}
	}
	// First the row, so a round of automatic apply that runs now already
	// skips the node.
	if _, err := s.pool.Exec(ctx, `INSERT INTO zabbix_agent_removals (node_id) VALUES ($1)
		ON CONFLICT (node_id) DO UPDATE SET requested_at = now(), removed_at = NULL, error = ''`, n.NodeID); err != nil {
		return uuid.Nil, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zabbix_agent_nodes SET managed = false WHERE node_id = $1`, n.NodeID); err != nil {
		return uuid.Nil, err
	}
	j, err := s.runner.Enqueue(ctx, jobs.Spec{Kind: RemoveKind, Title: "Zabbix-agent verwijderen van " + n.Hostname, NodeID: &n.NodeID,
		ClusterID: n.ClusterID, Actor: actor, Params: removeParams{NodeID: n.NodeID, Hostname: n.Hostname}})
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zabbix_agent_removals SET job_id = $2 WHERE node_id = $1`, n.NodeID, j.ID); err != nil {
		return uuid.Nil, err
	}
	s.event(ctx, actor, &n, "zabbixagent.remove_requested", map[string]any{"job_id": j.ID.String()})
	return j.ID, nil
}

func (s *Service) remove(ctx context.Context, j *jobs.Job) error {
	var p removeParams
	if err := j.Decode(&p); err != nil {
		return err
	}
	err := j.Step(ctx, p.Hostname+": Zabbix-agent verwijderen", func(ctx context.Context, st *jobs.Step) error {
		spec := protocol.RunSpec{ID: "zabbixagent-remove-" + j.ID.String(), Kind: protocol.RunScript, Title: j.Title,
			TimeoutSeconds: 1200, Script: RemoveScript()}
		res, err := s.Run.Do(ctx, st, p.NodeID, spec)
		if err != nil {
			return err
		}
		if res.State != protocol.RunOK {
			return errors.New(noderun.Describe(res))
		}
		return nil
	})
	if err != nil && (jobs.Canceled(ctx) || jobs.Interrupted(ctx)) {
		return err
	}
	bg := context.WithoutCancel(ctx)
	n, nerr := s.Node(bg, p.NodeID)
	if nerr != nil {
		return errors.Join(err, nerr)
	}
	actor := events.System()
	if j.RequestedBy != nil {
		actor = events.User(*j.RequestedBy)
	}
	if err != nil {
		_, _ = s.pool.Exec(bg, `UPDATE zabbix_agent_removals SET error = $2 WHERE node_id = $1`, p.NodeID, err.Error())
		s.event(bg, actor, &n, "zabbixagent.remove_failed", map[string]any{"job_id": j.ID.String(), "error": err.Error()})
		return err
	}
	if err := s.markRemoved(bg, p.NodeID); err != nil {
		return err
	}
	s.event(bg, actor, &n, "zabbixagent.removed", map[string]any{"job_id": j.ID.String(), "zabbix_host_id": n.ZabbixHostID})
	if s.Changed != nil {
		s.Changed()
	}
	return nil
}

// markRemoved records that nothing of the agent is left on the node: no
// applied configuration and no Zabbix templates per application. The key
// (PSK) stays, so applying again by hand needs no change in Zabbix.
func (s *Service) markRemoved(ctx context.Context, nodeID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, q := range []string{
		`UPDATE zabbix_agent_removals SET removed_at = now(), error = '' WHERE node_id = $1`,
		`UPDATE zabbix_agent_nodes SET managed = false, applied_hash = '', applied_at = NULL, apply_error = '',
			apply_failed_at = NULL, apply_failed_hash = '', apply_failures = 0 WHERE node_id = $1`,
		`DELETE FROM zabbix_pack_nodes WHERE node_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, nodeID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
