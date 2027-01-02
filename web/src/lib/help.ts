import { tr } from "@/lib/tr";
// Uitleg in gewone taal (fase 41): per pagina "Wat is dit?" en een
// woordenlijst met de vaktermen. Zo kan ook wie de techniek niet kent een
// cluster beheren. Een pagina zonder eigen uitleg krijgt die van het
// dichtstbijzijnde menu-item erboven.

export type PageHelp = {
  // wat: wat je op deze pagina ziet, in één of twee zinnen.
  wat: string;
  // waarom: waarom het nuttig is.
  waarom?: string;
  // doen: wat je hier kunt doen, als korte stappen.
  doen?: string[];
  // termen: woorden uit de woordenlijst die hier vaak voorkomen.
  termen?: string[];
};

export const pageHelp: Record<string, PageHelp> = {
  "/": {
    wat: tr("l.help.het_overzicht_van_al_je"),
    waarom: tr("l.help.bovenaan_staat_wat_moet_ik"),
    doen: [
      tr("l.help.dezelfde_oorzaak_op_veel_servers"),
      tr("l.help.klik_op_uitleg_bij_een"),
      tr("l.help.nieuw_hier_begin_bij_aan"),
    ],
    termen: ["cluster", "node", "agent"],
  },
  "/aan-de-slag": {
    wat: tr("l.help.begeleide_taken_stap_voor_stap"),
    waarom: tr("l.help.je_hoeft_niet_te_weten"),
  },
  "/uitleg": {
    wat: tr("l.help.de_woordenlijst_de_vaktermen_die"),
  },
  "/clusters": {
    wat: tr("l.help.je_clusters_groepen_servers_die"),
    waarom: tr("l.help.valt_een_server_uit_dan"),
    doen: [
      tr("l.help.groen_is_gezond_oranje_werkt"),
      tr("l.help.klik_op_een_cluster_voor"),
    ],
    termen: ["cluster", "vip", "failover", "keepalived"],
  },
  "/clusters/detail": {
    wat: tr("l.help.alles_over_een_cluster_de"),
    doen: [
      tr("l.help.bovenaan_staat_de_status_en"),
      tr("l.help.onderhoud_aan_een_server_zet"),
      tr("l.help.met_failover_testen_controleer_je"),
    ],
    termen: ["vip", "failover", "split-brain", "drift"],
  },
  "/nodes": {
    wat: tr("l.help.al_je_servers_nodes_virtuele"),
    waarom: tr("l.help.hier_zie_je_per_server"),
    doen: [
      tr("l.help.een_nieuwe_server_toevoegen_agent"),
      tr("l.help.klik_op_een_node_voor"),
    ],
    termen: ["node", "agent", "lxc", "vm"],
  },
  "/nodes/detail": {
    wat: tr("l.help.alles_over_een_server_bovenaan"),
    doen: [
      tr("l.help.herstarten_of_onderhoud_bij_levenscyclus"),
      tr("l.help.schijf_vol_bij_schijfruimte_meet"),
    ],
    termen: ["agent", "onderhoud", "drift"],
  },
  "/kubernetes": { wat: tr("l.help.kubernetes_clusters_k3s_en_hun"), termen: ["kubernetes"] },
  "/kaart": {
    wat: tr("l.help.een_tekening_van_je_netwerk"),
    waarom: tr("l.help.handig_om_te_zien_wat"),
    termen: ["vlan", "vip"],
  },
  "/afhankelijkheden": {
    wat: tr("l.help.welke_dienst_van_welke_andere"),
    waarom: tr("l.help.zo_zie_je_wat_er"),
  },
  "/proxmox/datacenter": {
    wat: tr("l.help.je_proxmox_servers_de_fysieke"),
    waarom: tr("l.help.hier_zie_je_of_ze"),
    doen: [tr("l.help.een_host_onderhouden_of_herstarten")],
    termen: ["proxmox", "quorum", "host"],
  },
  "/proxmox/gasten": {
    wat: tr("l.help.alle_virtuele_machines_vm_en"),
    doen: [tr("l.help.starten_stoppen_een_momentopname_snapsho")],
    termen: ["vm", "lxc", "snapshot"],
  },
  "/proxmox/opslag": { wat: tr("l.help.de_opslag_van_proxmox_waar"), termen: ["opslag"] },
  "/proxmox/ha": { wat: tr("l.help.proxmox_ha_machines_die_proxmox"), termen: ["ha", "failover"] },
  "/proxmox/netwerk": { wat: tr("l.help.de_netwerkinstellingen_van_de_proxmox"), termen: ["vlan"] },
  "/proxmox/toegang": { wat: tr("l.help.wie_in_proxmox_mag_inloggen") },
  "/proxmox/host-updates": { wat: tr("l.help.updates_voor_de_proxmox_hosts") },
  "/proxmox/backups": { wat: tr("l.help.de_back_ups_die_proxmox"), termen: ["back-up"] },
  "/proxmox/taken": { wat: tr("l.help.wat_proxmox_zelf_uitvoerde_of") },
  "/proxmox/syslog": { wat: tr("l.help.het_systeemlogboek_van_de_proxmox"), termen: ["log"] },
  "/proxmox/hardware": { wat: tr("l.help.de_hardware_van_je_hosts") },
  "/proxmox/hosts": { wat: tr("l.help.je_machines_gegroepeerd_per_proxmox"), termen: ["host"] },
  "/proxmox/replicatie": { wat: tr("l.help.proxmox_kopieert_de_schijven_van"), termen: ["replicatie"] },
  "/proxmox/firewall": { wat: tr("l.help.de_firewall_die_proxmox_zelf"), termen: ["firewall"] },
  "/proxmox/certificaten": { wat: tr("l.help.de_certificaten_het_slotje_van") },
  "/proxmox": { wat: tr("l.help.de_koppeling_met_proxmox_het"), termen: ["proxmox"] },
  "/pbs": {
    wat: tr("l.help.proxmox_backup_server_de_server"),
    waarom: tr("l.help.zonder_werkende_back_ups_kun"),
    termen: ["back-up"],
  },
  "/truenas": { wat: tr("l.help.truenas_je_opslagserver_pools_schijven"), termen: ["snapshot"] },
  "/opnsense": {
    wat: tr("l.help.je_firewall_opnsense_regels_netwerken"),
    waarom: tr("l.help.elke_wijziging_maakt_eerst_een"),
    termen: ["firewall", "vlan", "dhcp", "dns"],
  },
  "/docker": {
    wat: tr("l.help.docker_op_je_servers_containers"),
    doen: [tr("l.help.een_app_herstarten_logs_bekijken")],
    termen: ["docker", "container"],
  },
  "/publicatie": {
    wat: tr("l.help.wat_je_naar_het_internet"),
    termen: ["reverse proxy", "sso"],
  },
  "/homepage-apps": { wat: tr("l.help.de_apps_die_op_je") },
  "/databases": {
    wat: tr("l.help.je_databases_mariadb_galera_en"),
    termen: ["galera", "patroni", "replicatie"],
  },
  "/cronjobs": { wat: tr("l.help.geplande_taken_cronjobs_op_je"), termen: ["cronjob"] },
  "/templates": {
    wat: tr("l.help.templates_kant_en_klare_recepten"),
    doen: [tr("l.help.kies_een_template_vul_naam")],
    termen: ["template", "vip"],
  },
  "/recepten": { wat: tr("l.help.recepten_vaste_reeksen_stappen_die") },
  "/updates": {
    wat: tr("l.help.software_updates_voor_je_servers"),
    waarom: tr("l.help.updates_dichten_beveiligingslekken_in_ee"),
    termen: ["update"],
  },
  "/onderhoud": {
    wat: tr("l.help.automatisch_onderhoud_de_agents_ruimen"),
    waarom: tr("l.help.een_volle_schijf_of_trage"),
  },
  "/onderhoud/wijzigingsstop": {
    wat: tr("l.help.wijzigingsstop_wat"),
    waarom: tr("l.help.wijzigingsstop_waarom"),
    doen: [tr("l.help.wijzigingsstop_doen_starten"), tr("l.help.wijzigingsstop_doen_eerder")],
    termen: ["update", "failover"],
  },
  "/rampenplan": {
    wat: tr("l.help.rampenplan_wat"),
    waarom: tr("l.help.rampenplan_waarom"),
    doen: [
      tr("l.help.rampenplan_doen_nakijken"),
      tr("l.help.rampenplan_doen_afhankelijkheden"),
      tr("l.help.rampenplan_doen_scenario"),
      tr("l.help.rampenplan_doen_aannames"),
      tr("l.help.rampenplan_doen_gaten"),
      tr("l.help.rampenplan_doen_buitenshuis"),
      tr("l.help.rampenplan_doen_meegaan"),
      tr("l.help.rampenplan_doen_elders"),
    ],
    termen: ["rto", "rpo", "back-up"],
  },
  "/commandos": { wat: tr("l.help.eigen_commando_s_uitvoeren_op") },
  "/gitops": { wat: tr("l.help.gitops_de_instellingen_van_je"), termen: ["gitops"] },
  "/soc": {
    wat: tr("l.help.het_beveiligingsoverzicht_aanvallen_verd"),
    doen: [tr("l.help.klik_op_een_regel_voor")],
    termen: ["crowdsec", "firewall"],
  },
  "/aiverslag": { wat: tr("l.help.het_ai_verslag_analyseert_je") },
  "/firewall": { wat: tr("l.help.de_firewall_op_elke_server"), termen: ["firewall", "poort"] },
  "/crowdsec": { wat: tr("l.help.crowdsec_herkent_aanvallen_in_de"), termen: ["crowdsec"] },
  "/kwetsbaarheden": {
    wat: tr("l.help.gekende_lekken_in_de_software"),
    doen: [tr("l.help.begin_bij_actief_misbruikt_die")],
    termen: ["cve", "update"],
  },
  "/monitoring": { wat: tr("l.help.grafieken_van_processor_geheugen_schijf"), waarom: tr("l.help.zo_zie_je_of_een") },
  "/zabbix": { wat: tr("l.help.zabbix_een_tweede_monitoringsysteem_dat"), termen: ["monitoring"] },
  "/logs": { wat: tr("l.help.de_logboeken_van_al_je"), termen: ["log"] },
  "/incidenten": {
    wat: tr("l.help.storingen_die_clusterforge_vaststelde_me"),
    waarom: tr("l.help.zo_vind_je_sneller_de"),
  },
  "/tijdlijn": { wat: tr("l.help.alles_wat_er_gebeurde_op") },
  "/rapporten": { wat: tr("l.help.rapporten_per_cluster_beschikbaarheid_ba") },
  "/risico": { wat: tr("l.help.wat_er_mis_kan_gaan") },
  "/back-ups": {
    wat: tr("l.help.controle_van_je_back_ups"),
    waarom: tr("l.help.een_back_up_die_je"),
    termen: ["back-up"],
  },
  "/tests": { wat: tr("l.help.proeven_failover_testen_en_rampen"), termen: ["failover"] },
  "/taken": {
    wat: tr("l.help.taken_alles_wat_clusterforge_voor"),
    doen: [
      tr("l.help.standaard_zie_je_wat_jij"),
      tr("l.help.klik_op_een_taak_voor"),
    ],
  },
  "/platformen": {
    wat: tr("l.help.de_systemen_onder_je_clusters"),
    waarom: tr("l.help.zo_blijft_het_menu_kort"),
  },
  "/documentatie": { wat: tr("l.help.automatisch_gemaakte_documentatie_van_je") },
  "/assistent": { wat: tr("l.help.de_ai_assistent_stel_een") },
  "/logboek": { wat: tr("l.help.het_logboek_wie_wat_deed") },
  "/instellingen": { wat: tr("l.help.je_account_wachtwoord_tweestapsverificat"), termen: ["totp"] },
};

// helpFor zoekt de uitleg voor een pad: exact, dan het langste begin.
export function helpFor(path: string | null): PageHelp | null {
  if (!path) return null;
  const p = path.replace(/\/+$/, "") || "/";
  if (pageHelp[p]) return pageHelp[p];
  let best: string | null = null;
  for (const k of Object.keys(pageHelp)) {
    if (k !== "/" && p.startsWith(k + "/") && (!best || k.length > best.length)) best = k;
  }
  return best ? pageHelp[best] : null;
}

export type Term = { term: string; uitleg: string; zie?: string };

// De woordenlijst, alfabetisch op sleutel.
export const glossary: Record<string, Term> = {
  agent: {
    term: tr("common.agent"),
    uitleg:
      tr("l.help.een_klein_programma_van_clusterforge"),
  },
  "back-up": { term: tr("common.back_up"), uitleg: tr("l.help.een_kopie_van_een_machine") },
  cluster: {
    term: tr("common.cluster"),
    uitleg: tr("l.help.een_groep_servers_die_samen"),
  },
  container: { term: tr("common.container"), uitleg: tr("l.help.een_app_die_afgeschermd_draait") },
  cronjob: { term: tr("l.help.cronjob"), uitleg: tr("l.help.een_taak_die_een_server") },
  crowdsec: { term: "CrowdSec", uitleg: tr("l.help.beveiliging_die_aanvallen_herkent_in") },
  cve: { term: tr("l.help.cve_lek"), uitleg: tr("l.help.een_gekend_beveiligingslek_in_software") },
  dhcp: { term: "DHCP", uitleg: tr("l.help.geeft_toestellen_in_je_netwerk") },
  dns: { term: "DNS", uitleg: tr("l.help.zet_een_naam_zoals_nas") },
  docker: { term: tr("common.docker"), uitleg: tr("l.help.software_om_apps_in_containers") },
  drift: {
    term: tr("l.help.drift_afwijking"),
    uitleg: tr("l.help.de_server_staat_anders_ingesteld"),
  },
  failover: {
    term: tr("l.help.failover"),
    uitleg: tr("l.help.het_overnemen_valt_de_server"),
  },
  firewall: { term: tr("common.firewall"), uitleg: tr("l.help.bepaalt_welk_netwerkverkeer_binnen_of") },
  galera: { term: tr("l.help.galera"), uitleg: tr("l.help.een_manier_om_mariadb_op") },
  gitops: { term: "GitOps", uitleg: tr("l.help.de_instellingen_staan_als_tekst") },
  ha: { term: tr("l.help.ha_hoge_beschikbaarheid"), uitleg: tr("l.help.zo_opgezet_dat_een_dienst") },
  host: { term: tr("common.host"), uitleg: tr("l.help.de_fysieke_machine_waarop_virtuele") },
  keepalived: { term: tr("common.keepalived"), uitleg: tr("l.help.het_programma_dat_bepaalt_welke") },
  kubernetes: { term: tr("common.kubernetes"), uitleg: tr("l.help.een_groot_systeem_om_veel") },
  log: { term: tr("l.help.logboek_log"), uitleg: tr("l.help.de_regels_die_een_programma") },
  lxc: { term: tr("l.help.lxc_ct_container_in_proxmox"), uitleg: tr("l.help.een_lichte_virtuele_server_in") },
  monitoring: { term: tr("l.help.monitoring"), uitleg: tr("l.help.voortdurend_meten_hoe_het_met") },
  node: { term: tr("common.node"), uitleg: tr("l.help.een_server_een_virtuele_machine") },
  onderhoud: {
    term: tr("common.onderhoud"),
    uitleg: tr("l.help.een_node_in_onderhoud_krijgt"),
  },
  opslag: { term: tr("common.opslag"), uitleg: tr("l.help.waar_de_schijven_van_je") },
  patroni: { term: tr("l.help.patroni"), uitleg: tr("l.help.beheert_een_postgresql_cluster_kiest") },
  poort: { term: tr("common.poort"), uitleg: tr("l.help.een_nummer_waarop_een_dienst") },
  proxmox: { term: tr("common.proxmox"), uitleg: tr("l.help.de_software_op_je_fysieke") },
  quorum: {
    term: tr("common.quorum"),
    uitleg: tr("l.help.de_meerderheid_een_cluster_beslist"),
  },
  replicatie: { term: tr("common.replicatie"), uitleg: tr("l.help.gegevens_worden_voortdurend_naar_een") },
  "reverse proxy": {
    term: tr("l.help.reverse_proxy_npm"),
    uitleg: tr("l.help.een_ingang_voor_al_je"),
  },
  rpo: { term: tr("l.help.rpo_term"), uitleg: tr("l.help.rpo_uitleg") },
  rto: { term: tr("l.help.rto_term"), uitleg: tr("l.help.rto_uitleg") },
  snapshot: { term: tr("l.help.snapshot_momentopname"), uitleg: tr("l.help.de_toestand_van_een_machine") },
  "split-brain": {
    term: tr("l.help.split_brain"),
    uitleg: tr("l.help.twee_servers_denken_allebei_dat"),
  },
  sso: { term: tr("l.help.sso_authentik"), uitleg: tr("l.help.een_keer_inloggen_voor_al") },
  template: { term: tr("common.template"), uitleg: tr("l.help.een_kant_en_klaar_recept") },
  totp: {
    term: tr("l.help.tweestapsverificatie_totp"),
    uitleg: tr("l.help.naast_je_wachtwoord_een_code"),
  },
  update: { term: tr("l.help.update"), uitleg: tr("l.help.een_nieuwere_versie_van_software") },
  vip: {
    term: tr("l.help.vip_virtueel_ip_adres"),
    uitleg: tr("l.help.het_gedeelde_adres_van_een"),
  },
  vlan: { term: "VLAN", uitleg: tr("l.help.een_afgescheiden_netwerk_binnen_hetzelfd") },
  vm: { term: tr("l.help.vm_virtuele_machine"), uitleg: tr("l.help.een_volledige_computer_in_software") },
};
