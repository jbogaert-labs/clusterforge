"use client";

import { Tabs } from "@/components/Tabs";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState, type ReactNode } from "react";
import { ExplainButton } from "@/components/assistant/ExplainButton";
import { Empty, EnvBadge, QueryState, StatusBadge, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { AcceptDialog, FindingItem, GradeBadge } from "@/components/risk/Risk";
import { Alert, Badge, Button, Card, cx, PageHeader, Select } from "@/components/ui";
import { impacts } from "@/lib/deps";
import { environments, envInfo, useIsAdmin } from "@/lib/inventory";
import {
  cardLabels,
  kindInfo,
  kindOrder,
  useRisk,
  useRiskComponents,
  useSPOFs,
  useWhatIf,
  type RiskCardId,
  type RiskClusterOutcome,
  type RiskComponent,
  type RiskFinding,
  type RiskGuestOutcome,
  type RiskSPOF,
  type RiskWhatIf,
} from "@/lib/risk";
import { tr } from "@/lib/tr";

const tabs = [
  { id: "bevindingen", label: tr("p.risico.bevindingen") },
  { id: "spof", label: "SPOF's" },
  { id: "wat-als", label: tr("p.risico.wat_als") },
] as const;
type Tab = (typeof tabs)[number]["id"];

// Zoveel onderdelen rekent de wat-als in één keer.
const maxComponents = 20;

const linkClass = "text-brand-600 hover:underline dark:text-sky-300";

export default function RiskPage() {
  return (
    <Suspense>
      <RiskInner />
    </Suspense>
  );
}

// De tab en de gekozen onderdelen staan in de URL, zodat een bevinding over
// een SPOF meteen de wat-als met dat onderdeel opent.
function RiskInner() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const isAdmin = useIsAdmin();
  const raw = params.get("tab");
  const tab: Tab = tabs.some((t) => t.id === raw) ? (raw as Tab) : "bevindingen";
  const chosen = params.getAll("onderdeel");

  const go = (t: Tab, onderdelen: string[] = t === "wat-als" ? chosen : []) => {
    const next = new URLSearchParams();
    if (t !== "bevindingen") next.set("tab", t);
    for (const o of onderdelen) next.append("onderdeel", o);
    const s = next.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
  };

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("p.risico.risico")}
        description={tr("p.risico.wat_de_health_score_drukt")}
      />
      <Tabs tabs={tabs.map((t) => ({ key: t.id, label: t.label }))} value={tab} onChange={(k) => go(k)} />
      {tab === "bevindingen" && <Findings isAdmin={isAdmin} />}
      {tab === "spof" && <SPOFs onOpen={(key) => go("wat-als", [key])} />}
      {tab === "wat-als" && <WhatIf chosen={chosen} onChange={(keys) => go("wat-als", keys)} />}
    </div>
  );
}

// Findings is elke bevinding, de grootste winst bovenaan, te filteren op
// kaart en omgeving.
function Findings({ isAdmin }: { isAdmin: boolean }) {
  const q = useRisk();
  const [card, setCard] = useState<RiskCardId | "">("");
  const [env, setEnv] = useState("");
  const [showAccepted, setShowAccepted] = useState(true);
  const [accepting, setAccepting] = useState<RiskFinding | null>(null);
  const d = q.data;
  const all = d?.findings ?? [];
  const list = all
    .filter((f) => (card ? f.card === card : true))
    .filter((f) => (env === "" ? true : env === "platform" ? f.cluster === null : f.cluster?.environment === env))
    .filter((f) => showAccepted || !f.accepted)
    .sort((a, b) => Number(!!a.accepted) - Number(!!b.accepted) || b.fleet_gain - a.fleet_gain);
  const open = all.filter((f) => !f.accepted).length;
  return (
    <QueryState q={q}>
      {d && (
        <div className="space-y-4">
          <p className="flex flex-wrap items-center gap-2 text-sm text-slate-600 dark:text-slate-400">
            <GradeBadge score={d.score} grade={d.grade} />
            <span>
              {open === 1 ? tr("p.risico.een_open_bevinding") : tr("p.risico.n_open_bevindingen", { count: open })}
              {all.length > open && tr("p.risico.n_geaccepteerd", { count: all.length - open })}{tr("p.risico.de_grootste_winst_voor_de")}</span>
          </p>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
            <Select
              aria-label={tr("common.kaart")}
              className="w-auto"
              value={card}
              onChange={(e) => setCard(e.target.value as RiskCardId | "")}
            >
              <option value="">{tr("p.risico.alle_kaarten")}</option>
              {(Object.keys(cardLabels) as RiskCardId[]).map((c) => (
                <option key={c} value={c}>
                  {cardLabels[c]}
                </option>
              ))}
            </Select>
            <Select aria-label={tr("common.omgeving")} className="w-auto" value={env} onChange={(e) => setEnv(e.target.value)}>
              <option value="">{tr("common.alle_omgevingen")}</option>
              {environments.map((e) => (
                <option key={e.value} value={e.value}>
                  {e.label}
                </option>
              ))}
              <option value="platform">{tr("p.risico.clusterforge_zelf")}</option>
            </Select>
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={showAccepted} onChange={(e) => setShowAccepted(e.target.checked)} />
              {tr("p.risico.geaccepteerde_tonen")}</label>
          </div>
          {!d.computed_at ? (
            <Empty>{tr("p.risico.de_score_is_nog_niet")}</Empty>
          ) : list.length === 0 ? (
            <Empty>
              {all.length === 0 ? tr("p.risico.geen_bevindingen_alles_staat_zoals") : tr("p.risico.geen_bevindingen_met_deze_filters")}
            </Empty>
          ) : (
            <Card>
              <ul className="-my-2 divide-y divide-slate-100 dark:divide-slate-800">
                {list.map((f) => (
                  <FindingItem
                    key={`${f.check}-${f.subject.type}-${f.subject.id}-${f.cluster?.id ?? ""}`}
                    f={f}
                    gain={f.fleet_gain}
                    cluster={f.cluster?.name ?? "ClusterForge"}
                    isAdmin={isAdmin}
                    onAccept={setAccepting}
                  />
                ))}
              </ul>
            </Card>
          )}
        </div>
      )}
      {accepting && <AcceptDialog f={accepting} onClose={() => setAccepting(null)} />}
    </QueryState>
  );
}

function KindBadge({ kind }: { kind: RiskComponent["kind"] }) {
  return <Badge tone="blue">{kindInfo[kind].label}</Badge>;
}

// SPOFs zijn de onderdelen die alleen al een prod-cluster of een bevestigde
// prod-dienst down leggen, ook nadat HA herstart wat het kan.
function SPOFs({ onOpen }: { onOpen: (key: string) => void }) {
  const q = useSPOFs();
  const spofs = q.data?.spofs ?? [];
  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.risico.een_single_point_of_failure")}</p>
      <QueryState q={q}>
        {q.data && spofs.length === 0 ? (
          <Empty>
            {tr("p.risico.geen_single_points_of_failure")}</Empty>
        ) : (
          <ul className="space-y-3">
            {spofs.map((s) => (
              <SPOFItem key={s.component.key} s={s} onOpen={onOpen} />
            ))}
          </ul>
        )}
      </QueryState>
    </div>
  );
}

function SPOFItem({ s, onOpen }: { s: RiskSPOF; onOpen: (key: string) => void }) {
  const c = s.component;
  const prod = s.clusters.length + s.services.length;
  return (
    <li className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <p className="flex flex-wrap items-center gap-2">
            <KindBadge kind={c.kind} />
            <span className="font-medium break-words">{c.name}</span>
            {c.group && <span className="text-sm text-slate-500">{c.group}</span>}
            {s.self && <Badge tone="red">{tr("p.risico.ook_clusterforge_zelf")}</Badge>}
          </p>
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("p.risico.valt_dit_uit_dan")}{" "}{s.down === 1 ? tr("p.risico.gaat_1_cluster_of_dienst") : tr("p.risico.gaan_clusters_of_diensten", { down: s.down })} {" "}{tr("p.risico.down")}{s.down > prod && tr("p.risico.waarvan_productie", { count: prod })}.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <ExplainButton button input={{ spof: c.key }} title={tr("p.risico.als_single_point_of_failure", { name: c.name })} />
          <Button variant="secondary" onClick={() => onOpen(c.key)}>
            {tr("p.risico.bekijk_in_wat_als")}</Button>
        </div>
      </div>
      <ul className="mt-3 space-y-1 text-sm">
        {s.clusters.map((cl) => (
          <li key={cl.id} className="flex flex-wrap items-baseline gap-x-2">
            <Badge tone="red">{tr("p.risico.down_2")}</Badge>
            <Link href={`/clusters/detail?id=${cl.id}`} className={linkClass}>
              {cl.name}
            </Link>
            <span className="text-slate-500">{cl.reason}</span>
          </li>
        ))}
        {s.services.map((sv) => (
          <li key={sv.id} className="flex flex-wrap items-baseline gap-x-2">
            <Badge tone="red">{tr("p.risico.down_2")}</Badge>
            <Link href={`/afhankelijkheden?dienst=${sv.id}`} className={linkClass}>
              {sv.name}
            </Link>
            <span className="text-slate-500">
              {tr("p.risico.in", { group: sv.group, reason: sv.reason })}</span>
          </li>
        ))}
      </ul>
    </li>
  );
}

// componentLabel is een onderdeel in de keuzelijst: een node of dienst met
// zijn cluster, een host of storage met de koppeling als er meer zijn.
function componentLabel(c: RiskComponent, manyConns: boolean) {
  switch (c.kind) {
    case "node":
    case "service":
      return c.group ? `${c.name} in ${c.group}` : c.name;
    case "cluster":
      return `${c.name} (${envInfo(c.group).label})`;
    default:
      return manyConns && c.group ? `${c.name} · ${c.group}` : c.name;
  }
}

function WhatIf({ chosen, onChange }: { chosen: string[]; onChange: (keys: string[]) => void }) {
  const comps = useRiskComponents();
  const all = useMemo(() => comps.data?.components ?? [], [comps.data]);
  const byKey = useMemo(() => new Map(all.map((c) => [c.key, c])), [all]);
  const manyConns = new Set(all.filter((c) => ["host", "storage", "bridge"].includes(c.kind)).map((c) => c.group)).size > 1;
  const result = useWhatIf(chosen);
  const full = chosen.length >= maxComponents;

  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.risico.kies_wat_er_uitvalt_en")}</p>
      <QueryState q={comps}>
        <div className="flex flex-wrap items-center gap-2">
          <Select
            aria-label={tr("p.risico.onderdeel_toevoegen")}
            className="w-full sm:w-80"
            value=""
            disabled={full || all.length === 0}
            onChange={(e) => e.target.value && onChange([...chosen, e.target.value])}
          >
            <option value="">{full ? tr("p.risico.hoogstens_onderdelen", { maxComponents }) : tr("p.risico.onderdeel_toevoegen_2")}</option>
            {kindOrder.map((k) => {
              const list = all.filter((c) => c.kind === k);
              if (list.length === 0) return null;
              return (
                <optgroup key={k} label={kindInfo[k].plural}>
                  {list.map((c) => (
                    <option key={c.key} value={c.key} disabled={chosen.includes(c.key)}>
                      {componentLabel(c, manyConns)}
                    </option>
                  ))}
                </optgroup>
              );
            })}
          </Select>
          {chosen.length > 0 && (
            <Button variant="ghost" onClick={() => onChange([])}>
              {tr("p.risico.alles_wissen")}</Button>
          )}
        </div>
        {chosen.length > 0 && (
          <ul className="flex flex-wrap gap-2" aria-label={tr("p.risico.valt_uit")}>
            {chosen.map((key) => {
              const c = byKey.get(key);
              return (
                <li
                  key={key}
                  className="inline-flex items-center gap-1.5 rounded-full border border-slate-300 bg-white py-0.5 pr-1 pl-2.5 text-sm dark:border-slate-700 dark:bg-slate-900"
                >
                  {c ? (
                    <>
                      <span className="text-xs text-slate-500">{kindInfo[c.kind].label}</span>
                      <span>{componentLabel(c, manyConns)}</span>
                    </>
                  ) : (
                    <span className="text-slate-500">{key}</span>
                  )}
                  <button
                    type="button"
                    className="rounded-full px-1.5 text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                    aria-label={tr("common.f.weghalen", { name: c ? c.name : key })}
                    onClick={() => onChange(chosen.filter((k) => k !== key))}
                  >
                    ×
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </QueryState>
      {chosen.length === 0 ? (
        <Empty>
          {tr("p.risico.kies_hierboven_een_of_meer")}</Empty>
      ) : result.isError ? (
        <Alert>{result.error instanceof Error ? result.error.message : tr("p.risico.rekenen_mislukt")}</Alert>
      ) : !result.data ? (
        <p className="text-sm text-slate-500">{tr("p.risico.rekenen")}</p>
      ) : (
        <WhatIfResult r={result.data} stale={result.isFetching && result.isPlaceholderData} />
      )}
    </div>
  );
}

// sentence maakt van een reden zoals "pve1 valt uit" een zin.
function sentence(s: string) {
  if (!s) return "";
  const t = s.charAt(0).toUpperCase() + s.slice(1);
  return /[.!?]$/.test(t) ? t : `${t}.`;
}

function Section({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <Card
      title={
        <span>
          {title}
          {count !== undefined && <span className="ml-1.5 font-normal text-slate-500">({count})</span>}
        </span>
      }
    >
      {children}
    </Card>
  );
}

function WhatIfResult({ r, stale }: { r: RiskWhatIf; stale: boolean }) {
  const down = r.guests.filter((g) => g.outcome === "down");
  const restarted = r.guests.filter((g) => g.outcome === "restarted");
  const partial = r.guests.filter((g) => g.outcome === "partial");
  const nothing = r.guests.length === 0 && r.clusters.length === 0 && r.services.length === 0 && !r.self;
  return (
    <div className={cx("space-y-4", stale && "opacity-60")} aria-busy={stale}>
      {!nothing && (
        <div className="text-right text-sm">
          <Link href={`/kaart?${new URLSearchParams(r.components.map((c) => ["onderdeel", c.key]))}`} className={linkClass}>
            {tr("p.risico.op_de_kaart_tonen")}</Link>
        </div>
      )}
      {r.self && (
        <Alert kind={r.self.outcome === "down" ? "error" : "info"}>
          {r.self.outcome === "down" ? (
            <>
              <span className="font-medium">{tr("p.risico.clusterforge_valt_zelf_uit")}</span>{tr("p.risico.tot_hij_terug_is_zie", { reason: r.self.reason })}</>
          ) : (
            <>
              <span className="font-medium">{tr("p.risico.clusterforge_valt_even_uit")}</span>{tr("p.risico.proxmox_ha_start_hem_opnieuw", { reason: r.self.reason })}{" "}
              {tr("p.risico.tot_dan_zie_je_niets", { restart_host: r.self.restart_host })}</>
          )}
        </Alert>
      )}
      {r.notes.length === 1 && <Alert kind="info">{r.notes[0]}</Alert>}
      {r.notes.length > 1 && (
        <Alert kind="info">
          <ul className="list-disc space-y-0.5 pl-4">
            {r.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </Alert>
      )}
      {nothing && <Empty>{tr("p.risico.hier_valt_niets_door_uit")}</Empty>}
      {r.clusters.length > 0 && (
        <Section title={tr("common.clusters")} count={r.clusters.length}>
          <ClusterTable clusters={r.clusters} />
        </Section>
      )}
      {r.guests.length > 0 && (
        <Section title={tr("p.risico.vm_s_en_containers")} count={r.guests.length}>
          <div className="space-y-4">
            <GuestGroup title={tr("p.risico.vallen_uit")} tone="red" guests={down} />
            <GuestGroup title={tr("p.risico.proxmox_ha_herstart_ze")} tone="green" guests={restarted} />
            <GuestGroup title={tr("p.risico.draaien_door_met_minder_netwerk")} tone="amber" guests={partial} />
          </div>
        </Section>
      )}
      {r.services.length > 0 && (
        <Section title={tr("common.diensten")} count={r.services.length}>
          <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
            {r.services.map((s) => (
              <li key={s.id} className="flex flex-col gap-1 py-2 sm:flex-row sm:items-baseline sm:gap-3">
                <span className="flex shrink-0 flex-wrap items-center gap-1.5">
                  <Badge tone={impacts[s.impact].tone}>{s.impact === "down" ? tr("p.risico.down_2") : tr("common.verminderd")}</Badge>
                  {s.recovers && <Badge tone="green">{tr("p.risico.komt_terug_na_ha")}</Badge>}
                </span>
                <span className="min-w-0 break-words">
                  <Link href={`/afhankelijkheden?dienst=${s.id}`} className={linkClass}>
                    {s.name}
                  </Link>
                  <span className="text-slate-500">
                    {" "}
                    {tr("p.risico.in_2", { group: s.group })}{s.environment && <> · {envInfo(s.environment).label}</>}: {s.reason}
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </Section>
      )}
    </div>
  );
}

function Prediction({ p, show }: { p: RiskClusterOutcome["before"]; show: boolean }) {
  return (
    <div className="space-y-0.5">
      <StatusBadge status={p.status} reason={p.reason} />
      {show && p.reason && <p className="max-w-xs text-xs text-slate-500">{p.reason}</p>}
    </div>
  );
}

function ClusterTable({ clusters }: { clusters: RiskClusterOutcome[] }) {
  return (
    <div className="-mx-5 overflow-x-auto">
      <table className={tableClass}>
        <thead>
          <tr className="border-b border-slate-200 dark:border-slate-800">
            <th className={cx(thClass, "pl-5")}>{tr("common.cluster")}</th>
            <th className={thClass}>{tr("common.nu")}</th>
            <th className={thClass}>{tr("p.risico.bij_uitval")}</th>
            <th className={thClass}>{tr("p.risico.na_ha")}</th>
            <th className={cx(thClass, "pr-5")}>{tr("p.risico.nodes_weg")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {clusters.map((c) => (
            <tr key={c.id}>
              <td className={cx(tdClass, "pl-5")}>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Link href={`/clusters/detail?id=${c.id}`} className={cx(linkClass, "font-medium")}>
                    {c.name}
                  </Link>
                  <EnvBadge env={c.environment} />
                </div>
              </td>
              <td className={tdClass}>
                <Prediction p={c.before} show={false} />
              </td>
              <td className={tdClass}>
                <Prediction p={c.during} show={c.during.status !== c.before.status || c.during.reason !== c.before.reason} />
              </td>
              <td className={tdClass}>
                {c.after_ha ? (
                  <Prediction p={c.after_ha} show={c.after_ha.reason !== c.during.reason} />
                ) : (
                  <span className="text-slate-500 dark:text-slate-400" title={tr("p.risico.ha_herstart_in_dit_cluster")}>
                    –
                  </span>
                )}
              </td>
              <td className={cx(tdClass, "pr-5 text-slate-600 dark:text-slate-400")}>
                {c.nodes_down.length > 0 ? c.nodes_down.join(", ") : tr("common.geen_2")}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function GuestGroup({ title, tone, guests }: { title: string; tone: "red" | "green" | "amber"; guests: RiskGuestOutcome[] }) {
  if (guests.length === 0) return null;
  return (
    <div>
      <h3 className="flex items-center gap-2 text-sm font-medium">
        <Badge tone={tone}>{guests.length}</Badge>
        {title}
      </h3>
      <ul className="mt-1 divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {guests.map((g) => (
          <li key={`${g.connection}-${g.vmid}`} className="flex flex-col gap-0.5 py-1.5 sm:flex-row sm:items-baseline sm:gap-3">
            <span className="flex shrink-0 flex-wrap items-center gap-1.5">
              {g.node_id ? (
                <Link href={`/nodes/detail?id=${g.node_id}`} className={linkClass}>
                  {g.hostname || g.name}
                </Link>
              ) : (
                <span>{g.name || `VM ${g.vmid}`}</span>
              )}
              <span className="text-xs text-slate-500">
                {tr("p.risico.op", { vmid: g.vmid, host: g.host })}</span>
              {g.unknown && <Badge>{tr("common.geen_node")}</Badge>}
            </span>
            <span className="min-w-0 text-slate-500">
              {sentence(g.reason)}
              {g.outcome === "restarted" && g.restart_host && <> {" "}{tr("p.risico.ha_start_hem_op", { restart_host: g.restart_host })}</>}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
