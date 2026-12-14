"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useMemo, useState } from "react";
import { useOpenFlag } from "@/lib/openFlag";
import { ClusterForm } from "@/components/inventory/ClusterForm";
import { Empty, EnvBadge, QueryState, StatusBadge, Tags, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Button, Card, Input, PageHeader, Select } from "@/components/ui";
import { BackupBadge } from "@/components/backups/Backups";
import { ImpactBadge } from "@/components/deps/ImpactList";
import { DriftBadge } from "@/components/drift/Drift";
import { GradeBadge } from "@/components/risk/Risk";
import { useBackups } from "@/lib/backups";
import { environments, typeLabel, useClusters, useCreateCluster, useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function ClustersPage() {
  const clusters = useClusters();
  const backups = useBackups();
  const backupOf = useMemo(() => new Map((backups.data?.clusters ?? []).map((b) => [b.id, b.freshness])), [backups.data]);
  const isAdmin = useIsAdmin();
  const create = useCreateCluster();
  const router = useRouter();
  const [adding, setAdding] = useState(false);
  const [search, setSearch] = useState("");
  const [env, setEnv] = useState("");
  useOpenFlag(tr("p.clusters.nieuw"), isAdmin, () => setAdding(true));

  const filtered = useMemo(() => {
    const s = search.trim().toLowerCase();
    return (clusters.data ?? []).filter(
      (c) =>
        (env === "" || c.environment === env) &&
        (s === "" ||
          c.name.toLowerCase().includes(s) ||
          c.slug.includes(s) ||
          c.tags.some((t) => t.includes(s)) ||
          typeLabel(c.type).toLowerCase().includes(s)),
    );
  }, [clusters.data, search, env]);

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
            <div className="flex flex-wrap gap-2">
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
            </div>
            <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
              <table className={tableClass}>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("common.naam")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={thClass}>{tr("p.clusters.type")}</th>
                    <th className={thClass}>{tr("common.omgeving")}</th>
                    <th className={`${thClass} text-right`}>{tr("common.nodes")}</th>
                    <th className={`${thClass} text-right`}>{tr("common.vip_s")}</th>
                    <th className={thClass}>{tr("p.clusters.tags")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {filtered.map((c) => (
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
                          <ImpactBadge impact={c.impact} by={c.impacted_by} />
                          <DriftBadge drift={c.drift} href={`/clusters/detail?id=${c.id}`} />
                          <BackupBadge freshness={backupOf.get(c.id)} />
                        </span>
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
                    </tr>
                  ))}
                  {filtered.length === 0 && (
                    <tr>
                      <td colSpan={7} className="px-3 py-6 text-center text-sm text-slate-500">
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
