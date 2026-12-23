"use client";

import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { Card, Input, Select, cx } from "@/components/ui";
import { ProblemDetailButton } from "@/components/zabbix/ProblemDetail";
import { HostLabel, ProblemRow, ZabbixPage } from "@/components/zabbix/Zabbix";
import {
  countBySeverity,
  severities,
  severityLabel,
  severityStyle,
  useZabbixEvents,
  windowLabel,
  type ZabbixEvents,
  type ZabbixOverview,
  type ZabbixWindow,
} from "@/lib/zabbixMonitoring";
import { tr, fmtLocale, hours } from "@/lib/tr";

export default function ZabbixProblemsPage() {
  return (
    <Suspense>
      <ZabbixPage
        title={tr("p.zabbix.problemen.zabbix_problemen")}
        description={tr("p.zabbix.problemen.de_open_problemen_in_zabbix")}
      >
        {(o) => <Problems o={o} />}
      </ZabbixPage>
    </Suspense>
  );
}

function Problems({ o }: { o: ZabbixOverview }) {
  const params = useSearchParams();
  const router = useRouter();
  const [now] = useState(() => Date.now());
  const min = Number(params.get("ernst") ?? "0");
  const cluster = params.get("cluster") ?? "";
  const scope = params.get("hosts") ?? "";
  const unacked = params.get("open") === "1";
  const suppressed = params.get("onderdrukt") === "1";
  const [search, setSearch] = useState(params.get("q") ?? "");
  const resolvedTab = params.get("weergave") === "opgelost";
  const win: ZabbixWindow = params.get("venster") === "7d" ? "7d" : "24h";
  const events = useZabbixEvents(win, resolvedTab);

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params.toString());
    if (v) next.set(k, v);
    else next.delete(k);
    const qs = next.toString();
    router.replace(qs ? `/zabbix/problemen?${qs}` : "/zabbix/problemen", {
      scroll: false,
    });
  };

  const clusters = useMemo(() => {
    const s = new Set<string>();
    for (const p of o.problems)
      for (const h of p.hosts)
        if (h.node?.cluster_name) s.add(h.node.cluster_name);
    return [...s].sort((a, b) => a.localeCompare(b, "nl"));
  }, [o.problems]);

  const q = search.trim().toLowerCase();
  type Res = ZabbixEvents["recent_resolved"][number];
  const resolved = (events.data?.recent_resolved ?? []).filter((p: Res) => {
    if (p.severity < min) return false;
    if (cluster && !p.hosts.some((h) => h.node?.cluster_name === cluster))
      return false;
    if (scope === "nodes" && !p.hosts.some((h) => h.node)) return false;
    if (scope === "other" && p.hosts.some((h) => h.node)) return false;
    if (
      q &&
      ![
        p.name,
        ...p.hosts.flatMap((h) => [
          h.name,
          h.node?.hostname ?? "",
          h.node?.cluster_name ?? "",
        ]),
      ]
        .join(" ")
        .toLowerCase()
        .includes(q)
    )
      return false;
    return true;
  });
  const list = o.problems.filter((p) => {
    if (p.severity < min) return false;
    if (!suppressed && p.suppressed) return false;
    if (unacked && p.acknowledged) return false;
    if (cluster && !p.hosts.some((h) => h.node?.cluster_name === cluster))
      return false;
    if (scope === "nodes" && !p.hosts.some((h) => h.node)) return false;
    if (scope === "other" && p.hosts.some((h) => h.node)) return false;
    if (q) {
      const hay = [
        p.name,
        p.opdata,
        ...p.hosts.flatMap((h) => [
          h.name,
          h.node?.hostname ?? "",
          h.node?.cluster_name ?? "",
        ]),
        ...p.tags.map((t) => `${t.tag}:${t.value}`),
      ]
        .join(" ")
        .toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
  const bySev = countBySeverity(o);

  const tab = (on: boolean) =>
    cx(
      "rounded-md px-3 py-1.5 text-sm font-medium",
      on
        ? "bg-brand-600 text-white dark:bg-sky-600"
        : "border border-slate-200 bg-white hover:border-brand-500 dark:border-slate-800 dark:bg-slate-900",
    );

  return (
    <>
      <div
        className="flex flex-wrap items-center gap-2"
        role="group"
        aria-label={tr("p.zabbix.problemen.weergave")}
      >
        <button
          type="button"
          aria-pressed={!resolvedTab}
          className={tab(!resolvedTab)}
          onClick={() => set("weergave", "")}
        >
          {tr("p.zabbix.problemen.open")}</button>
        <button
          type="button"
          aria-pressed={resolvedTab}
          className={tab(resolvedTab)}
          onClick={() => set("weergave", "opgelost")}
        >
          {tr("common.opgelost")}</button>
        {resolvedTab && (
          <Select
            value={win}
            onChange={(e) =>
              set("venster", e.target.value === "24h" ? "" : e.target.value)
            }
            aria-label={tr("common.venster")}
            className="w-40"
          >
            {(["24h", "7d"] as const).map((w) => (
              <option key={w} value={w}>
                {tr("p.zabbix.problemen.laatste", { v: windowLabel[w] })}</option>
            ))}
          </Select>
        )}
      </div>
      <div
        className="flex flex-wrap gap-2"
        role="group"
        aria-label={tr("p.zabbix.problemen.vanaf_ernst")}
      >
        {severities.map((s) => (
          <button
            key={s}
            onClick={() => set("ernst", min === s ? "" : String(s))}
            aria-pressed={min === s}
            className={cx(
              "inline-flex items-center gap-2 rounded-md border px-3 py-1.5 text-sm",
              min === s
                ? "border-brand-500 bg-brand-50 dark:bg-slate-800"
                : "border-slate-200 bg-white hover:border-brand-500 dark:border-slate-800 dark:bg-slate-900",
            )}
            title={tr("p.zabbix.problemen.alleen_vanaf", { v: severityLabel[s].toLowerCase() })}
          >
            <span
              className={cx("size-2.5 rounded-full", severityStyle[s].dot)}
              aria-hidden
            />
            {severityLabel[s]}
            <span className="font-semibold tabular-nums">{bySev[s]}</span>
          </button>
        ))}
      </div>
      <Card>
        <div className="mb-3 grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <Input
            type="search"
            placeholder={tr("p.zabbix.problemen.zoeken_op_naam_host_tag")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            aria-label={tr("common.zoeken")}
          />
          <Select
            value={cluster}
            onChange={(e) => set("cluster", e.target.value)}
            aria-label={tr("common.cluster")}
          >
            <option value="">{tr("common.alle_clusters")}</option>
            {clusters.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </Select>
          <Select
            value={scope}
            onChange={(e) => set("hosts", e.target.value)}
            aria-label={tr("common.hosts")}
          >
            <option value="">{tr("p.zabbix.problemen.alle_hosts")}</option>
            <option value="nodes">{tr("p.zabbix.problemen.alleen_clusterforge_nodes")}</option>
            <option value="other">{tr("p.zabbix.problemen.alleen_andere_hosts")}</option>
          </Select>
          <div
            className={cx(
              "flex flex-wrap items-center gap-x-4 gap-y-1 text-sm",
              resolvedTab && "hidden",
            )}
          >
            <label className="inline-flex items-center gap-2">
              <input
                type="checkbox"
                checked={unacked}
                onChange={(e) => set("open", e.target.checked ? "1" : "")}
                className="size-4 rounded border-slate-300"
              />
              {tr("p.zabbix.problemen.niet_bevestigd")}</label>
            <label className="inline-flex items-center gap-2">
              <input
                type="checkbox"
                checked={suppressed}
                onChange={(e) => set("onderdrukt", e.target.checked ? "1" : "")}
                className="size-4 rounded border-slate-300"
              />
              {tr("p.zabbix.problemen.onderdrukte")}</label>
          </div>
        </div>
        {resolvedTab ? (
          <ResolvedList
            items={resolved}
            total={events.data?.recent_resolved.length ?? 0}
            loading={events.isLoading}
            error={!!events.error}
            truncated={!!events.data?.truncated}
            win={win}
          />
        ) : (
          <>
            <p className="mb-2 text-xs text-slate-500">
              {tr("p.zabbix.problemen.van_de_problemen", { count: list.length, count2: o.problems.length })}{o.problems.length >= 2000 &&
                tr("p.zabbix.problemen.zabbix_gaf_er_meer_de")}
            </p>
            {list.length === 0 ? (
              <p className="text-sm text-slate-500">
                {o.problems.length === 0
                  ? tr("p.zabbix.problemen.geen_open_problemen_in_zabbix")
                  : tr("p.zabbix.problemen.niets_met_deze_filters")}
              </p>
            ) : (
              <ul className="-mx-2 space-y-1">
                {list.map((p) => (
                  <ProblemRow
                    key={p.eventid}
                    p={p}
                    base={o.frontend_url}
                    now={now}
                  />
                ))}
              </ul>
            )}
          </>
        )}
      </Card>
    </>
  );
}

const fmt = new Intl.DateTimeFormat(fmtLocale(), {
  weekday: "short",
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

function took(sec: number) {
  if (sec < 60) return `${sec} s`;
  const m = Math.round(sec / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 ? `${hours(h)} ${m % 60} min` : `${hours(h)}`;
  return tr("p.zabbix.problemen.dagen", { v: Math.round(h / 24) });
}

function ResolvedList({
  items,
  total,
  loading,
  error,
  truncated,
  win,
}: {
  items: ZabbixEvents["recent_resolved"];
  total: number;
  loading: boolean;
  error: boolean;
  truncated: boolean;
  win: ZabbixWindow;
}) {
  if (loading) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (error)
    return (
      <p className="text-sm text-red-700 dark:text-red-300">
        {tr("p.zabbix.problemen.de_opgeloste_problemen_konden_niet")}</p>
    );
  return (
    <>
      <p className="mb-2 text-xs text-slate-500">
        {tr("p.zabbix.problemen.van_de_problemen_die_de", { count: items.length, total })}{" "}
        {tr("p.zabbix.problemen.opgelost_werden_het_laatst_opgeloste", { v: windowLabel[win] })}{(truncated || total >= 300) &&
          tr("p.zabbix.problemen.zabbix_gaf_er_meer_de")}
      </p>
      {items.length === 0 ? (
        <p className="text-sm text-slate-500">
          {total === 0
            ? tr("p.zabbix.problemen.niets_opgelost_in_de_laatste", { v: windowLabel[win] })
            : tr("p.zabbix.problemen.niets_met_deze_filters")}
        </p>
      ) : (
        <ul className="-mx-2 space-y-1">
          {items.map((p) => (
            <li
              key={p.eventid}
              className="flex items-start gap-3 rounded-md px-2 py-2 hover:bg-slate-50 dark:hover:bg-slate-800/60"
            >
              <span
                className={cx(
                  "mt-1.5 size-2.5 shrink-0 rounded-full",
                  severityStyle[p.severity]?.dot,
                )}
                aria-hidden
              />
              <span className="min-w-0 flex-1">
                <span className="text-sm font-medium break-words">
                  {p.name}
                </span>
                <span className="mt-0.5 block text-xs text-slate-600 dark:text-slate-400">
                  {p.hosts.length === 0
                    ? tr("common.geen_host")
                    : p.hosts.map((h, i) => (
                        <span key={h.hostid}>
                          {i > 0 && ", "}
                          <HostLabel name={h.name} node={h.node} />
                        </span>
                      ))}
                </span>
                <span className="mt-0.5 block text-xs text-slate-500">
                  {fmt.format(new Date(p.started))} {" "}{tr("common.tot_2")}{" "}
                  {fmt.format(new Date(p.resolved_at))} {" "}{tr("p.zabbix.problemen.duurde")}{" "}
                  {took(p.seconds)}
                </span>
              </span>
              <ProblemDetailButton p={{ eventid: p.eventid, name: p.name }} />
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
