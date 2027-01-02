"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { Empty, EnvBadge, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Card, cx } from "@/components/ui";
import {
  ageText,
  type DrpAppGaps,
  type DrpGap,
  type DrpGapKind,
  type DrpGaps,
  drpGapKinds,
  drpPath,
  spanText,
  systemLabel,
  tierLabel,
  tierTone,
  useDrpGaps,
} from "@/lib/drp";
import { rpoUnits } from "@/lib/drpSpan";
import { usePluginOff } from "@/lib/plugins";
import { fmtLocale, tr } from "@/lib/tr";

// The gaps of the disaster recovery plan: what is missing today for an app
// to come back the way the plan says. A scenario says what a disaster does;
// a gap says what to fix before one happens. Everything here is worked out
// from what ClusterForge already read: nothing is tested, restored or
// changed.

const linkClass = "font-medium text-brand-700 hover:underline dark:text-sky-300";

function kindTitle(kind: DrpGapKind): string {
  switch (kind) {
    case "rpo":
      return tr("p.rampenplan.gat_soort_rpo");
    case "test":
      return tr("p.rampenplan.gat_soort_test");
    case "offsite":
      return tr("p.rampenplan.gat_soort_offsite");
    default:
      return tr("p.rampenplan.gat_soort_host");
  }
}

function kindHint(kind: DrpGapKind): string {
  switch (kind) {
    case "rpo":
      return tr("p.rampenplan.gat_soort_rpo_uitleg");
    case "test":
      return tr("p.rampenplan.gat_soort_test_uitleg");
    case "offsite":
      return tr("p.rampenplan.gat_soort_offsite_uitleg");
    default:
      return tr("p.rampenplan.gat_soort_host_uitleg");
  }
}

// kindShort is the word on the label of one gap.
function kindShort(kind: DrpGapKind): string {
  switch (kind) {
    case "rpo":
      return tr("p.rampenplan.gat_kort_rpo");
    case "test":
      return tr("p.rampenplan.gat_kort_test");
    case "offsite":
      return tr("p.rampenplan.gat_kort_offsite");
    default:
      return tr("p.rampenplan.gat_kort_host");
  }
}

const isKind = (k: string): k is DrpGapKind => (drpGapKinds as readonly string[]).includes(k);

const countOf = (v: DrpGaps, kind: DrpGapKind) => v[kind];

function appsText(count: number): string {
  return count === 1 ? tr("p.rampenplan.een_app") : tr("p.rampenplan.apps_aantal", { count });
}

// names writes a list of names the way a sentence says it: "a, b and c", or
// "a, b or c" for hosts of which any one is meant.
function names(list: string[], type: "conjunction" | "disjunction"): string {
  return new Intl.ListFormat(fmtLocale(), { style: "long", type }).format(list);
}

// gapText is one gap in a sentence. The server says what is missing, for
// which nodes and hosts and with which number; the words are made here.
function gapText(g: DrpGap, a: DrpAppGaps, days: number): string {
  const rpo = spanText(a.rpo_hours * 60, rpoUnits);
  // The number is that of the worst of the nodes the gap holds for.
  const age = g.nodes.length > 1 ? tr("p.rampenplan.gat_tot", { age: ageText(g.hours) }) : ageText(g.hours);
  const hosts = names(g.hosts, "disjunction");
  switch (g.code) {
    case "no_backup":
      return tr("p.rampenplan.gat_no_backup", { rpo });
    case "backup_rhythm":
      return tr("p.rampenplan.gat_backup_rhythm", { age, rpo });
    case "backup_old":
      return tr("p.rampenplan.gat_backup_old", { age, rpo });
    case "test_failed":
      return tr("p.rampenplan.gat_test_failed");
    case "test_never":
      return tr("p.rampenplan.gat_test_never");
    case "test_old":
      return tr("p.rampenplan.gat_test_old", { age, days });
    case "copy_none":
      return tr("p.rampenplan.gat_copy_none");
    case "copy_old":
      return tr("p.rampenplan.gat_copy_old", { age, rpo });
    case "copy_deletable":
      return tr("p.rampenplan.gat_copy_deletable");
    case "host_nodes":
      return tr("p.rampenplan.gat_host_nodes", { hosts });
    case "host_backups":
      return tr("p.rampenplan.gat_host_backups", { hosts });
    case "host_backup_server":
      return tr("p.rampenplan.gat_host_backup_server", { hosts });
    case "host_own_backup":
      return tr("p.rampenplan.gat_host_own_backup");
    default:
      return g.code;
  }
}

function AppLink({ a }: { a: DrpAppGaps }) {
  return (
    <Link href={a.kind === "cluster" ? `/clusters/detail?id=${a.id}` : `/nodes/detail?id=${a.id}`} className={linkClass}>
      {a.name}
    </Link>
  );
}

// KindButton is the counter of one kind of gap. It also filters the list on
// that kind; pressing it again shows every gap.
function KindButton({ kind, count, on, onClick }: { kind: DrpGapKind; count: number; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cx(
        "rounded-lg border px-3 py-2 text-left text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-500",
        on
          ? "border-brand-600 bg-brand-50 dark:border-sky-400 dark:bg-slate-800"
          : "border-slate-200 bg-white hover:border-slate-400 dark:border-slate-800 dark:bg-slate-900 dark:hover:border-slate-600",
      )}
    >
      <span className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
        <span className={cx("font-medium", on && "text-brand-700 dark:text-sky-300")}>{kindTitle(kind)}</span>
        <Badge tone={count > 0 ? "amber" : "green"}>{appsText(count)}</Badge>
      </span>
      <span className="mt-0.5 block text-xs text-slate-600 dark:text-slate-400">{kindHint(kind)}</span>
    </button>
  );
}

// AppItem is an app with what is missing for it. For a cluster every gap
// names the nodes it holds for; a node without a cluster is the node itself.
function AppItem({ a, gaps, days }: { a: DrpAppGaps; gaps: DrpGap[]; days: number }) {
  const system = systemLabel(a.system);
  return (
    <li className="space-y-1.5 py-3 text-sm first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <AppLink a={a} />
        <Badge tone={tierTone(a.tier)}>{tierLabel(a.tier)}</Badge>
        {a.kind === "cluster" ? <EnvBadge env={a.environment} /> : <span className="text-xs text-slate-500">{tr("p.rampenplan.losse_node")}</span>}
        {system && <Badge tone="blue">{system}</Badge>}
        <span className="text-xs text-slate-500">
          {a.rpo_hours > 0 ? tr("p.rampenplan.hs_mag_verliezen", { rpo: spanText(a.rpo_hours * 60, rpoUnits) }) : tr("p.rampenplan.gat_geen_rpo")}
        </span>
      </div>
      <ul className="space-y-1.5 text-slate-700 dark:text-slate-300">
        {gaps.map((g) => (
          <li key={g.code} className="flex flex-col items-start gap-x-2 gap-y-0.5 sm:flex-row sm:items-baseline">
            <span className="shrink-0 sm:w-24">
              <Badge tone="amber">{isKind(g.kind) ? kindShort(g.kind) : g.kind}</Badge>
            </span>
            <span className="min-w-0 break-words">
              {gapText(g, a, days)}
              {a.kind === "cluster" && g.nodes.length > 0 && (
                <span className="text-slate-500"> {tr("p.rampenplan.gat_voor", { nodes: names(g.nodes, "conjunction") })}</span>
              )}
            </span>
          </li>
        ))}
      </ul>
    </li>
  );
}

// Fix says what to do about one kind of gap, with where to do it.
function Fix({ kind, children }: { kind: DrpGapKind; children?: ReactNode }) {
  const text =
    kind === "rpo"
      ? tr("p.rampenplan.gat_doen_rpo")
      : kind === "test"
        ? tr("p.rampenplan.gat_doen_test")
        : kind === "offsite"
          ? tr("p.rampenplan.gat_doen_offsite")
          : tr("p.rampenplan.gat_doen_host");
  return (
    <li>
      <span className="font-medium">{kindTitle(kind)}.</span> {text}
      {children && <span className="mt-0.5 flex flex-wrap gap-x-4 gap-y-1">{children}</span>}
    </li>
  );
}

function View({ v, kind, onKind }: { v: DrpGaps; kind: DrpGapKind | ""; onKind: (kind: DrpGapKind | "") => void }) {
  const pluginOff = usePluginOff();
  // The gaps of an app that the list shows: all of them, or those of the
  // kind it is narrowed to.
  const shown = (a: DrpAppGaps) => (kind ? a.gaps.filter((g) => g.kind === kind) : a.gaps);
  const missing = v.apps.filter((a) => shown(a).length > 0);
  const fine = v.apps.filter((a) => shown(a).length === 0);
  const backups = !pluginOff("/back-ups");
  const kinds = drpGapKinds.filter((k) => (kind ? k === kind : countOf(v, k) > 0));
  // The apps an administrator left out of the copy off-site: nothing asks a
  // copy of those, and the list says so where it is about the copy.
  const leftOut = kind === "" || kind === "offsite" ? v.apps.filter((a) => a.left_out) : [];

  return (
    <>
      {v.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      {v.apps.length === 0 ? (
        <Empty>{tr("p.rampenplan.geen_apps")}</Empty>
      ) : (
        <>
          <div role="group" aria-label={tr("p.rampenplan.gat_soorten")} className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {drpGapKinds.map((k) => (
              <KindButton key={k} kind={k} count={countOf(v, k)} on={k === kind} onClick={() => onKind(k === kind ? "" : k)} />
            ))}
          </div>
          {!v.storages_marked && v.offsite > 0 && (
            <Alert kind="info">
              {tr("p.rampenplan.gat_niets_aangeduid")}{" "}
              <Link href={`${drpPath}?tab=offsite`} className="font-medium underline">
                {tr("p.rampenplan.gat_naar_buitenshuis")}
              </Link>
            </Alert>
          )}
          {missing.length === 0 ? (
            <Alert kind="success">{kind ? tr("p.rampenplan.gat_geen_van_soort") : tr("p.rampenplan.gat_geen")}</Alert>
          ) : (
            <Card
              title={
                <span className="flex flex-wrap items-center gap-2">
                  <Badge tone="amber">{missing.length}</Badge>
                  <span>{kind ? kindTitle(kind) : tr("p.rampenplan.gat_titel")}</span>
                </span>
              }
            >
              <p className="mb-3 text-sm text-slate-500">
                {tr("p.rampenplan.gat_van", { count: missing.length, total: v.apps.length })}
                {kind && (
                  <>
                    {" "}
                    <button type="button" onClick={() => onKind("")} className={linkClass}>
                      {tr("p.rampenplan.gat_toon_alle")}
                    </button>
                  </>
                )}
              </p>
              <ul className="divide-y divide-slate-100 dark:divide-slate-800">
                {missing.map((a) => (
                  <AppItem key={a.key} a={a} gaps={shown(a)} days={v.test_days} />
                ))}
              </ul>
            </Card>
          )}
          {leftOut.length > 0 && (
            <p className="max-w-4xl text-sm text-slate-600 dark:text-slate-400">
              {tr("p.rampenplan.gat_uitgesloten", { names: names(leftOut.map((a) => a.name), "conjunction") })}{" "}
              <Link href={`${drpPath}?tab=offsite`} className={linkClass}>
                {tr("p.rampenplan.gat_naar_buitenshuis")}
              </Link>
            </p>
          )}
          {missing.length > 0 && kinds.length > 0 && (
            <Card title={tr("p.rampenplan.gat_doen_titel")}>
              <ul className="space-y-2 text-sm text-slate-700 dark:text-slate-300">
                {kinds.map((k) => (
                  <Fix key={k} kind={k}>
                    {k === "rpo" && (
                      <>
                        {backups && (
                          <Link href="/back-ups" className={linkClass}>
                            {tr("p.rampenplan.hs_naar_backups")}
                          </Link>
                        )}
                        <Link href={drpPath} className={linkClass}>
                          {tr("p.rampenplan.gat_naar_doelen")}
                        </Link>
                      </>
                    )}
                    {k === "test" && (
                      <>
                        {backups && (
                          <Link href="/back-ups" className={linkClass}>
                            {tr("p.rampenplan.hs_naar_backups")}
                          </Link>
                        )}
                        {!pluginOff("/proxmox/backups") && (
                          <Link href="/proxmox/backups" className={linkClass}>
                            {tr("p.rampenplan.gat_naar_proxmox")}
                          </Link>
                        )}
                      </>
                    )}
                    {k === "offsite" && (
                      <Link href={`${drpPath}?tab=offsite`} className={linkClass}>
                        {tr("p.rampenplan.gat_naar_buitenshuis")}
                      </Link>
                    )}
                    {k === "host" && (
                      <Link href={`${drpPath}?tab=scenarios&scenario=host`} className={linkClass}>
                        {tr("p.rampenplan.gat_naar_host")}
                      </Link>
                    )}
                  </Fix>
                ))}
              </ul>
            </Card>
          )}
          {fine.length > 0 && missing.length > 0 && (
            <Card
              title={
                <span className="flex flex-wrap items-center gap-2">
                  <Badge tone="green">{fine.length}</Badge>
                  <span>{kind ? tr("p.rampenplan.gat_zonder_soort") : tr("p.rampenplan.gat_zonder")}</span>
                </span>
              }
            >
              <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
                {fine.map((a) => (
                  <li key={a.key}>
                    <AppLink a={a} />
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </>
      )}
      <Card title={tr("p.rampenplan.gat_zo_titel")}>
        <ul className="list-disc space-y-1 pl-5 text-sm text-slate-700 dark:text-slate-300">
          <li>{tr("p.rampenplan.gat_zo_rpo")}</li>
          <li>{tr("p.rampenplan.gat_zo_test", { days: v.test_days })}</li>
          <li>{tr("p.rampenplan.gat_zo_offsite")}</li>
          <li>{tr("p.rampenplan.gat_zo_host")}</li>
          <li>{tr("p.rampenplan.gat_zo_geen_doel")}</li>
        </ul>
      </Card>
    </>
  );
}

export function Gaps({ kind, onKind }: { kind: string; onKind: (kind: DrpGapKind | "") => void }) {
  const q = useDrpGaps();
  return (
    <div className="space-y-5">
      <p className="max-w-3xl text-sm text-slate-600 dark:text-slate-400">{tr("p.rampenplan.gat_intro")}</p>
      <QueryState q={q}>{q.data && <View v={q.data} kind={isKind(kind) ? kind : ""} onKind={onKind} />}</QueryState>
    </div>
  );
}
