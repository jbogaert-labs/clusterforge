"use client";

import { useState } from "react";
import { MetricsView } from "@/components/charts/MetricsPanels";
import type { MetricsRange } from "@/lib/inventory";
import { kubectl, nsFlag, useKubeMetrics, type KubeMetricsScope } from "@/lib/kube";
import { Learn } from "./Kube";
import { tr } from "@/lib/tr";

// KubeMetrics toont CPU en geheugen uit metrics-server: per namespace voor
// het cluster, per pod voor een app of één pod. ClusterForge leest ze elke
// minuut en bewaart ze in VictoriaMetrics, dus ook van gisteren.
export function KubeMetrics({ clusterId, scope, title }: { clusterId: string; scope: KubeMetricsScope; title: string }) {
  const [range, setRange] = useState<MetricsRange>("1h");
  const q = useKubeMetrics(clusterId, scope, range);
  const top = scope.namespace
    ? kubectl(`top pods ${nsFlag(scope.namespace)}${scope.pod ? ` ${scope.pod}` : ""}`)
    : kubectl("top pods -A");
  return (
    <div className="space-y-3">
      <MetricsView
        q={q}
        range={range}
        onRange={setRange}
        title={title}
        empty={tr("c.kube.kubemetrics.nog_geen_metingen_clusterforge_leest")}
      />
      <Learn title={tr("c.kube.kubemetrics.wat_zie_je_hier")} commands={[top]}>
        <p>
          {tr("c.kube.kubemetrics.cpu_staat_in_millicores_1000")}{" "}<code>kubectl top</code> {" "}{tr("c.kube.kubemetrics.toont_alleen_het_moment_zelf")}</p>
      </Learn>
    </div>
  );
}
