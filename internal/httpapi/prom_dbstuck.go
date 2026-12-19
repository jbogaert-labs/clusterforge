package httpapi

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/databases"
)

// promDBStuck (backlog 356): per MariaDB-node of hij nu vastzit en hoe
// lang, en per cluster de ingrepen van het zelfherstel in 24 uur.
func (s *Server) promDBStuck(ctx context.Context, m *promWriter) {
	var stuck map[uuid.UUID]databases.StuckNode
	if s.databases != nil {
		stuck = s.databases.StuckNow()
	}
	s.promDBStuckFrom(ctx, m, stuck, time.Now())
}

func (s *Server) promDBStuckFrom(ctx context.Context, m *promWriter, stuck map[uuid.UUID]databases.StuckNode, now time.Time) {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, coalesce(c.name, ''), coalesce(c.environment::text, ''), coalesce(h.mode, 'auto')
		FROM db_servers d JOIN nodes n ON n.id = d.node_id
		LEFT JOIN clusters c ON c.id = n.cluster_id LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'mariadb' ORDER BY lower(n.hostname)`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: vastgelopen MariaDB", "err", err)
		return
	}
	type node struct {
		id                     uuid.UUID
		host, cluster, env, md string
	}
	var nodes []node
	for rows.Next() {
		var n node
		if err := rows.Scan(&n.id, &n.host, &n.cluster, &n.env, &n.md); err != nil {
			rows.Close()
			return
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: vastgelopen MariaDB", "err", err)
		return
	}
	rows.Close()
	m.help("clusterforge_db_stuck", "gauge", "1 als een MariaDB-node nu vastzit volgens het zelfherstel; mode is de stand (auto, notify, off).")
	for _, n := range nodes {
		_, ok := stuck[n.id]
		m.line("clusterforge_db_stuck", map[string]string{"node": n.host, "cluster": n.cluster, "environment": n.env, "mode": n.md}, boolGauge(ok))
	}
	m.help("clusterforge_db_stuck_seconds", "gauge", "Hoe lang een MariaDB-node al vastzit, in seconden; alleen nodes die nu vastzitten.")
	for _, n := range nodes {
		if st, ok := stuck[n.id]; ok {
			m.line("clusterforge_db_stuck_seconds", map[string]string{"node": n.host, "cluster": n.cluster, "environment": n.env}, now.Sub(st.Since).Seconds())
		}
	}
	acts, err := s.pool.Query(ctx, `SELECT coalesce(c.name, ''), e.action, count(*)::float8
		FROM events e LEFT JOIN clusters c ON c.id = e.cluster_id
		WHERE e.action IN ('cluster.database_stuck', 'cluster.database_stuck_killed', 'cluster.database_stuck_restarted', 'cluster.database_stuck_alarm')
			AND e.ts > now() - interval '24 hours'
		GROUP BY 1, 2 ORDER BY 1, 2`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: ingrepen zelfherstel", "err", err)
		return
	}
	defer acts.Close()
	short := map[string]string{
		"cluster.database_stuck": "detected", "cluster.database_stuck_killed": "killed",
		"cluster.database_stuck_restarted": "restarted", "cluster.database_stuck_alarm": "alarm",
	}
	m.help("clusterforge_db_stuck_actions_24h", "gauge", "Zelfherstel van MariaDB de voorbije 24 uur per cluster: detected, killed, restarted, alarm.")
	for acts.Next() {
		var cluster, action string
		var n float64
		if err := acts.Scan(&cluster, &action, &n); err != nil {
			return
		}
		m.line("clusterforge_db_stuck_actions_24h", map[string]string{"cluster": cluster, "action": short[action]}, n)
	}
	if err := acts.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: ingrepen zelfherstel", "err", err)
	}
}
