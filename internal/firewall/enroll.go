package firewall

import (
	"context"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// enrollTemplates (hardening 13/12): elke node van een cluster uit een
// template krijgt standaard firewallbeheer, ook een nieuwe node en ook de
// mailrelay- en camera-nodes die tot nu toe niets hadden. Een node met een
// eigen stand (ook "uit") blijft zoals hij is; OPNsense en TrueNAS nooit.
func (s *Service) enrollTemplates(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `
INSERT INTO firewall_nodes (node_id, mode)
SELECT n.id, 'managed'
FROM nodes n
JOIN clusters c ON c.id = n.cluster_id AND coalesce(c.template_name, '') <> ''
JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL AND a.protocol_version >= $1
LEFT JOIN node_facts f ON f.node_id = n.id
WHERE n.lifecycle = 'active'
  AND NOT EXISTS (SELECT 1 FROM firewall_nodes fn WHERE fn.node_id = n.id)
  AND (f.facts IS NULL OR (coalesce(f.facts->'opnsense', 'null') = 'null' AND coalesce(f.facts->'truenas', 'null') = 'null'))
ON CONFLICT (node_id) DO NOTHING
RETURNING node_id`, protocol.FirewallSince)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		n, err := s.Node(ctx, id)
		if err != nil {
			continue
		}
		s.event(ctx, events.System(), &n, "firewall.mode_changed", map[string]any{"mode": "managed", "previous": "off",
			"reason": "standaard voor elke node van een template-cluster (hardening 13/12)"})
	}
	return nil
}
