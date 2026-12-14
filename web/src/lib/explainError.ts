import { tr } from "@/lib/tr";
// Foutmeldingen die zeggen wat je moet doen (fase 41). De server geeft een
// korte fout; hier staat per soort fout wat er waarschijnlijk misging en de
// volgende stap, in gewone taal. Onbekende fouten krijgen een algemene stap.

export type ErrorHelp = { uitleg: string; doen: string };

const rules: { re: RegExp; help: ErrorHelp }[] = [
  {
    re: /agent te oud|protocol \d+ nodig|te oude agent/i,
    help: {
      uitleg: tr("l.explainerror.de_agent_op_die_server"),
      doen: tr("l.explainerror.werk_de_agents_bij_via"),
    },
  },
  {
    re: /tweestapsverificatie|totp_required|\btotp\b/i,
    help: {
      uitleg: tr("l.explainerror.voor_deze_actie_is_tweestapsverificatie"),
      doen: tr("l.explainerror.zet_tweestapsverificatie_aan_bij_instell"),
    },
  },
  {
    re: /tik ter bevestiging|needs_confirmation|ter bevestiging/i,
    help: {
      uitleg: tr("l.explainerror.dit_is_een_prodcluster_clusterforge"),
      doen: tr("l.explainerror.typ_de_korte_naam_slug"),
    },
  },
  {
    re: /no space left|schijf.*vol|disk[_ ]full|bijna vol/i,
    help: {
      uitleg: tr("l.explainerror.de_schijf_van_de_server"),
      doen: tr("l.explainerror.open_de_node_ga_naar"),
    },
  },
  {
    re: /could not get lock|dpkg.*(lock|interrupted)|apt.*(bezet|lock)|unattended-upgr/i,
    help: {
      uitleg: tr("l.explainerror.op_de_server_loopt_al"),
      doen: tr("l.explainerror.wacht_een_paar_minuten_en"),
    },
  },
  {
    re: /loopt al|al bezig|wacht of loopt|busy|cluster_busy|already running/i,
    help: {
      uitleg: tr("l.explainerror.er_loopt_al_een_taak"),
      doen: tr("l.explainerror.volg_de_lopende_taak_bij"),
    },
  },
  {
    re: /offline|antwoordt (al .* )?niet|geen antwoord|no responders|niet bereikbaar|unreachable|timeout|time-out|timed out|deadline exceeded/i,
    help: {
      uitleg: tr("l.explainerror.clusterforge_kreeg_geen_antwoord_van"),
      doen: tr("l.explainerror.kijk_of_de_machine_aan"),
    },
  },
  {
    re: /connection refused|verbinding geweigerd/i,
    help: {
      uitleg: tr("l.explainerror.de_server_is_bereikbaar_maar"),
      doen: tr("l.explainerror.kijk_of_de_dienst_draait"),
    },
  },
  {
    re: /authentication failed|\b401\b|unauthori[sz]ed|ongeldig token|invalid token|permission denied for/i,
    help: {
      uitleg: tr("l.explainerror.het_wachtwoord_of_token_voor"),
      doen: tr("l.explainerror.open_de_koppeling_bijvoorbeeld_instellin"),
    },
  },
  {
    re: /geen rechten|forbidden|alleen een beheerder|alleen beheerders|admin nodig|\b403\b/i,
    help: {
      uitleg: tr("l.explainerror.je_account_mag_dit_niet"),
      doen: tr("l.explainerror.vraag_een_beheerder_om_dit"),
    },
  },
  {
    re: /name resolution|no such host|nxdomain|dns/i,
    help: {
      uitleg: tr("l.explainerror.de_naam_van_de_server"),
      doen: tr("l.explainerror.kijk_of_de_naam_juist"),
    },
  },
  {
    re: /x509|certificate|certificaat|tls handshake/i,
    help: {
      uitleg: tr("l.explainerror.het_certificaat_het_slotje_van"),
      doen: tr("l.explainerror.is_het_een_eigen_server"),
    },
  },
  {
    re: /niet gevonden|not found|\b404\b|bestaat niet/i,
    help: {
      uitleg: tr("l.explainerror.wat_je_zoekt_bestaat_niet"),
      doen: tr("l.explainerror.ververs_de_pagina_staat_het"),
    },
  },
  {
    re: /onverwachte fout|internal|er ging iets mis|\b500\b|\b502\b|\b503\b/i,
    help: {
      uitleg: tr("l.explainerror.er_ging_iets_mis_in"),
      doen: tr("l.explainerror.probeer_opnieuw_blijft_het_fout"),
    },
  },
];

/** explainError geeft de uitleg bij een foutmelding, of null. */
export function explainError(message: string | null | undefined): ErrorHelp | null {
  if (!message) return null;
  for (const r of rules) {
    if (r.re.test(message)) return r.help;
  }
  return null;
}
