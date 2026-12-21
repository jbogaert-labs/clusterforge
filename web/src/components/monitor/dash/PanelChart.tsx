"use client";

import { useEffect, useMemo, useRef } from "react";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";
import { formatUnits } from "@/lib/dashboards";
import type { MonDashAnnotation, MonThreshold } from "@/lib/monitor";
import { isDarkNow } from "@/lib/theme";
import { fmtLocale, tr } from "@/lib/tr";

// PanelChart draws the time series of a dashboard panel with uPlot: lines,
// areas, bars or points, stacked or not, with threshold lines, annotations
// (a dashed line for a ClusterForge change, a band for a problem) and
// dragging over the chart to zoom in.

export type ChartLine = { label: string; color: string; values: (number | null)[] };

const fullFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { hour: "2-digit", minute: "2-digit" });
const dayFmt = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "short" });

function ticks(_u: uPlot, splits: number[]) {
  if (splits.length === 0) return [];
  const span = splits[splits.length - 1] - splits[0];
  return splits.map((ts) => (span > 2 * 86400 ? dayFmt : timeFmt).format(new Date(ts * 1000)));
}

function withAlpha(hex: string, a: number) {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${a})`;
}

// stackLines adds every line onto the ones before it; gaps count as 0.
function stackLines(lines: ChartLine[]): ChartLine[] {
  const acc: number[] = [];
  return lines.map((l) => ({
    ...l,
    values: l.values.map((v, i) => {
      acc[i] = (acc[i] ?? 0) + (v ?? 0);
      return v === null ? null : acc[i];
    }),
  }));
}

export function PanelChart({
  ts,
  lines,
  units,
  draw,
  stack,
  thresholds,
  annotations,
  min,
  max,
  decimals,
  legend,
  height,
  onZoom,
}: {
  ts: number[];
  lines: ChartLine[];
  units: string;
  draw: string;
  stack: boolean;
  thresholds?: MonThreshold[];
  annotations?: MonDashAnnotation[];
  min?: number;
  max?: number;
  decimals?: number;
  legend: string;
  height: number;
  onZoom?: (fromMs: number, toMs: number) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const zoomRef = useRef(onZoom);
  useEffect(() => {
    zoomRef.current = onZoom;
  }, [onZoom]);
  const shown = useMemo(() => (stack ? stackLines(lines) : lines), [lines, stack]);
  const shape = JSON.stringify([
    lines.map((l) => [l.label, l.color]),
    units,
    draw,
    stack,
    thresholds,
    min,
    max,
    decimals,
    legend,
    height,
    (annotations ?? []).map((a) => [a.at, a.end, a.kind]),
  ]);
  const data = useMemo<uPlot.AlignedData>(() => [ts, ...shown.map((l) => l.values)], [ts, shown]);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const dark = isDarkNow();
    const axis = {
      stroke: dark ? "#94a3b8" : "#64748b",
      grid: { stroke: dark ? "#1e293b" : "#e2e8f0", width: 1 },
      ticks: { stroke: dark ? "#1e293b" : "#e2e8f0", width: 1 },
    };
    const fv = (v: number) => formatUnits(v, units, decimals);
    const paths =
      draw === "bars"
        ? uPlot.paths.bars?.({ size: [0.8, 40] })
        : draw === "points"
          ? () => null
          : undefined;
    const marks = annotations ?? [];
    const legendOn = legend !== "off";
    const opts: uPlot.Options = {
      width: el.clientWidth,
      height: Math.max(80, height - (legendOn ? 28 + Math.min(lines.length, 6) * 4 : 0)),
      cursor: { drag: { x: !!zoomRef.current, y: false } },
      legend: { show: legendOn, live: true },
      select: { show: true, left: 0, top: 0, width: 0, height: 0 },
      scales: {
        y: {
          range: (_u, lo, hi) => [
            min ?? (lo < 0 ? lo * 1.1 : 0),
            max ?? (units === "%" && hi <= 100 ? 100 : hi > 0 ? hi * 1.1 : 1),
          ],
        },
      },
      series: [
        { label: tr("c.charts.timechart.tijd"), value: (_u, v) => (v == null ? "" : fullFmt.format(new Date(v * 1000))) },
        ...lines.map((l, i) => ({
          label: l.label,
          stroke: l.color,
          width: draw === "bars" ? 0 : 1.5,
          fill: draw === "area" || draw === "bars" || stack ? withAlpha(l.color, draw === "bars" ? 0.8 : 0.18) : undefined,
          paths,
          points: { show: draw === "points" ? true : undefined, size: draw === "points" ? 4 : undefined, fill: l.color },
          // Stacked: the legend shows the line's own value, not the sum.
          value: (_u: uPlot, v: number | null, _si: number, idx: number | null) => {
            if (idx == null) return "";
            const own = stack ? lines[i].values[idx] : v;
            return own == null ? "–" : fv(own);
          },
        })),
      ],
      axes: [
        { ...axis, values: ticks },
        { ...axis, size: 72, values: (_u, vals) => vals.map((v) => fv(v)) },
      ],
      hooks: {
        setSelect: [
          (u: uPlot) => {
            if (u.select.width < 5 || !zoomRef.current) return;
            const a = u.posToVal(u.select.left, "x");
            const b = u.posToVal(u.select.left + u.select.width, "x");
            u.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false);
            zoomRef.current(a * 1000, b * 1000);
          },
        ],
        draw: [
          (u: uPlot) => {
            const ctx = u.ctx;
            const { left, top, width, height: h } = u.bbox;
            ctx.save();
            for (const t of thresholds ?? []) {
              const y = Math.round(u.valToPos(t.value, "y", true));
              if (y < top || y > top + h) continue;
              ctx.strokeStyle = t.color;
              ctx.lineWidth = devicePixelRatio;
              ctx.setLineDash([6 * devicePixelRatio, 4 * devicePixelRatio]);
              ctx.beginPath();
              ctx.moveTo(left, y);
              ctx.lineTo(left + width, y);
              ctx.stroke();
            }
            for (const m of marks) {
              const at = new Date(m.at).getTime() / 1000;
              const x = Math.round(u.valToPos(at, "x", true));
              const color = m.kind === "problem" ? "#dc2626" : "#2563eb";
              if (m.kind === "problem") {
                const end = m.end ? new Date(m.end).getTime() / 1000 : (u.scales.x.max ?? at);
                const x2 = Math.round(u.valToPos(end, "x", true));
                const a = Math.max(left, x);
                const b = Math.min(left + width, x2);
                if (b > a) {
                  ctx.fillStyle = withAlpha(color, 0.07);
                  ctx.fillRect(a, top, b - a, h);
                }
              }
              if (x < left || x > left + width) continue;
              ctx.strokeStyle = color;
              ctx.lineWidth = 1.5 * devicePixelRatio;
              ctx.setLineDash([4 * devicePixelRatio, 3 * devicePixelRatio]);
              ctx.beginPath();
              ctx.moveTo(x, top);
              ctx.lineTo(x, top + h);
              ctx.stroke();
            }
            ctx.restore();
          },
        ],
      },
    };
    const u = new uPlot(opts, [[], ...lines.map(() => [])], el);
    plot.current = u;
    // The annotations as titles on hover: uPlot has no tooltip of its own.
    const over = el.querySelector(".u-over") as HTMLElement | null;
    const onMove = (e: MouseEvent) => {
      if (!over) return;
      const rect = over.getBoundingClientRect();
      const x = e.clientX - rect.left;
      const near = marks.filter((m) => Math.abs(u.valToPos(new Date(m.at).getTime() / 1000, "x") - x) < 4);
      over.title = near.map((m) => `${fullFmt.format(new Date(m.at))} ${m.host ? `${m.host}: ` : ""}${m.label}`).join("\n");
    };
    over?.addEventListener("mousemove", onMove);
    const ro = new ResizeObserver(() => u.setSize({ width: el.clientWidth, height: opts.height }));
    ro.observe(el);
    return () => {
      over?.removeEventListener("mousemove", onMove);
      ro.disconnect();
      u.destroy();
      plot.current = null;
    };
    // The chart is rebuilt only when its shape changes (shape holds the
    // props); new data goes in through setData below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape]);

  useEffect(() => {
    plot.current?.setData(data);
  }, [data, shape]);

  return <div ref={ref} className="cf-chart w-full" />;
}
