"use client";

import { useMemo, useState } from "react";
import { TimeChart } from "@/components/charts/TimeChart";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { useMonGraph, type MonGraphRange } from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// ItemGraph shows one item of a host over a range (step 13 of the
// monitoring plan): the values up to 7 days, hourly trends beyond, with
// the changes ClusterForge made (blue) and the problems of the host (red)
// as markers.

const ranges: MonGraphRange[] = [
  "1h",
  "6h",
  "1d",
  "7d",
  "30d",
  "90d",
  "1y",
  "2y",
];
const fullFmt = new Intl.DateTimeFormat(fmtLocale(), {
  dateStyle: "short",
  timeStyle: "short",
});

export function ItemGraph({
  host,
  hostName,
  itemKey,
  units,
  onClose,
}: {
  host: string;
  hostName: string;
  itemKey: string;
  units?: string;
  onClose: () => void;
}) {
  const [range, setRange] = useState<MonGraphRange>("1d");
  const q = useMonGraph(host, itemKey, range);
  const g = q.data;
  const chart = useMemo(() => {
    if (!g) return null;
    // Align min and max on the timestamps of the values.
    const ts = g.points.map((p) => p.t);
    const byT = (pts: { t: number; v: number }[]) => {
      const m = new Map(pts.map((p) => [p.t, p.v]));
      return ts.map((t) => m.get(t) ?? null);
    };
    const series = [
      {
        label: tr("p.monitor.graph_value"),
        values: g.points.map((p) => p.v) as (number | null)[],
      },
    ];
    if (g.min.length > 0)
      series.push({ label: tr("p.monitor.graph_min"), values: byT(g.min) });
    if (g.max.length > 0)
      series.push({ label: tr("p.monitor.graph_max"), values: byT(g.max) });
    const markers = g.markers.map((m) => ({
      at: Math.floor(new Date(m.at).getTime() / 1000),
      color: m.kind === "problem" ? "#dc2626" : "#2563eb",
    }));
    return { ts, series, markers };
  }, [g]);
  const fmt = (v: number) =>
    `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: Math.abs(v) < 10 ? 2 : 1 })}${units ? ` ${units}` : ""}`;
  return (
    <Modal title={`${hostName}: ${itemKey}`} onClose={onClose} wide>
      <div
        className="mb-3 flex flex-wrap gap-1"
        role="group"
        aria-label={tr("p.monitor.graph_range")}
      >
        {ranges.map((r) => (
          <button
            key={r}
            type="button"
            onClick={() => setRange(r)}
            aria-pressed={r === range}
            className={`rounded px-2 py-1 text-xs font-medium ${
              r === range
                ? "bg-blue-600 text-white"
                : "bg-slate-100 text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
            }`}
          >
            {r}
          </button>
        ))}
      </div>
      <QueryState q={q}>
        {g && chart && (
          <>
            {g.points.length === 0 ? (
              <Empty>{tr("p.monitor.graph_empty")}</Empty>
            ) : (
              <TimeChart
                timestamps={chart.ts}
                series={chart.series}
                unit="count"
                height={260}
                markers={chart.markers}
                format={fmt}
                formatKey={units ?? ""}
              />
            )}
            <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
              {g.source === "trends"
                ? tr("p.monitor.graph_source_trends")
                : tr("p.monitor.graph_source_raw")}{" "}
              {tr("p.monitor.graph_markers_hint")}
            </p>
            {g.markers.length > 0 && (
              <ul className="mt-3 max-h-48 space-y-1 overflow-y-auto text-sm">
                {g.markers.map((m, i) => (
                  <li key={`${m.at}-${i}`} className="flex gap-2">
                    <span
                      className={`mt-1.5 inline-block h-2 w-2 shrink-0 rounded-full ${
                        m.kind === "problem" ? "bg-red-600" : "bg-blue-600"
                      }`}
                      aria-hidden
                    />
                    <span className="shrink-0 text-slate-500 dark:text-slate-400">
                      {fullFmt.format(new Date(m.at))}
                    </span>
                    <span>{m.label}</span>
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </QueryState>
    </Modal>
  );
}
