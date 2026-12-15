"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { Learn, LearnToggle, ReadyBadge } from "@/components/kube/Kube";
import { ago, Empty, EnvBadge, QueryState, StatusBadge, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Badge, Button, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { kubectl, useKubeClusters, type KubeClusterSummary } from "@/lib/kube";
import { tr } from "@/lib/tr";

export default function KubernetesPage() {
  const clusters = useKubeClusters();
  const isAdmin = useIsAdmin();
  const router = useRouter();

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kubernetes.kubernetes")}
        description={tr("p.kubernetes.de_kubernetes_clusters_k3s_met")}
        actions={
          <>
            <span className="flex items-center px-2">
              <LearnToggle />
            </span>
            {isAdmin && <Button onClick={() => router.push("/clusters/uitrollen?template=kubernetes")}>{tr("common.cluster_uitrollen")}</Button>}
          </>
        }
      />

      <Learn title={tr("p.kubernetes.wat_is_kubernetes")} commands={[kubectl("get nodes"), kubectl("get pods -A")]}>
        <p>
          {tr("p.kubernetes.kubernetes_draait_je_apps_in")}</p>
        <p>
          {tr("p.kubernetes.clusterforge_gebruikt_k3s_een_kleine")}{" "}<em>{tr("p.kubernetes.servers")}</em> {" "}{tr("p.kubernetes.beheren_het_cluster_en_bewaren")}{" "}<em>{tr("p.kubernetes.agents")}</em> {" "}{tr("p.kubernetes.workers_draaien_de_apps_met")}</p>
        <p>{tr("p.kubernetes.deze_uitleg_zie_je_zolang")}</p>
      </Learn>

      <QueryState q={clusters}>
        {clusters.data?.length === 0 ? (
          <Empty>
            {tr("p.kubernetes.nog_geen_kubernetes_cluster")}{" "}
            {isAdmin
              ? tr("p.kubernetes.rol_er_een_uit_met")
              : tr("p.kubernetes.een_beheerder_kan_er_een")}
          </Empty>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.status")}</th>
                  <th className={thClass}>{tr("common.versie")}</th>
                  <th className={`${thClass} text-right`}>{tr("common.nodes")}</th>
                  <th className={`${thClass} text-right`}>{tr("p.kubernetes.apps")}</th>
                  <th className={`${thClass} text-right`}>{tr("common.pods")}</th>
                  <th className={thClass}>{tr("common.bijgewerkt")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(clusters.data ?? []).map((c) => (
                  <ClusterRow key={c.id} c={c} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </div>
  );
}

function ClusterRow({ c }: { c: KubeClusterSummary }) {
  return (
    <tr className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
      <td className={tdClass}>
        <Link href={`/kubernetes/cluster?id=${c.id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
          {c.name}
        </Link>
        <div className="flex items-center gap-1 text-xs text-slate-500">
          <EnvBadge env={c.environment} />
          {c.vip && <span>{c.vip}</span>}
        </div>
      </td>
      <td className={tdClass}>
        <span className="flex flex-wrap gap-1">
          <StatusBadge status={c.status} reason={c.status_reason} />
          {c.synced && !c.api_ok && (
            <span title={c.error}>
              <Badge tone="red">{tr("p.kubernetes.api_niet_bereikbaar")}</Badge>
            </span>
          )}
          {c.pods_problem > 0 && <Badge tone="red">{tr("p.kubernetes.pods_met_problemen", { pods_problem: c.pods_problem })}</Badge>}
        </span>
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>{c.version || "–"}</td>
      <td className={`${tdClass} text-right`}>{c.synced ? <ReadyBadge ready={c.nodes_ready} total={c.nodes_total} /> : "–"}</td>
      <td className={`${tdClass} text-right`}>
        {c.synced ? <ReadyBadge ready={c.workloads_ready} total={c.workloads_total} /> : "–"}
      </td>
      <td className={`${tdClass} text-right tabular-nums`}>
        {c.synced ? (
          <span title={tr("p.kubernetes.draaien_wachten", { running: c.pods_running, pending: c.pods_pending })}>
            {c.pods_running}/{c.pods_total}
          </span>
        ) : (
          "–"
        )}
      </td>
      <td className={`${tdClass} whitespace-nowrap text-slate-500`}>
        {c.synced ? (c.api_ok ? ago(c.synced_at) : tr("p.kubernetes.laatst_gelukt", { v: ago(c.ok_at) })) : tr("common.nog_niet")}
      </td>
    </tr>
  );
}
