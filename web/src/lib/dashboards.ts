// Dashboards of the monitoring plugin: layout on the grid, time ranges,
// variables, value formatting and the reductions of the panels. The
// server keeps the dashboard (internal/monitor/dashboards.go) and reads
// the series (dashquery.go); everything here runs in the browser.

import { formatBytes } from "@/components/inventory/bits";
import type {
  MonDashRefresh,
  MonDashSeries,
  MonDashTimeRange,
  MonHost,
  MonPanelQuery,
  MonThreshold,
  MonVariable,
  MonWidget,
} from "@/lib/monitor";
import { fmtLocale } from "@/lib/tr";

// --- grid ---------------------------------------------------------------------------

export const COLS = 12;
export const ROW_PX = 40;
export const GAP_PX = 12;

export type Box = { id: string; x: number; y: number; w: number; h: number };

export function overlaps(a: Box, b: Box) {
  return a.id !== b.id && a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

// placeAll gives every widget a place: those without one go below the
// others, left to right, as the dashboards before the free layout showed
// them.
export function placeAll(widgets: MonWidget[]): Box[] {
  const boxes: Box[] = [];
  const free: MonWidget[] = [];
  for (const w of widgets) {
    if (w.x === undefined || w.y === undefined) free.push(w);
    else boxes.push({ id: w.id, x: w.x, y: w.y, w: Math.min(w.w, COLS), h: w.h });
  }
  let y = boxes.reduce((m, b) => Math.max(m, b.y + b.h), 0);
  let x = 0;
  let rowH = 0;
  for (const w of free) {
    const width = Math.min(w.w, COLS);
    if (x + width > COLS) {
      y += rowH;
      x = 0;
      rowH = 0;
    }
    boxes.push({ id: w.id, x, y, w: width, h: w.h });
    x += width;
    rowH = Math.max(rowH, w.h);
  }
  return compact(boxes);
}

// compact moves every box up as far as it goes without overlapping.
export function compact(boxes: Box[]): Box[] {
  const sorted = [...boxes].sort((a, b) => a.y - b.y || a.x - b.x);
  const out: Box[] = [];
  for (const b of sorted) {
    const n = { ...b };
    while (n.y > 0 && !out.some((o) => overlaps({ ...n, y: n.y - 1 }, o))) n.y--;
    while (out.some((o) => overlaps(n, o))) n.y++;
    out.push(n);
  }
  return out;
}

// moveBox puts one box at its new place and pushes the boxes it lands on
// down, then compacts.
export function moveBox(boxes: Box[], moved: Box): Box[] {
  const m = {
    ...moved,
    w: Math.max(1, Math.min(moved.w, COLS)),
    h: Math.max(1, Math.min(moved.h, 40)),
  };
  m.x = Math.max(0, Math.min(m.x, COLS - m.w));
  m.y = Math.max(0, m.y);
  const fixed: Box[] = [m];
  const others = boxes.filter((b) => b.id !== m.id).sort((a, b) => a.y - b.y || a.x - b.x);
  for (const o of others) {
    const n = { ...o };
    for (let guard = 0; guard < 500; guard++) {
      const hit = fixed.find((f) => overlaps(n, f));
      if (!hit) break;
      n.y = hit.y + hit.h;
    }
    fixed.push(n);
  }
  return compact(fixed);
}

export function withBoxes(widgets: MonWidget[], boxes: Box[]): MonWidget[] {
  const by = new Map(boxes.map((b) => [b.id, b]));
  return widgets.map((w) => {
    const b = by.get(w.id);
    return b ? { ...w, x: b.x, y: b.y, w: b.w, h: b.h } : w;
  });
}

// --- time ---------------------------------------------------------------------------

export const timeRanges: MonDashTimeRange[] = ["15m", "1h", "3h", "6h", "12h", "1d", "2d", "7d", "30d", "90d", "1y", "2y"];
export const refreshes: MonDashRefresh[] = ["off", "30s", "1m", "5m", "15m", "1h"];

const unitMs: Record<string, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000, y: 365 * 86_400_000 };

export function durationMs(r: string): number {
  const m = /^(\d+)([smhdy])$/.exec(r);
  return m ? Number(m[1]) * unitMs[m[2]] : 6 * unitMs.h;
}

// TimeWindow is a relative range ("6h" up to now) or a fixed one (from a
// zoom or a shared link), in milliseconds.
export type TimeWindow = { rel: string } | { from: number; to: number };

export function resolveWindow(t: TimeWindow, now = Date.now()): { from: number; to: number } {
  if ("rel" in t) return { from: now - durationMs(t.rel), to: now };
  return t;
}

// zoomOut doubles the window around its middle, no further than now.
export function zoomOut(t: TimeWindow, now = Date.now()): TimeWindow {
  const { from, to } = resolveWindow(t, now);
  const span = to - from;
  const nt = Math.min(now, to + span / 2);
  return { from: nt - span * 2, to: nt };
}

// --- variables ----------------------------------------------------------------------

export const ALL = "__all";

export type VarValues = Record<string, string[]>;
export type Option = { value: string; label: string };

export function variableOptions(v: MonVariable, hosts: MonHost[], clusters: { id: string; name: string }[]): Option[] {
  switch (v.type) {
    case "host":
      return hosts.map((h) => ({ value: h.id, label: h.name })).sort((a, b) => a.label.localeCompare(b.label));
    case "cluster":
      return clusters.map((c) => ({ value: c.id, label: c.name })).sort((a, b) => a.label.localeCompare(b.label));
    case "tag": {
      const vals = new Set<string>();
      for (const h of hosts) for (const t of h.tags) if (t.tag === v.tag) vals.add(t.value);
      return [...vals].sort().map((x) => ({ value: x, label: x }));
    }
    default:
      return (v.options ?? []).map((x) => ({ value: x, label: x }));
  }
}

// currentValues takes the values from the link, else the defaults, else
// the first option (or all).
export function currentValues(vars: MonVariable[], fromURL: VarValues, options: (v: MonVariable) => Option[]): VarValues {
  const out: VarValues = {};
  for (const v of vars) {
    const pick = fromURL[v.name]?.length ? fromURL[v.name] : v.default?.length ? v.default : undefined;
    if (pick) out[v.name] = v.multi ? pick : pick.slice(0, 1);
    else if (v.include_all) out[v.name] = [ALL];
    else {
      const first = options(v)[0];
      out[v.name] = first ? [first.value] : [];
    }
  }
  return out;
}

// hostsOf gives the hosts a variable's chosen values stand for, or null
// for all hosts.
export function hostsOf(v: MonVariable, chosen: string[], hosts: MonHost[]): string[] | null {
  if (chosen.includes(ALL)) return null;
  const set = new Set(chosen);
  switch (v.type) {
    case "host":
      return chosen;
    case "cluster":
      return hosts.filter((h) => h.cluster_id && set.has(h.cluster_id)).map((h) => h.id);
    case "tag":
      return hosts.filter((h) => h.tags.some((t) => t.tag === v.tag && set.has(t.value))).map((h) => h.id);
    default:
      // A custom variable names hosts by name.
      return hosts.filter((h) => set.has(h.name)).map((h) => h.id);
  }
}

// resolveQueries fills in the variables: a query on a variable gets the
// hosts it stands for; $name in a key or label gets the chosen value.
export function resolveQueries(qs: MonPanelQuery[], vars: MonVariable[], values: VarValues, hosts: MonHost[], options: (v: MonVariable) => Option[]): MonPanelQuery[] {
  const text = (s: string) =>
    s.replace(/\$([a-z][a-z0-9_]*)/g, (m, name: string) => {
      const v = vars.find((x) => x.name === name);
      const chosen = values[name];
      if (!v || !chosen?.length) return m;
      if (chosen.includes(ALL)) return "*";
      const opts = options(v);
      return chosen.map((c) => opts.find((o) => o.value === c)?.label ?? c).join(",");
    });
  return qs.map((q) => {
    const out: MonPanelQuery = { ...q, key: text(q.key), label: q.label ? text(q.label) : q.label };
    delete out.host_var;
    if (q.host_var) {
      const v = vars.find((x) => x.name === q.host_var);
      const ids = v ? hostsOf(v, values[v.name] ?? [], hosts) : null;
      // An empty choice shows nothing rather than everything.
      out.host_ids = ids === null ? undefined : ids.length ? ids.slice(0, 50) : ["00000000-0000-0000-0000-000000000000"];
      out.cluster_id = undefined;
      out.tag = undefined;
    }
    return out;
  });
}

// --- values -------------------------------------------------------------------------

export function reduce(points: { v: number }[], how: string): number | null {
  if (points.length === 0) return null;
  const vs = points.map((p) => p.v);
  switch (how) {
    case "avg":
      return vs.reduce((a, b) => a + b, 0) / vs.length;
    case "min":
      return Math.min(...vs);
    case "max":
      return Math.max(...vs);
    case "sum":
      return vs.reduce((a, b) => a + b, 0);
    default:
      return vs[vs.length - 1];
  }
}

const bitUnits = ["bps", "Kbps", "Mbps", "Gbps", "Tbps"];

// formatUnits writes a value with the units of its item, as the monitoring
// pages do: B in KB/MB/GB, bps in Kbps/Mbps, s in ms when small.
export function formatUnits(v: number, units: string, decimals?: number): string {
  const num = (n: number, d = decimals) =>
    n.toLocaleString(fmtLocale(), {
      maximumFractionDigits: d ?? (Math.abs(n) < 10 ? 2 : Math.abs(n) < 100 ? 1 : 0),
      minimumFractionDigits: d ?? 0,
    });
  switch (units) {
    case "B":
      return formatBytes(v);
    case "bps": {
      let i = 0;
      let n = v;
      while (Math.abs(n) >= 1000 && i < bitUnits.length - 1) {
        n /= 1000;
        i++;
      }
      return `${num(n)} ${bitUnits[i]}`;
    }
    case "s":
      return Math.abs(v) < 1 && v !== 0 ? `${num(v * 1000)} ms` : `${num(v)} s`;
    case "":
      return num(v);
    case "%":
      return `${num(v)} %`;
    default:
      return `${num(v)} ${units}`;
  }
}

export const palette = ["#2563eb", "#16a34a", "#d97706", "#dc2626", "#7c3aed", "#0891b2", "#db2777", "#65a30d", "#475569", "#ea580c"];

export function thresholdColor(v: number | null, ts: MonThreshold[] | undefined, fallback: string): string {
  if (v === null || !ts?.length) return fallback;
  let c = fallback;
  for (const t of ts) if (v >= t.value) c = t.color;
  return c;
}

// seriesLabel names a line: the query's label with {host}, {key} and
// {name}, else the item name, with the host when the panel shows several.
export function seriesLabel(s: MonDashSeries, q: MonPanelQuery | undefined, manyHosts: boolean): string {
  if (q?.label) return q.label.replace(/\{host\}/g, s.host).replace(/\{key\}/g, s.key).replace(/\{name\}/g, s.name);
  return manyHosts ? `${s.host}: ${s.name}` : s.name;
}

export function seriesColor(i: number, q: MonPanelQuery | undefined, single: boolean): string {
  return single && q?.color ? q.color : palette[i % palette.length];
}

// --- link -----------------------------------------------------------------------------

// The link of a dashboard holds its id, the window and the variables, so a
// view can be shared as an address.
export function viewURL(path: string, id: string, t: TimeWindow, values: VarValues, kiosk: boolean): string {
  const p = new URLSearchParams({ d: id });
  if ("rel" in t) p.set("from", `now-${t.rel}`);
  else {
    p.set("from", String(Math.round(t.from)));
    p.set("to", String(Math.round(t.to)));
  }
  for (const [k, vs] of Object.entries(values)) for (const v of vs) p.append(`var-${k}`, v);
  if (kiosk) p.set("kiosk", "1");
  return `${path}?${p.toString()}`;
}

export function windowFromURL(p: URLSearchParams): TimeWindow | null {
  const from = p.get("from");
  if (!from) return null;
  if (from.startsWith("now-")) {
    const rel = from.slice(4);
    return /^(\d+)([smhdy])$/.test(rel) ? { rel } : null;
  }
  const f = Number(from);
  const t = Number(p.get("to") ?? Date.now());
  return Number.isFinite(f) && Number.isFinite(t) && f < t ? { from: f, to: t } : null;
}

export function varsFromURL(p: URLSearchParams): VarValues {
  const out: VarValues = {};
  p.forEach((v, k) => {
    if (k.startsWith("var-")) (out[k.slice(4)] ??= []).push(v);
  });
  return out;
}

export const queryTypes = ["timeseries", "stat", "gauge", "bargauge", "table", "pie"] as const;
export const legacyTypes = ["problems", "graph", "value", "hosts", "clusters", "text"] as const;

export function isQueryPanel(t: string) {
  return (queryTypes as readonly string[]).includes(t);
}
