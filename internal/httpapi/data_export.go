package httpapi

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Jonasz1996/clusterforge/internal/certs"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Jonas 1/12, punt 1: dieper inzicht in data en flows. Naast /metrics (de
// stand nu, voor Prometheus) geeft /data de geschiedenis als tabellen, voor
// Power BI, Excel of een eigen script: één rij per cluster, incident, dag,
// taak of stroom door de firewall. Alleen lezen, met een API-token met
// scope metrics voor alle clusters, net als /metrics.

// dataMaxDays is hoe ver een aanvraag terug mag gaan.
const dataMaxDays = 400

// dataMaxRows begrenst één antwoord; staat er meer, dan zegt de kop
// X-ClusterForge-Truncated het.
const dataMaxRows = 50000

// dataSet is één tabel. SQL krijgt $1 = van en $2 = tot (tot niet
// inbegrepen); een set zonder tijd negeert ze.
type dataSet struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Timed       bool     `json:"timed"`
	Columns     []string `json:"columns"`
	sql         string
	// rows maakt de rijen zelf in plaats van met sql.
	rows func(s *Server, ctx context.Context, from, to time.Time) ([][]any, error)
}

var dataSets = []dataSet{
	{
		Name: "clusters", Description: "Elk cluster met zijn toestand nu.",
		Columns: []string{"cluster_id", "name", "slug", "type", "environment", "status", "status_reason", "status_since", "nodes", "created_at"},
		sql: `SELECT c.id::text, c.name, c.slug, c.type, c.environment::text, c.status, c.status_reason, c.status_since,
			(SELECT count(*) FROM nodes n WHERE n.cluster_id = c.id)::int, c.created_at
			FROM clusters c ORDER BY lower(c.name)`,
	},
	{
		Name: "nodes", Description: "Elke node met cluster, adres, agent en toestand nu.",
		Columns: []string{"node_id", "hostname", "cluster", "environment", "role", "primary_ip", "status", "status_reason", "agent_version", "agent_last_seen", "proxmox_vmid", "created_at"},
		sql: `SELECT n.id::text, n.hostname, coalesce(c.name, ''), coalesce(c.environment::text, ''), n.role, coalesce(host(n.primary_ip), ''),
			n.status, n.status_reason, coalesce(a.version, ''), a.last_seen_at, n.pve_vmid, n.created_at
			FROM nodes n LEFT JOIN clusters c ON c.id = n.cluster_id LEFT JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
			ORDER BY lower(n.hostname)`,
	},
	{
		// Backlog 257: elke VIP met zijn eigenaar nu en hoe vaak hij de
		// voorbije 24 uur wisselde, zoals clusterforge_vip_owner_changes_24h.
		Name: "vips", Description: "Elke VIP: adres, cluster, interface, eigenaar nu, sinds wanneer en hoe vaak hij de voorbije 24 uur van eigenaar wisselde.",
		Columns: []string{"vip_id", "address", "cluster", "environment", "interface", "vrid", "description", "owner", "owner_since", "changes_24h"},
		sql: `SELECT v.id::text, host(v.address), coalesce(c.name, ''), coalesce(c.environment::text, ''), v.interface, v.vrid, v.description,
			coalesce(n.hostname, ''), v.owner_since,
			(SELECT count(*) FROM events e WHERE e.subject_type = 'vip' AND e.subject_id = v.id::text AND e.action = 'vip.owner_changed' AND e.ts >= now() - interval '24 hours')
			FROM vips v LEFT JOIN clusters c ON c.id = v.cluster_id LEFT JOIN nodes n ON n.id = v.owner_node_id
			ORDER BY v.address`,
	},
	{
		// Backlog 259: open en aanvaarde beveiligingsbevindingen, zoals
		// clusterforge_security_findings_open ze telt; opgeloste niet.
		Name: "findings", Description: "Elke open of aanvaarde beveiligingsbevinding: soort, onderwerp, node, cluster, ernst, titel, status, eerst en laatst gezien, dagen open en tot wanneer aanvaard.",
		Columns: []string{"finding_id", "kind", "subject", "node", "cluster", "environment", "severity", "title", "status", "first_seen", "last_seen", "days_open", "accepted_until"},
		sql: `SELECT f.id::text, f.kind, f.subject, coalesce(n.hostname, ''), coalesce(c.name, ''), coalesce(c.environment::text, ''),
			f.severity, f.title, f.status, f.first_seen, f.last_seen,
			floor(extract(epoch FROM now() - f.first_seen) / 86400)::int, f.accepted_until
			FROM security_findings f LEFT JOIN nodes n ON n.id = f.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
			WHERE f.status <> 'opgelost'
			ORDER BY array_position(ARRAY['kritiek','hoog','middel','laag','info'], f.severity), f.first_seen`,
	},
	{
		// Backlog 280: elke snapshot die ClusterForge nam (vóór een update of
		// vóór Toepassen), ook teruggezette en verwijderde.
		Name: "update_snapshots", Description: "Elke snapshot die ClusterForge in Proxmox nam vóór een update of vóór Toepassen: node, cluster, gast, taak, genomen, teruggezet, verwijderd (en door wie) en hoe oud.",
		Columns: []string{"snapshot_id", "node", "cluster", "environment", "proxmox_host", "guest_type", "vmid", "name", "job_id", "job_kind", "taken_at", "rolled_back_at", "deleted_at", "deleted_by", "age_days"},
		sql: `SELECT s.id::text, n.hostname, coalesce(c.name, ''), coalesce(c.environment::text, ''), h.hostname, s.guest_type, s.vmid, s.name,
			coalesce(s.job_id::text, ''), coalesce(j.kind, ''), s.taken_at, s.rolled_back_at, s.deleted_at, coalesce(u.username, ''),
			floor(extract(epoch FROM coalesce(s.deleted_at, now()) - s.taken_at) / 86400)::int
			FROM update_snapshots s JOIN nodes n ON n.id = s.node_id JOIN nodes h ON h.id = s.host_node_id
			LEFT JOIN clusters c ON c.id = n.cluster_id LEFT JOIN jobs j ON j.id = s.job_id LEFT JOIN users u ON u.id = s.deleted_by
			ORDER BY s.taken_at DESC`,
	},
	{
		// Backlog 295: elk account met 2FA en Authentik-koppeling, zonder
		// wachtwoorden, geheimen of adressen.
		Name: "users", Description: "Elk account: rol, 2FA, aan Authentik gekoppeld, uitgeschakeld, aangemaakt, laatste login (en hoe), het aantal logins in 30 dagen, break-glass en of er een ongebruikt tijdelijk wachtwoord openstaat (tot wanneer). Geen wachtwoorden, geheimen of adressen.",
		Columns: []string{"username", "role", "totp_enabled", "authentik_linked", "disabled", "created_at", "last_login_at", "last_login_method", "logins_30d", "break_glass", "temp_password_until"},
		sql: `SELECT u.username, u.role::text, u.totp_enabled_at IS NOT NULL, u.oidc_subject IS NOT NULL, u.disabled_at IS NOT NULL, u.created_at,
				l.ts, coalesce(l.method, ''),
				(SELECT count(*) FROM events e WHERE e.action = 'auth.login' AND e.subject_type = 'user' AND e.subject_id = u.id::text AND e.ts > now() - interval '30 days'),
				u.break_glass, CASE WHEN u.must_change_password AND u.temp_password_used_at IS NULL THEN u.temp_password_expires_at END
			FROM users u
			LEFT JOIN LATERAL (SELECT e.ts, e.payload->>'method' AS method FROM events e
				WHERE e.action = 'auth.login' AND e.subject_type = 'user' AND e.subject_id = u.id::text ORDER BY e.ts DESC LIMIT 1) l ON true
			ORDER BY u.disabled_at IS NOT NULL, lower(u.username)`,
	},
	{
		// Backlog 267: Wat moet ik doen per dag en kleur (red, amber): het
		// hoogste aantal regels tegelijk en het laatste van de dag.
		Name: "attention_daily", Description: "Wat moet ik doen per dag en kleur (red, amber): het hoogste aantal regels tegelijk die dag en het laatste aantal. Begint bij deze versie.", Timed: true,
		Columns: []string{"day", "tone", "max_count", "last_count"},
		sql: `SELECT day::text, tone, max_count, last_count
			FROM attention_daily WHERE day >= ($1 AT TIME ZONE $3)::date AND day < ($2 AT TIME ZONE $3)::date + 1 ORDER BY day, tone`,
	},
	{
		Name: "uptime_daily", Description: "Per cluster en per dag: hoe lang plat en verminderd, en het uptimepercentage.", Timed: true,
		Columns: []string{"day", "cluster_id", "cluster", "environment", "uptime_percent", "down_seconds", "degraded_seconds", "outages"},
		rows:    dataUptimeDaily,
	},
	{
		Name: "incidents", Description: "Elk incident dat in de periode begon, met duur, wat geraakt was en de notitie over de oorzaak (1000 tekens).", Timed: true,
		// Backlog 235: met de notitie (de oorzaak, zoals iemand ze opschreef)
		// en wie ze het laatst schreef. Een incident sluit altijd vanzelf,
		// zodra alles weer werkt; "wie sloot" is dus de notitie.
		Columns: []string{"number", "title", "severity", "status", "started_at", "resolved_at", "duration_minutes", "clusters", "subjects", "caused_by_test", "note", "note_by"},
		sql: `SELECT i.number, i.title, i.severity, i.status, i.started_at, i.resolved_at,
			CASE WHEN i.resolved_at IS NULL THEN NULL ELSE round(extract(epoch FROM i.resolved_at - i.started_at) / 60)::bigint END,
			coalesce((SELECT string_agg(DISTINCT c.name, ', ') FROM incident_subjects s JOIN clusters c ON c.id = s.cluster_id WHERE s.incident_id = i.id), ''),
			coalesce((SELECT string_agg(s.name, ', ' ORDER BY s.name) FROM incident_subjects s WHERE s.incident_id = i.id), ''),
			i.caused_by_test, left(i.note, 1000),
			coalesce((SELECT u.username FROM events e JOIN users u ON u.id::text = e.actor_id
				WHERE e.subject_type = 'incident' AND e.subject_id = i.id::text AND e.action = 'incident.note_updated'
				ORDER BY e.ts DESC LIMIT 1), '')
			FROM incidents i WHERE i.started_at >= $1 AND i.started_at < $2 ORDER BY i.started_at`,
	},
	{
		Name: "jobs_daily", Description: "Taken per dag, soort en uitkomst, met de gemiddelde duur.", Timed: true,
		Columns: []string{"day", "kind", "status", "count", "avg_seconds"},
		sql: `SELECT (date_trunc('day', created_at AT TIME ZONE $3))::date::text, kind, status::text, count(*)::bigint,
			round(avg(extract(epoch FROM finished_at - started_at)))::bigint
			FROM jobs WHERE created_at >= $1 AND created_at < $2 GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`,
	},
	{
		// Backlog 226: één rij per taak, om de traagste en de mislukte te vinden.
		Name: "jobs", Description: "Elke taak die in de periode begon: soort, titel, uitkomst, cluster, node, pogingen en duur; de fout ingekort tot 300 tekens.", Timed: true,
		Columns: []string{"job_id", "created_at", "kind", "title", "status", "cluster", "node", "attempts", "started_at", "finished_at", "duration_seconds", "error"},
		sql: `SELECT j.id::text, j.created_at, j.kind, j.title, j.status::text, coalesce(c.name, ''), coalesce(n.hostname, ''), j.attempts,
				j.started_at, j.finished_at, round(extract(epoch FROM j.finished_at - j.started_at))::bigint, left(j.error, 300)
			FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id LEFT JOIN nodes n ON n.id = j.node_id
			WHERE j.created_at >= $1 AND j.created_at < $2 ORDER BY j.created_at`,
	},
	{
		// Backlog 285: elke Toepassen (cluster.apply) die in de periode begon.
		Name: "rollouts", Description: "Elke Toepassen (cluster.apply) die in de periode begon: cluster, template, versie, revisie, soort, wie, uitkomst, aantal nodes, snapshots, duur, de fout ingekort tot 300 tekens en bij een mislukte de stap en de node waar ze stopte.", Timed: true,
		Columns: []string{"job_id", "created_at", "cluster", "environment", "template", "version", "revision", "mode", "all_steps", "requested_by", "status", "nodes", "snapshots", "started_at", "finished_at", "duration_seconds", "error", "failed_step", "failed_node"},
		sql: `SELECT j.id::text, j.created_at, coalesce(c.name, j.params->>'cluster', ''), coalesce(c.environment::text, j.params->>'environment', ''),
				coalesce(j.params->>'template', ''), coalesce(j.params->>'version', ''), coalesce((j.params->>'revision')::int, 0),
				coalesce(j.params->>'mode', ''), coalesce((j.params->>'all')::boolean, false), coalesce(u.username, ''), j.status::text,
				coalesce(jsonb_array_length(CASE WHEN jsonb_typeof(j.params->'nodes') = 'array' THEN j.params->'nodes' END), 0),
				(SELECT count(*) FROM update_snapshots s WHERE s.job_id = j.id),
				j.started_at, j.finished_at, round(extract(epoch FROM j.finished_at - j.started_at))::bigint, left(j.error, 300),
				coalesce(fs.name, ''), coalesce(substring(fs.name from '^(?:Toepassen op|Herstel op|Snapshot van|VM) (\S+)'), '')
			FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id LEFT JOIN users u ON u.id = j.requested_by
			LEFT JOIN LATERAL (SELECT s.name FROM job_steps s WHERE s.job_id = j.id AND s.status = 'failed' ORDER BY s.seq LIMIT 1) fs ON true
			WHERE j.kind = 'cluster.apply' AND j.created_at >= $1 AND j.created_at < $2 ORDER BY j.created_at`,
	},
	{
		Name: "events_daily", Description: "Regels in het logboek per dag en soort: wat er gebeurde, hoe vaak.", Timed: true,
		Columns: []string{"day", "action", "count"},
		sql: `SELECT (date_trunc('day', ts AT TIME ZONE $3))::date::text, action, count(*)::bigint
			FROM events WHERE ts >= $1 AND ts < $2 GROUP BY 1, 2 ORDER BY 1, 2`,
	},
	{
		// Backlog 225: logins over maanden. Geen adressen en niets van wat
		// er getypt werd; een mislukte poging zonder bekende gebruiker heeft
		// een lege user.
		Name: "logins_daily", Description: "Logins per dag, gebruiker en uitkomst (ok of failed), met de manier (wachtwoord, Authentik) of de reden van mislukken.", Timed: true,
		Columns: []string{"day", "user", "outcome", "method", "reason", "count"},
		sql: `SELECT (date_trunc('day', e.ts AT TIME ZONE $3))::date::text, coalesce(u.username, ''),
				CASE e.action WHEN 'auth.login' THEN 'ok' ELSE 'failed' END,
				coalesce(e.payload->>'method', ''), coalesce(e.payload->>'reason', ''), count(*)::bigint
			FROM events e LEFT JOIN users u ON u.id::text = e.subject_id
			WHERE e.action IN ('auth.login', 'auth.login_failed') AND e.ts >= $1 AND e.ts < $2
			GROUP BY 1, 2, 3, 4, 5 ORDER BY 1, 2, 3, 4, 5`,
	},
	{
		// Backlog 354: wie deed wat met welk account, over maanden. Elke
		// regel over een bestaand account (aanmaken, rol, 2FA, wachtwoord,
		// logins, sessies), met wie het deed en de manier van aanmelden.
		// Geen adressen en niets van wat er getypt werd.
		Name: "account_events", Description: "Elke wijziging en login van een account: tijd, account, soort, door wie (gebruiker, system of agent) en de manier van aanmelden. Geen adressen of geheimen.", Timed: true,
		Columns: []string{"ts", "account", "action", "by", "method"},
		sql: `SELECT e.ts, u.username, e.action,
				CASE WHEN e.actor_type = 'user' THEN coalesce(a.username, '') ELSE e.actor_type::text END,
				coalesce(e.payload->>'method', '')
			FROM events e JOIN users u ON u.id::text = e.subject_id
			LEFT JOIN users a ON e.actor_type = 'user' AND a.id::text = e.actor_id
			WHERE e.subject_type = 'user' AND e.ts >= $1 AND e.ts < $2
			ORDER BY e.ts, e.id`,
	},
	{
		// Backlog 360: elke keer dat een MariaDB vastzat, met hoe lang en
		// wat ClusterForge deed. Een episode loopt van "zit vast" tot "zit
		// niet meer vast" op dezelfde node; zonder einde loopt ze nog.
		Name: "db_stuck", Description: "Elke keer dat een MariaDB-node vastzat (zelfherstel): begin, node, cluster, reden, einde, duur, hoeveel queries afgebroken, herstart, alarm en wat hielp. Zonder einde zit hij nog vast.", Timed: true,
		Columns: []string{"started_at", "node", "cluster", "environment", "reason", "resolved_at", "duration_seconds", "killed", "restarted", "alarm", "did"},
		sql: `SELECT d.ts, coalesce(d.payload->>'hostname', ''), coalesce(c.name, ''), coalesce(c.environment::text, ''), coalesce(d.payload->>'reason', ''),
				r.ts, extract(epoch FROM coalesce(r.ts, now()) - d.ts)::int,
				(SELECT count(*) FROM events k WHERE k.subject_type = 'node' AND k.subject_id = d.subject_id AND k.action = 'cluster.database_stuck_killed' AND k.ts >= d.ts AND k.ts <= coalesce(r.ts, now()))::int,
				(SELECT count(*) FROM events k WHERE k.subject_type = 'node' AND k.subject_id = d.subject_id AND k.action = 'cluster.database_stuck_restarted' AND k.ts >= d.ts AND k.ts <= coalesce(r.ts, now()))::int,
				EXISTS (SELECT 1 FROM events k WHERE k.subject_type = 'node' AND k.subject_id = d.subject_id AND k.action = 'cluster.database_stuck_alarm' AND k.ts >= d.ts AND k.ts <= coalesce(r.ts, now())),
				coalesce(r.payload->>'did', '')
			FROM events d
			LEFT JOIN clusters c ON c.id = d.cluster_id
			LEFT JOIN LATERAL (SELECT e.ts, e.payload FROM events e WHERE e.subject_type = 'node' AND e.subject_id = d.subject_id
				AND e.action = 'cluster.database_stuck_resolved' AND e.ts >= d.ts ORDER BY e.ts, e.id LIMIT 1) r ON true
			WHERE d.action = 'cluster.database_stuck' AND d.subject_type = 'node' AND d.ts >= $1 AND d.ts < $2
			ORDER BY d.ts, d.id`,
	},
	{
		// Backlog 202: de ruis van de meldingen (Jonas 1/12, punt 3).
		Name: "notify_daily", Description: "Meldingen per dag, soort en uitkomst: los gestuurd, gebundeld of tegengehouden (herhaling, gedempt, grens, stille uren).", Timed: true,
		Columns: []string{"day", "event", "level", "outcome", "count"},
		sql: `SELECT (date_trunc('day', ts AT TIME ZONE $3))::date::text, event, level, outcome, count(*)::bigint
			FROM notify_log WHERE ts >= $1 AND ts < $2 GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4`,
	},
	{
		// Backlog 233: afleveringen per kanaal; tests tellen apart.
		Name: "notify_channels", Description: "Afleveringen per dag en meldingskanaal: gelukt, mislukt en hoeveel daarvan tests waren (30 dagen bewaard).", Timed: true,
		Columns: []string{"day", "channel", "kind", "sent", "failed", "tests"},
		sql: `SELECT (date_trunc('day', ts AT TIME ZONE $3))::date::text, channel, kind,
				count(*) FILTER (WHERE ok)::bigint, count(*) FILTER (WHERE NOT ok)::bigint, count(*) FILTER (WHERE test)::bigint
			FROM notify_deliveries WHERE ts >= $1 AND ts < $2 GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`,
	},
	{
		// Backlog 224: welke titel het meeste lawaai maakt, per dag.
		Name: "notify_titles", Description: "Meldingen per dag, soort en titel: hoeveel er kwamen, los gingen, gebundeld of tegengehouden werden.", Timed: true,
		Columns: []string{"day", "event", "title", "count", "sent", "bundled", "held"},
		sql: `SELECT (date_trunc('day', ts AT TIME ZONE $3))::date::text, event, title, count(*)::bigint,
				count(*) FILTER (WHERE outcome = 'sent')::bigint, count(*) FILTER (WHERE outcome = 'bundled')::bigint,
				count(*) FILTER (WHERE outcome NOT IN ('sent', 'bundled'))::bigint
			FROM notify_log WHERE ts >= $1 AND ts < $2 GROUP BY 1, 2, 3 ORDER BY 1, 4 DESC, 2, 3`,
	},
	{
		// Backlog 249: alle certificaten die ClusterForge ziet, zoals de
		// pagina Certificaten ze toont.
		Name: "certificates", Description: "Elk certificaat (op nodes, in NPM en in Proxmox): naam, waar, bron, uitgever, vervaldatum, dagen nog geldig en status.",
		Columns: []string{"name", "where", "cluster", "source", "issuer", "not_after", "days_left", "status", "lets_encrypt", "self_signed"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			src, err := certs.Read(ctx, s.q, s.publish)
			if err != nil {
				return nil, err
			}
			out := [][]any{}
			for _, it := range certs.Build(src, time.Now()).Items {
				cl := ""
				if it.Cluster != nil {
					cl = it.Cluster.Name
				}
				var days any
				if it.NotAfter != nil {
					days = it.Days
				}
				out = append(out, []any{it.Name, it.Where, cl, it.Source, it.Issuer, it.NotAfter, days, it.Status, it.LetsEncrypt, it.SelfSigned})
			}
			return out, nil
		},
	},
	{
		// Backlog 258: openstaande updates per node, zoals de pagina Updates
		// en clusterforge_updates_pending ze tonen. Een node waarvan de agent
		// nog niets meldde, heeft lege getallen.
		Name: "updates", Description: "Per node: openstaande pakketupdates, waarvan voor beveiliging, of een herstart nodig is, wanneer apt de lijst laatst ververste en of het een Proxmox-host is.",
		Columns: []string{"node", "cluster", "environment", "online", "pending", "security", "reboot_required", "apt_updated_at", "facts_at", "proxmox_host"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			out := [][]any{}
			if s.updates == nil {
				return out, nil
			}
			nodes, err := s.updates.Overview(ctx)
			if err != nil {
				return nil, err
			}
			for _, n := range nodes {
				var pending, security any
				if n.Upgrades != nil {
					pending, security = n.Upgrades.Total, n.Upgrades.Security
				}
				var apt any
				if !n.AptUpdatedAt.IsZero() {
					apt = n.AptUpdatedAt
				}
				out = append(out, []any{n.Hostname, n.ClusterName, n.ClusterEnv, n.Online, pending, security, n.RebootRequired, apt, n.FactsAt, n.PVEHost})
			}
			return out, nil
		},
	},
	{
		// Backlog 248: elke agent met zijn versie tegenover wat de server
		// aanbiedt, zoals Nodes → Agents bijwerken ze toont.
		Name: "agents", Description: "Elke agent: node, cluster, versie, architectuur, online, laatst gezien en zijn toestand tegenover de agent die de server aanbiedt (current, outdated, failed, manual, newer, unknown).",
		Columns: []string{"node", "cluster", "environment", "version", "arch", "online", "last_seen_at", "state", "why", "auto"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			out := [][]any{}
			if s.upgrades == nil {
				return out, nil
			}
			ov, err := s.upgrades.Overview(ctx)
			if err != nil {
				return nil, err
			}
			seen := map[string]*time.Time{}
			rows, err := s.pool.Query(ctx, `SELECT node_id::text, last_seen_at FROM agents WHERE revoked_at IS NULL`)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var id string
				var at *time.Time
				if err := rows.Scan(&id, &at); err != nil {
					rows.Close()
					return nil, err
				}
				seen[id] = at
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			for _, a := range ov.Agents {
				out = append(out, []any{a.Hostname, a.ClusterName, a.ClusterEnv, a.Version, a.Arch, a.Online, seen[a.NodeID.String()], a.State, a.Why, a.Auto})
			}
			return out, nil
		},
	},
	{
		// Backlog 247: wat nu gedempt is (soort, titel of cluster).
		Name: "muted", Description: "Wat nu gedempt is: een soort melding, één titel of een cluster, met sinds en tot wanneer (leeg is voor altijd) en hoeveel er de laatste 24 uur tegengehouden werd.",
		Columns: []string{"key", "label", "since", "until", "held_24h"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			out := [][]any{}
			if s.notify == nil {
				return out, nil
			}
			n, err := s.notify.Noise(ctx, 1)
			if err != nil {
				return nil, err
			}
			for _, m := range n.Muted {
				out = append(out, []any{m.Event, m.Label, m.Since, m.Until, m.Held})
			}
			return out, nil
		},
	},
	{
		// Backlog 212: Wat moet ik doen, nu.
		Name: "attention", Description: "Wat moet ik doen nu: elke regel met kleur, aantal en sinds wanneer hij er staat. Wat weggezet is, staat er niet in.",
		Columns: []string{"id", "tone", "title", "detail", "count", "since", "href"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			items, err := s.attentionShared(ctx)
			if err != nil {
				return nil, err
			}
			out := make([][]any, 0, len(items))
			for _, it := range items {
				out = append(out, []any{it.Id, string(it.Tone), it.Title, it.Detail, it.Count, it.Since, it.Href})
			}
			return out, nil
		},
	},
	{
		// Backlog 213: capaciteit nu, met de trend.
		Name: "capacity", Description: "Per schijf, datastore en host de bezetting nu, de groei per week en over hoeveel dagen hij vol zit (leeg zonder groei).",
		Columns: []string{"kind", "name", "location", "used_bytes", "size_bytes", "percent", "per_week_bytes", "days_left", "soon"},
		rows: func(s *Server, ctx context.Context, _, _ time.Time) ([][]any, error) {
			if s.capacity == nil {
				return nil, nil
			}
			items, _, err := s.capacity.List(ctx)
			if err != nil {
				return nil, err
			}
			round := func(v *float64) any {
				if v == nil {
					return nil
				}
				return math.Round(*v*10) / 10
			}
			out := make([][]any, 0, len(items))
			for _, it := range items {
				out = append(out, []any{it.Kind, it.Label, it.Location, it.Used, it.Size, math.Round(it.Percent*10) / 10, round(it.PerWeek), round(it.DaysLeft), it.Soon})
			}
			return out, nil
		},
	},
	{
		Name: "capacity_daily", Description: "Per dag de bezetting van elke schijf, datastore en host, voor een eigen trend.", Timed: true,
		Columns: []string{"day", "kind", "name", "location", "used_bytes", "size_bytes"},
		sql: `SELECT day::text, kind, label, location, used_bytes, size_bytes
			FROM capacity_history WHERE day >= ($1 AT TIME ZONE $3)::date AND day < ($2 AT TIME ZONE $3)::date + 1 ORDER BY day, kind, label`,
	},
	{
		Name: "backups", Description: "Per bewaakte VM de nieuwste back-up en of die vers is.",
		Columns: []string{"cluster", "node", "proxmox", "vmid", "freshness", "latest_backup_at", "changed_at"},
		sql: `SELECT coalesce(c.name, ''), coalesce(n.hostname, w.label, ''), pc.name, b.vmid, b.freshness, b.latest_backup_at, b.changed_at
			FROM backup_status b JOIN proxmox_connections pc ON pc.id = b.connection_id
			LEFT JOIN nodes n ON n.proxmox_id = b.connection_id AND n.pve_vmid = b.vmid
			LEFT JOIN clusters c ON c.id = n.cluster_id
			LEFT JOIN backup_watch w ON w.connection_id = b.connection_id AND w.vmid = b.vmid
			ORDER BY 1, 2`,
	},
	{
		// Backlog 234: de back-ups zelf per dag, uit wat Proxmox nog bewaart.
		Name: "backups_daily", Description: "Back-ups per dag, Proxmox, opslag en VM met aantal, grootte en hoeveel de verificatie van PBS niet doorstonden. Alleen wat Proxmox nog bewaart; opgeruimde back-ups staan er niet meer in.", Timed: true,
		Columns: []string{"day", "proxmox", "storage", "vmid", "name", "backups", "size_bytes", "verify_failed"},
		sql: `SELECT (date_trunc('day', b.ctime AT TIME ZONE $3))::date::text, pc.name, b.storage, b.vmid,
				coalesce(min(n.hostname), min(w.label), ''), count(*)::bigint, sum(b.size_bytes)::bigint,
				count(*) FILTER (WHERE b.verify_state = 'failed')::bigint
			FROM proxmox_backups b JOIN proxmox_connections pc ON pc.id = b.connection_id
			LEFT JOIN nodes n ON n.proxmox_id = b.connection_id AND n.pve_vmid = b.vmid
			LEFT JOIN backup_watch w ON w.connection_id = b.connection_id AND w.vmid = b.vmid
			WHERE b.ctime >= $1 AND b.ctime < $2 GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4`,
	},
	{
		Name: "tests", Description: "Back-upcontroles, failovertests, rampoefeningen en herstelrepetities met hun uitkomst.", Timed: true,
		Columns: []string{"kind", "cluster", "node", "result", "trigger", "started_at", "finished_at", "duration_seconds", "summary"},
		sql: `SELECT r.kind, coalesce(c.name, ''), r.hostname, coalesce(r.result, ''), r.trigger, r.created_at, r.finished_at,
			round(extract(epoch FROM r.finished_at - r.created_at))::bigint, r.summary
			FROM test_runs r LEFT JOIN clusters c ON c.id = r.cluster_id
			WHERE r.created_at >= $1 AND r.created_at < $2 ORDER BY r.created_at`,
	},
	{
		Name: "zabbix_problems", Description: "Zabbix-problemen op ClusterForge-nodes die in de periode begonnen, met duur en tags (tag:waarde, gescheiden door een komma).", Timed: true,
		Columns: []string{"eventid", "name", "host", "severity", "severity_label", "started_at", "resolved_at", "duration_seconds", "tags"},
		sql: `SELECT DISTINCT ON (s.payload->>'eventid', s.payload->>'host') s.payload->>'eventid', coalesce(s.payload->>'name', ''), coalesce(s.payload->>'host', ''),
			coalesce((s.payload->>'severity')::int, 0), coalesce(s.payload->>'severity_label', ''), s.ts, r.ts, (r.payload->>'duration_s')::bigint,
			coalesce(s.payload->>'tags', '')
			FROM events s
			LEFT JOIN events r ON r.action = 'zabbix.problem_resolved' AND r.payload->>'eventid' = s.payload->>'eventid' AND r.payload->>'host' = s.payload->>'host'
			WHERE s.action = 'zabbix.problem_started' AND s.ts >= $1 AND s.ts < $2
			ORDER BY s.payload->>'eventid', s.payload->>'host', s.ts`,
	},
	{
		Name: "flows_hourly", Description: "Verkeer door de OPNsense-firewalls per uur: van, naar, poort, doorgelaten of geblokkeerd, met de namen van nodes, VIP's en netten.", Timed: true,
		Columns: []string{"hour", "firewall", "action", "interface", "dir", "proto", "src", "src_name", "dst", "dst_name", "port", "rule", "count"},
		rows:    dataFlowsHourly,
	},
}

func dataSetByName(name string) (dataSet, bool) {
	for _, d := range dataSets {
		if d.Name == name {
			return d, true
		}
	}
	return dataSet{}, false
}

// dataToken laat alleen een token voor alle clusters door.
func dataToken(w http.ResponseWriter, r *http.Request) bool {
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	if len(t.ClusterIds) > 0 {
		writeError(w, http.StatusForbidden, "forbidden", "data vraagt een token voor alle clusters")
		return false
	}
	return true
}

// dataIndex geeft de tabellen met hun kolommen.
func (s *Server) dataIndex(w http.ResponseWriter, r *http.Request) {
	if !dataToken(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sets": dataSets, "max_days": dataMaxDays, "max_rows": dataMaxRows})
}

// dataPeriod leest from en to: een datum (2026-11-01, lokale middernacht)
// of een RFC 3339-tijd. Standaard de laatste 30 dagen tot nu.
func dataPeriod(q map[string][]string, loc *time.Location, now time.Time) (time.Time, time.Time, error) {
	parse := func(v string) (time.Time, error) {
		if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
			return t, nil
		}
		return time.Parse(time.RFC3339, v)
	}
	to, from := now, now.AddDate(0, 0, -30)
	if v := strings.TrimSpace(first(q["to"])); v != "" {
		t, err := parse(v)
		if err != nil {
			return from, to, fmt.Errorf("to is geen datum (2026-11-30) of tijd (RFC 3339)")
		}
		to = t
	}
	if v := strings.TrimSpace(first(q["from"])); v != "" {
		t, err := parse(v)
		if err != nil {
			return from, to, fmt.Errorf("from is geen datum (2026-11-01) of tijd (RFC 3339)")
		}
		from = t
	} else {
		from = to.AddDate(0, 0, -30)
	}
	switch {
	case !from.Before(to):
		return from, to, fmt.Errorf("from moet voor to liggen")
	case to.Sub(from) > dataMaxDays*24*time.Hour:
		return from, to, fmt.Errorf("hoogstens %d dagen per aanvraag", dataMaxDays)
	}
	return from, to, nil
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// dataSetHandler geeft één tabel als JSON (een lijst objecten, wat Power BI
// meteen als tabel leest) of als CSV.
func (s *Server) dataSetHandler(w http.ResponseWriter, r *http.Request) {
	if !dataToken(w, r) {
		return
	}
	d, ok := dataSetByName(chi.URLParam(r, "set"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "deze tabel bestaat niet; GET /api/v1/data geeft de lijst")
		return
	}
	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "csv" {
		writeError(w, http.StatusBadRequest, "bad_request", "format is json of csv")
		return
	}
	// Backlog 214: columns=a,b kiest kolommen, in die volgorde.
	cols, idx, err := dataColumns(d.Columns, r.URL.Query().Get("columns"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	loc := time.Local
	from, to, err := dataPeriod(r.URL.Query(), loc, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.metricsRead.note(tokenName(r), time.Now())
	s.dataReads.note(d.Name, time.Now())
	start := time.Now()
	rows, err := s.dataRows(r.Context(), d, from, to, loc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.dataReads.took(d.Name, time.Since(start))
	if len(rows) > dataMaxRows {
		rows = rows[:dataMaxRows]
		s.dataReads.truncated(d.Name)
		w.Header().Set("X-ClusterForge-Truncated", strconv.Itoa(dataMaxRows))
	}
	if idx != nil {
		for i, row := range rows {
			picked := make([]any, len(idx))
			for j, k := range idx {
				picked[j] = row[k]
			}
			rows[i] = picked
		}
	}
	if d.Timed {
		w.Header().Set("X-ClusterForge-From", from.Format(time.RFC3339))
		w.Header().Set("X-ClusterForge-To", to.Format(time.RFC3339))
	}
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="clusterforge-`+d.Name+`.csv"`)
		_, _ = w.Write(dataCSV(cols, rows))
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = dataValue(row[i])
		}
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, out)
}

func tokenName(r *http.Request) string {
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	return t.Name
}

func (s *Server) dataRows(ctx context.Context, d dataSet, from, to time.Time, loc *time.Location) ([][]any, error) {
	if d.rows != nil {
		return d.rows(s, ctx, from, to)
	}
	sql := d.sql
	var args []any
	switch {
	case strings.Contains(sql, "$3"):
		args = []any{from, to, pgZone(loc)}
	case strings.Contains(sql, "$1"):
		args = []any{from, to}
	}
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			return nil, err
		}
		if len(v) != len(d.Columns) {
			return nil, fmt.Errorf("data %s: %d kolommen, %d verwacht", d.Name, len(v), len(d.Columns))
		}
		out = append(out, v)
		if len(out) > dataMaxRows {
			break
		}
	}
	return out, rows.Err()
}

// pgZone geeft de naam van de tijdzone voor PostgreSQL. time.Local heet
// "Local"; dan telt TZ, en anders UTC.
func pgZone(loc *time.Location) string {
	if n := loc.String(); n != "Local" && n != "" {
		return n
	}
	if tz := os.Getenv("TZ"); tz != "" && !strings.HasPrefix(tz, ":") {
		return tz
	}
	return "UTC"
}

// dataValue maakt een waarde klaar voor JSON en CSV: tijden in UTC
// (RFC 3339), de rest zoals hij is.
func dataValue(v any) any {
	switch x := v.(type) {
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case *time.Time:
		if x == nil {
			return nil
		}
		return x.UTC().Format(time.RFC3339)
	}
	return v
}

// dataCSV schrijft komma's en punten als decimaalteken: Power BI en een
// script lezen dat zonder instellingen. Tekst die een spreadsheet als
// formule zou lezen, krijgt een apostrof (csvCell).
func dataCSV(cols []string, rows [][]any) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write(cols)
	rec := make([]string, len(cols))
	for _, row := range rows {
		for i, v := range row {
			switch x := dataValue(v).(type) {
			case nil:
				rec[i] = ""
			case string:
				rec[i] = csvCell(x)
			case float64:
				rec[i] = strconv.FormatFloat(x, 'f', -1, 64)
			case float32:
				rec[i] = strconv.FormatFloat(float64(x), 'f', -1, 32)
			case bool:
				rec[i] = strconv.FormatBool(x)
			default:
				rec[i] = fmt.Sprint(x)
			}
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return b.Bytes()
}

// dataUptimeDaily rekent de uptime per dag zoals het weekrapport dat per
// week doet.
func dataUptimeDaily(s *Server, ctx context.Context, from, to time.Time) ([][]any, error) {
	loc := time.Local
	var out [][]any
	day := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc)
	now := time.Now()
	for ; day.Before(to) && day.Before(now); day = day.AddDate(0, 0, 1) {
		end := day.AddDate(0, 0, 1)
		if end.After(now) {
			end = now
		}
		var wr weekReportOut
		if err := s.weekReportUptime(ctx, day, end, &wr); err != nil {
			return nil, err
		}
		for _, u := range wr.Uptime {
			out = append(out, []any{day.Format("2006-01-02"), u.ClusterID.String(), u.Name, u.Env, u.Percent, u.DownSeconds, u.DegradedSeconds, u.Outages})
		}
		if len(out) > dataMaxRows {
			break
		}
	}
	return out, nil
}

// dataFlowsHourly geeft de stromen per uur met namen.
func dataFlowsHourly(s *Server, ctx context.Context, from, to time.Time) ([][]any, error) {
	if s.opnsense == nil {
		return nil, nil
	}
	flows, err := s.opnsense.FlowsExport(ctx, from, to, dataMaxRows+1)
	if err != nil {
		return nil, err
	}
	out := make([][]any, 0, len(flows))
	for _, f := range flows {
		out = append(out, []any{f.Hour, f.Firewall, f.Action, f.Interface, f.Dir, f.Proto, f.Src, f.SrcName, f.Dst, f.DstName, f.Port, f.Rule, f.Count})
	}
	return out, nil
}

// dataColumns leest columns=a,b: de gekozen kolommen en hun plaats in de
// tabel. Leeg geeft alle kolommen en idx nil.
func dataColumns(all []string, q string) ([]string, []int, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return all, nil, nil
	}
	var cols []string
	var idx []int
	seen := map[string]bool{}
	for _, c := range strings.Split(q, ",") {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		k := slices.Index(all, c)
		if k < 0 {
			return nil, nil, fmt.Errorf("onbekende kolom %q; deze tabel heeft %s", c, strings.Join(all, ", "))
		}
		seen[c] = true
		cols, idx = append(cols, c), append(idx, k)
	}
	if len(cols) == 0 {
		return all, nil, nil
	}
	return cols, idx, nil
}
