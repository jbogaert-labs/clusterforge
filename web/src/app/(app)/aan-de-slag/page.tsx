"use client";

import Link from "next/link";
import { useState } from "react";
import { Term } from "@/components/help/Term";
import { Badge, Card, PageHeader, cx } from "@/components/ui";
import { useAttention } from "@/lib/attention";
import { useMe } from "@/lib/auth";
import { useClusters, useNodes } from "@/lib/inventory";
import { useProxmoxConnections } from "@/lib/proxmox";
import type { ReactNode } from "react";
import { tr } from "@/lib/tr";

// Aan de slag (fase 41): de gewone taken stap voor stap, met per stap wat er
// gebeurt en, waar ClusterForge het kan nagaan, of hij al gedaan is.

type Step = {
  title: string;
  uitleg: ReactNode;
  href?: string;
  link?: string;
  // done: true klaar, false nog te doen, undefined niet na te gaan.
  done?: boolean;
};

type Task = { id: string; title: string; wanneer: string; steps: Step[] };

export default function GettingStartedPage() {
  const me = useMe();
  const nodes = useNodes();
  const clusters = useClusters();
  const pve = useProxmoxConnections();
  const att = useAttention();

  const withAgent = nodes.data?.filter((n) => n.agent) ?? [];
  const online = withAgent.filter((n) => n.agent?.connection === "online");
  const items = att.data?.items ?? [];
  const has = (prefix: string) => items.some((i) => i.id.startsWith(prefix));

  const tasks: Task[] = [
    {
      id: "eerste-keer",
      title: tr("p.aan_de_slag.de_eerste_keer_instellen"),
      wanneer: tr("p.aan_de_slag.een_keer_als_je_clusterforge"),
      steps: [
        {
          title: tr("p.aan_de_slag.zet_tweestapsverificatie_aan"),
          uitleg: (
            <>
              {tr("p.aan_de_slag.naast_je_wachtwoord_een_code")}{" "}<Term id="totp">{tr("p.aan_de_slag.wat_is_dat")}</Term>
            </>
          ),
          href: "/instellingen#tweestap",
          link: tr("p.aan_de_slag.naar_instellingen"),
          done: me.data ? me.data.user.totp_enabled : undefined,
        },
        {
          title: tr("common.koppel_proxmox"),
          uitleg: tr("p.aan_de_slag.met_een_token_van_proxmox"),
          href: "/proxmox",
          link: tr("common.proxmox_koppelen"),
          done: pve.data ? pve.data.items.length > 0 : undefined,
        },
        {
          title: tr("p.aan_de_slag.installeer_de_agent_op_je"),
          uitleg: (
            <>
              {tr("p.aan_de_slag.bij_nodes_agent_installeren_krijg")}{" "}
              <Term id="agent">{tr("p.aan_de_slag.wat_is_een_agent")}</Term>
            </>
          ),
          href: "/nodes",
          link: tr("p.aan_de_slag.naar_nodes"),
          done: nodes.data ? withAgent.length > 0 : undefined,
        },
        {
          title: tr("p.aan_de_slag.kies_wanneer_een_schijf_te"),
          uitleg: tr("p.aan_de_slag.standaard_krijg_je_een_melding"),
          href: "/instellingen#schijfbewaking",
          link: tr("common.schijfbewaking"),
        },
      ],
    },
    {
      id: "server-toevoegen",
      title: tr("p.aan_de_slag.een_server_toevoegen"),
      wanneer: tr("p.aan_de_slag.als_je_een_nieuwe_machine"),
      steps: [
        {
          title: tr("p.aan_de_slag.maak_de_machine_in_proxmox"),
          uitleg: (
            <>
              {tr("common.een")}{" "}<Term id="lxc">{tr("p.aan_de_slag.container_ct")}</Term> {" "}{tr("p.aan_de_slag.is_licht_en_snel_een")}{" "}<Term id="vm">VM</Term> {" "}{tr("p.aan_de_slag.is_een_volledige_computer_voor")}</>
          ),
          href: "/proxmox/gasten",
          link: tr("p.aan_de_slag.naar_gasten"),
        },
        {
          title: tr("p.aan_de_slag.installeer_de_agent"),
          uitleg: tr("p.aan_de_slag.nodes_agent_installeren_kopieer_het"),
          href: "/nodes",
          link: tr("common.agent_installeren"),
        },
        {
          title: tr("p.aan_de_slag.controleer_dat_hij_online_is"),
          uitleg: tr("p.aan_de_slag.een_groen_bolletje_bij_de"),
          href: "/nodes",
          link: tr("p.aan_de_slag.nodes_bekijken"),
          done: nodes.data ? online.length > 0 : undefined,
        },
        {
          title: tr("p.aan_de_slag.zet_hem_in_een_cluster"),
          uitleg: tr("p.aan_de_slag.open_de_node_klik_bewerken"),
        },
      ],
    },
    {
      id: "cluster-maken",
      title: tr("p.aan_de_slag.een_nieuw_cluster_maken"),
      wanneer: tr("p.aan_de_slag.als_je_een_dienst_wilt"),
      steps: [
        {
          title: tr("p.aan_de_slag.kies_een_template"),
          uitleg: (
            <>
              {tr("common.een")}{" "}<Term id="template">{tr("p.aan_de_slag.template")}</Term> {" "}{tr("p.aan_de_slag.is_een_kant_en_klaar")}</>
          ),
          href: "/templates",
          link: tr("p.aan_de_slag.naar_templates"),
        },
        {
          title: tr("p.aan_de_slag.vul_naam_aantal_servers_en"),
          uitleg: (
            <>
              {tr("p.aan_de_slag.het")}{" "}<Term id="vip">VIP</Term> {" "}{tr("p.aan_de_slag.is_het_adres_dat_gebruikers")}</>
          ),
        },
        {
          title: tr("p.aan_de_slag.rol_uit_en_volg_de"),
          uitleg: tr("p.aan_de_slag.clusterforge_maakt_de_machines_installee"),
          href: "/taken",
          link: tr("p.aan_de_slag.naar_taken"),
          done: clusters.data ? clusters.data.length > 0 : undefined,
        },
        {
          title: tr("p.aan_de_slag.test_of_overnemen_werkt"),
          uitleg: (
            <>
              {tr("p.aan_de_slag.met_een")}{" "}<Term id="failover">{tr("p.aan_de_slag.failover")}</Term>{tr("p.aan_de_slag.test_zet_clusterforge_de_actieve")}</>
          ),
          href: "/tests",
          link: tr("p.aan_de_slag.naar_tests"),
        },
      ],
    },
    {
      id: "herstarten",
      title: tr("p.aan_de_slag.een_server_veilig_herstarten_of"),
      wanneer: tr("p.aan_de_slag.voor_een_update_een_kernel"),
      steps: [
        {
          title: tr("p.aan_de_slag.zet_de_node_in_onderhoud"),
          uitleg: (
            <>
              {tr("p.aan_de_slag.open_de_node_levenscyclus_onderhoud")}{" "}<Term id="onderhoud">{tr("p.aan_de_slag.meer_uitleg")}</Term>
            </>
          ),
          href: "/nodes",
          link: tr("common.kies_een_node"),
        },
        { title: tr("common.herstart"), uitleg: tr("p.aan_de_slag.op_dezelfde_kaart_herstarten_clusterforg") },
        { title: tr("p.aan_de_slag.zet_onderhoud_weer_uit"), uitleg: tr("p.aan_de_slag.dan_doet_de_node_weer") },
      ],
    },
    {
      id: "updates",
      title: tr("p.aan_de_slag.updates_installeren"),
      wanneer: tr("p.aan_de_slag.elke_week_of_twee_en"),
      steps: [
        {
          title: tr("p.aan_de_slag.bekijk_welke_updates_er_zijn"),
          uitleg: tr("p.aan_de_slag.bij_updates_staat_per_server"),
          href: "/updates",
          link: tr("p.aan_de_slag.naar_updates"),
        },
        {
          title: tr("p.aan_de_slag.werk_bij_cluster_per_cluster"),
          uitleg: tr("p.aan_de_slag.clusterforge_doet_in_een_cluster"),
        },
        {
          title: tr("p.aan_de_slag.herstart_waar_het_gevraagd_wordt"),
          uitleg: tr("p.aan_de_slag.na_sommige_updates_zoals_de"),
        },
      ],
    },
    {
      id: "schijf",
      title: tr("p.aan_de_slag.de_schijf_raakt_vol"),
      wanneer: tr("p.aan_de_slag.als_aandacht_nodig_schijf_raakt"),
      steps: [
        {
          title: tr("p.aan_de_slag.open_de_node_bij_schijfruimte"),
          uitleg: tr("p.aan_de_slag.klik_op_de_melding_bij"),
          href: "/",
          link: tr("p.aan_de_slag.naar_het_overzicht"),
          done: att.data ? !has("disk-") : undefined,
        },
        { title: tr("p.aan_de_slag.kijk_wat_ruimte_inneemt"), uitleg: tr("p.aan_de_slag.dit_meet_alleen_en_verandert") },
        { title: tr("p.aan_de_slag.maak_ruimte_vrij"), uitleg: tr("p.aan_de_slag.wat_aangevinkt_staat_is_veilig") },
        {
          title: tr("p.aan_de_slag.nog_te_vol_maak_de"),
          uitleg: tr("p.aan_de_slag.is_het_je_eigen_data"),
          href: "/proxmox/gasten",
          link: tr("p.aan_de_slag.naar_gasten"),
        },
      ],
    },
    {
      id: "rood",
      title: tr("p.aan_de_slag.er_staat_iets_in_het"),
      wanneer: tr("p.aan_de_slag.bij_een_melding_of_als"),
      steps: [
        {
          title: tr("p.aan_de_slag.kijk_bij_aandacht_nodig"),
          uitleg: tr("p.aan_de_slag.op_het_overzicht_klik_op"),
          href: "/",
          link: tr("p.aan_de_slag.naar_het_overzicht"),
          done: att.data ? !items.some((i) => i.tone === "red") : undefined,
        },
        {
          title: tr("p.aan_de_slag.open_het_incident"),
          uitleg: tr("p.aan_de_slag.clusterforge_toont_wat_er_net"),
          href: "/incidenten",
          link: tr("p.aan_de_slag.naar_incidenten"),
        },
        {
          title: tr("p.aan_de_slag.vraag_het_de_assistent"),
          uitleg: tr("p.aan_de_slag.typ_in_gewone_taal_zoals"),
          href: "/assistent",
          link: tr("p.aan_de_slag.naar_de_assistent"),
        },
      ],
    },
    {
      id: "backups",
      title: tr("p.aan_de_slag.back_ups_controleren"),
      wanneer: tr("p.aan_de_slag.elke_maand_en_zeker_voor"),
      steps: [
        {
          title: tr("p.aan_de_slag.heeft_elke_machine_een_recente"),
          uitleg: tr("p.aan_de_slag.bij_backup_server_dekking_zie"),
          href: "/pbs/dekking",
          link: tr("p.aan_de_slag.naar_dekking"),
          done: att.data ? !has("pbs-backup") : undefined,
        },
        {
          title: tr("p.aan_de_slag.zet_een_back_up_proef"),
          uitleg: tr("p.aan_de_slag.bij_back_ups_controle_zet"),
          href: "/back-ups",
          link: tr("p.aan_de_slag.naar_back_ups"),
        },
      ],
    },
  ];

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.aan_de_slag")}
        description={tr("p.aan_de_slag.de_gewone_taken_stap_voor")}
      />
      <div className="space-y-3">
        {tasks.map((t, i) => (
          <TaskCard key={t.id} task={t} defaultOpen={i === 0 && t.steps.some((s) => s.done === false)} />
        ))}
      </div>
      <p className="text-sm text-slate-500">
        {tr("p.aan_de_slag.een_woord_niet_begrepen_kijk")}{" "}
        <Link href="/uitleg" className="underline">
          {tr("p.aan_de_slag.woordenlijst")}</Link>
        .
      </p>
    </div>
  );
}

function TaskCard({ task, defaultOpen }: { task: Task; defaultOpen: boolean }) {
  const [open, setOpen] = useState(defaultOpen);
  const checked = task.steps.filter((s) => s.done !== undefined);
  const done = checked.filter((s) => s.done).length;
  const allDone = checked.length > 0 && done === checked.length;
  return (
    <Card>
      <button type="button" onClick={() => setOpen((o) => !o)} aria-expanded={open} className="flex w-full items-start gap-3 text-left">
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-2">
            <span className="text-base font-semibold">{task.title}</span>
            {checked.length > 0 && (
              <Badge tone={allDone ? "green" : "amber"}>
                {/* Only the steps ClusterForge can check count; say so when
                    others remain, so "3 of 3" does not read as all of them. */}
                {allDone
                  ? checked.length === task.steps.length
                    ? tr("p.aan_de_slag.klaar")
                    : tr("p.aan_de_slag.nagekeken_klaar")
                  : checked.length === task.steps.length
                    ? tr("p.aan_de_slag.van_gedaan", { done, count: checked.length })
                    : tr("p.aan_de_slag.van_nagekeken", { done, count: checked.length })}
              </Badge>
            )}
          </span>
          <span className="mt-0.5 block text-sm text-slate-500">{task.wanneer}</span>
        </span>
        <span aria-hidden className={cx("mt-1 text-slate-500 dark:text-slate-400 transition", open && "rotate-90")}>
          ›
        </span>
      </button>
      {open && (
        <ol className="mt-4 space-y-3">
          {task.steps.map((s, i) => (
            <li key={s.title} className="flex gap-3">
              <span
                className={cx(
                  "flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold",
                  s.done ? "bg-emerald-500 text-white" : "bg-slate-200 text-slate-700 dark:bg-slate-700 dark:text-slate-200",
                )}
                aria-label={s.done ? tr("p.aan_de_slag.gedaan") : tr("p.aan_de_slag.stap_n", { n: i + 1 })}
              >
                {s.done ? "✓" : i + 1}
              </span>
              <div className="min-w-0 flex-1 text-sm">
                <p className="font-medium">{s.title}</p>
                <p className="mt-0.5 text-slate-600 dark:text-slate-400">{s.uitleg}</p>
                {s.href && (
                  <Link href={s.href} className="mt-1 inline-block text-brand-700 hover:underline dark:text-sky-300">
                    {s.link ?? tr("common.openen")} ›
                  </Link>
                )}
              </div>
            </li>
          ))}
        </ol>
      )}
    </Card>
  );
}
