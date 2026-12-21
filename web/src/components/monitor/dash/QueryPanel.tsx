"use client";

import { useMemo, useState } from "react";
import { Empty } from "@/components/inventory/bits";
import { PanelChart, type ChartLine } from "@/components/monitor/dash/PanelChart";
import {
  formatUnits,
  palette,
  reduce,
  resolveQueries,
  seriesColor,
  seriesLabel,
  thresholdColor,
  type Option,
  type VarValues,
} from "@/lib/dashboards";
import {
  useMonDashQuery,
  type MonDashQueryResult,
  type MonDashSeries,
  type MonHost,
  type MonVariable,
  type MonWidget,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// QueryPanel is a dashboard panel that reads series: time series, stat,
// gauge, bar gauge, table or pie. The queries get the dashboard's
// variables filled in, then go to the server in one call.

export type PanelContext = {
  from: number;
  to: number;
  values: VarValues;
  vars: MonVariable[];
  hosts: MonHost[];
  options: (v: MonVariable) => Option[];
  refreshMs: number;
  onZoom: (from: number, to: number) => void;
};

export function QueryPanel({ w, ctx, height }: { w: MonWidget; ctx: PanelContext; height: number }) {
  const c = w.config;
  const queries = useMemo(
    () => resolveQueries(c.queries ?? [], ctx.vars, ctx.values, ctx.hosts, ctx.options),
    [c.queries, ctx.vars, ctx.values, ctx.hosts, ctx.options],
  );
  // The window is rounded to the minute so a refresh shares its cache.
  const minute = 60_000;
  const body = useMemo(
    () => ({
      queries,
      from: new Date(Math.floor(ctx.from / minute) * minute).toISOString(),
      to: new Date(Math.ceil(ctx.to / minute) * minute).toISOString(),
      points: w.type === "timeseries" ? Math.min(1000, Math.max(60, w.w * 40)) : 120,
      annotations: w.type === "timeseries" && !!c.annotations,
    }),
    [queries, ctx.from, ctx.to, w.type, w.w, c.annotations],
  );
  const q = useMonDashQuery(queries.length ? body : null, ctx.refreshMs);
  if (q.error) return <p className="text-sm text-red-600">{(q.error as Error).message}</p>;
  if (!q.data) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (q.data.series.length === 0) return <Empty>{tr("p.monitor.dash2_no_data")}</Empty>;
  return (
    <div className="flex h-full flex-col">
      <PanelBody w={w} res={q.data} height={height} ctx={ctx} />
      {q.data.truncated && <p className="mt-1 text-xs text-amber-700 dark:text-amber-300">{tr("p.monitor.dash2_truncated")}</p>}
    </div>
  );
}

type Row = { s: MonDashSeries; label: string; color: string; value: number | null };

function rows(w: MonWidget, res: MonDashQueryResult): Row[] {
  const c = w.config;
  const manyHosts = new Set(res.series.map((s) => s.host_id)).size > 1;
  const perRef = new Map<string, number>();
  for (const s of res.series) perRef.set(s.ref, (perRef.get(s.ref) ?? 0) + 1);
  return res.series.map((s, i) => {
    const q = (c.queries ?? []).find((x) => (x.ref ?? "") === s.ref);
    return {
      s,
      label: seriesLabel(s, q, manyHosts),
      color: seriesColor(i, q, perRef.get(s.ref) === 1),
      value: reduce(s.points, c.reduce ?? "last"),
    };
  });
}

function PanelBody({ w, res, height, ctx }: { w: MonWidget; res: MonDashQueryResult; height: number; ctx: PanelContext }) {
  const c = w.config;
  const list = useMemo(() => rows(w, res), [w, res]);
  const units = res.series[0]?.units ?? "";
  const fmt = (v: number | null) => (v === null ? "–" : formatUnits(v, units, c.decimals));
  switch (w.type) {
    case "timeseries":
      return <TimeSeries w={w} res={res} list={list} units={units} height={height} onZoom={ctx.onZoom} />;
    case "stat":
      return <Stats w={w} list={list} fmt={fmt} />;
    case "gauge":
      return <Gauges w={w} list={list} fmt={fmt} units={units} />;
    case "bargauge":
      return <BarGauges w={w} list={list} fmt={fmt} units={units} />;
    case "table":
      return <SeriesTable list={list} units={units} decimals={c.decimals} />;
    default:
      return <Pie list={list} fmt={fmt} />;
  }
}

function TimeSeries({
  w,
  res,
  list,
  units,
  height,
  onZoom,
}: {
  w: MonWidget;
  res: MonDashQueryResult;
  list: Row[];
  units: string;
  height: number;
  onZoom: (a: number, b: number) => void;
}) {
  const c = w.config;
  const { ts, lines } = useMemo(() => {
    const all = new Set<number>();
    for (const r of list) for (const p of r.s.points) all.add(p.t);
    const ts = [...all].sort((a, b) => a - b);
    const idx = new Map(ts.map((t, i) => [t, i]));
    const lines: ChartLine[] = list.map((r) => {
      const values: (number | null)[] = new Array(ts.length).fill(null);
      for (const p of r.s.points) values[idx.get(p.t)!] = p.v;
      return { label: r.label, color: r.color, values };
    });
    return { ts, lines };
  }, [list]);
  return (
    <PanelChart
      ts={ts}
      lines={lines}
      units={units}
      draw={c.draw ?? "line"}
      stack={!!c.stack}
      thresholds={c.thresholds}
      annotations={res.annotations}
      min={c.min}
      max={c.max}
      decimals={c.decimals}
      legend={c.legend ?? "list"}
      height={height}
      onZoom={onZoom}
    />
  );
}

function Stats({ w, list, fmt }: { w: MonWidget; list: Row[]; fmt: (v: number | null) => string }) {
  const c = w.config;
  return (
    <div className="grid h-full gap-2" style={{ gridTemplateColumns: `repeat(${Math.min(list.length, 4)}, minmax(0, 1fr))` }}>
      {list.map((r, i) => {
        const color = thresholdColor(r.value, c.thresholds, c.thresholds?.length ? "#16a34a" : r.color);
        const vs = r.s.points.map((p) => p.v);
        const lo = Math.min(...vs);
        const hi = Math.max(...vs);
        const pts = r.s.points
          .map((p, j) => `${(j / Math.max(1, vs.length - 1)) * 100},${hi === lo ? 20 : 38 - ((p.v - lo) / (hi - lo)) * 36}`)
          .join(" ");
        return (
          <div key={i} className="relative flex min-h-0 flex-col items-center justify-center overflow-hidden rounded-md" style={{ background: `${color}14` }}>
            <svg viewBox="0 0 100 40" preserveAspectRatio="none" className="absolute inset-x-0 bottom-0 h-1/2 w-full opacity-40" aria-hidden>
              {vs.length > 1 && <polyline points={pts} fill="none" stroke={color} strokeWidth="1.5" vectorEffect="non-scaling-stroke" />}
            </svg>
            <div className="relative text-3xl font-semibold tabular-nums" style={{ color }}>
              {fmt(r.value)}
            </div>
            {list.length > 1 && <div className="relative mt-1 max-w-full truncate px-2 text-xs text-slate-600 dark:text-slate-300">{r.label}</div>}
          </div>
        );
      })}
    </div>
  );
}

function bounds(w: MonWidget, list: Row[], units: string): [number, number] {
  const c = w.config;
  const lo = c.min ?? 0;
  const top = Math.max(...list.map((r) => r.value ?? 0));
  const hi = c.max ?? (units === "%" ? 100 : top > 0 ? top * 1.2 : 1);
  return [lo, hi > lo ? hi : lo + 1];
}

function Gauges({ w, list, fmt, units }: { w: MonWidget; list: Row[]; fmt: (v: number | null) => string; units: string }) {
  const c = w.config;
  const [lo, hi] = bounds(w, list, units);
  const arc = (frac: number) => {
    const a = Math.PI * (1 - Math.max(0, Math.min(1, frac)));
    return `${50 + 40 * Math.cos(a)} ${50 - 40 * Math.sin(a)}`;
  };
  return (
    <div className="grid h-full gap-2" style={{ gridTemplateColumns: `repeat(${Math.min(list.length, 4)}, minmax(0, 1fr))` }}>
      {list.map((r, i) => {
        const frac = r.value === null ? 0 : (r.value - lo) / (hi - lo);
        const color = thresholdColor(r.value, c.thresholds, c.thresholds?.length ? "#16a34a" : r.color);
        return (
          <div key={i} className="flex min-h-0 flex-col items-center justify-center">
            <svg viewBox="0 0 100 58" className="w-full max-w-[14rem]" role="img" aria-label={`${r.label}: ${fmt(r.value)}`}>
              <path d={`M 10 50 A 40 40 0 0 1 90 50`} fill="none" stroke="currentColor" className="text-slate-200 dark:text-slate-700" strokeWidth="9" />
              {(c.thresholds ?? []).map((t, j) => {
                const f = (t.value - lo) / (hi - lo);
                if (f <= 0 || f >= 1) return null;
                const a = Math.PI * (1 - f);
                return <circle key={j} cx={50 + 47 * Math.cos(a)} cy={50 - 47 * Math.sin(a)} r="1.6" fill={t.color} />;
              })}
              {frac > 0 && <path d={`M 10 50 A 40 40 0 0 1 ${arc(frac)}`} fill="none" stroke={color} strokeWidth="9" />}
              <text x="50" y="47" textAnchor="middle" className="fill-current text-[13px] font-semibold" style={{ fill: color }}>
                {fmt(r.value)}
              </text>
            </svg>
            <div className="max-w-full truncate text-xs text-slate-600 dark:text-slate-300">{r.label}</div>
          </div>
        );
      })}
    </div>
  );
}

function BarGauges({ w, list, fmt, units }: { w: MonWidget; list: Row[]; fmt: (v: number | null) => string; units: string }) {
  const c = w.config;
  const [lo, hi] = bounds(w, list, units);
  const sorted = [...list].sort((a, b) => (b.value ?? -Infinity) - (a.value ?? -Infinity));
  return (
    <ul className="space-y-1.5 text-sm">
      {sorted.map((r, i) => {
        const frac = r.value === null ? 0 : Math.max(0, Math.min(1, (r.value - lo) / (hi - lo)));
        const color = thresholdColor(r.value, c.thresholds, c.thresholds?.length ? "#16a34a" : r.color);
        return (
          <li key={i} className="grid grid-cols-[minmax(6rem,30%)_1fr_auto] items-center gap-2">
            <span className="truncate text-slate-700 dark:text-slate-200" title={r.label}>
              {r.label}
            </span>
            <span className="h-3 overflow-hidden rounded bg-slate-100 dark:bg-slate-800">
              <span className="block h-full rounded" style={{ width: `${frac * 100}%`, background: color }} />
            </span>
            <span className="tabular-nums" style={{ color }}>
              {fmt(r.value)}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

type SortKey = "label" | "host" | "last" | "min" | "avg" | "max";

function SeriesTable({ list, units, decimals }: { list: Row[]; units: string; decimals?: number }) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "last", desc: true });
  const data = list.map((r) => ({
    label: r.label,
    host: r.s.host,
    units: r.s.units || units,
    last: reduce(r.s.points, "last"),
    min: reduce(r.s.points, "min"),
    avg: reduce(r.s.points, "avg"),
    max: reduce(r.s.points, "max"),
  }));
  data.sort((a, b) => {
    const x = a[sort.key];
    const y = b[sort.key];
    const d = typeof x === "string" || typeof y === "string" ? String(x).localeCompare(String(y)) : (x ?? -Infinity) - (y ?? -Infinity);
    return sort.desc ? -d : d;
  });
  const head = (k: SortKey, label: string) => (
    <th className="px-2 py-1 font-medium">
      <button type="button" className="hover:underline" onClick={() => setSort({ key: k, desc: sort.key === k ? !sort.desc : k !== "label" && k !== "host" })}>
        {label}
        {sort.key === k ? (sort.desc ? " ↓" : " ↑") : ""}
      </button>
    </th>
  );
  const f = (v: number | null, u: string) => (v === null ? "–" : formatUnits(v, u, decimals));
  return (
    <table className="w-full text-left text-sm">
      <thead className="text-xs text-slate-500">
        <tr>
          {head("label", tr("p.monitor.dash2_col_series"))}
          {head("host", tr("p.monitor.host"))}
          {head("last", tr("p.monitor.dash2_reduce_last"))}
          {head("min", tr("p.monitor.dash2_reduce_min"))}
          {head("avg", tr("p.monitor.dash2_reduce_avg"))}
          {head("max", tr("p.monitor.dash2_reduce_max"))}
        </tr>
      </thead>
      <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
        {data.map((r, i) => (
          <tr key={i}>
            <td className="max-w-[16rem] truncate px-2 py-1">{r.label}</td>
            <td className="px-2 py-1 text-slate-500">{r.host}</td>
            <td className="px-2 py-1 tabular-nums">{f(r.last, r.units)}</td>
            <td className="px-2 py-1 tabular-nums">{f(r.min, r.units)}</td>
            <td className="px-2 py-1 tabular-nums">{f(r.avg, r.units)}</td>
            <td className="px-2 py-1 tabular-nums">{f(r.max, r.units)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function Pie({ list, fmt }: { list: Row[]; fmt: (v: number | null) => string }) {
  const parts = list.filter((r) => (r.value ?? 0) > 0);
  const total = parts.reduce((a, r) => a + (r.value ?? 0), 0);
  let acc = 0;
  return (
    <div className="flex h-full flex-wrap items-center gap-4">
      <svg viewBox="-1.1 -1.1 2.2 2.2" className="h-full max-h-56 min-h-24 w-auto" role="img" aria-label={tr("p.monitor.widget_pie")}>
        {total > 0 &&
          parts.map((r, i) => {
            const a0 = (acc / total) * 2 * Math.PI;
            acc += r.value ?? 0;
            const a1 = (acc / total) * 2 * Math.PI;
            const large = a1 - a0 > Math.PI ? 1 : 0;
            const p = (a: number) => `${Math.sin(a)} ${-Math.cos(a)}`;
            const d = parts.length === 1 ? "M 0 -1 A 1 1 0 1 1 -0.001 -1 Z" : `M 0 0 L ${p(a0)} A 1 1 0 ${large} 1 ${p(a1)} Z`;
            return <path key={i} d={d} fill={palette[i % palette.length]} stroke="white" strokeWidth="0.01" />;
          })}
        <circle r="0.55" className="fill-white dark:fill-slate-900" />
      </svg>
      <ul className="min-w-0 flex-1 space-y-1 text-sm">
        {parts.map((r, i) => (
          <li key={i} className="flex items-center gap-2">
            <span className="inline-block h-2.5 w-2.5 shrink-0 rounded-sm" style={{ background: palette[i % palette.length] }} />
            <span className="min-w-0 flex-1 truncate">{r.label}</span>
            <span className="tabular-nums text-slate-600 dark:text-slate-300">
              {fmt(r.value)} · {Math.round(((r.value ?? 0) / total) * 100)}%
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
