"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { Empty, EnvBadge, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Card, cx, Label, Select } from "@/components/ui";
import {
  type DrpAppOutcome,
  type DrpGuestDown,
  type DrpOutcome,
  type DrpScenario,
  type DrpScenarioKey,
  type DrpTarget,
  spanText,
  systemLabel,
  tierLabel,
  tierTone,
  useDrpScenario,
  useDrpScenarios,
} from "@/lib/drp";
import { rtoUnits } from "@/lib/drpSpan";
import { tr } from "@/lib/tr";

// The scenarios of the disaster recovery plan: pick a disaster and see which
// apps fail, which work with less and which keep working. Everything here is
// worked out: nothing is stopped or changed.

const linkClass = "font-medium text-brand-700 hover:underline dark:text-sky-300";

function scenarioTitle(key: DrpScenarioKey): string {
  switch (key) {
    case "node":
      return tr("p.rampenplan.sc_node");
    case "host":
      return tr("p.rampenplan.sc_host");
    case "storage":
      return tr("p.rampenplan.sc_storage");
    case "database":
      return tr("p.rampenplan.sc_database");
    case "network":
      return tr("p.rampenplan.sc_network");
    case "power":
      return tr("p.rampenplan.sc_power");
    case "ransomware":
      return tr("p.rampenplan.sc_ransomware");
    case "site":
      return tr("p.rampenplan.sc_site");
    default:
      return tr("p.rampenplan.sc_self");
  }
}

function scenarioHint(key: DrpScenarioKey): string {
  switch (key) {
    case "node":
      return tr("p.rampenplan.sc_node_uitleg");
    case "host":
      return tr("p.rampenplan.sc_host_uitleg");
    case "storage":
      return tr("p.rampenplan.sc_storage_uitleg");
    case "database":
      return tr("p.rampenplan.sc_database_uitleg");
    case "network":
      return tr("p.rampenplan.sc_network_uitleg");
    case "power":
      return tr("p.rampenplan.sc_power_uitleg");
    case "ransomware":
      return tr("p.rampenplan.sc_ransomware_uitleg");
    case "site":
      return tr("p.rampenplan.sc_site_uitleg");
    default:
      return tr("p.rampenplan.sc_self_uitleg");
  }
}

// targetQuestion asks which part fails in a scenario.
function targetQuestion(key: DrpScenarioKey): string {
  switch (key) {
    case "node":
      return tr("p.rampenplan.sc_welke_node");
    case "host":
      return tr("p.rampenplan.sc_welke_host");
    case "storage":
      return tr("p.rampenplan.sc_welke_storage");
    case "database":
      return tr("p.rampenplan.sc_welke_database");
    default:
      return tr("p.rampenplan.sc_wat_is_weg");
  }
}

// targetLabel names a part that can fail. The server gives the name and the
// host apart, so the words around them are those of the reader's language.
function targetLabel(t: DrpTarget, manyConns: boolean): string {
  const conn = (label: string) => (manyConns && t.group ? `${label} · ${t.group}` : label);
  switch (t.kind) {
    case "network":
      return tr("p.rampenplan.sc_heel_netwerk");
    case "node":
      return t.group && t.group !== t.name ? `${t.name} (${t.group})` : t.name;
    case "host":
      return conn(t.name);
    case "storage":
      return conn(t.host ? tr("p.rampenplan.sc_op_host", { name: t.name, host: t.host }) : tr("p.rampenplan.sc_gedeeld", { name: t.name }));
    case "bridge":
      return conn(tr("p.rampenplan.sc_op_host", { name: t.name, host: t.host }));
    default:
      return t.name;
  }
}

// The parts of a scenario in the groups of its list: the apps with a known
// database before the others, a firewall before a bridge.
function targetGroups(s: DrpScenario, manyConns: boolean): { label: string; targets: { key: string; label: string }[] }[] {
  const of = (kind: DrpTarget["kind"]) => s.targets.filter((t) => t.kind === kind).map((t) => ({ key: t.key, label: targetLabel(t, manyConns) }));
  const byLabel = (list: { key: string; label: string }[]) => [...list].sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }));
  switch (s.key) {
    case "node":
      return [{ label: "", targets: byLabel(of("node")) }];
    case "database":
      return [
        { label: tr("p.rampenplan.sc_groep_database"), targets: of("database") },
        { label: tr("p.rampenplan.sc_groep_app"), targets: of("app") },
      ];
    case "network":
      return [
        { label: "", targets: of("network") },
        { label: tr("p.rampenplan.sc_groep_firewall"), targets: of("firewall") },
        { label: tr("p.rampenplan.sc_groep_bridge"), targets: of("bridge") },
      ];
    default:
      return [{ label: "", targets: s.targets.map((t) => ({ key: t.key, label: targetLabel(t, manyConns) })) }];
  }
}

// closed ends a reason of the server with a full stop; sentence also starts
// it with a capital, unless it starts with a name such as db-01.
function closed(s: string): string {
  const t = s.trim();
  return t === "" || /[.!?]$/.test(t) ? t : `${t}.`;
}

function sentence(s: string): string {
  const t = closed(s);
  return /^\p{Ll}+([\s,:;.]|$)/u.test(t) ? t.charAt(0).toUpperCase() + t.slice(1) : t;
}

export function Scenarios({
  scenario,
  target,
  onChoose,
}: {
  scenario: string;
  target: string;
  onChoose: (scenario: DrpScenarioKey, target: string) => void;
}) {
  const list = useDrpScenarios();
  const all = list.data?.scenarios ?? [];
  const current = all.find((s) => s.key === scenario);
  const chosen = current?.needs_target ? target : "";
  // A scenario that asks which part fails is worked out once one is chosen.
  const ask = !!current && (!current.needs_target || chosen !== "");
  const result = useDrpScenario(current?.key ?? "node", chosen, ask);
  const manyConns = new Set(all.flatMap((s) => s.targets.filter((t) => ["host", "storage", "bridge"].includes(t.kind)).map((t) => t.group))).size > 1;
  const groups = current ? targetGroups(current, manyConns).filter((g) => g.targets.length > 0) : [];
  const known = groups.some((g) => g.targets.some((t) => t.key === chosen));

  return (
    <div className="space-y-5">
      <p className="max-w-3xl text-sm text-slate-600 dark:text-slate-400">{tr("p.rampenplan.sc_intro")}</p>
      <QueryState q={list}>
        {(list.data?.notes ?? []).map((n) => (
          <Alert key={n} kind="info">
            {n}
          </Alert>
        ))}
        <div role="group" aria-label={tr("p.rampenplan.sc_scenario")} className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {all.map((s) => {
            const on = s.key === current?.key;
            return (
              <button
                key={s.key}
                type="button"
                aria-pressed={on}
                onClick={() => !on && onChoose(s.key, "")}
                className={cx(
                  "rounded-lg border px-3 py-2 text-left text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-500",
                  on
                    ? "border-brand-600 bg-brand-50 dark:border-sky-400 dark:bg-slate-800"
                    : "border-slate-200 bg-white hover:border-slate-400 dark:border-slate-800 dark:bg-slate-900 dark:hover:border-slate-600",
                )}
              >
                <span className={cx("block font-medium", on && "text-brand-700 dark:text-sky-300")}>{scenarioTitle(s.key)}</span>
                <span className="mt-0.5 block text-xs text-slate-600 dark:text-slate-400">{scenarioHint(s.key)}</span>
              </button>
            );
          })}
        </div>
        {current?.needs_target && groups.length > 0 && (
          <div className="max-w-md">
            <Label htmlFor="drp-target">{targetQuestion(current.key)}</Label>
            <Select id="drp-target" value={known ? chosen : ""} onChange={(e) => onChoose(current.key, e.target.value)}>
              <option value="">{tr("p.rampenplan.sc_kies")}</option>
              {groups.map((g) =>
                g.label ? (
                  <optgroup key={g.label} label={g.label}>
                    {g.targets.map((t) => (
                      <option key={t.key} value={t.key}>
                        {t.label}
                      </option>
                    ))}
                  </optgroup>
                ) : (
                  g.targets.map((t) => (
                    <option key={t.key} value={t.key}>
                      {t.label}
                    </option>
                  ))
                ),
              )}
            </Select>
          </div>
        )}
        {!current ? (
          <Empty>{tr("p.rampenplan.sc_kies_scenario")}</Empty>
        ) : !ask ? (
          <Empty>{groups.length === 0 ? tr("p.rampenplan.sc_niets_te_kiezen") : tr("p.rampenplan.sc_kies_onderdeel")}</Empty>
        ) : result.isError ? (
          <Alert>{result.error instanceof Error ? result.error.message : tr("p.rampenplan.sc_mislukt")}</Alert>
        ) : !result.data ? (
          <p className="text-sm text-slate-500">{tr("p.rampenplan.sc_rekenen")}</p>
        ) : (
          <Outcome o={result.data} stale={result.isFetching && result.isPlaceholderData} />
        )}
      </QueryState>
    </div>
  );
}

function Stat({ tone, label, count, extra }: { tone: "red" | "amber" | "green"; label: string; count: number; extra?: string }) {
  return (
    <Card>
      <div className="flex items-baseline justify-between gap-2">
        <Badge tone={count > 0 ? tone : "slate"}>{label}</Badge>
        <span className="text-2xl font-semibold tabular-nums">{count}</span>
      </div>
      <p className="mt-2 text-xs text-slate-500">{extra || "\u00a0"}</p>
    </Card>
  );
}

// critical says how many of the apps are critical, for under a counter.
function critical(apps: DrpAppOutcome[]): string {
  const count = apps.filter((a) => a.tier === "critical").length;
  if (count === 0) return "";
  if (count < apps.length) return tr("p.rampenplan.sc_waarvan_kritiek", { count });
  return count === 1 ? tierLabel("critical") : tr("p.rampenplan.sc_alle_kritiek");
}

// whatIfLink opens the what-if of the risk page with the same part, where
// every VM, container and service is listed. Only for the parts the what-if
// takes down in the same way.
function whatIfLink(o: DrpOutcome): string {
  const t = o.target;
  if (!t || !["node", "host", "storage", "bridge", "firewall"].includes(t.kind)) return "";
  return `/risico?${new URLSearchParams([
    ["tab", "wat-als"],
    ["onderdeel", t.key],
  ])}`;
}

function Outcome({ o, stale }: { o: DrpOutcome; stale: boolean }) {
  const down = o.apps.filter((a) => a.state === "down");
  const degraded = o.apps.filter((a) => a.state === "degraded");
  const working = o.apps.filter((a) => a.state === "working");
  const self = o.apps.find((a) => a.system === "clusterforge" && a.state === o.self);
  const link = whatIfLink(o);
  return (
    <div className={cx("space-y-4", stale && "opacity-60")} aria-busy={stale}>
      <div className="grid gap-4 sm:grid-cols-3">
        <Stat tone="red" label={tr("p.rampenplan.sc_valt_uit")} count={o.down} extra={critical(down)} />
        <Stat tone="amber" label={tr("p.rampenplan.sc_beperkt")} count={o.degraded} extra={critical(degraded)} />
        <Stat tone="green" label={tr("p.rampenplan.sc_blijft")} count={o.working} />
      </div>
      {o.scenario !== "self" && o.self === "down" && (
        <Alert kind={self?.returns === "ha" ? "info" : "error"}>
          {self?.returns === "ha" ? (
            <>
              <span className="font-medium">{tr("p.rampenplan.sc_zelf_even")}</span> {tr("p.rampenplan.sc_zelf_even_uitleg")}
            </>
          ) : (
            <>
              <span className="font-medium">{tr("p.rampenplan.sc_zelf_uit")}</span> {tr("p.rampenplan.sc_zelf_uit_uitleg")}
            </>
          )}
        </Alert>
      )}
      {o.self === "degraded" && <Alert kind="info">{tr("p.rampenplan.sc_zelf_beperkt")}</Alert>}
      {o.self === "" && (
        <Alert kind="info">
          {tr("p.rampenplan.sc_zelf_onbekend")}{" "}
          <Link href="/instellingen#locatie" className="font-medium underline">
            {tr("p.rampenplan.sc_zelf_kiezen")}
          </Link>
        </Alert>
      )}
      {o.notes.length === 1 && <Alert kind="info">{o.notes[0]}</Alert>}
      {o.notes.length > 1 && (
        <Alert kind="info">
          <ul className="list-disc space-y-0.5 pl-4">
            {o.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </Alert>
      )}
      {down.length === 0 && degraded.length === 0 && <Empty>{tr("p.rampenplan.sc_niets_geraakt")}</Empty>}
      <Hit title={tr("p.rampenplan.sc_valt_uit")} tone="red" apps={down} />
      <Hit title={tr("p.rampenplan.sc_beperkt")} tone="amber" apps={degraded} />
      {link && (
        <p className="text-sm">
          <Link href={link} className={linkClass}>
            {tr("p.rampenplan.sc_wat_als")}
          </Link>
        </p>
      )}
      {working.length > 0 && (
        <Section title={tr("p.rampenplan.sc_blijft")} tone="green" count={working.length}>
          <ul className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
            {working.map((a) => (
              <li key={a.key} className="flex items-center gap-1.5">
                <AppLink a={a} />
                <Badge tone={tierTone(a.tier)}>{tierLabel(a.tier)}</Badge>
              </li>
            ))}
          </ul>
        </Section>
      )}
      {o.guests.length > 0 && (
        <Section title={tr("p.rampenplan.sc_gasten_titel")} tone="amber" count={o.guests.length}>
          <p className="mb-2 text-sm text-slate-600 dark:text-slate-400">{tr("p.rampenplan.sc_gasten_uitleg")}</p>
          <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
            {o.guests.map((g) => (
              <GuestItem key={`${g.connection}/${g.vmid}`} g={g} />
            ))}
          </ul>
        </Section>
      )}
      {o.lost.length > 0 && (
        <Card title={tr("p.rampenplan.sc_kwijt_titel")}>
          <ul className="list-disc space-y-1 pl-5 text-sm text-slate-700 dark:text-slate-300">
            {o.lost.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  );
}

function Section({ title, tone, count, children }: { title: string; tone: "red" | "amber" | "green"; count: number; children: ReactNode }) {
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <Badge tone={tone}>{count}</Badge>
          <span>{title}</span>
        </span>
      }
    >
      {children}
    </Card>
  );
}

function AppLink({ a }: { a: DrpAppOutcome }) {
  return (
    <Link href={a.kind === "cluster" ? `/clusters/detail?id=${a.id}` : `/nodes/detail?id=${a.id}`} className={linkClass}>
      {a.name}
    </Link>
  );
}

// waits: nothing of the app itself is broken, it only waits for what it
// needs.
const waits = (a: DrpAppOutcome) => a.returns === "follows" && a.after === "working";

// returnsText says how an app gets better without anyone recovering it.
function returnsText(a: DrpAppOutcome): string {
  if (a.returns === "ha") return a.after === "working" ? tr("p.rampenplan.sc_ha_werkt") : tr("p.rampenplan.sc_ha_beperkt");
  if (a.returns === "follows") return a.after === "working" ? tr("p.rampenplan.sc_volgt") : tr("p.rampenplan.sc_volgt_beperkt");
  return "";
}

// Hit lists the apps that fail or that work with less: first what is broken
// itself, then what only waits for what it needs.
function Hit({ title, tone, apps }: { title: string; tone: "red" | "amber"; apps: DrpAppOutcome[] }) {
  if (apps.length === 0) return null;
  return (
    <Section title={title} tone={tone} count={apps.length}>
      <div className="space-y-4">
        <Group apps={apps.filter((a) => !waits(a))} />
        <Group apps={apps.filter(waits)} follows />
      </div>
    </Section>
  );
}

// Group is a list of apps. What holds for every app in it, such as that the
// power is out, is said once above the list.
function Group({ apps, follows = false }: { apps: DrpAppOutcome[]; follows?: boolean }) {
  if (apps.length === 0) return null;
  const reason = apps[0].reason;
  const shared = apps.length > 1 && reason !== "" && apps.every((a) => a.reason === reason);
  const together = follows && apps.length > 1;
  return (
    <div>
      {(shared || together) && (
        <p className="mb-2 text-sm text-slate-700 dark:text-slate-300">
          {shared && sentence(reason)} {together && tr("p.rampenplan.sc_volgen")}
        </p>
      )}
      <ul className="divide-y divide-slate-100 dark:divide-slate-800">
        {apps.map((a) => (
          <AppItem key={a.key} a={a} shared={shared} together={together} />
        ))}
      </ul>
    </div>
  );
}

// nodesText says how many of the nodes of an app fail.
function nodesText(a: DrpAppOutcome): string {
  const count = a.nodes_down.length;
  if (count === a.nodes) return count === 1 ? tr("p.rampenplan.sc_nodes_enige") : tr("p.rampenplan.sc_nodes_alle", { total: a.nodes });
  return count === 1 ? tr("p.rampenplan.sc_nodes_een_van", { total: a.nodes }) : tr("p.rampenplan.sc_nodes_n_van", { count, total: a.nodes });
}

// NodesDown says which nodes of an app fail and why. said: the reason above
// the list already says that everything fails.
function NodesDown({ a, said }: { a: DrpAppOutcome; said: boolean }) {
  const list = a.nodes_down;
  if (list.length === 0) return null;
  const ha = (n: DrpAppOutcome["nodes_down"][number]) => (n.restart_host ? ` ${tr("p.rampenplan.sc_ha_start", { host: n.restart_host })}` : "");
  if (a.kind === "node") {
    // The app is the node itself: only why it fails is left to say.
    const n = list[0];
    if (!n.reason && !n.restart_host) return null;
    return (
      <p>
        {sentence(n.reason)}
        {ha(n)}
      </p>
    );
  }
  if (list.length === 1) {
    const n = list[0];
    if (said && a.nodes === 1 && !n.reason && !n.restart_host) return null;
    return (
      <p>
        {nodesText(a)}: {n.hostname}
        {n.reason && ` (${n.reason})`}.{ha(n)}
      </p>
    );
  }
  if (!list.some((n) => n.reason || n.restart_host)) {
    if (list.length === a.nodes) return said ? null : <p>{nodesText(a)}.</p>;
    return (
      <p>
        {nodesText(a)}: {list.map((n) => n.hostname).join(", ")}.
      </p>
    );
  }
  return (
    <>
      <p>{nodesText(a)}:</p>
      <ul className="mt-0.5 list-disc space-y-0.5 pl-5">
        {list.map((n) => (
          <li key={n.hostname}>
            {n.reason ? closed(`${n.hostname}: ${n.reason}`) : n.hostname}
            {ha(n)}
          </li>
        ))}
      </ul>
    </>
  );
}

// AppItem is an app that is hit. shared: its reason stands above the list;
// together: so does that it only waits for what it needs.
function AppItem({ a, shared, together }: { a: DrpAppOutcome; shared: boolean; together: boolean }) {
  const system = systemLabel(a.system);
  const returns = together ? "" : returnsText(a);
  return (
    <li className="space-y-1 py-3 text-sm first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <AppLink a={a} />
        <Badge tone={tierTone(a.tier)}>{tierLabel(a.tier)}</Badge>
        {a.kind === "cluster" ? <EnvBadge env={a.environment} /> : <span className="text-xs text-slate-500">{tr("p.rampenplan.losse_node")}</span>}
        {system && <Badge tone="blue">{system}</Badge>}
        <span className="text-xs text-slate-500">
          {a.rto_minutes > 0 ? tr("p.rampenplan.sc_mag_plat", { rto: spanText(a.rto_minutes, rtoUnits) }) : tr("p.rampenplan.sc_geen_rto")}
        </span>
      </div>
      <div className="space-y-1 text-slate-700 dark:text-slate-300">
        {!shared && a.reason && <p>{sentence(a.reason)}</p>}
        <NodesDown a={a} said={shared} />
        {a.services.map((s) => (
          <p key={`${s.name}/${s.reason}`} className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5">
            <Badge tone={s.state === "down" ? "red" : "amber"}>{s.state === "down" ? tr("p.rampenplan.sc_dienst_uit") : tr("p.rampenplan.sc_dienst_minder")}</Badge>
            <span className="min-w-0 break-words">
              <span className="font-medium">{s.name}</span>: {closed(s.reason)}
            </span>
          </p>
        ))}
      </div>
      {returns && <p className="text-slate-600 dark:text-slate-400">{returns}</p>}
    </li>
  );
}

function GuestItem({ g }: { g: DrpGuestDown }) {
  return (
    <li className="flex flex-col gap-0.5 py-1.5 sm:flex-row sm:items-baseline sm:gap-3">
      <span className="flex shrink-0 flex-wrap items-baseline gap-1.5">
        <span className="font-medium">{g.name || `${g.vmid}`}</span>
        <span className="text-xs text-slate-500">
          {g.type === "lxc" ? tr("common.container_2") : "VM"} {tr("p.rampenplan.sc_op_host", { name: g.vmid, host: g.host })}
        </span>
      </span>
      <span className="min-w-0 text-slate-600 dark:text-slate-400">
        {sentence(g.reason)} {g.restart_host && tr("p.rampenplan.sc_ha_start", { host: g.restart_host })}
      </span>
    </li>
  );
}
