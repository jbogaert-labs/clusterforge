"use client";

import { useEffect, useMemo, useRef } from "react";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";
import { formatBytes } from "@/components/inventory/bits";
import type { MetricPanel } from "@/lib/inventory";
import { formatCPU } from "@/lib/kube";
import { isDarkNow } from "@/lib/theme";
import { tr, fmtLocale } from "@/lib/tr";

type Unit = MetricPanel["unit"];
type Series = MetricPanel["series"][number];

const palette = [
  "#2563eb",
  "#16a34a",
  "#d97706",
  "#dc2626",
  "#7c3aed",
  "#0891b2",
  "#db2777",
  "#65a30d",
  "#475569",
  "#ea580c",
];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  hour: "2-digit",
  minute: "2-digit",
});
const dayFmt = new Intl.DateTimeFormat(fmtLocale(), {
  day: "numeric",
  month: "short",
});
const fullFmt = new Intl.DateTimeFormat(fmtLocale(), {
  dateStyle: "short",
  timeStyle: "short",
});

// timeTicks maakt de labels van de tijdas: uren binnen een dag, anders de
// datum, met de datum erbij waar een nieuwe dag begint.
function timeTicks(_u: uPlot, splits: number[]) {
  if (splits.length === 0) return [];
  const span = splits[splits.length - 1] - splits[0];
  let prevDay = "";
  return splits.map((ts) => {
    const d = new Date(ts * 1000);
    const day = dayFmt.format(d);
    if (span > 2 * 86400) return day;
    const label =
      day !== prevDay && prevDay !== ""
        ? `${timeFmt.format(d)}\n${day}`
        : timeFmt.format(d);
    prevDay = day;
    return label;
  });
}

// seriesStats gives the last, lowest and highest measured value of a line,
// or null when it has no measurements.
export function seriesStats(values: readonly (number | null | undefined)[]) {
  let last: number | null = null;
  let min = Infinity;
  let max = -Infinity;
  for (const v of values) {
    if (v == null || Number.isNaN(v)) continue;
    last = v;
    if (v < min) min = v;
    if (v > max) max = v;
  }
  return last === null ? null : { last, min, max };
}

export function formatValue(v: number, unit: Unit) {
  switch (unit) {
    case "percent":
      return `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: v < 10 ? 1 : 0 })} %`;
    case "bytes_per_second":
      return `${formatBytes(v)}/s`;
    case "celsius":
      return `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: 0 })} °C`;
    case "millicores":
      return formatCPU(v);
    case "bytes":
      return formatBytes(v);
    case "per_second":
      return `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: v < 10 ? 1 : 0 })}/s`;
    case "seconds":
      return `${v.toLocaleString(fmtLocale(), { maximumFractionDigits: v < 10 ? 1 : 0 })} s`;
    case "count":
      return v.toLocaleString(fmtLocale(), {
        maximumFractionDigits: v < 10 ? 1 : 0,
      });
    default:
      return v.toLocaleString(fmtLocale(), { maximumFractionDigits: 2 });
  }
}

function isDark() {
  return isDarkNow();
}

// TimeChart tekent lijnen op een gedeelde tijdas met uPlot. De grafiek wordt
// alleen opnieuw opgebouwd als de lijnen veranderen; de data komt erin met
// setData, zodat verversen de muispositie niet kwijtraakt. marker is een
// tijdstip in seconden dat als rode stippellijn verschijnt, zoals het eerste
// symptoom van een incident. markers zijn meer tijdstippen, elk met een
// eigen kleur (bv. wijzigingen en problemen bij een monitoringgrafiek).
export function TimeChart({
  timestamps,
  series,
  unit,
  height = 180,
  marker,
  markers,
  format,
  formatKey = "",
}: {
  timestamps: number[];
  series: Series[];
  unit: Unit;
  height?: number;
  marker?: number;
  markers?: { at: number; color: string }[];
  // format vervangt de opmaak van unit (bv. de eenheden van Zabbix);
  // formatKey verandert als format iets anders doet.
  format?: (v: number) => string;
  formatKey?: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const fmtRef = useRef(format);
  useEffect(() => {
    fmtRef.current = format;
  }, [format]);
  const shape = `${unit}|${formatKey}|${series.map((s) => s.label).join("|")}`;
  const marks = useMemo(
    () => [
      ...(marker === undefined ? [] : [{ at: marker, color: "#dc2626" }]),
      ...(markers ?? []),
    ],
    [marker, markers],
  );
  const markKey = marks.map((m) => `${m.at}:${m.color}`).join(",");
  const data = useMemo<uPlot.AlignedData>(
    () => [timestamps, ...series.map((s) => s.values)],
    [timestamps, series],
  );

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const dark = isDark();
    const axis = {
      stroke: dark ? "#94a3b8" : "#64748b",
      grid: { stroke: dark ? "#1e293b" : "#e2e8f0", width: 1 },
      ticks: { stroke: dark ? "#1e293b" : "#e2e8f0", width: 1 },
    };
    const labels = shape.split("|").slice(2);
    const fv = (v: number) =>
      fmtRef.current ? fmtRef.current(v) : formatValue(v, unit);
    const opts: uPlot.Options = {
      width: el.clientWidth,
      height,
      cursor: { drag: { x: false, y: false } },
      legend: { live: true },
      scales: {
        y:
          unit === "percent"
            ? { range: [0, 100] }
            : {
                range: (_u, min, max) => [
                  min < 0 ? min * 1.1 : 0,
                  max > 0 ? max * 1.1 : 1,
                ],
              },
      },
      series: [
        {
          label: tr("c.charts.timechart.tijd"),
          value: (_u, v) =>
            v == null ? "" : fullFmt.format(new Date(v * 1000)),
        },
        ...labels.map((label, i) => ({
          label,
          stroke: palette[i % palette.length],
          width: 1.5,
          // Review 20/12: without the cursor on the chart the legend showed
          // only "–"; it now shows last, min and max of the period.
          value: (u: uPlot, v: number | null, si: number, idx: number | null) => {
            if (idx != null) return v == null ? "–" : fv(v);
            const st = seriesStats((u.data[si] ?? []) as (number | null)[]);
            return st === null
              ? "–"
              : tr("c.charts.timechart.laatst_min_max", { last: fv(st.last), min: fv(st.min), max: fv(st.max) });
          },
        })),
      ],
      axes: [
        { ...axis, values: timeTicks },
        { ...axis, size: 70, values: (_u, vals) => vals.map((v) => fv(v)) },
      ],
      hooks:
        marks.length === 0
          ? {}
          : {
              draw: [
                (u: uPlot) => {
                  const ctx = u.ctx;
                  ctx.save();
                  ctx.lineWidth = 1.5 * devicePixelRatio;
                  ctx.setLineDash([4 * devicePixelRatio, 3 * devicePixelRatio]);
                  for (const m of marks) {
                    const x = Math.round(u.valToPos(m.at, "x", true));
                    if (x < u.bbox.left || x > u.bbox.left + u.bbox.width)
                      continue;
                    ctx.strokeStyle = m.color;
                    ctx.beginPath();
                    ctx.moveTo(x, u.bbox.top);
                    ctx.lineTo(x, u.bbox.top + u.bbox.height);
                    ctx.stroke();
                  }
                  ctx.restore();
                },
              ],
            },
    };
    const u = new uPlot(opts, [[], ...labels.map(() => [])], el);
    plot.current = u;
    const ro = new ResizeObserver(() =>
      u.setSize({ width: el.clientWidth, height }),
    );
    ro.observe(el);
    return () => {
      ro.disconnect();
      u.destroy();
      plot.current = null;
    };
    // marks is read through markKey: a new array with the same marks
    // does not rebuild the chart.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape, unit, height, markKey]);

  useEffect(() => {
    plot.current?.setData(data);
  }, [data, shape]);

  return <div ref={ref} className="cf-chart w-full" />;
}
