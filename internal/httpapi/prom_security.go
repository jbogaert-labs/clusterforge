package httpapi

import (
	"context"
)

// promLogins schrijft de logins van de voorbije 24 uur per uitkomst
// (backlog 138): gelukt, mislukt en vanaf een nieuw adres. Elke uitkomst
// staat erin, ook met 0, zodat een alarm op een stijging werkt.
func (s *Server) promLogins(ctx context.Context, m *promWriter) {
	var ok, failed, newIP int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action = 'auth.login')::int,
			count(*) FILTER (WHERE action = 'auth.login_failed')::int,
			count(*) FILTER (WHERE action = 'auth.login_new_ip' AND coalesce(payload->>'first', '') <> 'true')::int
		FROM events WHERE action IN ('auth.login', 'auth.login_failed', 'auth.login_new_ip') AND ts >= now() - interval '24 hours'`).Scan(&ok, &failed, &newIP); err != nil {
		s.log.WarnContext(ctx, "metrics: logins", "err", err)
		return
	}
	m.help("clusterforge_logins_24h", "gauge", "Logins de voorbije 24 uur per uitkomst (new_ip: vanaf een nog onbekend adres, de eerste login niet meegeteld).")
	m.counts("logins_24h", "outcome", map[string]int{"success": ok, "failed": failed, "new_ip": newIP})
}

// promAccounts schrijft hoeveel actieve accounts er zijn, hoeveel zonder
// 2FA (ook alleen de beheerders) en hoeveel aan Authentik gekoppeld
// (backlog 296). Elke soort staat erin, ook met 0.
func (s *Server) promAccounts(ctx context.Context, m *promWriter) {
	var total, no2fa, adminNo2fa, linked, bg, bgUntested, stale int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int,
			count(*) FILTER (WHERE totp_enabled_at IS NULL)::int,
			count(*) FILTER (WHERE totp_enabled_at IS NULL AND role = 'admin')::int,
			count(*) FILTER (WHERE oidc_subject IS NOT NULL)::int,
			count(*) FILTER (WHERE break_glass)::int,
			count(*) FILTER (WHERE break_glass AND coalesce((SELECT max(e.ts) FROM events e WHERE e.action = 'auth.break_glass_login'
				AND e.subject_type = 'user' AND e.subject_id = u.id::text), u.created_at) < now() - interval '90 days')::int,
			count(*) FILTER (WHERE NOT break_glass AND coalesce((SELECT max(e.ts) FROM events e WHERE e.action = 'auth.login'
				AND e.subject_type = 'user' AND e.subject_id = u.id::text), u.created_at) < now() - interval '90 days')::int
		FROM users u WHERE disabled_at IS NULL`).Scan(&total, &no2fa, &adminNo2fa, &linked, &bg, &bgUntested, &stale); err != nil {
		s.log.WarnContext(ctx, "metrics: accounts", "err", err)
		return
	}
	m.help("clusterforge_accounts", "gauge", "Actieve accounts: total, without_2fa, admin_without_2fa, authentik_linked, break_glass, break_glass_untested (90 dagen geen login) en stale (90 dagen geen login, zonder break-glass).")
	m.counts("accounts", "kind", map[string]int{"total": total, "without_2fa": no2fa, "admin_without_2fa": adminNo2fa, "authentik_linked": linked,
		"break_glass": bg, "break_glass_untested": bgUntested, "stale": stale})
}

// promOIDC (backlog 334): staat inloggen via Authentik aan, en antwoordt
// Authentik (dezelfde controle als de loginpagina, hoogstens één per
// minuut). Uit: reachable 0, het alarm kijkt ook naar enabled.
func (s *Server) promOIDC(ctx context.Context, m *promWriter) {
	o, err := s.loadOIDC(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: Authentik", "err", err)
		return
	}
	enabled, reachable := 0, 0
	if o.Enabled && o.Issuer != "" && o.ClientID != "" {
		enabled = 1
		if s.oidcReachable(ctx, o.Issuer) {
			reachable = 1
		}
	}
	m.help("clusterforge_oidc", "gauge", "Inloggen via Authentik: enabled (1 als het aan staat) en reachable (1 als Authentik antwoordt; 0 als het uit staat).")
	m.counts("oidc", "kind", map[string]int{"enabled": enabled, "reachable": reachable})
}
