"use client";

import { useQueries } from "@tanstack/react-query";
import { useMemo, useState, type ReactNode } from "react";
import { askConfirm } from "@/components/Confirm";
import { Markdown } from "@/components/Markdown";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { TimeChart } from "@/components/charts/TimeChart";
import { Alert, Button, Field, Input, Select, Textarea, cx } from "@/components/ui";
import { ProblemRow, nf } from "@/components/zabbix/Zabbix";
import { ApiError } from "@/lib/api/client";
import {
  boardInput,
  formatZabbix,
  panelTypeLabel,
  rangeLabel,
  seriesQuery,
  severities,
  severityLabel,
  since,
  useDeleteZabbixBoard,
  useSaveZabbixBoard,
  useZabbixHostItems,
  useZabbixByKey,
  useZabbixLatest,
  type PanelType,
  type ZabbixDashboard,
  type ZabbixDashboardInput,
  type ZabbixLatestItem,
  type ZabbixOverview,
  type ZabbixPanel,
  type ZabbixRange,
} from "@/lib/zabbixMonitoring";
import { tr } from "@/lib/tr";

// Eigen dashboards (fase 33 M4): panelen met Zabbix-items die je zelf kiest,
// in een raster van vier kolommen. Bewaren kan alleen een admin.

const MAX_PANELS = 48;
const MAX_GRAPH_ITEMS = 6;

const spanClass: Record<number, string> = {
  1: "",
  2: "md:col-span-2",
  3: "md:col-span-2 xl:col-span-3",
  4: "md:col-span-2 xl:col-span-4",
};
// Hoogte van de inhoud van een paneel, in pixels.
const bodyHeight: Record<number, number> = { 1: 140, 2: 260, 3: 400 };
const heightLabel: Record<number, string> = { 1: tr("c.zabbix.boards.klein"), 2: tr("c.zabbix.boards.middel"), 3: tr("c.zabbix.boards.groot") };
const refreshChoices = [
  { v: 0, label: tr("c.zabbix.boards.niet") },
  { v: 30, label: tr("c.zabbix.boards.elke_30_s") },
  { v: 60, label: tr("c.zabbix.boards.elke_minuut") },
  { v: 300, label: tr("c.zabbix.boards.elke_5_min") },
  { v: 900, label: tr("c.zabbix.boards.elke_15_min") },
];

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

export function emptyPanel(type: PanelType = "graph"): ZabbixPanel {
  const p: ZabbixPanel = { id: "", type, title: "", w: type === "graph" || type === "table" ? 2 : 1, h: type === "text" || type === "stat" || type === "gauge" ? 1 : 2, items: [], range: "24h", warn: null, crit: null, max: null, min_severity: 2, hostid: "", text: "" };
  if (type === "table") Object.assign(p, { limit: 10, order: "desc" });
  return p;
}

// usesHostChoice: een paneel met een item-key volgt de host die bovenaan
// het dashboard gekozen is (Jonas 1/12, punt 2; zoals een variabele in
// Grafana). Een tabel toont de key over alle hosts en telt niet mee.
export function usesHostChoice(panels: ZabbixPanel[]) {
  return panels.some((p) => (p.type === "problems" ? p.hostid === chosenHost : p.type !== "table" && p.items.some((i) => !!i.key)));
}

// chosenHost als host van een problemenpaneel: de gekozen host (backlog 209).
export const chosenHost = "$host";

// resolvePanels zet de keys om in de items van de gekozen host, en legt
// het venster van het dashboard op elke grafiek als dat gekozen is.
function resolvePanels(panels: ZabbixPanel[], byKey: Map<string, string>, range: ZabbixRange | "", host: string) {
  return panels.map((p) => ({
    ...p,
    hostid: p.type === "problems" && p.hostid === chosenHost ? host : p.hostid,
    range: p.type === "graph" && range ? range : p.range,
    items: p.type === "table" ? p.items : p.items.map((i) => (i.key ? { ...i, itemid: byKey.get(i.key) ?? "" } : i)),
  }));
}

// numberOf leest de laatste waarde van een item als getal (of null).
function numberOf(it: ZabbixLatestItem | undefined) {
  if (!it || !it.numeric || it.error || it.last_value.trim() === "") return null;
  const v = Number(it.last_value);
  return Number.isFinite(v) ? v : null;
}

function tone(v: number | null, p: ZabbixPanel): "red" | "amber" | "green" | null {
  if (v == null || (p.warn == null && p.crit == null)) return null;
  // Backlog 205: bij "lager is slechter" gelden de grenzen naar beneden.
  const past = (limit: number) => (p.below ? v <= limit : v >= limit);
  if (p.crit != null && past(p.crit)) return "red";
  if (p.warn != null && past(p.warn)) return "amber";
  return "green";
}

const toneText = { red: "text-red-600 dark:text-red-400", amber: "text-amber-600 dark:text-amber-400", green: "text-emerald-600 dark:text-emerald-400" };
const toneColor = { red: "#ef4444", amber: "#f59e0b", green: "#10b981" };

function hostNames(o: ZabbixOverview) {
  return new Map(o.hosts.map((h) => [h.hostid, h.node?.hostname ?? h.name]));
}

// --- weergave ------------------------------------------------------------------------

// BoardGrid toont de panelen; frame geeft een paneel eventueel knoppen (bewerken).
export function BoardGrid({
  panels: raw,
  o,
  controls,
  host,
  range = "",
}: {
  panels: ZabbixPanel[];
  o: ZabbixOverview;
  controls?: (i: number) => ReactNode;
  // host is de gekozen host voor panelen met een item-key.
  host?: string;
  // range legt één venster op alle grafieken; leeg: elk zijn eigen.
  range?: ZabbixRange | "";
}) {
  const needHost = usesHostChoice(raw);
  const hostItems = useZabbixHostItems(needHost ? host || undefined : undefined);
  const byKey = useMemo(() => new Map((hostItems.data?.items ?? []).map((it) => [it.key, it.itemid])), [hostItems.data]);
  const panels = useMemo(() => resolvePanels(raw, byKey, range, host ?? ""), [raw, byKey, range, host]);
  const ids = panels.filter((p) => p.type === "stat" || p.type === "gauge").flatMap((p) => p.items.map((i) => i.itemid).filter(Boolean));
  const latest = useZabbixLatest(ids);
  const byId = useMemo(() => new Map((latest.data ?? []).map((it) => [it.itemid, it])), [latest.data]);
  const names = useMemo(() => hostNames(o), [o]);
  if (panels.length === 0 && !controls) {
    return <p className="rounded-lg border border-dashed border-slate-300 p-8 text-center text-sm text-slate-500 dark:border-slate-700">{tr("c.zabbix.boards.dit_dashboard_heeft_nog_geen")}</p>;
  }
  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
      {panels.map((p, i) => (
        <section
          key={p.id || i}
          className={cx("flex min-w-0 flex-col rounded-lg border border-slate-200 bg-white p-4 shadow-xs dark:border-slate-800 dark:bg-slate-900", spanClass[p.w])}
        >
          <div className="mb-2 flex flex-wrap items-start justify-between gap-x-2 gap-y-1">
            <h2 className="min-w-0 flex-1 basis-40 truncate text-sm font-semibold" title={panelTitle(p, byId, names)}>
              {panelTitle(p, byId, names)}
            </h2>
            {controls?.(i)}
          </div>
          <div className="min-w-0 flex-1" style={{ minHeight: bodyHeight[p.h] }}>
            {p.type !== "table" && p.items.some((i) => i.key && !i.itemid) ? (
              <p className="text-sm text-slate-500">
                {!host
                  ? tr("c.zabbix.boards.kies_bovenaan_een_host")
                  : hostItems.isLoading
                    ? tr("c.zabbix.boards.items_laden")
                    : tr("c.zabbix.boards.deze_host_heeft_geen_item", { v: p.items
                        .filter((i) => i.key && !i.itemid)
                        .map((i) => i.key)
                        .join(", ") })}
              </p>
            ) : (
              <PanelBody p={p} o={o} latest={byId} latestError={latest.error} names={names} />
            )}
          </div>
        </section>
      ))}
    </div>
  );
}

function panelTitle(p: ZabbixPanel, latest: Map<string, ZabbixLatestItem>, names: Map<string, string>) {
  if (p.title) return p.title;
  if (p.type === "problems") return p.hostid ? tr("c.zabbix.boards.problemen_van", { names: names.get(p.hostid) ?? "host" }) : tr("common.open_problemen");
  if (p.type === "text") return "";
  if (p.type === "table") return p.items[0]?.label || p.items[0]?.key || panelTypeLabel.table;
  const it = latest.get(p.items[0]?.itemid ?? "");
  if (it && p.items.length === 1) return `${names.get(it.hostid) ?? it.host_name} · ${p.items[0].label || it.name}`;
  return panelTypeLabel[p.type as PanelType] ?? tr("c.zabbix.boards.paneel");
}

function PanelBody({
  p,
  o,
  latest,
  latestError,
  names,
}: {
  p: ZabbixPanel;
  o: ZabbixOverview;
  latest: Map<string, ZabbixLatestItem>;
  latestError: unknown;
  names: Map<string, string>;
}) {
  switch (p.type) {
    case "graph":
      return <GraphBody p={p} names={names} />;
    case "stat":
    case "gauge":
      return <ValueBody p={p} it={latest.get(p.items[0]?.itemid ?? "")} error={latestError} names={names} />;
    case "problems":
      return <ProblemsBody p={p} o={o} />;
    case "text":
      return p.text ? <Markdown text={p.text} className="text-sm" /> : <p className="text-sm text-slate-500">{tr("c.zabbix.boards.geen_tekst")}</p>;
    case "table":
      return <TableBody p={p} names={names} />;
    default:
      return <p className="text-sm text-slate-500">{tr("c.zabbix.boards.onbekende_soort_paneel")}</p>;
  }
}

// GraphBody legt de lijnen van meerdere items op één tijdas. De server legt
// de stukjes op vaste tijdstippen, zodat ze samenvallen.
function GraphBody({ p, names }: { p: ZabbixPanel; names: Map<string, string> }) {
  const range = (p.range || "24h") as ZabbixRange;
  const qs = useQueries({ queries: p.items.map((it) => seriesQuery(it.itemid, range)) });
  const data = qs.map((q) => q.data);
  const key = qs.map((q) => q.dataUpdatedAt).join(",");
  const merged = useMemo(() => {
    const ok = data.map((s, i) => ({ s, it: p.items[i] })).filter((x) => x.s);
    if (ok.length === 0) return null;
    const hosts = new Set(ok.map((x) => x.s!.hostid));
    const ts = [...new Set(ok.flatMap((x) => x.s!.timestamps))].sort((a, b) => a - b);
    const series = ok.map(({ s, it }) => {
      const at = new Map(s!.timestamps.map((t, i) => [t, s!.avg[i]]));
      const name = it.label || s!.name;
      return { label: hosts.size > 1 && !it.label ? `${names.get(s!.hostid) ?? s!.hostid}: ${name}` : name, values: ts.map((t) => at.get(t) ?? null) };
    });
    return { ts, series, units: ok[0].s!.units };
    // key verandert als een van de lijnen nieuwe data heeft.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, p.items, names]);
  const units = merged?.units ?? "";
  const format = useMemo(() => (v: number) => formatZabbix(v, units), [units]);
  const errors = qs.map((q, i) => (q.error ? `${p.items[i].label || `item ${p.items[i].itemid}`}: ${errText(q.error)}` : null)).filter(Boolean);
  const height = bodyHeight[p.h] - 70;
  return (
    <div className="min-w-0">
      {!merged && qs.some((q) => q.isLoading) && <div className="flex items-center justify-center text-xs text-slate-500" style={{ height }}>{tr("common.laden")}</div>}
      {merged && <TimeChart timestamps={merged.ts} series={merged.series} unit={units === "%" ? "percent" : "count"} height={Math.max(height, 90)} format={format} formatKey={units} />}
      {errors.length > 0 && (
        <ul className="mt-1 space-y-0.5 text-xs text-red-600 dark:text-red-400">
          {errors.map((e) => (
            <li key={e}>{e}</li>
          ))}
        </ul>
      )}
      <p className="mt-1 flex justify-end gap-3 text-[11px] text-slate-500">
        {/* Backlog 230: de lijnen als CSV, om verder te bekijken in Excel. */}
        {merged && (
          <button type="button" className="underline hover:text-slate-700 dark:hover:text-slate-300" onClick={() => downloadSeriesCsv(p.title || merged.series[0]?.label || "paneel", merged.ts, merged.series)}>
            CSV
          </button>
        )}
        <span>{rangeLabel[range]}</span>
      </p>
    </div>
  );
}

// csvCell zet een waarde tussen aanhalingstekens en zet een ' voor wat
// Excel als formule zou lezen.
function csvCell(v: string) {
  const safe = /^[=+\-@\t\r]/.test(v) ? "'" + v : v;
  return `"${safe.replace(/"/g, '""')}"`;
}

// seriesCsv: één rij per tijdstip (UTC, RFC 3339), één kolom per lijn, met
// een punt als decimaalteken; een ontbrekende waarde is leeg.
function seriesCsv(ts: number[], series: { label: string; values: (number | null)[] }[]) {
  const head = ["time", ...series.map((s) => s.label)].map(csvCell).join(",");
  const rows = ts.map((t, i) => [new Date(t * 1000).toISOString(), ...series.map((s) => (s.values[i] == null ? "" : String(s.values[i])))].join(","));
  return [head, ...rows].join("\r\n") + "\r\n";
}

function downloadSeriesCsv(title: string, ts: number[], series: { label: string; values: (number | null)[] }[]) {
  saveCsv(title, seriesCsv(ts, series));
}

// downloadCsv: rijen met cellen die al als CSV klaarstaan (tekst via csvCell).
function downloadCsv(title: string, head: string[], rows: string[][]) {
  saveCsv(title, [head.map(csvCell).join(","), ...rows.map((r) => r.join(","))].join("\r\n") + "\r\n");
}

function saveCsv(title: string, body: string) {
  const url = URL.createObjectURL(new Blob([body], { type: "text/csv;charset=utf-8" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = `zabbix-${slugify(title)}.csv`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function ValueBody({ p, it, error, names }: { p: ZabbixPanel; it: ZabbixLatestItem | undefined; error: unknown; names: Map<string, string> }) {
  if (!it) {
    return <p className="text-sm text-slate-500">{error ? errText(error) : tr("c.zabbix.boards.item_niet_gevonden_nog_laden")}</p>;
  }
  const v = numberOf(it);
  const t = tone(v, p);
  const sub = (
    <span className="text-xs text-slate-500">
      {names.get(it.hostid) ?? it.host_name}
      {it.last_clock && ` · ${since(it.last_clock)}`}
    </span>
  );
  if (it.error) return <p className="text-sm text-red-600 dark:text-red-400">{it.error}</p>;
  if (p.type === "gauge" && v != null) {
    return (
      <div className="flex flex-col items-center justify-center gap-1">
        <Meter value={v} max={p.max ?? 100} color={t ? toneColor[t] : "#3b82f6"} label={formatZabbix(v, it.units)} />
        {sub}
      </div>
    );
  }
  return (
    <div className="flex h-full flex-col justify-center">
      <span className={cx("text-4xl font-semibold tabular-nums break-words", t && toneText[t])}>
        {v != null ? formatZabbix(v, it.units) : it.last_value || "—"}
      </span>
      {sub}
    </div>
  );
}

// TableBody toont één key over alle hosts, de hoogste (of laagste) eerst,
// met een balk per host (zoals een bar gauge in Grafana).
function TableBody({ p, names }: { p: ZabbixPanel; names: Map<string, string> }) {
  const key = p.items[0]?.key ?? "";
  const q = useZabbixByKey(key, p.limit ?? 10, p.order === "asc" ? "asc" : "desc");
  if (q.error) return <p className="text-sm text-red-600 dark:text-red-400">{errText(q.error)}</p>;
  if (!q.data) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (q.data.length === 0) return <p className="text-sm text-slate-500">{tr("c.zabbix.boards.geen_host_met_een_getal", { key })}</p>;
  const values = q.data.map((it) => numberOf(it) ?? 0);
  const top = p.max ?? Math.max(...values, 0);
  return (
    <div className="overflow-y-auto" style={{ maxHeight: bodyHeight[p.h] }}>
      <ul className="space-y-1">
        {q.data.map((it, n) => {
          const v = values[n];
          const t = tone(v, p);
          const f = top > 0 ? Math.min(1, Math.max(0, v / top)) : 0;
          return (
            <li key={it.itemid} className="grid grid-cols-[minmax(0,10rem)_1fr_auto] items-center gap-2 text-sm">
              <span className="truncate" title={it.host_name}>
                {names.get(it.hostid) ?? it.host_name}
              </span>
              <span className="h-2 overflow-hidden rounded bg-slate-100 dark:bg-slate-800">
                <span className="block h-full rounded" style={{ width: `${f * 100}%`, background: t ? toneColor[t] : "#3b82f6" }} />
              </span>
              <span className={cx("text-xs tabular-nums", t && toneText[t])}>{formatZabbix(v, it.units)}</span>
            </li>
          );
        })}
      </ul>
      {/* Backlog 242: de tabel als CSV, zoals de grafiek. */}
      <p className="mt-1 text-right text-[11px] text-slate-500">
        <button
          type="button"
          className="underline hover:text-slate-700 dark:hover:text-slate-300"
          onClick={() =>
            downloadCsv(
              p.title || key,
              ["host", "key", "value", "units"],
              q.data!.map((it, n) => [csvCell(names.get(it.hostid) ?? it.host_name), csvCell(key), String(values[n]), csvCell(it.units)]),
            )
          }
        >
          CSV
        </button>
      </p>
    </div>
  );
}

// Meter is een halve boog van 0 tot max.
function Meter({ value, max, color, label }: { value: number; max: number; color: string; label: string }) {
  const c = Math.PI * 34;
  const f = Math.min(1, Math.max(0, value / (max || 1)));
  return (
    <svg viewBox="0 0 80 46" className="w-full max-w-[200px]" role="img" aria-label={label}>
      <path d="M6 40 A34 34 0 0 1 74 40" fill="none" stroke="currentColor" strokeWidth="8" className="text-slate-100 dark:text-slate-800" strokeLinecap="round" />
      <path d="M6 40 A34 34 0 0 1 74 40" fill="none" stroke={color} strokeWidth="8" strokeLinecap="round" strokeDasharray={`${f * c} ${c}`} />
      <text x="40" y="38" textAnchor="middle" className="fill-current text-[10px] font-semibold tabular-nums">
        {label}
      </text>
    </svg>
  );
}

function ProblemsBody({ p, o }: { p: ZabbixPanel; o: ZabbixOverview }) {
  const [now] = useState(() => Date.now());
  const list = o.problems
    .filter((x) => !x.suppressed && x.severity >= p.min_severity && (!p.hostid || x.hosts.some((h) => h.hostid === p.hostid)))
    .sort((a, b) => b.severity - a.severity || b.since.localeCompare(a.since));
  if (list.length === 0) return <p className="text-sm text-emerald-700 dark:text-emerald-400">{tr("c.zabbix.boards.geen_open_problemen_vanaf", { v: severityLabel[p.min_severity]?.toLowerCase() })}</p>;
  return (
    <div className="overflow-y-auto" style={{ maxHeight: bodyHeight[p.h] }}>
      <ul className="-mx-2">
        {list.map((x) => (
          <ProblemRow key={x.eventid} p={x} base={o.frontend_url} now={now} />
        ))}
      </ul>
      {/* Backlog 254: de open problemen als CSV, zoals grafiek en tabel. */}
      <p className="mt-1 text-right text-[11px] text-slate-500">
        <button
          type="button"
          className="underline hover:text-slate-700 dark:hover:text-slate-300"
          onClick={() =>
            downloadCsv(
              p.title || "problemen",
              ["since", "severity", "name", "hosts", "acknowledged", "opdata"],
              list.map((x) => [
                x.since,
                csvCell(severityLabel[x.severity] ?? String(x.severity)),
                csvCell(x.name),
                csvCell(x.hosts.map((h) => h.name).join(", ")),
                String(x.acknowledged),
                csvCell(x.opdata),
              ]),
            )
          }
        >
          CSV
        </button>
      </p>
    </div>
  );
}

// --- bewerken ------------------------------------------------------------------------

function IconButton({ label, onClick, children, disabled }: { label: string; onClick: () => void; children: ReactNode; disabled?: boolean }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      className="rounded px-1.5 py-0.5 text-sm text-slate-500 hover:bg-slate-100 hover:text-slate-900 disabled:opacity-30 dark:hover:bg-slate-800 dark:hover:text-slate-100"
    >
      {children}
    </button>
  );
}

// BoardEditor bewerkt een dashboard: naam, verversen en de panelen. Bewaren
// gaat pas naar de server met de knop.
export function BoardEditor({
  board,
  o,
  onDone,
}: {
  board: ZabbixDashboard | null;
  o: ZabbixOverview;
  onDone: (saved: ZabbixDashboard | null) => void;
}) {
  const [draft, setDraft] = useState<ZabbixDashboardInput>(() => (board ? boardInput(board) : { name: "", description: "", refresh: 60, panels: [] }));
  const [editing, setEditing] = useState<{ i: number | null; p: ZabbixPanel } | null>(null);
  const save = useSaveZabbixBoard();
  const set = (patch: Partial<ZabbixDashboardInput>) => setDraft((d) => ({ ...d, ...patch }));
  const setPanels = (f: (ps: ZabbixPanel[]) => ZabbixPanel[]) => setDraft((d) => ({ ...d, panels: f(d.panels) }));
  const move = (i: number, by: number) =>
    setPanels((ps) => {
      const j = i + by;
      if (j < 0 || j >= ps.length) return ps;
      const n = [...ps];
      [n[i], n[j]] = [n[j], n[i]];
      return n;
    });

  const submit = () =>
    save.mutate(
      { id: board?.id, body: draft },
      {
        onSuccess: (b) => {
          toast(board ? tr("c.zabbix.boards.dashboard_bewaard") : tr("c.zabbix.boards.dashboard_gemaakt"));
          onDone(b);
        },
      },
    );

  return (
    <div className="space-y-4">
      <div className="grid gap-3 rounded-lg border border-slate-200 bg-white p-4 md:grid-cols-[2fr_3fr_1fr] dark:border-slate-800 dark:bg-slate-900">
        <Field label={tr("common.naam")} htmlFor="board-name">
          <Input id="board-name" value={draft.name} maxLength={80} onChange={(e) => set({ name: e.target.value })} placeholder={tr("c.zabbix.boards.placeholder_naam")} />
        </Field>
        <Field label={tr("common.beschrijving")} htmlFor="board-desc">
          <Input id="board-desc" value={draft.description} maxLength={300} onChange={(e) => set({ description: e.target.value })} placeholder={tr("c.zabbix.boards.waarvoor_dient_dit_dashboard")} />
        </Field>
        <Field label={tr("c.zabbix.boards.verversen")} htmlFor="board-refresh">
          <Select id="board-refresh" value={draft.refresh} onChange={(e) => set({ refresh: Number(e.target.value) })}>
            {refreshChoices.map((r) => (
              <option key={r.v} value={r.v}>
                {r.label}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      {save.error && <Alert>{errText(save.error)}</Alert>}
      <div className="flex flex-wrap items-center gap-2">
        <Button onClick={submit} disabled={save.isPending || draft.name.trim() === ""}>
          {save.isPending ? tr("c.zabbix.boards.bewaren") : tr("common.bewaren_2")}
        </Button>
        <Button variant="secondary" onClick={() => onDone(null)} disabled={save.isPending}>
          {tr("common.annuleren")}</Button>
        <Button variant="secondary" onClick={() => setEditing({ i: null, p: emptyPanel() })} disabled={draft.panels.length >= MAX_PANELS}>
          {tr("c.zabbix.boards.paneel_2")}</Button>
        <span className="text-xs text-slate-500">
          {tr("c.zabbix.boards.van_hoogstens_panelen", { count: draft.panels.length, MAX_PANELS })}</span>
      </div>
      {draft.panels.length === 0 ? (
        <button
          type="button"
          onClick={() => setEditing({ i: null, p: emptyPanel() })}
          className="block w-full rounded-lg border border-dashed border-slate-300 p-10 text-center text-sm text-slate-500 hover:border-brand-500 hover:text-brand-700 dark:border-slate-700 dark:hover:text-sky-300"
        >
          {tr("c.zabbix.boards.nog_leeg_voeg_een_eerste")}</button>
      ) : (
        <BoardGrid
          panels={draft.panels}
          o={o}
          controls={(i) => (
            <div className="flex shrink-0 items-center">
              <IconButton label={tr("c.zabbix.boards.naar_voren")} onClick={() => move(i, -1)} disabled={i === 0}>
                ←
              </IconButton>
              <IconButton label={tr("c.zabbix.boards.naar_achter")} onClick={() => move(i, 1)} disabled={i === draft.panels.length - 1}>
                →
              </IconButton>
              <IconButton label={tr("c.zabbix.boards.paneel_bewerken")} onClick={() => setEditing({ i, p: draft.panels[i] })}>
                ✎
              </IconButton>
              <IconButton label={tr("c.zabbix.boards.paneel_kopieren")} onClick={() => setPanels((ps) => (ps.length >= MAX_PANELS ? ps : [...ps.slice(0, i + 1), { ...ps[i], id: "" }, ...ps.slice(i + 1)]))}>
                ⧉
              </IconButton>
              <IconButton label={tr("c.zabbix.boards.paneel_weghalen")} onClick={() => setPanels((ps) => ps.filter((_, j) => j !== i))}>
                ✕
              </IconButton>
            </div>
          )}
        />
      )}
      {editing && (
        <PanelDialog
          initial={editing.p}
          o={o}
          onClose={() => setEditing(null)}
          onSave={(p) => {
            setPanels((ps) => (editing.i == null ? [...ps, p] : ps.map((x, j) => (j === editing.i ? p : x))));
            setEditing(null);
          }}
        />
      )}
    </div>
  );
}

function PanelDialog({ initial, o, onClose, onSave }: { initial: ZabbixPanel; o: ZabbixOverview; onClose: () => void; onSave: (p: ZabbixPanel) => void }) {
  const [p, setP] = useState<ZabbixPanel>(initial);
  const set = (patch: Partial<ZabbixPanel>) => setP((x) => ({ ...x, ...patch }));
  const type = p.type as PanelType;
  const usesItems = type === "graph" || type === "stat" || type === "gauge";
  const tableKey = type === "table" ? (p.items[0]?.key ?? "") : "";
  const maxItems = type === "graph" ? MAX_GRAPH_ITEMS : 1;
  const hosts = useMemo(() => [...o.hosts].sort((a, b) => (a.node?.hostname ?? a.name).localeCompare(b.node?.hostname ?? b.name)), [o.hosts]);
  const problem =
    usesItems && p.items.length === 0
      ? tr("c.zabbix.boards.kies_minstens_een_item")
      : usesItems && p.items.length > maxItems
        ? tr("c.zabbix.boards.hoogstens_item_voor_deze_soort", { maxItems, v: maxItems > 1 ? "s" : "" })
        : type === "gauge" && p.max != null && p.max <= 0
          ? tr("c.zabbix.boards.het_maximum_moet_boven_0")
          : type === "table" && tableKey.trim() === ""
            ? tr("c.zabbix.boards.geef_een_item_key_zoals")
            : null;
  const num = (s: string) => (s.trim() === "" ? null : Number(s.replace(",", ".")));

  return (
    <Modal title={initial.id || initial.items.length || initial.text ? tr("c.zabbix.boards.paneel_bewerken") : tr("c.zabbix.boards.paneel_toevoegen")} onClose={onClose} wide>
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("common.soort")} htmlFor="panel-type">
            <Select
              id="panel-type"
              value={p.type}
              onChange={(e) => {
                const t = e.target.value as PanelType;
                const items = t === "graph" ? p.items : p.items.slice(0, 1);
                set({
                  type: t,
                  items: t === "table" ? items.filter((i) => i.key) : items,
                  ...(t === "table" ? { limit: p.limit ?? 10, order: p.order ?? "desc" } : {}),
                });
              }}
            >
              {(Object.keys(panelTypeLabel) as PanelType[]).map((t) => (
                <option key={t} value={t}>
                  {panelTypeLabel[t]}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("c.zabbix.boards.titel")} htmlFor="panel-title" hint={tr("c.zabbix.boards.leeg_de_naam_van_het")}>
            <Input id="panel-title" value={p.title} maxLength={80} onChange={(e) => set({ title: e.target.value })} />
          </Field>
          <Field label={tr("c.zabbix.boards.breedte")} htmlFor="panel-w" hint={tr("c.zabbix.boards.op_een_gsm_is_elk")}>
            <Select id="panel-w" value={p.w} onChange={(e) => set({ w: Number(e.target.value) })}>
              {[1, 2, 3, 4].map((w) => (
                <option key={w} value={w}>
                  {w === 4 ? tr("c.zabbix.boards.volle_breedte") : tr("c.zabbix.boards.van_4_kolommen", { w })}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("c.zabbix.boards.hoogte")} htmlFor="panel-h">
            <Select id="panel-h" value={p.h} onChange={(e) => set({ h: Number(e.target.value) })}>
              {[1, 2, 3].map((h) => (
                <option key={h} value={h}>
                  {heightLabel[h]}
                </option>
              ))}
            </Select>
          </Field>
        </div>

        {usesItems && <ItemPicker hosts={hosts} items={p.items} max={maxItems} onChange={(items) => set({ items })} />}

        {type === "graph" && (
          <Field label={tr("common.venster")} htmlFor="panel-range">
            <Select id="panel-range" value={p.range || "24h"} onChange={(e) => set({ range: e.target.value })}>
              {(Object.keys(rangeLabel) as ZabbixRange[]).map((r) => (
                <option key={r} value={r}>
                  {tr("c.zabbix.boards.laatste", { v: rangeLabel[r] })}</option>
              ))}
            </Select>
          </Field>
        )}

        {type === "table" && (
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={tr("c.zabbix.boards.item_key")} htmlFor="panel-key" hint={tr("c.zabbix.boards.zoals_system_cpu_util_vm")}>
              <Input id="panel-key" value={tableKey} maxLength={255} onChange={(e) => set({ items: [{ itemid: "", key: e.target.value, label: p.items[0]?.label ?? "" }] })} />
            </Field>
            <Field label={tr("c.zabbix.boards.hoeveel_hosts")} htmlFor="panel-limit">
              <Input id="panel-limit" type="number" min={1} max={50} value={p.limit ?? 10} onChange={(e) => set({ limit: Number(e.target.value) || 10 })} />
            </Field>
            <Field label={tr("c.zabbix.boards.volgorde")} htmlFor="panel-order">
              <Select id="panel-order" value={p.order ?? "desc"} onChange={(e) => set({ order: e.target.value })}>
                <option value="desc">{tr("c.zabbix.boards.hoogste_eerst")}</option>
                <option value="asc">{tr("c.zabbix.boards.laagste_eerst")}</option>
              </Select>
            </Field>
          </div>
        )}

        {(type === "stat" || type === "gauge" || type === "table") && (
          <div className="grid gap-3 sm:grid-cols-3">
            <label className="flex items-center gap-2 text-sm sm:col-span-3">
              <input type="checkbox" checked={!!p.below} onChange={(e) => set({ below: e.target.checked })} />
              {tr("c.zabbix.boards.lager_is_slechter_zoals_vrije")}</label>
            <Field label={tr("c.zabbix.boards.oranje_vanaf")} htmlFor="panel-warn" hint={tr("c.zabbix.boards.leeg_geen_kleur")}>
              <Input id="panel-warn" inputMode="decimal" defaultValue={p.warn ?? ""} onChange={(e) => set({ warn: num(e.target.value) })} />
            </Field>
            <Field label={tr("c.zabbix.boards.rood_vanaf")} htmlFor="panel-crit">
              <Input id="panel-crit" inputMode="decimal" defaultValue={p.crit ?? ""} onChange={(e) => set({ crit: num(e.target.value) })} />
            </Field>
            {(type === "gauge" || type === "table") && (
              <Field label={type === "table" ? tr("c.zabbix.boards.volle_balk") : tr("c.zabbix.boards.volle_meter")} htmlFor="panel-max" hint={type === "table" ? tr("c.zabbix.boards.leeg_de_hoogste_waarde") : tr("c.zabbix.boards.leeg_100_voor_procenten")}>
                <Input id="panel-max" inputMode="decimal" defaultValue={p.max ?? ""} onChange={(e) => set({ max: num(e.target.value) })} />
              </Field>
            )}
          </div>
        )}

        {type === "problems" && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.zabbix.boards.vanaf_ernst")} htmlFor="panel-sev">
              <Select id="panel-sev" value={p.min_severity} onChange={(e) => set({ min_severity: Number(e.target.value) })}>
                {[...severities].reverse().map((s) => (
                  <option key={s} value={s}>
                    {severityLabel[s]}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("common.host")} htmlFor="panel-host">
              <Select id="panel-host" value={p.hostid} onChange={(e) => set({ hostid: e.target.value })}>
                <option value="">{tr("c.zabbix.boards.alle_hosts")}</option>
                <option value={chosenHost}>{tr("c.zabbix.boards.de_host_die_bovenaan_gekozen")}</option>
                {hosts.map((h) => (
                  <option key={h.hostid} value={h.hostid}>
                    {h.node?.hostname ?? h.name}
                  </option>
                ))}
              </Select>
            </Field>
          </div>
        )}

        {type === "text" && (
          <Field label={tr("c.zabbix.boards.tekst")} htmlFor="panel-text" hint={tr("c.zabbix.boards.markdown_vet_lijstjes_links")}>
            <Textarea id="panel-text" rows={6} maxLength={2000} value={p.text} onChange={(e) => set({ text: e.target.value })} />
          </Field>
        )}

        {problem && <p className="text-sm text-amber-700 dark:text-amber-400">{problem}</p>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={() => onSave(p)} disabled={!!problem}>
            {tr("common.klaar")}</Button>
        </div>
      </div>
    </Modal>
  );
}

// ItemPicker kiest numerieke items: eerst de host, dan zoeken in zijn items.
function ItemPicker({
  hosts,
  items,
  max,
  onChange,
}: {
  hosts: ZabbixOverview["hosts"];
  items: ZabbixPanel["items"];
  max: number;
  onChange: (items: ZabbixPanel["items"]) => void;
}) {
  const [hostid, setHostid] = useState("");
  const [q, setQ] = useState("");
  // byKey: bewaar de key, zodat het paneel de host volgt die bovenaan het
  // dashboard gekozen is.
  const [byKey, setByKey] = useState(() => items.some((i) => !!i.key));
  const hi = useZabbixHostItems(hostid || undefined);
  const chosen = useZabbixLatest(items.map((i) => i.itemid));
  const info = new Map((chosen.data ?? []).map((it) => [it.itemid, it]));
  const names = new Map(hosts.map((h) => [h.hostid, h.node?.hostname ?? h.name]));
  const list = (hi.data?.items ?? []).filter((it) => it.numeric && !it.error && (q === "" || `${it.name} ${it.key}`.toLowerCase().includes(q.toLowerCase())));
  const same = (i: ZabbixPanel["items"][number], it: { itemid: string; key: string }) => (i.key ? i.key === it.key : i.itemid === it.itemid);
  const has = (it: { itemid: string; key: string }) => items.some((i) => same(i, it));
  const toggle = (it: { itemid: string; key: string }) => {
    const next = byKey ? { itemid: "", key: it.key, label: "" } : { itemid: it.itemid, label: "" };
    if (has(it)) onChange(items.filter((i) => !same(i, it)));
    else if (max === 1) onChange([next]);
    else if (items.length < max) onChange([...items, next]);
  };

  return (
    <div className="space-y-3">
      <div>
        <span className="mb-1 block text-sm font-medium text-slate-700 dark:text-slate-300">{max === 1 ? tr("c.zabbix.boards.item") : tr("c.zabbix.boards.items_hoogstens", { max })}</span>
        {items.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("c.zabbix.boards.nog_niets_gekozen")}</p>
        ) : (
          <ul className="space-y-1.5">
            {items.map((i, n) => {
              const it = info.get(i.itemid);
              return (
                <li key={i.key || i.itemid} className="flex flex-wrap items-center gap-2 rounded-md bg-slate-50 px-2 py-1.5 text-sm dark:bg-slate-800/60">
                  <span className="min-w-0 flex-1 truncate">
                    {i.key ? (
                      <>
                        <span className="text-slate-500">{tr("c.zabbix.boards.gekozen_host")}{" "}</span>
                        <code className="text-xs">{i.key}</code>
                      </>
                    ) : it ? (
                      <>
                        <span className="text-slate-500">{names.get(it.hostid) ?? it.host_name} · </span>
                        {it.name}
                      </>
                    ) : (
                      <span className="text-slate-500">{tr("c.zabbix.boards.item_2", { itemid: i.itemid })}</span>
                    )}
                  </span>
                  {max > 1 && (
                    <Input
                      aria-label={tr("c.zabbix.boards.eigen_naam_in_de_legende")}
                      placeholder={tr("c.zabbix.boards.eigen_naam_mag_leeg")}
                      value={i.label}
                      maxLength={80}
                      onChange={(e) => onChange(items.map((x, j) => (j === n ? { ...x, label: e.target.value } : x)))}
                      className="!w-48 !py-1"
                    />
                  )}
                  <IconButton label={tr("common.weghalen")} onClick={() => onChange(items.filter((_, j) => j !== n))}>
                    ✕
                  </IconButton>
                </li>
              );
            })}
          </ul>
        )}
      </div>
      <label className="flex items-start gap-2 text-sm">
        <input type="checkbox" className="mt-1" checked={byKey} onChange={(e) => setByKey(e.target.checked)} />
        <span>
          {tr("c.zabbix.boards.volgt_de_host_die_bovenaan")}<span className="block text-xs text-slate-500">{tr("c.zabbix.boards.bewaart_de_key_van_het")}</span>
        </span>
      </label>
      <div className="grid gap-2 sm:grid-cols-2">
        <Select aria-label={tr("common.host")} value={hostid} onChange={(e) => setHostid(e.target.value)}>
          <option value="">{tr("c.zabbix.boards.kies_een_host")}</option>
          {hosts.map((h) => (
            <option key={h.hostid} value={h.hostid}>
              {h.node?.hostname ?? h.name}
            </option>
          ))}
        </Select>
        <Input aria-label={tr("c.zabbix.boards.zoek_een_item")} placeholder={tr("c.zabbix.boards.zoek_op_naam_of_key")} value={q} onChange={(e) => setQ(e.target.value)} disabled={!hostid} />
      </div>
      {hostid && (
        <div className="max-h-60 overflow-y-auto rounded-md border border-slate-200 dark:border-slate-800">
          {hi.isLoading && <p className="p-3 text-sm text-slate-500">{tr("c.zabbix.boards.items_laden")}</p>}
          {hi.error && <p className="p-3 text-sm text-red-600 dark:text-red-400">{errText(hi.error)}</p>}
          {hi.data && list.length === 0 && <p className="p-3 text-sm text-slate-500">{tr("c.zabbix.boards.geen_numerieke_items")}{q && tr("c.zabbix.boards.met_die_naam")}.</p>}
          <ul>
            {list.slice(0, 200).map((it) => (
              <li key={it.itemid}>
                <label className="flex cursor-pointer items-center gap-2 px-3 py-1.5 text-sm hover:bg-slate-50 dark:hover:bg-slate-800/60">
                  <input
                    type={max === 1 ? "radio" : "checkbox"}
                    name="panel-item"
                    checked={has(it)}
                    disabled={!has(it) && max > 1 && items.length >= max}
                    onChange={() => toggle(it)}
                  />
                  <span className="min-w-0 flex-1 truncate">{it.name}</span>
                  <span className="shrink-0 tabular-nums text-xs text-slate-500">{it.last_value !== "" && !Number.isNaN(Number(it.last_value)) ? formatZabbix(Number(it.last_value), it.units) : ""}</span>
                </label>
              </li>
            ))}
          </ul>
          {list.length > 200 && <p className="p-2 text-xs text-slate-500">{tr("c.zabbix.boards.eerste_200_van")}{" "}{nf.format(list.length)}{tr("c.zabbix.boards.zoek_om_te_verfijnen")}</p>}
        </div>
      )}
    </div>
  );
}

// --- beheer: nieuw, import, export, kopie, weg -------------------------------------------------

function slugify(s: string) {
  return (
    s
      .toLowerCase()
      .normalize("NFD")
      .replace(/[̀-ͯ]/g, "")
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "") || "dashboard"
  );
}

export function exportBoard(b: ZabbixDashboard) {
  const body = { clusterforge: "zabbix-dashboard", version: 1, ...boardInput(b) };
  const url = URL.createObjectURL(new Blob([JSON.stringify(body, null, 2)], { type: "application/json" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = `zabbix-dashboard-${slugify(b.name)}.json`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// useBoardActions geeft kopiëren, importeren en weggooien, met meldingen.
export function useBoardActions(onOpen: (id: string | null) => void) {
  const save = useSaveZabbixBoard();
  const del = useDeleteZabbixBoard();
  const create = (body: ZabbixDashboardInput, done: string) =>
    save.mutate({ body }, { onSuccess: (b) => (toast(done), onOpen(b.id)), onError: (e) => toast(errText(e), "error") });
  return {
    busy: save.isPending || del.isPending,
    copy: (b: ZabbixDashboard) => create({ ...boardInput(b), name: `${b.name} (${tr("c.pve.guest.kopie")})`.slice(0, 80) }, tr("c.zabbix.boards.kopie_gemaakt")),
    fromTemplate: (t: BoardTemplate) => create(boardInput(t.board), tr("c.zabbix.boards.dashboard_gemaakt_uit_het_sjabloon")),
    importFile: async (f: File) => {
      let v: unknown;
      try {
        v = JSON.parse(await f.text());
      } catch {
        toast(tr("c.zabbix.boards.dat_is_geen_json_bestand"), "error");
        return;
      }
      create(boardInput(v), tr("c.zabbix.boards.dashboard_geimporteerd"));
    },
    remove: async (b: ZabbixDashboard) => {
      if (!(await askConfirm(tr("c.zabbix.boards.dashboard_weggooien_dat_kan_niet", { name: b.name }), { danger: true, confirmLabel: tr("c.zabbix.boards.weggooien") }))) return;
      del.mutate(b.id, { onSuccess: () => (toast(tr("c.zabbix.boards.dashboard_weggegooid")), onOpen(null)), onError: (e) => toast(errText(e), "error") });
    },
  };
}

// --- sjablonen (Jonas 1/12, punt 2) ------------------------------------------------------

export type BoardTemplate = { key: string; label: string; description: string; board: ZabbixDashboardInput };

const tpl = (type: PanelType, title: string, w: number, h: number, patch: Partial<ZabbixPanel>): ZabbixPanel => ({ ...emptyPanel(type), title, w, h, ...patch });
const k = (key: string, label = "") => ({ itemid: "", key, label });

// boardTemplates zijn kant-en-klare dashboards met de standaard-keys van de
// Zabbix-agent (Linux by Zabbix agent). Een host zonder zo'n item toont dat
// in het paneel; pas ze gerust aan.
export const boardTemplates: BoardTemplate[] = [
  {
    key: "host",
    label: tr("c.zabbix.boards.een_host_in_detail"),
    description: tr("c.zabbix.boards.kies_bovenaan_een_host_cpu"),
    board: {
      name: tr("c.zabbix.boards.host_in_detail"),
      description: tr("c.zabbix.boards.kies_bovenaan_een_host"),
      refresh: 60,
      panels: [
        tpl("gauge", "CPU", 1, 1, { items: [k("system.cpu.util")], warn: 80, crit: 95 }),
        tpl("gauge", tr("common.geheugen"), 1, 1, { items: [k("vm.memory.utilization")], warn: 85, crit: 95 }),
        tpl("gauge", tr("c.zabbix.boards.schijf"), 1, 1, { items: [k("vfs.fs.size[/,pused]")], warn: 80, crit: 90 }),
        tpl("stat", tr("c.zabbix.boards.load_1_min"), 1, 1, { items: [k("system.cpu.load[all,avg1]")] }),
        tpl("graph", tr("c.zabbix.boards.cpu_en_geheugen"), 2, 2, { items: [k("system.cpu.util", "CPU"), k("vm.memory.utilization", tr("common.geheugen"))], range: "24h" }),
        tpl("graph", tr("c.zabbix.boards.load"), 2, 2, { items: [k("system.cpu.load[all,avg1]", "1 min"), k("system.cpu.load[all,avg5]", "5 min"), k("system.cpu.load[all,avg15]", "15 min")], range: "24h" }),
        tpl("graph", tr("c.zabbix.boards.schijfgebruik"), 2, 2, { items: [k("vfs.fs.size[/,pused]", "/")], range: "7d" }),
        tpl("problems", tr("common.open_problemen"), 2, 2, { min_severity: 2, hostid: chosenHost }),
      ],
    },
  },
  {
    key: "fleet",
    label: tr("c.zabbix.boards.alle_hosts_naast_elkaar"),
    description: tr("c.zabbix.boards.per_key_de_zwaarste_hosts"),
    board: {
      name: tr("c.zabbix.boards.alle_hosts"),
      description: tr("c.zabbix.boards.de_zwaarste_hosts_per_maat"),
      refresh: 60,
      panels: [
        tpl("table", "CPU", 2, 2, { items: [k("system.cpu.util")], warn: 80, crit: 95, limit: 10, order: "desc" }),
        tpl("table", tr("common.geheugen"), 2, 2, { items: [k("vm.memory.utilization")], warn: 85, crit: 95, limit: 10, order: "desc" }),
        tpl("table", tr("c.zabbix.boards.schijf_vol"), 2, 2, { items: [k("vfs.fs.size[/,pused]")], warn: 80, crit: 90, limit: 10, order: "desc", max: 100 }),
        tpl("table", tr("c.zabbix.boards.load_1_min"), 2, 2, { items: [k("system.cpu.load[all,avg1]")], limit: 10, order: "desc" }),
        tpl("problems", tr("c.zabbix.boards.open_problemen_vanaf_gemiddeld"), 4, 2, { min_severity: 3 }),
      ],
    },
  },
];
