package httpapi

import (
	"context"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// adminNo2FAAttention (backlog 301): actieve beheerders zonder
// tweestapsverificatie. Alleen tonen; ClusterForge verandert niets aan een
// account.
func (s *Server) adminNo2FAAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT username FROM users
		WHERE disabled_at IS NULL AND role = 'admin' AND totp_enabled_at IS NULL ORDER BY lower(username)`)
	if err != nil {
		s.log.WarnContext(ctx, "beheerders zonder 2FA lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			s.log.WarnContext(ctx, "beheerders zonder 2FA lezen", "err", err)
			return nil
		}
		list = append(list, name)
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "beheerders zonder 2FA lezen", "err", err)
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "admins-no-2fa", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/instellingen#accounts",
		Title:  plural(len(list), "beheerder heeft", "beheerders hebben") + " geen tweestapsverificatie",
		Detail: names(list),
		Help: ptr("Een beheerder zonder 2FA meldt lokaal aan met alleen een wachtwoord. Wie het account gebruikt, zet 2FA aan bij Instellingen → Tweestapsverificatie. " +
			"Een koppeling met Authentik vervangt dat niet: de lokale login blijft altijd werken. Instellingen → Accounts toont wie 2FA heeft."),
	}}
}

// breakGlassAttention (backlog 328): de lokale noodweg moet werken op de dag
// dat Authentik plat ligt. Een punt als Authentik aan staat en er geen
// actief break-glass-account is, als het geen 2FA heeft, of als er al 90 dagen niet mee aangemeld is
// (een test). Alleen tonen.
func (s *Server) breakGlassAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT u.username, u.totp_enabled_at IS NOT NULL,
			coalesce(l.ts, u.created_at) < now() - interval '90 days'
		FROM users u
		LEFT JOIN LATERAL (SELECT max(e.ts) AS ts FROM events e
			WHERE e.action = 'auth.break_glass_login' AND e.subject_type = 'user' AND e.subject_id = u.id::text) l ON true
		WHERE u.break_glass AND u.disabled_at IS NULL ORDER BY lower(u.username)`)
	if err != nil {
		s.log.WarnContext(ctx, "break-glass lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var all, no2fa, stale []string
	for rows.Next() {
		var name string
		var has2fa, old bool
		if err := rows.Scan(&name, &has2fa, &old); err != nil {
			s.log.WarnContext(ctx, "break-glass lezen", "err", err)
			return nil
		}
		all = append(all, name)
		if !has2fa {
			no2fa = append(no2fa, name)
		}
		if old {
			stale = append(stale, name)
		}
	}
	if rows.Err() != nil {
		return nil
	}
	const href = "/instellingen#accounts"
	if len(all) == 0 {
		// Zonder Authentik is elk lokaal beheerdersaccount al de noodweg.
		var sso bool
		if err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT enabled FROM oidc_settings), false)`).Scan(&sso); err != nil || !sso {
			return nil
		}
		return []gen.AttentionItem{{
			Id: "break-glass-missing", Tone: gen.AttentionItemToneAmber, Count: 1, Href: href,
			Title:  "Er is geen break-glass-account",
			Detail: "Lokale noodweg als Authentik plat ligt",
			Help: ptr("Maak bij Instellingen → Accounts een aparte lokale gebruiker aan als beheerder, meld er één keer mee aan om wachtwoord en 2FA in te stellen, " +
				"en kies dan Break-glass…. Bewaar wachtwoord en 2FA offline. Elke login ermee geeft een kritieke melding."),
		}}
	}
	var out []gen.AttentionItem
	if len(no2fa) > 0 {
		out = append(out, gen.AttentionItem{
			Id: "break-glass-no-2fa", Tone: gen.AttentionItemToneAmber, Count: len(no2fa), Href: href,
			Title:  "Break-glass zonder tweestapsverificatie",
			Detail: names(no2fa),
			Help:   ptr("Meld aan met het break-glass-account en zet 2FA aan bij Instellingen → Tweestapsverificatie. Bewaar de 2FA offline, los van je gewone telefoon."),
		})
	}
	if len(stale) > 0 {
		out = append(out, gen.AttentionItem{
			Id: "break-glass-untested", Tone: gen.AttentionItemToneAmber, Count: len(stale), Href: href,
			Title:  "Break-glass al 90 dagen niet getest",
			Detail: names(stale),
			Help: ptr("Meld eens aan met het break-glass-account, in een privévenster, om te zien dat wachtwoord en 2FA nog werken. " +
				"De kritieke melding die dan komt, is de verwachte test."),
		})
	}
	return out
}

// staleAccountsAttention (backlog 315): actieve accounts die al 90 dagen
// (of sinds ze bestaan, en dat is langer dan 90 dagen) niet aanmeldden.
// Break-glass telt niet: dat heeft een eigen punt. Alleen tonen.
func (s *Server) staleAccountsAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT u.username FROM users u
		LEFT JOIN LATERAL (SELECT max(e.ts) AS ts FROM events e
			WHERE e.action = 'auth.login' AND e.subject_type = 'user' AND e.subject_id = u.id::text) l ON true
		WHERE u.disabled_at IS NULL AND NOT u.break_glass AND coalesce(l.ts, u.created_at) < now() - interval '90 days'
		ORDER BY lower(u.username)`)
	if err != nil {
		s.log.WarnContext(ctx, "ongebruikte accounts lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			s.log.WarnContext(ctx, "ongebruikte accounts lezen", "err", err)
			return nil
		}
		list = append(list, name)
	}
	if rows.Err() != nil || len(list) == 0 {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "accounts-stale", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/instellingen#accounts",
		Title:  plural(len(list), "account meldde", "accounts meldden") + " 90 dagen niet aan",
		Detail: names(list),
		Help: ptr("Een account dat niemand gebruikt, is een open deur. Kijk bij Instellingen → Accounts of het nog nodig is; zo niet, kies Uitschakelen… " +
			"(er wordt niets verwijderd en Inschakelen… kan altijd). Sluimer het punt als het account bewust blijft."),
	}}
}

// authentikDownAttention (backlog 333): inloggen via Authentik staat aan,
// maar Authentik antwoordt niet. De controle is dezelfde als die van de
// loginpagina (hoogstens één per minuut).
func (s *Server) authentikDownAttention(ctx context.Context) []gen.AttentionItem {
	o, err := s.loadOIDC(ctx)
	if err != nil || !o.Enabled || o.Issuer == "" || o.ClientID == "" {
		return nil
	}
	if s.oidcReachable(ctx, o.Issuer) {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "authentik-unreachable", Tone: gen.AttentionItemToneRed, Count: 1, Href: "/instellingen#authentik",
		Title:  "Authentik antwoordt niet",
		Detail: o.Issuer,
		Help: ptr("Inloggen via Authentik lukt nu niet; de loginpagina opent vanzelf de lokale login. Meld lokaal aan (of met het break-glass-account) " +
			"en kijk naar het Authentik-cluster: draait cf-authentik, antwoordt nginx of NPM ervoor, klopt de issuer bij Instellingen → Inloggen via Authentik (Test)."),
	}}
}

// tempExpiredAttention (backlog 336): een account met een tijdelijk
// wachtwoord (aanmaken of herstel) dat verliep zonder dat ermee aangemeld
// werd. Alleen tonen: opnieuw herstellen of uitschakelen is een knop.
func (s *Server) tempExpiredAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT username FROM users
		WHERE disabled_at IS NULL AND must_change_password AND temp_password_used_at IS NULL AND temp_password_expires_at < now()
		ORDER BY lower(username)`)
	if err != nil {
		s.log.WarnContext(ctx, "verlopen tijdelijke wachtwoorden lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil
		}
		list = append(list, name)
	}
	if rows.Err() != nil || len(list) == 0 {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "accounts-temp-expired", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/instellingen#accounts",
		Title:  plural(len(list), "account heeft", "accounts hebben") + " een verlopen tijdelijk wachtwoord",
		Detail: names(list),
		Help: ptr("Het tijdelijke wachtwoord van aanmaken of herstel is verlopen zonder dat ermee aangemeld werd. " +
			"Heeft de gebruiker het account nog nodig, kies dan Herstellen… bij Instellingen → Accounts voor een nieuw tijdelijk wachtwoord; anders Uitschakelen…."),
	}}
}
