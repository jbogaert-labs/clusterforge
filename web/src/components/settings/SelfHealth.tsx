"use client";

import { useQuery } from "@tanstack/react-query";
import { Badge } from "@/components/ui";
import { api } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { tr } from "@/lib/tr";

type Health = components["schemas"]["Health"];
type Part = "ok" | "unreachable" | "off";

// Backlog 94: bovenaan "ClusterForge zelf" in één regel of de database,
// VictoriaMetrics en NATS antwoorden, uit /api/v1/health.
export function SelfHealth() {
  const q = useQuery({
    queryKey: ["health", "self"],
    queryFn: async () => {
      const r = await api.GET("/health");
      // Bij 503 (database plat) zit de toestand in het foutantwoord.
      return r.data ?? (r.error as unknown as Health | undefined) ?? null;
    },
    refetchInterval: 30_000,
  });
  const h = q.data;
  if (!h) return null;
  const parts: [string, Part, string][] = [
    [tr("common.database"), h.database, tr("c.settings.selfhealth.postgresql_zonder_werkt_clusterforge_nie")],
    [
      "VictoriaMetrics",
      h.metrics,
      tr("c.settings.selfhealth.grafieken_en_trends_zonder_werkt"),
    ],
    [
      "NATS",
      h.nats,
      tr("c.settings.selfhealth.verbinding_met_de_agents_op"),
    ],
  ];
  return (
    <div
      className="flex flex-wrap items-center gap-2"
      aria-label={tr("c.settings.selfhealth.gezondheid_van_de_server")}
    >
      <span className="text-slate-500">{tr("c.settings.selfhealth.gezondheid")}</span>
      {parts.map(([label, v, hint]) => (
        <span key={label} title={hint}>
          <Badge tone={v === "ok" ? "green" : v === "off" ? "slate" : "red"}>
            {label}{" "}
            {v === "ok" ? tr("c.settings.selfhealth.werkt") : v === "off" ? tr("common.uit") : tr("c.settings.selfhealth.onbereikbaar")}
          </Badge>
        </span>
      ))}
    </div>
  );
}
