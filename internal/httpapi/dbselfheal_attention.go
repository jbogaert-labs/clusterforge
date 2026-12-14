package httpapi

import (
	"context"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// dbSelfHealOldAgentAttention (backlog 357): een MariaDB-node waar het
// zelfherstel aan staat, maar waarvan de agent te oud is. ClusterForge
// slaat die node dan stil over.
func (s *Server) dbSelfHealOldAgentAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT n.hostname FROM db_servers d
		JOIN nodes n ON n.id = d.node_id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'mariadb' AND a.protocol_version < $1 AND coalesce(h.mode, 'auto') <> 'off'
		ORDER BY lower(n.hostname)`, protocol.StuckSince)
	if err != nil {
		s.log.WarnContext(ctx, "MariaDB-nodes zonder zelfherstel lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil
		}
		list = append(list, h)
	}
	if rows.Err() != nil || len(list) == 0 {
		return nil
	}
	help := "Het zelfherstel van een vastgelopen MariaDB (vastgelopen query afbreken, veilig herstarten, mariadb-upgrade na een start) " +
		"heeft een recente agent nodig. Werk de agents bij op Nodes met Agents bijwerken (vink Ook productie aan voor productieclusters)."
	return []gen.AttentionItem{{Id: "db-selfheal-old-agent", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/nodes",
		Title: plural(len(list), "MariaDB-node heeft", "MariaDB-nodes hebben") + " geen zelfherstel: de agent is te oud", Detail: names(list), Help: &help}}
}

// dbUpgradeFailedAttention (backlog 359): een MariaDB-node waar de laatste
// mariadb-upgrade van ClusterForge (de voorbije 7 dagen) mislukte.
// ClusterForge probeert het opnieuw na de volgende start van MariaDB.
func (s *Server) dbUpgradeFailedAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT n.hostname, coalesce(l.payload->>'error', '') FROM (
			SELECT DISTINCT ON (e.subject_id) e.subject_id, e.action, e.payload FROM events e
			WHERE e.subject_type = 'node' AND e.action IN ('cluster.database_upgrade_ran', 'cluster.database_upgrade_failed')
				AND e.ts > now() - interval '7 days'
			ORDER BY e.subject_id, e.ts DESC, e.id DESC) l
		JOIN nodes n ON n.id::text = l.subject_id
		WHERE l.action = 'cluster.database_upgrade_failed'
		ORDER BY lower(n.hostname)`)
	if err != nil {
		s.log.WarnContext(ctx, "mislukte mariadb-upgrades lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var h, e string
		if err := rows.Scan(&h, &e); err != nil {
			return nil
		}
		if e != "" {
			if r := []rune(e); len(r) > 80 {
				e = string(r[:80]) + "…"
			}
			h += " (" + e + ")"
		}
		list = append(list, h)
	}
	if rows.Err() != nil || len(list) == 0 {
		return nil
	}
	help := "ClusterForge draait mariadb-upgrade zelf na een start van MariaDB, als de node Synced is, met een timeout van 10 minuten. " +
		"Bij deze node mislukte dat. De uitvoer staat in het logboek. Draai het na het oplossen zelf op de node met " +
		"timeout 600 mariadb-upgrade --skip-write-binlog, of herstart MariaDB op een rustig moment: ClusterForge probeert het dan opnieuw."
	return []gen.AttentionItem{{Id: "db-upgrade-failed", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/logboek",
		Title: plural(len(list), "MariaDB-node: mariadb-upgrade", "MariaDB-nodes: mariadb-upgrade") + " mislukt", Detail: names(list), Help: &help}}
}
