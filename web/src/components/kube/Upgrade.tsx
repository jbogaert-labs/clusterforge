"use client";

import Link from "next/link";
import { useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ReapplyDialog } from "@/components/gitops/Decide";
import { SpecEditDialog } from "@/components/inventory/SpecEdit";
import { Learn, Term } from "@/components/kube/Kube";
import { Badge, Button, Card } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useCluster, useIsAdmin } from "@/lib/inventory";
import { kubectl, useKubeUpgrade, type KubeUpgrade } from "@/lib/kube";
import { tr } from "@/lib/tr";

// shortK3s maakt van v1.36.5+k3s1 v1.36.5.
function shortK3s(v: string) {
  return v.replace(/\+k3s\d+$/, "");
}

// UpgradeCard toont welke k3s het cluster draait, wat elke node meldt, en
// biedt de volgende versie aan. Bijwerken is overstappen naar een nieuwere
// versie van de template, met het plan zoals bij elke wijziging van de spec.
export function UpgradeCard({ id }: { id: string }) {
  const q = useKubeUpgrade(id);
  const cluster = useCluster(id);
  const isAdmin = useIsAdmin();
  const [open, setOpen] = useState(false);
  if (q.error instanceof ApiError && q.error.code === "not_template") {
    return (
      <Card title={tr("c.kube.upgrade.kubernetes_versie")}>
        <p className="text-sm text-slate-500">
          {tr("c.kube.upgrade.dit_cluster_komt_niet_uit")}</p>
      </Card>
    );
  }
  const u = q.data;
  const c = cluster.data;
  if (!u) return null;
  const next = u.next;
  const versions = new Set(u.nodes.map((n) => n.kubelet));
  return (
    <Card title={tr("c.kube.upgrade.kubernetes_versie")}>
      <div className="space-y-4 text-sm">
        <Learn commands={[kubectl("get nodes"), "sudo k3s --version"]}>
          <p>
            {tr("c.kube.upgrade.elke_node_draait_k3s_met")}{" "}<Term help={tr("c.kube.upgrade.de_agent_van_kubernetes_op")}>{tr("c.kube.upgrade.kubelet")}</Term>{tr("c.kube.upgrade.bijwerken_gaat_node_voor_node")}<em>{tr("c.kube.upgrade.drain")}</em>{tr("c.kube.upgrade.krijgt_de_nieuwe_k3s_herstart")}{" "}<code>kubectl get nodes</code> {" "}{tr("c.kube.upgrade.zie_je_per_node_welke")}</p>
        </Learn>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="space-y-1">
            <p>
              {u.k3s ? (
                <>
                  {tr("c.kube.upgrade.dit_cluster_hoort_k3s")}{" "}<code>{shortK3s(u.k3s)}</code> {" "}{tr("c.kube.upgrade.te_draaien_uit", { template: u.template, version: u.version })}</>
              ) : (
                <>
                  {tr("c.kube.upgrade.versie_van_zit_niet_in", { version: u.version, template: u.template })}</>
              )}
            </p>
            {next ? (
              <p>
                {tr("c.kube.upgrade.er_is_een_nieuwere_versie", { template: u.template, version: next.version })}{" "}<code>{shortK3s(next.k3s)}</code>.
              </p>
            ) : (
              u.k3s && <p className="text-slate-500">{tr("c.kube.upgrade.dit_is_de_nieuwste_k3s")}</p>
            )}
          </div>
          {next && isAdmin && (
            <Button disabled={!!u.blocked || !c} title={u.blocked || undefined} onClick={() => setOpen(true)}>
              {tr("c.kube.upgrade.bijwerken_naar_k3s", { shortK3s: shortK3s(next.k3s) })}</Button>
          )}
        </div>
        <Blocked u={u} id={id} />
        {u.nodes_error ? (
          <p className="text-xs text-slate-500">{tr("c.kube.upgrade.de_nodes_zijn_nu_niet", { nodes_error: u.nodes_error })}</p>
        ) : (
          <>
            {versions.size > 1 && (
              <p className="text-amber-800 dark:text-amber-300">
                {tr("c.kube.upgrade.niet_elke_node_draait_dezelfde")}</p>
            )}
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.node")}</th>
                    <th className={thClass}>{tr("common.rol")}</th>
                    <th className={thClass}>{tr("common.versie")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                  </tr>
                </thead>
                <tbody>
                  {u.nodes.map((n) => (
                    <tr key={n.name}>
                      <td className={`${tdClass} whitespace-nowrap`}>{n.name}</td>
                      <td className={tdClass}>{n.server ? tr("common.server_2") : tr("c.kube.upgrade.worker")}</td>
                      <td className={tdClass}>
                        <code>{shortK3s(n.kubelet)}</code>
                        {u.k3s && n.kubelet !== u.k3s && (
                          <span className="ml-2">
                            <Badge tone="amber">{tr("c.kube.upgrade.niet", { shortK3s: shortK3s(u.k3s) })}</Badge>
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>
                        {!n.ready ? (
                          <Badge tone="red">{tr("c.kube.upgrade.niet_ready")}</Badge>
                        ) : n.unschedulable ? (
                          <Badge tone="amber">{tr("c.kube.upgrade.ready_op_cordon")}</Badge>
                        ) : (
                          <Badge tone="green">{tr("c.kube.upgrade.ready")}</Badge>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
      {open && c && next && (
        <SpecEditDialog
          cluster={c}
          version={next.version}
          title={tr("c.kube.upgrade.bijwerken_naar_k3s_2", { shortK3s: shortK3s(next.k3s) })}
          intro={
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.kube.upgrade.het_cluster_gaat_naar_clusterforge", { template: u.template, version: next.version, shortK3s: shortK3s(next.k3s) })}</p>
          }
          onClose={() => setOpen(false)}
        />
      )}
    </Card>
  );
}

// Blocked zegt waarom bijwerken hier nu niet kan, en wat je dan doet.
function Blocked({ u, id }: { u: KubeUpgrade; id: string }) {
  const cluster = useCluster(id);
  const isAdmin = useIsAdmin();
  const [reapply, setReapply] = useState(false);
  const c = cluster.data;
  if (u.behind) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-amber-800 dark:text-amber-300">
          {tr("c.kube.upgrade.een_eerdere_toepassing_op_dit")}</p>
        {isAdmin && c && (
          <Button variant="secondary" onClick={() => setReapply(true)}>
            {tr("c.kube.upgrade.opnieuw_toepassen")}</Button>
        )}
        {reapply && c && (
          <ReapplyDialog
            clusterId={c.id}
            name={c.name}
            slug={c.slug}
            prod={c.environment === "prod"}
            revision={c.spec_revision}
            gitManaged={c.git_managed}
            kubernetes
            onClose={() => setReapply(false)}
          />
        )}
      </div>
    );
  }
  if (u.git_managed && u.next) {
    return (
      <p className="text-xs text-slate-500">
        {tr("c.kube.upgrade.dit_cluster_volgt_git_zet")}{" "}<code>cluster.yaml</code> {" "}{tr("c.kube.upgrade.de_versie_van_de_template", { version: u.next.version })}{" "}
        <Link href="/gitops" className="font-medium underline">
          {tr("c.kube.upgrade.gitops")}</Link>
        {tr("c.kube.upgrade.de_uitrol_gaat_dan_op")}</p>
    );
  }
  return null;
}
