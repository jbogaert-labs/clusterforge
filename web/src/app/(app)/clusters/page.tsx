"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { useOpenFlag } from "@/lib/openFlag";
import { useUrlFilter } from "@/lib/urlFilter";
import { ClusterForm } from "@/components/inventory/ClusterForm";
import { Empty, EnvBadge, QueryState, StatusBadge, Tags, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { useClusterMenu } from "@/components/inventory/rowMenus";
import { RowMenu } from "@/components/list/RowMenu";
import { StatTile, StatTiles } from "@/components/list/StatTiles";
import { Button, Card, Input, PageHeader, Select } from "@/components/ui";
import { BackupBadge } from "@/components/backups/Backups";
import { ImpactBadge } from "@/components/deps/ImpactList";
import { DriftBadge } from "@/components/drift/Drift";
import { GradeBadge } from "@/components/risk/Risk";
import { useBackups } from "@/lib/backups";
import { environments, typeLabel, useClusters, useCreateCluster, useIsAdmin, type Cluster } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function ClustersPage() {
  return (
    <Suspense>
      <ClustersInner />
    </Suspense>
  );
}

function ClustersInner() {
  const clusters = useClusters();
  const backups = useBackups();
  const backupOf = useMemo(() => new Map((backups.data?.clusters ?? []).map((b) => [b.id, b.freshness])), [backups.data]);
  const isAdmin = useIsAdmin();
  const create = useCreateCluster();
  const router = useRouter();
  const [adding, setAdding] = useState(false);
  // De filters staan in het adres, zodat een link of de terugknop dezelfde
  // lijst toont.
  const [search, setSearch] = useUrlFilter("zoek");
  const [env, setEnv] = useUrlFilter("omgeving");
  const [attentionParam, setAttentionParam] = useUrlFilter("aandacht");
  // Afgebouwde clusters (alle nodes uit dienst) alleen op vraag.
  const [retiredParam, setRetiredParam] = useUrlFilter("afgebouwd");
  const showRetired = retiredParam === "1";
  const onlyAttention = attentionParam === "1";
  const setOnlyAttention = (on: boolean) => setAttentionParam(on ? "1" : "");
  const clusterMenu = useClusterMenu();
  useOpenFlag(tr("p.clusters.nieuw"), isAdmin, () => setAdding(true));

  // Afgebouwd: alle nodes uit dienst (de status is dan "geen actieve nodes").
  const retired = (c: Cluster) => c.node_count > 0 && c.active_node_count === 0;
  const filtered = useMemo(() => {
    const s = search.trim().toLowerCase();
    return (clusters.data ?? []).filter(
      (c) =>
        retired(c) === showRetired &&
        (env === "" || c.environment === env) &&
        (s === "" ||
          c.name.toLowerCase().includes(s) ||
          c.slug.includes(s) ||
          c.tags.some((t) => t.includes(s)) ||
          typeLabel(c.type).toLowerCase().includes(s)),
    );
  }, [clusters.data, search, env, showRetired]);

  // Aandacht is alles wat afwijkt; wat in orde is, toont de lijst niet
  // apart (groen is stil).
  const badBackup = (c: Cluster) => {
    const f = backupOf.get(c.id);
    return !!f && f !== "ok";
  };
  // Drift en een oude back-up staan in de kolom, maar tellen niet mee als
  // aandacht (beoordeling GUI v2, 20/12): 16 van 17 clusters "aandacht"
  // door drift zei niets meer.
  const needsAttention = (c: Cluster) =>
    (c.status !== "healthy" && c.status !== "unknown") || (c.impact !== "none" && c.impacted_by.length > 0);
  const visible = onlyAttention ? filtered.filter(needsAttention) : filtered;
  // De tegels tellen afgebouwde clusters niet mee.
  const all = (clusters.data ?? []).filter((c) => !retired(c));
  const retiredCount = (clusters.data ?? []).length - all.length;
  const healthy = all.filter((c) => c.status === "healthy").length;
  const attention = all.filter(needsAttention).length;
  const nodeCount = all.reduce((n, c) => n + c.node_count, 0);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.clusters")}
        description={tr("p.clusters.groepen_nodes_die_samen_een")}
        actions={
          isAdmin &&
          !adding && (
            <>
              <Button variant="secondary" onClick={() => setAdding(true)}>
                {tr("p.clusters.bestaand_cluster_toevoegen")}</Button>
              <Button onClick={() => router.push("/clusters/uitrollen")}>{tr("p.clusters.cluster_uitrollen")}</Button>
            </>
          )
        }
      />

      {adding && (
        <Card title={tr("p.clusters.bestaand_cluster_toevoegen")}>
          <ClusterForm
            submitLabel={tr("p.clusters.aanmaken")}
            onCancel={() => setAdding(false)}
            onSubmit={async (v) => {
              const c = await create.mutateAsync(v);
              router.push(`/clusters/detail?id=${c.id}`);
            }}
          />
        </Card>
      )}

      <QueryState q={clusters}>
        {clusters.data?.length === 0 ? (
          <Empty>
            {tr("common.nog_geen_clusters")}{" "}{isAdmin ? tr("p.clusters.maak_er_een_aan_met") : tr("p.clusters.een_beheerder_kan_er_een")}
          </Empty>
        ) : (
          <>
            <StatTiles>
              <StatTile label={tr("common.clusters")} value={all.length} />
              <StatTile label={tr("common.gezond")} value={healthy} tone={healthy === all.length ? "green" : undefined} />
              <StatTile label={tr("c.list.aandacht")} value={attention} tone={attention > 0 ? "amber" : "green"} />
              <StatTile label={tr("common.nodes")} value={nodeCount} href="/nodes" />
            </StatTiles>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                className="max-w-xs"
                placeholder={tr("p.clusters.zoeken_op_naam_type_of")}
                aria-label={tr("common.zoeken")}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              <Select className="w-auto" aria-label={tr("common.omgeving")} value={env} onChange={(e) => setEnv(e.target.value)}>
                <option value="">{tr("common.alle_omgevingen")}</option>
                {environments.map((e) => (
                  <option key={e.value} value={e.value}>
                    {e.label}
                  </option>
                ))}
              </Select>
              <label className="flex items-center gap-2 rounded-md border border-slate-300 px-3 py-1.5 text-sm dark:border-slate-700">
                <input type="checkbox" checked={onlyAttention} onChange={(e) => setOnlyAttention(e.target.checked)} />
                {tr("c.list.alleen_met_aandacht")}
              </label>
              {!showRetired && visible.length !== all.length && (
                <span className="text-sm text-slate-500" aria-live="polite">
                  {tr("c.list.getoond", { shown: visible.length, total: all.length })}
                </span>
              )}
              {(retiredCount > 0 || showRetired) && (
                <button type="button" className="text-sm text-sky-700 underline dark:text-sky-400" onClick={() => setRetiredParam(showRetired ? "" : "1")}>
                  {showRetired ? tr("p.clusters.terug_naar_in_dienst") : tr("p.clusters.afgebouwd_verborgen", { count: retiredCount })}
                </button>
              )}
            </div>
            <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
              <table className={tableClass}>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("common.naam")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={thClass}>{tr("c.list.aandacht")}</th>
                    <th className={thClass}>{tr("p.clusters.type")}</th>
                    <th className={thClass}>{tr("common.omgeving")}</th>
                    <th className={`${thClass} text-right`}>{tr("common.nodes")}</th>
                    <th className={`${thClass} text-right`}>{tr("common.vip_s")}</th>
                    <th className={thClass}>{tr("p.clusters.tags")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("c.list.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {visible.map((c) => (
                    <tr key={c.id} className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
                      <td className={tdClass}>
                        <Link
                          href={`/clusters/detail?id=${c.id}`}
                          className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                        >
                          {c.name}
                        </Link>
                        <div className="text-xs text-slate-500">{c.slug}</div>
                      </td>
                      <td className={tdClass}>
                        <span className="flex flex-wrap gap-1">
                          <StatusBadge status={c.status} reason={c.status_reason} />
                          <GradeBadge score={c.score} grade={c.grade} />
                        </span>
                      </td>
                      <td className={tdClass}>
                        {needsAttention(c) || c.drift.status === "drift" || c.drift.status === "unknown" || badBackup(c) ? (
                          <span className="flex flex-wrap gap-1">
                            <ImpactBadge impact={c.impact} by={c.impacted_by} />
                            <DriftBadge drift={c.drift} href={`/clusters/detail?id=${c.id}`} />
                            {badBackup(c) && <BackupBadge freshness={backupOf.get(c.id)} />}
                          </span>
                        ) : (
                          <span className="text-slate-500 dark:text-slate-400">–</span>
                        )}
                      </td>
                      <td className={tdClass}>{typeLabel(c.type)}</td>
                      <td className={tdClass}>
                        <EnvBadge env={c.environment} />
                      </td>
                      <td className={`${tdClass} text-right tabular-nums`}>{c.node_count}</td>
                      <td className={`${tdClass} text-right tabular-nums`}>{c.vip_count}</td>
                      <td className={tdClass}>
                        <Tags tags={c.tags} />
                      </td>
                      <td className={`${tdClass} w-10 text-right`}>
                        <RowMenu label={c.name} items={clusterMenu(c, isAdmin)} />
                      </td>
                    </tr>
                  ))}
                  {visible.length === 0 && (
                    <tr>
                      <td colSpan={9} className="px-3 py-6 text-center text-sm text-slate-500">
                        {tr("p.clusters.geen_clusters_gevonden_met_dit")}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </>
        )}
      </QueryState>
    </div>
  );
}
