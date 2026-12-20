"use client";

import { Card } from "@/components/ui";
import { useMetrics, type MetricPanel } from "@/lib/inventory";
import { formatValue, seriesStats } from "./TimeChart";
import { tr } from "@/lib/tr";

// MiniMetrics shows small charts of the last hour at the top of the node
// page (review 20/12): CPU, memory, disk and network at a glance, without
// scrolling to the full charts. It uses the same query as MetricsPanels
// (range 1h), so it does not fetch twice.
const wanted = ["cpu", "memory", "disk", "network"];

export function MiniMetrics({ nodeId }: { nodeId: string }) {
  const q = useMetrics("node", nodeId, "1h");
  const panels = (q.data?.panels ?? []).filter((p) => wanted.includes(p.id));
  if (panels.length === 0) return null;
  return (
    <Card title={tr("c.charts.minimetrics.afgelopen_uur")}>
      <div className="grid grid-cols-2 gap-3">
        {panels.map((p) => (
          <Mini key={p.id} panel={p} />
        ))}
      </div>
    </Card>
  );
}

function Mini({ panel }: { panel: MetricPanel }) {
  // With several lines (disks, rx/tx) the one with the highest last value
  // is the one worth showing.
  let best: { values: (number | null)[]; label: string; last: number; min: number; max: number } | null = null;
  for (const s of panel.series) {
    const st = seriesStats(s.values);
    if (st && (!best || st.last > best.last)) best = { values: s.values, label: s.label, ...st };
  }
  const fv = (v: number) => formatValue(v, panel.unit);
  return (
    <div className="min-w-0 rounded-md border border-slate-200 p-2 dark:border-slate-700">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="truncate text-slate-600 dark:text-slate-300" title={best?.label || undefined}>
          {panel.title}
        </span>
        <span className="font-semibold tabular-nums">{best ? fv(best.last) : "–"}</span>
      </div>
      {best ? (
        <>
          <Sparkline values={best.values} percent={panel.unit === "percent"} />
          <div className="text-[11px] text-slate-600 tabular-nums dark:text-slate-400">
            {tr("c.charts.minimetrics.min_max", { min: fv(best.min), max: fv(best.max) })}
          </div>
        </>
      ) : (
        <div className="py-3 text-center text-[11px] text-slate-600 dark:text-slate-400">{tr("c.charts.minimetrics.geen_metingen")}</div>
      )}
    </div>
  );
}

// Sparkline draws one line without axes; gaps stay gaps.
function Sparkline({ values, percent }: { values: (number | null)[]; percent: boolean }) {
  const w = 120;
  const h = 32;
  const nums = values.filter((v): v is number => v != null);
  const top = percent ? 100 : Math.max(...nums, 0) * 1.1 || 1;
  const step = values.length > 1 ? w / (values.length - 1) : w;
  let d = "";
  let pen = false;
  values.forEach((v, i) => {
    if (v == null) {
      pen = false;
      return;
    }
    const x = (i * step).toFixed(1);
    const y = (h - (Math.min(v, top) / top) * h).toFixed(1);
    d += `${pen ? "L" : "M"}${x},${y}`;
    pen = true;
  });
  return (
    <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className="mt-1 h-8 w-full" aria-hidden="true">
      <path d={d} fill="none" stroke="#2563eb" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
