package httpapi

import (
	"context"
	"math"
	"sort"
	"strconv"

	"github.com/Jonasz1996/clusterforge/internal/agentupgrade"
	"github.com/Jonasz1996/clusterforge/internal/backups"
	"github.com/Jonasz1996/clusterforge/internal/capacity"
)

// promIncidents schrijft de open incidenten per ernst (backlog 131), zonder
// die van een failovertest. Elke ernst staat erin, ook met 0, zodat een
// alarm op "> 0" werkt.
func (s *Server) promIncidents(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT severity::text, count(*)::int FROM incidents
		WHERE status = 'open' AND NOT caused_by_test GROUP BY 1`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: incidenten", "err", err)
		return
	}
	c := map[string]int{"low": 0, "high": 0, "critical": 0}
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
	m.help("clusterforge_incidents_open", "gauge", "Open incidenten per ernst (zonder failovertests).")
	m.counts("incidents_open", "severity", c)
}

// promJobs schrijft de taken per stand (backlog 132): wat nu wacht of
// loopt, en wat de voorbije 24 uur mislukte of lukte.
func (s *Server) promJobs(ctx context.Context, m *promWriter) {
	var queued, running, failed, ok int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'queued')::int, count(*) FILTER (WHERE status = 'running')::int,
			count(*) FILTER (WHERE status = 'failed' AND finished_at >= now() - interval '24 hours')::int,
			count(*) FILTER (WHERE status = 'succeeded' AND finished_at >= now() - interval '24 hours')::int
		FROM jobs WHERE status IN ('queued', 'running') OR finished_at >= now() - interval '24 hours'`).Scan(&queued, &running, &failed, &ok); err != nil {
		s.log.WarnContext(ctx, "metrics: taken", "err", err)
		return
	}
	m.help("clusterforge_jobs", "gauge", "Taken die nu wachten of lopen.")
	m.counts("jobs", "status", map[string]int{"queued": queued, "running": running})
	m.help("clusterforge_jobs_finished_24h", "gauge", "Taken die de voorbije 24 uur afliepen, per uitkomst.")
	m.counts("jobs_finished_24h", "status", map[string]int{"failed": failed, "succeeded": ok})
}

// promTokenExpiry schrijft per API-token en importsleutel met een
// vervaldatum de seconden tot die verloopt (backlog 133); negatief als hij
// al verlopen is. Een sleutel zonder vervaldatum staat er niet in.
func (s *Server) promTokenExpiry(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT name, 'api', extract(epoch FROM expires_at - now())::float8 FROM api_tokens WHERE expires_at IS NOT NULL
		UNION ALL SELECT name, 'import', extract(epoch FROM expires_at - now())::float8 FROM security_import_tokens WHERE expires_at IS NOT NULL
		ORDER BY 2, 1`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: verloop van sleutels", "err", err)
		return
	}
	defer rows.Close()
	first := true
	for rows.Next() {
		var name, kind string
		var secs float64
		if rows.Scan(&name, &kind, &secs) != nil {
			return
		}
		if first {
			m.help("clusterforge_api_token_expiry_seconds", "gauge", "Seconden tot een API-token (kind api) of importsleutel (kind import) verloopt; negatief als verlopen.")
			first = false
		}
		m.line("clusterforge_api_token_expiry_seconds", map[string]string{"token": name, "kind": kind}, float64(int64(secs)))
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: verloop van sleutels", "err", err)
	}
}

// promCapacity schrijft per schijf, datastore en host de bezetting en,
// als de trend het toelaat, over hoeveel dagen hij vol zit (backlog 139),
// zoals Onderhoud → Capaciteit ze toont. Zonder groei staat er geen
// days_left-regel.
func (s *Server) promCapacity(ctx context.Context, m *promWriter) {
	if s.capacity == nil {
		return
	}
	items, _, err := s.capacity.List(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: capaciteit", "err", err)
		return
	}
	labels := func(it capacity.Item) map[string]string {
		return map[string]string{"kind": it.Kind, "name": it.Label, "location": it.Location}
	}
	m.help("clusterforge_capacity_used_ratio", "gauge", "Bezetting per schijf, datastore of host (0-1), laatste meting.")
	for _, it := range items {
		m.line("clusterforge_capacity_used_ratio", labels(it), it.Percent/100)
	}
	m.help("clusterforge_capacity_days_left", "gauge", "Over hoeveel dagen de schijf, datastore of host vol zit volgens de trend; ontbreekt zonder groei.")
	for _, it := range items {
		if it.DaysLeft != nil {
			m.line("clusterforge_capacity_days_left", labels(it), math.Round(*it.DaysLeft*10)/10)
		}
	}
}

// promDiskWear schrijft per SSD het verbruikte deel van de levensduur, of
// SMART in orde is en, met genoeg geschiedenis, over hoeveel dagen hij op
// is (backlog 140), zoals Proxmox → Opslag → Slijtage.
func (s *Server) promDiskWear(ctx context.Context, m *promWriter) {
	list, err := s.readDiskWear(ctx, true)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: schijfslijtage", "err", err)
		return
	}
	labels := func(d wearDisk) map[string]string {
		return map[string]string{"node": d.Hostname, "device": d.Devpath, "model": d.Model}
	}
	m.help("clusterforge_disk_smart_ok", "gauge", "1 als SMART van de schijf in orde is, 0 bij een fout.")
	for _, d := range list {
		v := 0.0
		if d.Healthy {
			v = 1
		}
		m.line("clusterforge_disk_smart_ok", labels(d), v)
	}
	m.help("clusterforge_disk_wear_used_ratio", "gauge", "Verbruikt deel van de levensduur van een SSD volgens SMART (0-1).")
	for _, d := range list {
		if d.Used != nil {
			m.line("clusterforge_disk_wear_used_ratio", labels(d), float64(*d.Used)/100)
		}
	}
	m.help("clusterforge_disk_wear_days_left", "gauge", "Over hoeveel dagen een SSD volgens de trend op is; ontbreekt zonder genoeg geschiedenis.")
	for _, d := range list {
		if d.DaysLeft != nil {
			m.line("clusterforge_disk_wear_days_left", labels(d), float64(*d.DaysLeft))
		}
	}
}

// promAgents schrijft de agents per toestand tegenover de agent die de
// server aanbiedt (backlog 141), en per agent die achterloopt of waarvan
// het bijwerken mislukte een regel met zijn versie.
func (s *Server) promAgents(ctx context.Context, m *promWriter) {
	if s.upgrades == nil {
		return
	}
	ov, err := s.upgrades.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: agentversies", "err", err)
		return
	}
	c := map[string]int{}
	for _, st := range []string{agentupgrade.StateCurrent, agentupgrade.StateOutdated, agentupgrade.StateFailed, agentupgrade.StateManual,
		agentupgrade.StateNewer, agentupgrade.StateUnknown} {
		c[st] = 0
	}
	for _, a := range ov.Agents {
		c[a.State]++
	}
	m.help("clusterforge_agents", "gauge", "Agents per toestand tegenover de agent die de server aanbiedt (outdated, failed en manual moeten bijgewerkt worden).")
	m.counts("agents", "state", c)
	m.help("clusterforge_agent_outdated", "gauge", "1 per agent die bijgewerkt moet worden, met zijn versie; auto=true als ClusterForge dat vanzelf doet.")
	for _, a := range ov.Agents {
		if a.State != agentupgrade.StateOutdated && a.State != agentupgrade.StateFailed && a.State != agentupgrade.StateManual {
			continue
		}
		m.line("clusterforge_agent_outdated", map[string]string{"node": a.Hostname, "cluster": a.ClusterSlug, "version": a.Version, "state": a.State,
			"auto": strconv.FormatBool(a.Auto)}, 1)
	}
}

// promBackups schrijft per bewaakte VM het tijdstip van de nieuwste
// back-up en de maximale leeftijd, en het aantal VM's per stand (backlog
// 142), zoals de pagina Back-ups ze toont. Een VM zonder back-up heeft
// geen timestamp-regel maar telt als missing.
func (s *Server) promBackups(ctx context.Context, m *promWriter) {
	if s.backups == nil {
		return
	}
	ov, err := s.backups.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: back-ups", "err", err)
		return
	}
	c := map[string]int{string(backups.OK): 0, string(backups.Stale): 0, string(backups.Missing): 0, string(backups.Unknown): 0}
	for _, it := range ov.Items {
		c[string(it.Freshness)]++
	}
	m.help("clusterforge_backup_guests", "gauge", "Bewaakte VM's en containers per stand van hun back-up.")
	m.counts("backup_guests", "freshness", c)
	labels := func(it backups.Item) map[string]string {
		name := it.Name
		if it.Label != "" {
			name = it.Label
		}
		l := map[string]string{"connection": it.ConnectionName, "vmid": strconv.Itoa(it.VMID), "name": name, "node": "", "cluster": ""}
		if it.Node != nil {
			l["node"] = it.Node.Name
		}
		if it.Cluster != nil {
			l["cluster"] = it.Cluster.Name
		}
		return l
	}
	m.help("clusterforge_backup_last_timestamp_seconds", "gauge", "Tijdstip (unix) van de nieuwste back-up per bewaakte VM of container.")
	for _, it := range ov.Items {
		if it.Latest != nil {
			m.line("clusterforge_backup_last_timestamp_seconds", labels(it), float64(it.Latest.Time.Unix()))
		}
	}
	m.help("clusterforge_backup_max_age_seconds", "gauge", "Hoe oud de nieuwste back-up hoogstens mag zijn (beleid van het cluster, standaard 192 uur = 8 dagen).")
	for _, it := range ov.Items {
		m.line("clusterforge_backup_max_age_seconds", labels(it), float64(it.MaxAgeHours*3600))
	}
}

// promUpdateSnapshots schrijft per node hoeveel snapshots van vóór een
// update nog bestaan en wanneer de oudste genomen werd (backlog 143). Een
// vergeten snapshot houdt schijfruimte vast op de Proxmox-host.
func (s *Server) promUpdateSnapshots(ctx context.Context, m *promWriter) {
	rows, err := s.q.ListUpdateSnapshots(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: update-snapshots", "err", err)
		return
	}
	type agg struct {
		n      int
		oldest int64
		l      map[string]string
	}
	per := map[string]*agg{}
	var keys []string
	for _, x := range rows {
		a := per[x.Hostname]
		if a == nil {
			a = &agg{l: map[string]string{"node": x.Hostname, "cluster": x.ClusterName, "host": x.HostHostname}}
			per[x.Hostname] = a
			keys = append(keys, x.Hostname)
		}
		a.n++
		if t := x.TakenAt.Unix(); a.oldest == 0 || t < a.oldest {
			a.oldest = t
		}
	}
	sort.Strings(keys)
	s.promApplySnapshotFailed(ctx, m)
	m.help("clusterforge_update_snapshots_total", "gauge", "Snapshots van vóór een update die nog bestaan, samen.")
	m.line("clusterforge_update_snapshots_total", nil, float64(len(rows)))
	m.help("clusterforge_update_snapshots", "gauge", "Snapshots van vóór een update die nog bestaan, per node.")
	for _, k := range keys {
		m.line("clusterforge_update_snapshots", per[k].l, float64(per[k].n))
	}
	m.help("clusterforge_update_snapshot_oldest_timestamp_seconds", "gauge", "Tijdstip (unix) van de oudste nog bestaande update-snapshot per node.")
	for _, k := range keys {
		m.line("clusterforge_update_snapshot_oldest_timestamp_seconds", per[k].l, float64(per[k].oldest))
	}
}

// promApplySnapshotFailed: per cluster met de snapshot vóór Toepassen aan
// (backlog 278), hoe vaak die de voorbije 24 uur mislukte (backlog 281).
// Toepassen gaat dan door zonder; zo blijft het niet stil.
func (s *Server) promApplySnapshotFailed(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT c.name, c.environment::text, count(e.id) FROM clusters c
		LEFT JOIN events e ON e.cluster_id = c.id AND e.action = 'cluster.apply_snapshot_failed' AND e.ts >= now() - interval '24 hours'
		WHERE c.apply_snapshot GROUP BY c.name, c.environment ORDER BY c.name`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: snapshots vóór Toepassen", "err", err)
		return
	}
	defer rows.Close()
	m.help("clusterforge_apply_snapshot_failed_24h", "gauge", "Snapshots vóór Toepassen die de voorbije 24 uur mislukten, per cluster (alleen clusters met de snapshot aan).")
	for rows.Next() {
		var name, env string
		var n int64
		if err := rows.Scan(&name, &env, &n); err != nil {
			return
		}
		m.line("clusterforge_apply_snapshot_failed_24h", map[string]string{"cluster": name, "environment": env}, float64(n))
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: snapshots vóór Toepassen", "err", err)
	}
}

// promRollouts (backlog 308): per cluster hoe vaak Toepassen de voorbije
// zeven dagen gelukt en mislukt is. Elk cluster staat erin, ook met 0, zodat
// een alarm op mislukt werkt.
func (s *Server) promRollouts(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT c.name, c.environment::text,
			count(j.id) FILTER (WHERE j.status = 'succeeded'), count(j.id) FILTER (WHERE j.status = 'failed')
		FROM clusters c
		LEFT JOIN jobs j ON j.cluster_id = c.id AND j.kind = 'cluster.apply' AND j.created_at >= now() - interval '7 days'
		GROUP BY c.name, c.environment ORDER BY c.name`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: Toepassen", "err", err)
		return
	}
	defer rows.Close()
	m.help("clusterforge_rollouts_7d", "gauge", "Toepassen (cluster.apply) de voorbije 7 dagen per cluster en uitkomst (succeeded, failed).")
	for rows.Next() {
		var name, env string
		var ok, failed int64
		if err := rows.Scan(&name, &env, &ok, &failed); err != nil {
			return
		}
		m.line("clusterforge_rollouts_7d", map[string]string{"cluster": name, "environment": env, "status": "succeeded"}, float64(ok))
		m.line("clusterforge_rollouts_7d", map[string]string{"cluster": name, "environment": env, "status": "failed"}, float64(failed))
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: Toepassen", "err", err)
	}
}

// promRolloutDuration (backlog 352): hoe lang de laatste geslaagde Toepassen
// per cluster duurde, in seconden. Alleen clusters die er al een hadden.
func (s *Server) promRolloutDuration(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (c.id) c.name, c.environment::text,
			extract(epoch FROM j.finished_at - j.started_at)::float8
		FROM clusters c
		JOIN jobs j ON j.cluster_id = c.id AND j.kind = 'cluster.apply' AND j.status = 'succeeded'
			AND j.started_at IS NOT NULL AND j.finished_at IS NOT NULL
		ORDER BY c.id, j.finished_at DESC`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: duur Toepassen", "err", err)
		return
	}
	defer rows.Close()
	m.help("clusterforge_rollout_last_duration_seconds", "gauge", "Duur van de laatste geslaagde Toepassen (cluster.apply) per cluster, in seconden.")
	for rows.Next() {
		var name, env string
		var sec float64
		if err := rows.Scan(&name, &env, &sec); err != nil {
			return
		}
		m.line("clusterforge_rollout_last_duration_seconds", map[string]string{"cluster": name, "environment": env}, sec)
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: duur Toepassen", "err", err)
	}
}
