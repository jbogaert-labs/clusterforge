package httpapi

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/backups"
	"github.com/Jonasz1996/clusterforge/internal/crowdsec"
	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/failover"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// promDatabases schrijft per database (cluster of losse server) de
// toestand zoals Databases ze toont, en per server of hij in orde is en
// hoeveel verbindingen hij heeft (backlog 161). Een groep waarvan geen
// enkele server te lezen was, staat er als unknown in.
func (s *Server) promDatabases(ctx context.Context, m *promWriter) {
	if s.databases == nil {
		return
	}
	groups, err := s.databases.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: databases", "err", err)
		return
	}
	name := func(g databases.Group) string {
		if g.ClusterSlug != "" {
			return g.ClusterSlug
		}
		if len(g.Servers) > 0 {
			return g.Servers[0].Hostname
		}
		return ""
	}
	m.help("clusterforge_database_health", "gauge", "1 voor de toestand van elke database (ok, warning, down, unknown); een alarm op health=\"down\" == 1.")
	for _, g := range groups {
		for _, h := range []string{databases.HealthOK, databases.HealthWarning, databases.HealthDown, databases.HealthUnknown} {
			m.line("clusterforge_database_health", map[string]string{"database": name(g), "engine": g.Engine, "health": h}, boolGauge(g.Health == h))
		}
	}
	m.help("clusterforge_database_server_ok", "gauge", "1 als de databaseserver in orde is (Galera Synced, replica bij, primary schrijfbaar).")
	for _, g := range groups {
		for _, srv := range g.Servers {
			if srv.ErrorKind != "" {
				continue
			}
			m.line("clusterforge_database_server_ok", map[string]string{"database": name(g), "engine": g.Engine, "node": srv.Hostname, "role": srv.Role}, boolGauge(srv.OK))
		}
	}
	m.help("clusterforge_database_server_connections", "gauge", "Verbindingen per databaseserver; max= het maximum dat de server toelaat.")
	for _, g := range groups {
		for _, srv := range g.Servers {
			if srv.ErrorKind != "" {
				continue
			}
			l := map[string]string{"database": name(g), "engine": g.Engine, "node": srv.Hostname}
			m.line("clusterforge_database_server_connections", withLabel(l, "kind", "used"), float64(srv.Connections))
			if srv.MaxConnections > 0 {
				m.line("clusterforge_database_server_connections", withLabel(l, "kind", "max"), float64(srv.MaxConnections))
			}
		}
	}
}

// promVIPChanges schrijft per VIP hoe vaak het de voorbije 24 uur van
// eigenaar wisselde (backlog 162); een VIP zonder wissel staat er niet in.
// Wat moet ik doen meldt vanaf vier wissels in een uur; hier kies je zelf.
func (s *Server) promVIPChanges(ctx context.Context, m *promWriter) {
	rows, err := s.q.FlappingVIPs(ctx, store.FlappingVIPsParams{Since: time.Now().Add(-24 * time.Hour), MinChanges: 1})
	if err != nil {
		s.log.WarnContext(ctx, "metrics: VIP-wissels", "err", err)
		return
	}
	m.help("clusterforge_vip_owner_changes_24h", "gauge", "Keren dat een VIP de voorbije 24 uur van eigenaar wisselde.")
	for _, r := range rows {
		m.line("clusterforge_vip_owner_changes_24h", map[string]string{"address": r.Address, "cluster": r.ClusterName}, float64(r.Changes))
	}
}

// promSyslog schrijft de stand van het doorsturen van het logboek naar
// syslog (backlog 163): aan of uit, of het nu lukt, hoeveel regels wachten
// en hoeveel er al vertrokken.
func (s *Server) promSyslog(ctx context.Context, m *promWriter) {
	if s.syslog == nil {
		return
	}
	st, err := s.syslog.Get(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: syslog", "err", err)
		return
	}
	m.help("clusterforge_syslog_forward_enabled", "gauge", "1 als het logboek naar een syslog-server of SIEM doorgestuurd wordt.")
	m.line("clusterforge_syslog_forward_enabled", nil, boolGauge(st.Enabled))
	if !st.Enabled {
		return
	}
	m.help("clusterforge_syslog_forward_ok", "gauge", "1 als de laatste poging om door te sturen lukte, 0 als elke poging faalt.")
	m.line("clusterforge_syslog_forward_ok", nil, boolGauge(st.FailingSince == nil))
	m.help("clusterforge_syslog_forward_behind", "gauge", "Logboekregels die nog niet doorgestuurd zijn.")
	m.line("clusterforge_syslog_forward_behind", nil, float64(st.Behind))
	m.help("clusterforge_syslog_forward_sent_total", "counter", "Logboekregels die al doorgestuurd zijn.")
	m.line("clusterforge_syslog_forward_sent_total", nil, float64(st.SentTotal))
	if st.FailingSince != nil {
		m.help("clusterforge_syslog_forward_failing_since_timestamp_seconds", "gauge", "Sinds wanneer elke poging om door te sturen faalt (unix).")
		m.line("clusterforge_syslog_forward_failing_since_timestamp_seconds", nil, float64(st.FailingSince.Unix()))
	}
}

// promLoginBlocks schrijft de lopende blokkades van inloggen (backlog 164),
// per gebruikersnaam en per IP, en hoeveel blokkades er de voorbije 24 uur
// bijkwamen. Een golf blokkades wijst op een aanval.
func (s *Server) promLoginBlocks(ctx context.Context, m *promWriter) {
	if s.auth == nil {
		return
	}
	c := map[string]int{"user": 0, "ip": 0}
	for _, b := range s.auth.LoginBlocks(ctx) {
		if b.ByIP {
			c["ip"]++
		} else {
			c["user"]++
		}
	}
	m.help("clusterforge_login_blocks", "gauge", "Lopende blokkades van inloggen, per gebruikersnaam (user) of IP (ip).")
	m.counts("login_blocks", "by", c)
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int FROM events
		WHERE action = 'auth.login_blocked' AND ts >= now() - interval '24 hours'`).Scan(&n); err != nil {
		return
	}
	m.help("clusterforge_login_blocked_24h", "gauge", "Nieuwe blokkades van inloggen de voorbije 24 uur.")
	m.line("clusterforge_login_blocked_24h", nil, float64(n))
}

// promBackupVerify schrijft per cluster de laatste afgeronde
// back-upcontrole (backlog 165, een back-up teruggezet in een sandbox):
// wanneer en of ze slaagde. Een cluster zonder controle staat er niet in.
func (s *Server) promBackupVerify(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (r.cluster_id) c.name, r.result, r.finished_at
		FROM test_runs r JOIN clusters c ON c.id = r.cluster_id
		WHERE r.kind = $1 AND r.finished_at IS NOT NULL AND r.result IN ('pass', 'warning', 'fail', 'error')
		ORDER BY r.cluster_id, r.finished_at DESC`, backups.KindVerify)
	if err != nil {
		return
	}
	defer rows.Close()
	type last struct {
		cluster, result string
		at              time.Time
	}
	var all []last
	for rows.Next() {
		var l last
		if rows.Scan(&l.cluster, &l.result, &l.at) == nil {
			all = append(all, l)
		}
	}
	if rows.Err() != nil || len(all) == 0 {
		return
	}
	m.help("clusterforge_backup_verify_ok", "gauge", "1 als de laatste back-upcontrole (terugzetten in een sandbox) van het cluster slaagde (ook met waarschuwing).")
	for _, l := range all {
		m.line("clusterforge_backup_verify_ok", map[string]string{"cluster": l.cluster, "result": l.result}, boolGauge(l.result == "pass" || l.result == "warning"))
	}
	m.help("clusterforge_backup_verify_last_timestamp_seconds", "gauge", "Einde van de laatste back-upcontrole van het cluster.")
	for _, l := range all {
		m.line("clusterforge_backup_verify_last_timestamp_seconds", map[string]string{"cluster": l.cluster}, float64(l.at.Unix()))
	}
}

// promZabbix schrijft de stand van Zabbix zoals de pagina Monitoring ze
// toont (backlog 181): open problemen per ernst, niet bevestigd, hosts per
// toestand en het niveau. Zonder ingestelde Zabbix-API niets.
func (s *Server) promZabbix(m *promWriter) {
	if s.zabbixMon == nil {
		return
	}
	snap, st, configured := s.zabbixMon.Current()
	promZabbixFrom(m, snap, st, configured)
}

func promZabbixFrom(m *promWriter, snap *zabbixmon.Snapshot, st zabbixmon.State, configured bool) {
	if !configured {
		return
	}
	m.help("clusterforge_zabbix_level", "gauge", "1 voor het niveau van Zabbix in ClusterForge (normaal, waarschuwing, probleem, kritiek, onbekend).")
	for _, l := range []string{zabbixmon.LevelNormal, zabbixmon.LevelWarning, zabbixmon.LevelProblem, zabbixmon.LevelCritical, zabbixmon.LevelUnknown} {
		m.line("clusterforge_zabbix_level", map[string]string{"level": l}, boolGauge(st.Level == l))
	}
	if snap == nil {
		return
	}
	c := snap.Counts
	m.help("clusterforge_zabbix_problems", "gauge", "Open Zabbix-problemen per ernst, zonder onderdrukte.")
	m.counts("zabbix_problems", "severity", map[string]int{
		"disaster": c.Disaster, "high": c.High, "average": c.Average, "warning": c.Warning, "info": c.Info, "not_classified": c.NotClassified,
	})
	m.help("clusterforge_zabbix_problems_unacked", "gauge", "Open Zabbix-problemen die niemand bevestigde.")
	m.line("clusterforge_zabbix_problems_unacked", nil, float64(c.Unacked))
	m.help("clusterforge_zabbix_hosts", "gauge", "Ingeschakelde Zabbix-hosts per toestand.")
	m.counts("zabbix_hosts", "state", map[string]int{"ok": c.HostsOK, "down": c.HostsDown, "unknown": c.HostsUnknown, "maintenance": c.HostsMaintenance})
	m.help("clusterforge_zabbix_updated_timestamp_seconds", "gauge", "Wanneer ClusterForge Zabbix laatst las.")
	m.line("clusterforge_zabbix_updated_timestamp_seconds", nil, float64(snap.At.Unix()))
}

// promDrift schrijft per actieve node met een driftcontrole hoeveel
// afwijkingen er zijn en sinds wanneer (backlog 182); een controle die niet
// lukt, staat apart. Een node zonder controle (none) staat er niet in.
func (s *Server) promDrift(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT n.hostname, coalesce(c.name, ''), d.status, jsonb_array_length(d.findings), d.drift_since, d.checked_at
		FROM drift_checks d JOIN nodes n ON n.id = d.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
		WHERE n.lifecycle = 'active' AND d.status IN ('in_sync', 'drift', 'error')
		ORDER BY n.hostname`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: drift", "err", err)
		return
	}
	type row struct {
		labels   map[string]string
		status   string
		findings int
		since    *time.Time
		checked  time.Time
	}
	var all []row
	for rows.Next() {
		var host, cluster string
		var r row
		if rows.Scan(&host, &cluster, &r.status, &r.findings, &r.since, &r.checked) == nil {
			r.labels = map[string]string{"node": host, "cluster": cluster}
			all = append(all, r)
		}
	}
	rows.Close()
	if rows.Err() != nil || len(all) == 0 {
		return
	}
	m.help("clusterforge_drift_findings", "gauge", "Afwijkingen van de gewenste staat per node; 0 als de node in orde is.")
	for _, r := range all {
		if r.status != "error" {
			n := 0
			if r.status == "drift" {
				n = r.findings
			}
			m.line("clusterforge_drift_findings", r.labels, float64(n))
		}
	}
	m.help("clusterforge_drift_check_failed", "gauge", "1 als de driftcontrole van de node niet lukt.")
	for _, r := range all {
		m.line("clusterforge_drift_check_failed", r.labels, boolGauge(r.status == "error"))
	}
	m.help("clusterforge_drift_since_timestamp_seconds", "gauge", "Sinds wanneer de node afwijkt (alleen nodes met drift).")
	for _, r := range all {
		if r.status == "drift" && r.since != nil {
			m.line("clusterforge_drift_since_timestamp_seconds", r.labels, float64(r.since.Unix()))
		}
	}
	m.help("clusterforge_drift_checked_timestamp_seconds", "gauge", "Laatste driftcontrole van de node.")
	for _, r := range all {
		m.line("clusterforge_drift_checked_timestamp_seconds", r.labels, float64(r.checked.Unix()))
	}
}

// promFailoverTests schrijft per cluster de laatste afgeronde failovertest
// (backlog 183), en hoeveel tests het cluster niet terugzetten zoals het
// was (restored = false). Een cluster zonder test staat er niet in.
func (s *Server) promFailoverTests(ctx context.Context, m *promWriter) {
	rows, err := s.pool.Query(ctx, `SELECT c.name, l.result, l.finished_at,
			(SELECT count(*)::int FROM test_runs u WHERE u.cluster_id = c.id AND u.kind = $1 AND u.restored = false)
		FROM (SELECT DISTINCT ON (r.cluster_id) r.cluster_id, r.result, r.finished_at FROM test_runs r
			WHERE r.kind = $1 AND r.finished_at IS NOT NULL AND r.result IN ('pass', 'warning', 'fail', 'error')
			ORDER BY r.cluster_id, r.finished_at DESC) l
		JOIN clusters c ON c.id = l.cluster_id ORDER BY c.name`, failover.KindTest)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: failovertests", "err", err)
		return
	}
	type last struct {
		cluster, result string
		at              time.Time
		unrestored      int
	}
	var all []last
	for rows.Next() {
		var l last
		if rows.Scan(&l.cluster, &l.result, &l.at, &l.unrestored) == nil {
			all = append(all, l)
		}
	}
	rows.Close()
	if rows.Err() != nil || len(all) == 0 {
		return
	}
	m.help("clusterforge_failover_test_ok", "gauge", "1 als de laatste failovertest van het cluster slaagde (ook met waarschuwing).")
	for _, l := range all {
		m.line("clusterforge_failover_test_ok", map[string]string{"cluster": l.cluster, "result": l.result}, boolGauge(l.result == "pass" || l.result == "warning"))
	}
	m.help("clusterforge_failover_test_last_timestamp_seconds", "gauge", "Einde van de laatste failovertest van het cluster.")
	for _, l := range all {
		m.line("clusterforge_failover_test_last_timestamp_seconds", map[string]string{"cluster": l.cluster}, float64(l.at.Unix()))
	}
	m.help("clusterforge_failover_test_unrestored", "gauge", "Failovertests die het cluster niet terugzetten zoals het was.")
	for _, l := range all {
		m.line("clusterforge_failover_test_unrestored", map[string]string{"cluster": l.cluster}, float64(l.unrestored))
	}
}

// promPublish schrijft de stand van de publicatie (backlog 189): of
// ClusterForge NPM en Authentik kan lezen, en per proxy host met een
// probleem het ergste niveau, zoals de pagina Publicatie ze toont.
func (s *Server) promPublish(ctx context.Context, m *promWriter) {
	if s.publish == nil {
		return
	}
	ov, err := s.publish.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: publicatie", "err", err)
		return
	}
	promPublishFrom(m, ov)
}

func promPublishFrom(m *promWriter, ov *publish.Overview) {
	reads := []struct {
		system string
		st     publish.ReadState
	}{{"npm", ov.NPM}, {"authentik", ov.Authentik}}
	m.help("clusterforge_publish_read_ok", "gauge", "1 als ClusterForge NPM of Authentik de laatste keer kon lezen (alleen gekoppelde).")
	for _, r := range reads {
		if r.st.Linked {
			m.line("clusterforge_publish_read_ok", map[string]string{"system": r.system}, boolGauge(r.st.Error == ""))
		}
	}
	m.help("clusterforge_publish_read_timestamp_seconds", "gauge", "Wanneer ClusterForge NPM of Authentik laatst las.")
	for _, r := range reads {
		if r.st.Linked && r.st.ReadAt != nil {
			m.line("clusterforge_publish_read_timestamp_seconds", map[string]string{"system": r.system}, float64(r.st.ReadAt.Unix()))
		}
	}
	c := map[string]int{"ok": 0, "warn": 0, "crit": 0}
	type bad struct{ domain, level string }
	var bads []bad
	for _, h := range ov.Hosts {
		level := "ok"
		for _, p := range h.Problems {
			if p.Level == "crit" {
				level = "crit"
			} else if level == "ok" {
				level = "warn"
			}
		}
		c[level]++
		if level != "ok" && len(h.Domains) > 0 {
			bads = append(bads, bad{h.Domains[0], level})
		}
	}
	m.help("clusterforge_publish_hosts", "gauge", "Proxy hosts in NPM per toestand: ok, warn (waarschuwing) of crit (probleem).")
	m.counts("publish_hosts", "state", c)
	m.help("clusterforge_publish_host_problem", "gauge", "1 per proxy host met een probleem, met het ergste niveau (warn of crit).")
	for _, b := range bads {
		m.line("clusterforge_publish_host_problem", map[string]string{"domain": b.domain, "level": b.level}, 1)
	}
}

// promCrowdSec schrijft de cijfers van de pagina CrowdSec (backlog 190):
// beheerde nodes en hoeveel CrowdSec draaien, bouncers die niet draaien,
// actieve bans, alerts van 24 uur en de waarschuwingen per node.
func (s *Server) promCrowdSec(ctx context.Context, m *promWriter) {
	if s.crowdsec == nil {
		return
	}
	o, err := s.crowdsec.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: crowdsec", "err", err)
		return
	}
	promCrowdSecFrom(m, o)
}

func promCrowdSecFrom(m *promWriter, o crowdsec.Overview) {
	if o.Stats.Managed == 0 {
		return
	}
	st := o.Stats
	m.help("clusterforge_crowdsec_nodes", "gauge", "Nodes met CrowdSec door ClusterForge beheerd (managed) en waarop het draait (running).")
	m.counts("crowdsec_nodes", "state", map[string]int{"managed": st.Managed, "running": st.Running})
	m.help("clusterforge_crowdsec_bouncers", "gauge", "Bouncers per toestand; down betekent dat bans niet tegengehouden worden.")
	m.counts("crowdsec_bouncers", "state", map[string]int{"up": st.Bouncers - st.BouncersDown, "down": st.BouncersDown})
	m.help("clusterforge_crowdsec_active_bans", "gauge", "Actieve bans (decisions) over alle nodes.")
	m.line("clusterforge_crowdsec_active_bans", nil, float64(st.ActiveBans))
	m.help("clusterforge_crowdsec_alerts_24h", "gauge", "Alerts van CrowdSec de voorbije 24 uur.")
	m.line("clusterforge_crowdsec_alerts_24h", nil, float64(st.Alerts24h))
	per := map[string]int{}
	for _, w := range o.Warnings {
		per[w.Hostname]++
	}
	m.help("clusterforge_crowdsec_node_warnings", "gauge", "Waarschuwingen van de pagina CrowdSec per node (offline, draait niet, bron leest niets ...).")
	for _, n := range o.Nodes {
		if n.Enabled && n.Managed {
			m.line("clusterforge_crowdsec_node_warnings", map[string]string{"node": n.Hostname}, float64(per[n.Hostname]))
		}
	}
}

// promKube geeft per Kubernetes-cluster de laatste samenvatting: of de API
// antwoordt, hoeveel nodes klaar zijn en hoeveel pods aandacht vragen
// (CrashLoopBackOff, ImagePullBackOff, mislukt). Leest alleen de database.
func (s *Server) promKube(ctx context.Context, m *promWriter) {
	rows, err := s.q.ListKubeClusters(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: kubernetes", "err", err)
		return
	}
	promKubeFrom(m, rows)
}

func promKubeFrom(m *promWriter, rows []store.ListKubeClustersRow) {
	var synced []store.ListKubeClustersRow
	for _, k := range rows {
		if k.Synced {
			synced = append(synced, k)
		}
	}
	if len(synced) == 0 {
		return
	}
	lbl := func(k store.ListKubeClustersRow) map[string]string {
		return map[string]string{"cluster": k.Name, "env": string(k.Environment)}
	}
	m.help("clusterforge_kube_api_ok", "gauge", "1 als de Kubernetes-API bij de laatste samenvatting antwoordde.")
	for _, k := range synced {
		m.line("clusterforge_kube_api_ok", lbl(k), boolGauge(k.ApiOk))
	}
	m.help("clusterforge_kube_nodes", "gauge", "Nodes in het Kubernetes-cluster.")
	for _, k := range synced {
		m.line("clusterforge_kube_nodes", lbl(k), float64(k.NodesTotal))
	}
	m.help("clusterforge_kube_nodes_not_ready", "gauge", "Nodes die niet Ready zijn.")
	for _, k := range synced {
		m.line("clusterforge_kube_nodes_not_ready", lbl(k), float64(k.NodesTotal-k.NodesReady))
	}
	m.help("clusterforge_kube_pods", "gauge", "Pods per toestand: running, pending en problem (blijft herstarten, image niet te halen of mislukt).")
	for _, k := range synced {
		for _, p := range []struct {
			state string
			n     int32
		}{{"running", k.PodsRunning}, {"pending", k.PodsPending}, {"problem", k.PodsProblem}} {
			l := lbl(k)
			l["state"] = p.state
			m.line("clusterforge_kube_pods", l, float64(p.n))
		}
	}
	m.help("clusterforge_kube_workloads_not_ready", "gauge", "Workloads die niet doen wat ze moeten.")
	for _, k := range synced {
		m.line("clusterforge_kube_workloads_not_ready", lbl(k), float64(k.WorkloadsTotal-k.WorkloadsReady))
	}
	m.help("clusterforge_kube_synced_timestamp_seconds", "gauge", "Wanneer het cluster laatst samengevat werd (Unix-tijd).")
	for _, k := range synced {
		if k.SyncedAt != nil {
			m.line("clusterforge_kube_synced_timestamp_seconds", lbl(k), float64(k.SyncedAt.Unix()))
		}
	}
}

// promOPNsense geeft per firewallcluster de CARP-toestand: of er precies
// één master is, de rol en demotion van elke node, onderhoudsmodus en de
// problemen die ClusterForge ziet. Leest alleen wat de agents al
// doorgaven.
func (s *Server) promOPNsense(ctx context.Context, m *promWriter) {
	if s.opnsense == nil {
		return
	}
	cs, err := s.opnsense.Clusters(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: opnsense", "err", err)
		return
	}
	promOPNsenseFrom(m, cs)
}

func promOPNsenseFrom(m *promWriter, cs []opnsense.Cluster) {
	if len(cs) == 0 {
		return
	}
	m.help("clusterforge_opnsense_problems", "gauge", "Problemen per firewallcluster en niveau (crit of warn).")
	for _, c := range cs {
		n := map[string]int{"crit": 0, "warn": 0}
		for _, p := range c.Problems {
			n[p.Level]++
		}
		for _, lvl := range []string{"crit", "warn"} {
			m.line("clusterforge_opnsense_problems", map[string]string{"firewall": c.Name, "level": lvl}, float64(n[lvl]))
		}
	}
	if slices.ContainsFunc(cs, func(c opnsense.Cluster) bool { return c.HA }) {
		m.help("clusterforge_opnsense_carp_master_ok", "gauge", "1 als precies één node MASTER is voor elke CARP-VIP (alleen voor HA-paren).")
	}
	for _, c := range cs {
		if c.HA {
			m.line("clusterforge_opnsense_carp_master_ok", map[string]string{"firewall": c.Name}, boolGauge(c.Master != nil))
		}
	}
	nodes := func(name, typ, help string, v func(opnsense.Firewall) (float64, bool)) {
		m.help(name, typ, help)
		for _, c := range cs {
			for _, n := range c.Nodes {
				if x, ok := v(n); ok {
					m.line(name, map[string]string{"firewall": c.Name, "node": n.Hostname}, x)
				}
			}
		}
	}
	carp := func(n opnsense.Firewall) bool { return n.Facts != nil && n.Role != "" }
	nodes("clusterforge_opnsense_node_online", "gauge", "1 als de agent op de firewall recent iets liet horen.",
		func(n opnsense.Firewall) (float64, bool) { return boolGauge(n.Online), true })
	nodes("clusterforge_opnsense_node_master", "gauge", "1 als deze firewall MASTER is voor al zijn CARP-VIP's.",
		func(n opnsense.Firewall) (float64, bool) { return boolGauge(n.Role == "master"), carp(n) })
	nodes("clusterforge_opnsense_carp_demotion", "gauge", "net.inet.carp.demotion; hoger dan 0 betekent dat de node zichzelf terugzet.",
		func(n opnsense.Firewall) (float64, bool) {
			if !carp(n) {
				return 0, false
			}
			return float64(n.Facts.CARP.Demotion), true
		})
	nodes("clusterforge_opnsense_carp_maintenance", "gauge", "1 als de node in CARP-onderhoudsmodus staat.",
		func(n opnsense.Firewall) (float64, bool) {
			return boolGauge(carp(n) && n.Facts.CARP.Maintenance), carp(n)
		})
}

// promFlows (Jonas 1/12, punt 1) telt het verkeer door de firewalls in het
// laatste volle uur en het lopende, per firewallcluster en actie.
func (s *Server) promFlows(ctx context.Context, m *promWriter) {
	if s.opnsense == nil {
		return
	}
	cs, err := s.opnsense.Clusters(ctx)
	if err != nil || len(cs) == 0 {
		return
	}
	fw := map[string]string{}
	var ids []string
	for _, c := range cs {
		for _, n := range c.Nodes {
			fw[n.NodeID.String()] = c.Name
			ids = append(ids, n.NodeID.String())
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT node_id::text, action, sum(count)::bigint FROM opnsense_flows
		WHERE node_id = ANY($1::uuid[]) AND hour >= $2 GROUP BY 1, 2`, ids, time.Now().Add(-time.Hour).Truncate(time.Hour))
	if err != nil {
		s.log.WarnContext(ctx, "metrics: opnsense-verkeer", "err", err)
		return
	}
	defer rows.Close()
	sum := map[[2]string]int64{}
	for rows.Next() {
		var id, action string
		var n int64
		if rows.Scan(&id, &action, &n) == nil {
			sum[[2]string{fw[id], action}] += n
		}
	}
	if err := rows.Err(); err != nil {
		s.log.WarnContext(ctx, "metrics: opnsense-verkeer", "err", err)
		return
	}
	promFlowsFrom(m, sum)
}

func promFlowsFrom(m *promWriter, sum map[[2]string]int64) {
	if len(sum) == 0 {
		return
	}
	keys := make([][2]string, 0, len(sum))
	for k := range sum {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b [2]string) int { return strings.Compare(a[0]+"|"+a[1], b[0]+"|"+b[1]) })
	m.help("clusterforge_opnsense_flows_recent", "gauge", "Pakketten door de firewall in het vorige en het lopende uur, per actie (pass, block, reject).")
	for _, k := range keys {
		m.line("clusterforge_opnsense_flows_recent", map[string]string{"firewall": k[0], "action": k[1]}, float64(sum[k]))
	}
}
