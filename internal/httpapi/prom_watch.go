package httpapi

import (
	"context"
)

// promSecurity schrijft de open beveiligingsbevindingen per ernst
// (backlog 149); aanvaarde en opgeloste tellen niet. Elke ernst staat erin,
// ook met 0.
func (s *Server) promSecurity(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT severity, count(*)::int FROM security_findings WHERE status = 'open' GROUP BY 1`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: beveiliging", "err", err)
		return
	}
	c := map[string]int{"kritiek": 0, "hoog": 0, "middel": 0, "laag": 0, "info": 0}
	for rows.Next() {
		var sev string
		var n int
		if rows.Scan(&sev, &n) == nil {
			c[sev] = n
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return
	}
	m.help("clusterforge_security_findings_open", "gauge", "Open beveiligingsbevindingen per ernst (kritiek, hoog, middel, laag, info); aanvaarde tellen niet.")
	m.counts("security_findings_open", "severity", c)
}

// promUpdates schrijft per node de openstaande pakketupdates (samen en
// voor beveiliging) en of een herstart nodig is (backlog 150), zoals de
// pagina Updates ze toont. Een node waarvan de agent nog niets meldde,
// staat er niet in.
func (s *Server) promUpdates(ctx context.Context, m *promWriter) {
	if s.updates == nil {
		return
	}
	nodes, err := s.updates.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: updates", "err", err)
		return
	}
	m.help("clusterforge_updates_pending", "gauge", "Openstaande pakketupdates per node; kind=security telt alleen de beveiligingsupdates.")
	for _, n := range nodes {
		if n.Upgrades == nil {
			continue
		}
		l := map[string]string{"node": n.Hostname, "cluster": n.ClusterSlug}
		m.line("clusterforge_updates_pending", withLabel(l, "kind", "total"), float64(n.Upgrades.Total))
		m.line("clusterforge_updates_pending", withLabel(l, "kind", "security"), float64(n.Upgrades.Security))
	}
	m.help("clusterforge_node_reboot_required", "gauge", "1 als de node een herstart nodig heeft na een update.")
	for _, n := range nodes {
		if n.Upgrades == nil && !n.RebootRequired {
			continue
		}
		m.line("clusterforge_node_reboot_required", map[string]string{"node": n.Hostname, "cluster": n.ClusterSlug}, boolGauge(n.RebootRequired))
	}
}

// withLabel geeft een kopie van l met één label erbij.
func withLabel(l map[string]string, k, v string) map[string]string {
	out := make(map[string]string, len(l)+1)
	for a, b := range l {
		out[a] = b
	}
	out[k] = v
	return out
}

// promHAProxy schrijft wat de HAProxy-bewaking zag (backlog 151): per
// server met een probleem een regel met zijn status, per backend die
// helemaal plat ligt een regel, en hoeveel nodes gelezen werden. Alleen
// problemen worden bewaard; een gezonde server staat er dus niet in.
func (s *Server) promHAProxy(m *promWriter) {
	if s.haproxy == nil {
		return
	}
	n, at := s.haproxy.Watched()
	m.help("clusterforge_haproxy_nodes", "gauge", "Nodes waarop HAProxy gelezen werd.")
	m.line("clusterforge_haproxy_nodes", nil, float64(n))
	if !at.IsZero() {
		m.help("clusterforge_haproxy_checked_timestamp_seconds", "gauge", "Wanneer HAProxy laatst gelezen werd (unix).")
		m.line("clusterforge_haproxy_checked_timestamp_seconds", nil, float64(at.Unix()))
	}
	probs := s.haproxy.Problems()
	m.help("clusterforge_haproxy_server_problem", "gauge", "1 per HAProxy-server die niet UP is, met zijn status (DOWN, MAINT, ...) en de laatste check.")
	for _, p := range probs {
		m.line("clusterforge_haproxy_server_problem", map[string]string{"node": p.Hostname, "backend": p.Backend, "server": p.Server,
			"status": p.Status, "check": p.Check}, 1)
	}
	m.help("clusterforge_haproxy_backend_down", "gauge", "1 per HAProxy-backend zonder enige server UP.")
	seen := map[[2]string]bool{}
	for _, p := range probs {
		k := [2]string{p.Hostname, p.Backend}
		if p.BackendDown && !seen[k] {
			seen[k] = true
			m.line("clusterforge_haproxy_backend_down", map[string]string{"node": p.Hostname, "backend": p.Backend}, 1)
		}
	}
}
