package security

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Een tool uitzetten per cluster of per node (AIDE na 7/12, Jonas:
// "desnoods uitzetten"). Staat een tool uit, dan weigert ClusterForge
// installeren, draaien en de basislijn (ook geplande runs), vallen wachtende
// acties weg en stopt een lopende run. Verwijderen kan altijd.

// ToolOff is één uit-regel.
type ToolOff struct {
	Tool      string     `json:"tool"`
	ClusterID *uuid.UUID `json:"cluster_id,omitempty"`
	NodeID    *uuid.UUID `json:"node_id,omitempty"`
	// Name is de naam van het cluster of de node.
	Name string `json:"name"`
}

// toolOffs leest de uit-regels.
func (s *Service) toolOffs(ctx context.Context) ([]ToolOff, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.tool, o.cluster_id, o.node_id, coalesce(c.name, n.hostname, '')
FROM security_tool_off o LEFT JOIN clusters c ON c.id = o.cluster_id LEFT JOIN nodes n ON n.id = o.node_id
ORDER BY o.tool, 4`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ToolOff{}
	for rows.Next() {
		var o ToolOff
		if err := rows.Scan(&o.Tool, &o.ClusterID, &o.NodeID, &o.Name); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// offReason zegt waarom tool op een node uit staat ("" = aan).
func offReason(offs []ToolOff, tool string, node uuid.UUID, cluster *uuid.UUID) string {
	name := toolName(tool)
	for _, o := range offs {
		if o.Tool != tool {
			continue
		}
		if o.NodeID != nil && *o.NodeID == node {
			return name + " staat uit voor deze node"
		}
		if o.ClusterID != nil && cluster != nil && *o.ClusterID == *cluster {
			return name + " staat uit voor cluster " + o.Name
		}
	}
	return ""
}

func toolName(tool string) string {
	if i, ok := toolInfo(tool); ok {
		return i.Name
	}
	return tool
}

// toolOffFor is offReason voor één node uit de database.
func (s *Service) toolOffFor(ctx context.Context, tool string, n Node) (string, error) {
	offs, err := s.toolOffs(ctx)
	if err != nil {
		return "", err
	}
	return offReason(offs, tool, n.NodeID, n.ClusterID), nil
}

// SetToolOff zet tool uit (off) of weer aan voor een cluster of een node.
// Uitzetten haalt wachtende acties weg en stopt lopende runs.
func (s *Service) SetToolOff(ctx context.Context, actor events.Actor, tool string, clusterID, nodeID *uuid.UUID, off bool) error {
	if _, ok := toolInfo(tool); !ok {
		return &FieldError{"Onbekende tool."}
	}
	if (clusterID == nil) == (nodeID == nil) {
		return &FieldError{"Kies een cluster of een node."}
	}
	var user *uuid.UUID
	if actor.Type == store.ActorTypeUser {
		if id, err := uuid.Parse(actor.ID); err == nil {
			user = &id
		}
	}
	if off {
		q := `INSERT INTO security_tool_off (tool, cluster_id, created_by) VALUES ($1, $2, $3) ON CONFLICT (tool, cluster_id) WHERE cluster_id IS NOT NULL DO NOTHING`
		id := clusterID
		if nodeID != nil {
			q = `INSERT INTO security_tool_off (tool, node_id, created_by) VALUES ($1, $2, $3) ON CONFLICT (tool, node_id) WHERE node_id IS NOT NULL DO NOTHING`
			id = nodeID
		}
		if _, err := s.pool.Exec(ctx, q, tool, *id, user); err != nil {
			return err
		}
	} else if _, err := s.pool.Exec(ctx, `DELETE FROM security_tool_off WHERE tool = $1 AND (cluster_id = $2 OR node_id = $3)`, tool, clusterID, nodeID); err != nil {
		return err
	}
	subject, sid := "cluster", ""
	if clusterID != nil {
		sid = clusterID.String()
	} else {
		subject, sid = "node", nodeID.String()
	}
	action := "security.tool_on"
	if off {
		action = "security.tool_off"
	}
	s.event(ctx, actor, subject, sid, clusterID, action, map[string]any{"tool": tool})
	if !off {
		return nil
	}
	// Wachtende en lopende acties op de nodes die het raakt.
	where, arg := "WHERE n.id = $1", any(nodeID)
	if clusterID != nil {
		where, arg = "WHERE n.cluster_id = $1", any(clusterID)
	}
	nodes, err := s.nodes(ctx, where, arg)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if _, err := s.pool.Exec(ctx, `DELETE FROM tool_queue WHERE node_id = $1 AND tool = $2 AND started_at IS NULL`, n.NodeID, tool); err != nil {
			return err
		}
		var running bool
		_ = s.pool.QueryRow(ctx, `SELECT running <> '' FROM security_tools WHERE node_id = $1 AND tool = $2`, n.NodeID, tool).Scan(&running)
		if !running || !n.Online || n.Protocol < protocol.SecurityToolsSince {
			continue
		}
		if err := s.toolRequest(ctx, n, &protocol.ToolsSpec{Action: protocol.ToolStop, Tool: tool}); err != nil {
			s.log.Warn("lopende tool stoppen", "node", n.Hostname, "tool", tool, "err", err)
			continue
		}
		s.event(ctx, actor, "node", n.NodeID.String(), n.ClusterID, "security.tool_stop", map[string]any{"hostname": n.Hostname, "tool": tool})
	}
	return nil
}

// toolOffError is de fout als een actie op een uitgezette tool gevraagd
// wordt.
func toolOffError(reason string) error {
	return &FieldError{fmt.Sprintf("%s; zet hem eerst weer aan bij Kwetsbaarheden → Tools.", reason)}
}
