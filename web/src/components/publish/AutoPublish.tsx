"use client";

import Link from "next/link";
import { useState } from "react";
import { Alert, Badge, Button, Card, Select } from "@/components/ui";
import { usePublishAuto, useRetryAuto, useSaveAutoRule, type AutoItem, type PublishOverview } from "@/lib/publish";
import { tr } from "@/lib/tr";

const stateText: Record<AutoItem["state"], [string, "slate" | "green" | "amber" | "red" | "blue"]> = {
  publishing: [tr("c.publish.autopublish.bezig"), "blue"],
  published: ["gepubliceerd", "green"],
  failed: [tr("common.mislukt"), "red"],
  removing: ["opruimen", "amber"],
  removed: ["opgeruimd", "slate"],
};

// AutoPublish is het blok "Automatisch publiceren" (fase 48): per cluster
// aanzetten; elke 5 minuten publiceert ClusterForge één nieuwe webdienst met
// de gewone taak (kopie, controles, terugdraaien) en ruimt hij op bij decomm.
export function AutoPublish({ ov, admin }: { ov: PublishOverview; admin: boolean }) {
  const q = usePublishAuto();
  const save = useSaveAutoRule();
  const retry = useRetryAuto();
  const [pick, setPick] = useState("");
  const v = q.data;
  if (!v) return null;
  const clusterRules = v.rules.filter((r) => r.cluster_id);
  const free = (ov.clusters ?? []).filter((c) => !clusterRules.some((r) => r.cluster_id === c.id));
  const todo = v.candidates.filter((c) => !c.skip);
  const skipped = v.candidates.filter((c) => c.skip);
  return (
    <Card title={tr("c.publish.autopublish.automatisch_publiceren")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.publish.autopublish.zet_het_aan_per_cluster")}{" "}<code>app.{ov.settings.domain || "example.com"}</code>{" "}
        {tr("c.publish.autopublish.met_het_sjabloon_en_een")}{" "}<Link href="/taken?who=all" className="underline">{tr("c.publish.autopublish.taken")}</Link>{tr("c.publish.autopublish.clusterforge_gokt_nooit_een_dienst")}</p>
      {v.ready && <Alert kind="info">{v.ready}</Alert>}
      {save.isError && <Alert>{(save.error as Error).message}</Alert>}
      <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {clusterRules.map((r) => (
          <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
            <span>
              {r.cluster_name} {r.enabled ? <Badge tone="green">{tr("common.aan_2")}</Badge> : <Badge>{tr("common.uit")}</Badge>}
              {r.enabled && !r.cleanup && <span className="ml-2 text-xs text-slate-500">{tr("c.publish.autopublish.niet_opruimen_bij_decomm")}</span>}
            </span>
            {admin && (
              <span className="flex gap-3 text-xs">
                <label className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={r.cleanup}
                    onChange={(e) => save.mutate({ cluster_id: r.cluster_id, enabled: r.enabled, cleanup: e.target.checked })}
                  />
                  {tr("c.publish.autopublish.opruimen_bij_decomm")}</label>
                <button
                  type="button"
                  className="text-brand-700 underline dark:text-sky-300"
                  onClick={() => save.mutate({ cluster_id: r.cluster_id, enabled: !r.enabled, cleanup: r.cleanup })}
                >
                  {r.enabled ? tr("c.publish.autopublish.uitzetten") : tr("c.publish.autopublish.aanzetten")}
                </button>
              </span>
            )}
          </li>
        ))}
      </ul>
      {admin && free.length > 0 && (
        <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
          <Select value={pick} onChange={(e) => setPick(e.target.value)} className="max-w-xs" aria-label={tr("common.cluster")}>
            <option value="">{tr("common.kies_een_cluster")}</option>
            {free.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
          <Button
            variant="secondary"
            disabled={!pick || save.isPending}
            onClick={() => save.mutate({ cluster_id: pick, enabled: true }, { onSuccess: () => setPick("") })}
          >
            {tr("c.publish.autopublish.automatisch_publiceren_aanzetten")}</Button>
        </div>
      )}
      {(todo.length > 0 || skipped.length > 0) && (
        <div className="mt-4 text-sm">
          <h3 className="font-medium">{tr("c.publish.autopublish.volgende_beurten")}</h3>
          <ul className="mt-1 space-y-1">
            {todo.map((c) => (
              <li key={c.service_key}>
                <Badge tone="blue">{tr("c.publish.autopublish.wordt_gepubliceerd")}</Badge> {c.domain} → {c.target}
                {c.authentik && <span className="ml-1 text-xs text-slate-500">{tr("c.publish.autopublish.achter_authentik")}</span>}
              </li>
            ))}
            {skipped.map((c) => (
              <li key={c.service_key} className="text-slate-500">
                <Badge>{tr("c.publish.autopublish.overgeslagen")}</Badge> {c.cluster_name} · {c.name} ({c.target}): {c.skip}
              </li>
            ))}
          </ul>
        </div>
      )}
      {v.items.length > 0 && (
        <div className="mt-4 text-sm">
          <h3 className="font-medium">{tr("c.publish.autopublish.wat_clusterforge_vanzelf_deed")}</h3>
          <ul className="mt-1 divide-y divide-slate-100 dark:divide-slate-800">
            {v.items.map((it) => {
              const [txt, tone] = stateText[it.state];
              return (
                <li key={it.service_key} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
                  <span>
                    <Badge tone={tone}>{txt}</Badge> {it.domain}
                    {it.cluster_name && <span className="ml-2 text-xs text-slate-500">{it.cluster_name}</span>}
                    {it.error && <div className="text-xs text-red-600 dark:text-red-400">{it.error}</div>}
                  </span>
                  <span className="flex gap-3 text-xs">
                    {it.job_id && (
                      <Link href={`/taken/detail?id=${it.job_id}`} className="underline">
                        {tr("common.taak")}</Link>
                    )}
                    {it.has_backup && (
                      <a href={`/api/v1/publish/auto/backup?service_key=${encodeURIComponent(it.service_key)}`} className="underline" download>
                        {tr("c.publish.autopublish.kopie_van_de_host")}</a>
                    )}
                    {admin && it.state === "failed" && (
                      <button type="button" className="text-brand-700 underline dark:text-sky-300" onClick={() => retry.mutate(it.service_key)}>
                        {tr("c.publish.autopublish.opnieuw")}</button>
                    )}
                  </span>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </Card>
  );
}
