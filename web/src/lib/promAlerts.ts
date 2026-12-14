import { tr } from "@/lib/tr";
// Backlog 194: de voorbeeldalarmen voor Prometheus als regelbestand. De
// API-gids toont ze en laat ze kopiëren of downloaden als
// clusterforge-alerts.yml; zet dat bestand bij rule_files in
// prometheus.yml. Een Go-test (prom_alerts_test.go) kijkt na dat elke
// metriek hier ook echt op /metrics staat.

export type PromAlert = {
  alert: string;
  expr: string;
  for?: string;
  severity: "critical" | "warning";
  summary: string;
};

export const promAlerts: PromAlert[] = [
  {
    alert: "ClusterForgeWeg",
    expr: 'up{job="clusterforge"} == 0',
    for: "5m",
    severity: "critical",
    summary: tr("l.promalerts.prometheus_kan_clusterforge_niet_lezen"),
  },
  {
    alert: "ClusterForgeClusterDown",
    expr: "clusterforge_cluster_down == 1",
    for: "5m",
    severity: "critical",
    summary: tr("l.promalerts.cluster_labels_cluster_is_plat"),
  },
  {
    alert: "ClusterForgeMeldingenFalen",
    expr: "clusterforge_notify_channel_failures >= 3",
    severity: "warning",
    summary: tr("l.promalerts.meldingskanaal_labels_channel_levert_nie"),
  },
  {
    alert: "ClusterForgeSnapshotVoorToepassenMislukt",
    expr: "clusterforge_apply_snapshot_failed_24h > 0",
    severity: "warning",
    summary:
      tr("l.promalerts.cluster_labels_cluster_value_snapshot"),
  },
  {
    alert: "ClusterForgeMeldingskanaalHapert",
    expr: 'clusterforge_notify_deliveries_24h{result="failed"} >= 3',
    severity: "warning",
    summary:
      tr("l.promalerts.meldingskanaal_labels_channel_faalde_val"),
  },
  {
    alert: "ClusterForgeRouteFouten",
    expr: 'sum by (route) (rate(clusterforge_http_request_duration_seconds_count{code="5xx"}[15m])) > 0.1',
    for: "15m",
    severity: "warning",
    summary: tr("l.promalerts.route_labels_route_geeft_vaak"),
  },
  {
    alert: "ClusterForgeKritiekIncident",
    expr: 'clusterforge_incidents_open{severity="critical"} > 0',
    severity: "critical",
    summary: tr("l.promalerts.er_staat_een_kritiek_incident"),
  },
  {
    alert: "ClusterForgeTakenMislukt",
    expr: 'clusterforge_jobs_finished_24h{status="failed"} > 0',
    severity: "warning",
    summary: tr("l.promalerts.er_zijn_taken_mislukt_het"),
  },
  {
    alert: "ClusterForgeSleutelVerloopt",
    expr: "clusterforge_api_token_expiry_seconds < 7 * 86400",
    severity: "warning",
    summary: tr("l.promalerts.api_sleutel_labels_token_verloopt"),
  },
  {
    alert: "ClusterForgeSchijfBijnaVol",
    expr: 'clusterforge_capacity_days_left{kind=~"node|storage|pbs"} < 14',
    severity: "warning",
    summary:
      "{{ $labels.name }} op {{ $labels.location }} is binnen twee weken vol.",
  },
  {
    alert: "ClusterForgeSchijfDefect",
    expr: "clusterforge_disk_smart_ok == 0 or clusterforge_disk_wear_used_ratio > 0.9",
    severity: "critical",
    summary:
      tr("l.promalerts.schijf_labels_device_op_labels"),
  },
  {
    alert: "ClusterForgeBackupTeOud",
    expr: 'clusterforge_backup_guests{freshness=~"stale|missing"} > 0',
    for: "1h",
    severity: "warning",
    summary: tr("l.promalerts.er_zijn_vm_s_zonder"),
  },
  {
    alert: "ClusterForgeBackupcontroleOud",
    expr: "time() - clusterforge_backup_verify_last_timestamp_seconds > 35 * 86400",
    severity: "warning",
    summary: tr("l.promalerts.al_vijf_weken_geen_back"),
  },
  {
    alert: "ClusterForgeToepassenMislukt",
    expr: 'clusterforge_rollouts_7d{status="failed"} > 2',
    severity: "warning",
    summary:
      tr("l.promalerts.toepassen_mislukte_deze_week_meer"),
  },
  // Backlog 355: Toepassen dat ineens veel langer duurt.
  {
    alert: "ClusterForgeToepassenTraag",
    expr: "clusterforge_rollout_last_duration_seconds > 1800",
    severity: "warning",
    summary:
      tr("l.promalerts.de_laatste_toepassen_op_labels"),
  },
  // Backlog 356: vastgelopen MariaDB (het zelfherstel van #631).
  {
    alert: "ClusterForgeMariaDBVast",
    expr: "clusterforge_db_stuck == 1",
    for: "15m",
    severity: "warning",
    summary: tr("l.promalerts.mariadb_op_labels_node_zit"),
  },
  {
    alert: "ClusterForgeMariaDBGeeftOp",
    expr: 'clusterforge_db_stuck_actions_24h{action="alarm"} > 0',
    severity: "critical",
    summary:
      tr("l.promalerts.het_zelfherstel_van_mariadb_op"),
  },
  {
    alert: "ClusterForgeMislukteLogins",
    expr: 'clusterforge_logins_24h{outcome="failed"} > 20',
    severity: "warning",
    summary: tr("l.promalerts.veel_mislukte_logins_het_voorbije"),
  },
  {
    alert: "ClusterForgeBeheerderZonder2FA",
    expr: 'clusterforge_accounts{kind="admin_without_2fa"} > 0',
    severity: "warning",
    summary: tr("l.promalerts.een_actief_beheerdersaccount_heeft_geen"),
  },
  // Backlog 334: de lokale noodweg als Authentik plat ligt.
  {
    alert: "ClusterForgeAuthentikOnbereikbaar",
    expr: 'clusterforge_oidc{kind="enabled"} == 1 and on() clusterforge_oidc{kind="reachable"} == 0',
    for: "5m",
    severity: "warning",
    summary:
      tr("l.promalerts.inloggen_via_authentik_staat_aan"),
  },
  {
    alert: "ClusterForgeGeenBreakGlass",
    expr: 'clusterforge_accounts{kind="break_glass"} == 0 and on() clusterforge_oidc{kind="enabled"} == 1',
    for: "1h",
    severity: "warning",
    summary:
      tr("l.promalerts.inloggen_via_authentik_staat_aan_2"),
  },
  {
    alert: "ClusterForgeBreakGlassNietGetest",
    expr: 'clusterforge_accounts{kind="break_glass_untested"} > 0',
    for: "1h",
    severity: "warning",
    summary:
      tr("l.promalerts.een_break_glass_account_is"),
  },
  {
    alert: "ClusterForgeLoginGolf",
    expr: "clusterforge_login_blocked_24h > 5",
    severity: "warning",
    summary: tr("l.promalerts.logins_worden_vaak_geblokkeerd"),
  },
  {
    alert: "ClusterForgeAgentVast",
    expr: 'clusterforge_agents{state=~"failed|manual"} > 0',
    severity: "warning",
    summary: tr("l.promalerts.een_agent_update_is_mislukt"),
  },
  {
    alert: "ClusterForgeAgentStil",
    expr: "time() - clusterforge_agent_last_seen_timestamp_seconds > 900",
    severity: "warning",
    summary: tr("l.promalerts.de_agent_op_labels_node"),
  },
  {
    alert: "ClusterForgeKritiekeBevinding",
    expr: 'clusterforge_security_findings_open{severity="kritiek"} > 0',
    severity: "critical",
    summary: tr("l.promalerts.er_staat_een_kritieke_beveiligingsbevind"),
  },
  {
    alert: "ClusterForgeBeveiligingsupdates",
    expr: 'clusterforge_updates_pending{kind="security"} > 0',
    for: "3d",
    severity: "warning",
    summary: tr("l.promalerts.beveiligingsupdates_wachten_al_drie_dage"),
  },
  {
    alert: "ClusterForgeHAProxyBackendPlat",
    expr: "clusterforge_haproxy_backend_down == 1",
    severity: "critical",
    summary: tr("l.promalerts.haproxy_backend_labels_backend_is"),
  },
  {
    alert: "ClusterForgeDatabasePlat",
    expr: 'clusterforge_database_health{health="down"} == 1',
    severity: "critical",
    summary: tr("l.promalerts.database_labels_database_is_plat"),
  },
  {
    alert: "ClusterForgeVIPWisselt",
    expr: "clusterforge_vip_owner_changes_24h > 2",
    severity: "warning",
    summary: tr("l.promalerts.vip_labels_address_wisselt_vaak"),
  },
  {
    alert: "ClusterForgeSyslog",
    expr: "clusterforge_syslog_forward_ok == 0",
    for: "15m",
    severity: "warning",
    summary: tr("l.promalerts.het_logboek_raakt_niet_bij"),
  },
  {
    alert: "ClusterForgeLogboekketen",
    expr: "clusterforge_audit_chain_ok == 0",
    severity: "critical",
    summary: tr("l.promalerts.de_hashketen_over_het_logboek"),
  },
  {
    alert: "ClusterForgeZabbixRamp",
    expr: 'clusterforge_zabbix_problems{severity="disaster"} > 0',
    severity: "critical",
    summary: tr("l.promalerts.zabbix_meldt_een_ramp"),
  },
  {
    alert: "ClusterForgeZabbixNietGelezen",
    expr: "time() - clusterforge_zabbix_updated_timestamp_seconds > 600",
    severity: "warning",
    summary: tr("l.promalerts.clusterforge_kan_zabbix_al_tien"),
  },
  {
    alert: "ClusterForgeDrift",
    expr: "clusterforge_drift_findings > 0",
    for: "1d",
    severity: "warning",
    summary: "{{ $labels.node }} wijkt al een dag af van de gewenste staat.",
  },
  {
    alert: "ClusterForgeFailovertestMislukt",
    expr: "clusterforge_failover_test_ok == 0",
    severity: "warning",
    summary: tr("l.promalerts.de_laatste_failovertest_van_labels"),
  },
  {
    alert: "ClusterForgeNietTeruggezet",
    expr: "clusterforge_failover_test_unrestored > 0",
    severity: "critical",
    summary: tr("l.promalerts.een_failovertest_zette_niet_alles"),
  },
  {
    alert: "ClusterForgePublicatieProbleem",
    expr: "clusterforge_publish_host_problem > 0",
    for: "30m",
    severity: "warning",
    summary: tr("l.promalerts.proxy_host_labels_domain_heeft"),
  },
  {
    alert: "ClusterForgeBouncerPlat",
    expr: 'clusterforge_crowdsec_bouncers{state="down"} > 0',
    for: "15m",
    severity: "warning",
    summary: tr("l.promalerts.een_crowdsec_bouncer_houdt_geen"),
  },
  {
    alert: "ClusterForgeMeldingenBovenGrens",
    expr: 'clusterforge_notify_outcomes_24h{outcome="limited"} > 0',
    for: "5m",
    severity: "warning",
    summary:
      tr("l.promalerts.er_gingen_meldingen_niet_weg"),
  },
  {
    alert: "ClusterForgeMeldingLangGedempt",
    expr: "clusterforge_notify_muted == 1 unless on (event) clusterforge_notify_muted_until_timestamp_seconds",
    for: "7d",
    severity: "warning",
    summary:
      tr("l.promalerts.de_melding_labels_event_is"),
  },
  {
    alert: "ClusterForgeClusterLangGedempt",
    expr: 'clusterforge_notify_muted_count{kind="cluster"} > 0',
    for: "7d",
    severity: "warning",
    summary:
      tr("l.promalerts.er_is_al_een_week"),
  },
  {
    alert: "ClusterForgeDataNietGelezen",
    expr: "time() - clusterforge_data_last_read_timestamp_seconds > 2 * 86400",
    for: "1h",
    severity: "warning",
    summary:
      tr("l.promalerts.de_tabel_labels_table_werd"),
  },
  {
    alert: "ClusterForgeDataAfgekapt",
    expr: "increase(clusterforge_data_truncated_total[1d]) > 0",
    for: "0m",
    severity: "warning",
    summary:
      tr("l.promalerts.een_rapport_vroeg_meer_dan"),
  },
  {
    alert: "ClusterForgeDataTraag",
    expr: "clusterforge_data_last_read_seconds > 30",
    for: "0m",
    severity: "warning",
    summary:
      tr("l.promalerts.de_tabel_labels_table_had"),
  },
  {
    alert: "ClusterForgeKubeApiWeg",
    expr: "clusterforge_kube_api_ok == 0",
    for: "5m",
    severity: "critical",
    summary: tr("l.promalerts.de_kubernetes_api_van_labels"),
  },
  {
    alert: "ClusterForgeKubeNietBijgewerkt",
    expr: "time() - clusterforge_kube_synced_timestamp_seconds > 1800",
    for: "10m",
    severity: "warning",
    summary: tr("l.promalerts.clusterforge_las_labels_cluster_al"),
  },
  {
    alert: "ClusterForgeKubeWorkloadsNietKlaar",
    expr: "clusterforge_kube_workloads_not_ready > 0",
    for: "15m",
    severity: "warning",
    summary:
      "{{ $labels.cluster }} heeft deployments of statefulsets die niet klaar zijn.",
  },
  {
    alert: "ClusterForgeOPNsenseNodeOffline",
    expr: "clusterforge_opnsense_node_online == 0",
    for: "5m",
    severity: "critical",
    summary:
      tr("l.promalerts.firewall_labels_node_van_labels"),
  },
  {
    alert: "ClusterForgeKubeNodeNietKlaar",
    expr: "clusterforge_kube_nodes_not_ready > 0",
    for: "10m",
    severity: "warning",
    summary: "{{ $labels.cluster }} heeft een node die niet Ready is.",
  },
  {
    alert: "ClusterForgeKubePodsProbleem",
    expr: 'clusterforge_kube_pods{state="problem"} > 0',
    for: "15m",
    severity: "warning",
    summary: "{{ $labels.cluster }} heeft pods die blijven herstarten.",
  },
  {
    alert: "ClusterForgeCARPGeenMaster",
    expr: "clusterforge_opnsense_carp_master_ok == 0",
    for: "2m",
    severity: "critical",
    summary:
      tr("l.promalerts.firewall_labels_firewall_heeft_geen"),
  },
  {
    alert: "ClusterForgeCARPOnderhoud",
    expr: "clusterforge_opnsense_carp_maintenance == 1",
    for: "1h",
    severity: "warning",
    summary: "{{ $labels.node }} staat al een uur in CARP-onderhoudsmodus.",
  },
];

function yamlString(s: string): string {
  return '"' + s.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
}

// promAlertsYAML geeft het regelbestand voor Prometheus.
export function promAlertsYAML(rules: PromAlert[] = promAlerts): string {
  const lines = ["groups:", "  - name: clusterforge", "    rules:"];
  for (const r of rules) {
    lines.push(`      - alert: ${r.alert}`);
    lines.push(
      `        expr: ${r.expr.includes(": ") || r.expr.startsWith("{") ? yamlString(r.expr) : r.expr}`,
    );
    if (r.for) lines.push(`        for: ${r.for}`);
    lines.push("        labels:", `          severity: ${r.severity}`);
    lines.push(
      "        annotations:",
      `          summary: ${yamlString(r.summary)}`,
    );
  }
  return lines.join("\n") + "\n";
}

// downloadPromAlerts bewaart het regelbestand als clusterforge-alerts.yml.
export function downloadPromAlerts(rules: PromAlert[] = promAlerts) {
  const url = URL.createObjectURL(
    new Blob([promAlertsYAML(rules)], { type: "application/yaml" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = "clusterforge-alerts.yml";
  a.click();
  URL.revokeObjectURL(url);
}

// Backlog 231: de lijst is lang; de gids toont ze per groep. De groep volgt
// uit de metrieken in de uitdrukking, de eerste die past.
const alertGroups: [test: RegExp, group: string][] = [
  [/_notify_/, tr("common.meldingen")],
  [/_data_/, tr("l.promalerts.data_en_rapporten")],
  [/_kube_/, tr("common.kubernetes")],
  [/_opnsense_/, tr("l.promalerts.opnsense")],
  [/_zabbix_/, tr("common.zabbix")],
  [/_(backup|capacity|disk)_/, tr("l.promalerts.back_ups_en_schijven")],
  [/_(login|security|updates|audit|crowdsec|api_token|syslog)/, tr("common.beveiliging")],
];

export function promAlertGroup(a: PromAlert): string {
  for (const [re, g] of alertGroups) if (re.test(a.expr)) return g;
  return tr("l.promalerts.algemeen");
}

// promAlertGroups geeft de groepen in een vaste volgorde, Algemeen eerst.
export function promAlertGroups(rules: PromAlert[] = promAlerts): string[] {
  const seen = new Set(rules.map(promAlertGroup));
  return [tr("l.promalerts.algemeen"), ...alertGroups.map(([, g]) => g)].filter(
    (g, i, all) => seen.has(g) && all.indexOf(g) === i,
  );
}
