"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import { useState } from "react";
import { Alert, Card, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { metricsRanges, useMetrics, type Metrics, type MetricsRange } from "@/lib/inventory";
import { TileButton, TileReset } from "@/components/Tiles";
import { TimeChart } from "./TimeChart";
import { tr } from "@/lib/tr";

// MetricsPanels toont de grafieken van een node of cluster, met een keuze van
// de periode.
export function MetricsPanels({ kind, id, actions }: { kind: "node" | "cluster"; id: string; actions?: React.ReactNode }) {
  const [range, setRange] = useState<MetricsRange>("1h");
  const q = useMetrics(kind, id, range);
  return <MetricsView q={q} range={range} onRange={setRange} actions={actions} />;
}

// MetricsView toont grafieken die al opgehaald worden, met de keuze van de
// periode; empty staat in een grafiek zonder punten.
export function MetricsView({
  q,
  range,
  onRange,
  title = tr("c.charts.metricspanels.grafieken"),
  actions,
  empty = tr("c.charts.metricspanels.nog_geen_gegevens_in_deze"),
}: {
  q: UseQueryResult<Metrics>;
  range: MetricsRange;
  onRange: (r: MetricsRange) => void;
  title?: string;
  actions?: React.ReactNode;
  empty?: React.ReactNode;
}) {
  const disabled = q.error instanceof ApiError && q.error.code === "metrics_disabled";

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-lg font-semibold">{title}</h2>
        <div className="flex items-center gap-3">
          {actions}
          {!disabled && (
            <div className="inline-flex rounded-md border border-slate-200 p-0.5 dark:border-slate-700" role="group" aria-label={tr("common.periode")}>
              {metricsRanges.map((r) => (
                <button
                  key={r.value}
                  type="button"
                  onClick={() => onRange(r.value)}
                  aria-pressed={range === r.value}
                  className={cx(
                    "rounded px-2.5 py-1 text-xs font-medium",
                    range === r.value
                      ? "bg-slate-900 text-white dark:bg-slate-100 dark:text-slate-900"
                      : "text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800",
                  )}
                >
                  {r.label}
                </button>
              ))}
            </div>
          )}
          <TileButton />
        </div>
      </div>
      {disabled && (
        <Alert kind="info">
          {tr("c.charts.metricspanels.grafieken_staan_uit_omdat_er")}{" "}<code>CF_VICTORIAMETRICS_URL</code> {" "}{tr("c.charts.metricspanels.in_de_configuratie_van_de")}</Alert>
      )}
      {q.isError && !disabled && <Alert>{q.error instanceof Error ? q.error.message : tr("c.charts.metricspanels.grafieken_laden_mislukt")}</Alert>}
      {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {q.data && (
        <TileReset>
        <div className="grid gap-4 lg:grid-cols-2">
          {q.data.panels
            .filter((p) => p.series.length > 0 || p.id !== "temperature")
            .map((p) => (
              <Card key={p.id} title={p.title}>
                {p.series.some((s) => s.values.some((v) => v !== null)) ? (
                  <TimeChart timestamps={q.data.timestamps} series={p.series} unit={p.unit} />
                ) : (
                  <p className="py-8 text-center text-sm text-slate-500">{empty}</p>
                )}
              </Card>
            ))}
        </div>
        </TileReset>
      )}
    </section>
  );
}
