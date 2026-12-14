"use client";

import Link from "next/link";
import { Alert } from "@/components/ui";
import { useNotifyNoise } from "@/lib/notify";
import { tr } from "@/lib/tr";

// Backlog 245: een gedempt cluster laat het op zijn pagina zien, zodat de
// stilte niet vergeten wordt. Zonder meldingen (404) of zonder demping:
// niets.
export function ClusterMutedBanner({ clusterId }: { clusterId: string }) {
  const q = useNotifyNoise(1);
  const m = q.data?.muted.find((x) => x.event === `cluster:${clusterId}`);
  if (!m) return null;
  const until = m.until
    ? tr("c.notify.clustermuted.tot", { v: new Date(m.until).toLocaleString("nl-BE", { dateStyle: "short", timeStyle: "short" }) })
    : tr("c.notify.clustermuted.voor_altijd");
  return (
    <Alert kind="info">
      {tr("c.notify.clustermuted.meldingen_over_dit_cluster_zijn", { until })}{m.since
        ? ` (sinds ${new Date(m.since).toLocaleDateString("nl-BE")})`
        : ""}
      {tr("c.notify.clustermuted.kritieke_komen_toch_door")}{" "}
      <Link href="/instellingen#meldingen" className="underline">
        {tr("common.weer_aanzetten")}</Link>
    </Alert>
  );
}
