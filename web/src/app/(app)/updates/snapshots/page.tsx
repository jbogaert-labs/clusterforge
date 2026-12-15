"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { formatWhen } from "@/lib/docs";
import { call } from "@/lib/replace";
import { tr } from "@/lib/tr";

// Update-snapshots (backlog 3): wat het update-venster vóór een update in
// Proxmox vastlegde. ClusterForge verwijdert ze nooit vanzelf; hier ruim je
// ze op, na bevestiging.

type Snap = {
  id: string;
  node_id: string;
  hostname: string;
  cluster: string;
  host: string;
  type: string;
  vmid: number;
  name: string;
  job_id: string | null;
  taken_at: string;
  rolled_back_at: string | null;
};

const linkClass = "text-brand-600 hover:underline dark:text-sky-300";
const OLD_DAYS = 14;

export default function UpdateSnapshotsPage() {
  const admin = useMe().data?.user.role === "admin";
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["update-snapshots"], queryFn: () => call<{ snapshots: Snap[] }>("GET", "/update-snapshots") });
  const [sel, setSel] = useState<string[]>([]);
  // Backlog 279: per cluster bekijken.
  const [cluster, setCluster] = useState("");
  const del = useMutation({
    mutationFn: (ids: string[]) => call<{ job_ids: string[]; failed: string[] }>("POST", "/update-snapshots/delete", { ids }),
    onSuccess: () => {
      setSel([]);
      void qc.invalidateQueries({ queryKey: ["update-snapshots"] });
    },
  });
  // Backlog 270: met de hand terugzetten, na bevestiging.
  const back = useMutation({
    mutationFn: (id: string) => call<{ id: string }>("POST", `/update-snapshots/${id}/rollback`),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["update-snapshots"] }),
  });
  const rollback = async (s: Snap) => {
    const ok = await askConfirm(tr("p.updates.snapshots.terugzetten_naar_snapshot", { hostname: s.hostname, name: s.name }), {
      danger: true,
      confirmLabel: tr("common.terugzetten"),
      what: (
        <>
          {s.type === "lxc" ? "CT" : "VM"} {" "}{tr("p.updates.snapshots.op_gaat_terug_naar_de", { vmid: s.vmid, host: s.host, formatWhen: formatWhen(s.taken_at) })}</>
      ),
      undo: tr("p.updates.snapshots.wil_je_terug_naar_nu"),
    });
    if (ok) back.mutate(s.id);
  };
  const all = q.data?.snapshots ?? [];
  const clusters = [...new Set(all.map((s) => s.cluster))].sort((a, b) => a.localeCompare(b));
  const list = cluster === "" ? all : all.filter((s) => (cluster === "-" ? s.cluster === "" : s.cluster === cluster));
  // Backlog 279: alle snapshots van dezelfde taak (een Toepassen of een update).
  const ofJob = (s: Snap) => (s.job_id ? all.filter((x) => x.job_id === s.job_id) : [s]);
  const old = list.filter((s) => q.dataUpdatedAt - new Date(s.taken_at).getTime() > OLD_DAYS * 86_400_000);
  const toggle = (id: string) => setSel((v) => (v.includes(id) ? v.filter((x) => x !== id) : [...v, id]));

  const remove = async (ids: string[]) => {
    const picked = list.filter((s) => ids.includes(s.id));
    const ok = await askConfirm(tr("p.updates.snapshots.verwijderen_in_proxmox", { v: picked.length === 1 ? tr("p.updates.snapshots.deze_snapshot") : tr("p.updates.snapshots.deze_n_snapshots", { count: picked.length }) }), {
      danger: true,
      confirmLabel: tr("common.verwijderen"),
      what: (
        <ul className="list-disc pl-5">
          {picked.map((s) => (
            <li key={s.id}>
              {s.hostname} ({s.vmid}): {s.name}
            </li>
          ))}
        </ul>
      ),
      undo: tr("p.updates.snapshots.een_verwijderde_snapshot_kun_je"),
    });
    if (ok) del.mutate(ids.slice(0, 50));
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.updates.snapshots.update_snapshots")}
        description={tr("p.updates.snapshots.de_snapshots_die_clusterforge_in")}
      />
      {del.data && (
        <Alert kind={del.data.failed.length > 0 ? "error" : "success"}>
          {del.data.job_ids.length > 0 && <>{tr("p.updates.snapshots.verwijderen_gestart", { count: del.data.job_ids.length })}{" "}{del.data.job_ids.length === 1 ? tr("common.taak") : tr("p.updates.snapshots.taken")}). </>}
          {del.data.failed.length > 0 && <>{tr("p.updates.snapshots.niet_gelukt", { failed: del.data.failed.join("; ") })}</>}
        </Alert>
      )}
      {back.data && (
        <Alert kind="success">
          {tr("p.updates.snapshots.terugzetten_gestart")}{" "}
          <Link href={`/taken/detail?id=${back.data.id}`} className={linkClass}>
            {tr("common.volg_de_taak")}</Link>
          .
        </Alert>
      )}
      {back.error && <Alert>{back.error instanceof Error ? back.error.message : tr("p.updates.snapshots.terugzetten_mislukte")}</Alert>}
      {del.error && <Alert>{del.error instanceof Error ? del.error.message : tr("p.updates.snapshots.verwijderen_mislukte")}</Alert>}
      <QueryState q={q}>
        {all.length > 0 && clusters.length > 1 && (
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <label htmlFor="snap-cluster" className="text-slate-600 dark:text-slate-400">
              {tr("common.cluster")}</label>
            <select
              id="snap-cluster"
              className="rounded border border-slate-300 bg-white px-2 py-1 dark:border-slate-700 dark:bg-slate-900"
              value={cluster}
              onChange={(e) => {
                setCluster(e.target.value);
                setSel([]);
              }}
            >
              <option value="">{tr("p.updates.snapshots.alle", { count: all.length })}</option>
              {clusters.map((c) => (
                <option key={c || "-"} value={c || "-"}>
                  {c || tr("common.zonder_cluster_2")} ({all.filter((s) => s.cluster === c).length})
                </option>
              ))}
            </select>
          </div>
        )}
        {list.length === 0 ? (
          <Empty>
            {tr("p.updates.snapshots.er_staan_geen_update_snapshots")}{" "}<Link href="/updates" className={linkClass}>{tr("p.updates.snapshots.updates_automatisch")}</Link> {" "}{tr("p.updates.snapshots.of_vink_eerst_een_snapshot")}</Empty>
        ) : (
          <Card
            title={`${list.length} ${list.length === 1 ? "snapshot" : "snapshots"}${old.length > 0 ? tr("p.updates.snapshots.ouder_dan_dagen", { length: old.length, OLD_DAYS }) : ""}`}
          >
            {admin && (
              <div className="mb-3 flex flex-wrap gap-2">
                <Button variant="danger" disabled={sel.length === 0 || del.isPending} onClick={() => void remove(sel)}>
                  {tr("p.updates.snapshots.gekozen_verwijderen")}</Button>
                {old.length > 0 && (
                  <Button variant="secondary" disabled={del.isPending} onClick={() => setSel(old.map((s) => s.id))}>
                    {tr("p.updates.snapshots.kies_alles_ouder_dan_dagen", { OLD_DAYS })}</Button>
                )}
              </div>
            )}
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    {admin && <th className={thClass} aria-label={tr("p.updates.snapshots.kiezen")} />}
                    <th className={thClass}>{tr("common.node")}</th>
                    <th className={thClass}>{tr("p.updates.snapshots.gast")}</th>
                    <th className={thClass}>{tr("p.updates.snapshots.snapshot")}</th>
                    <th className={thClass}>{tr("p.updates.snapshots.genomen")}</th>
                    <th className={thClass}>{tr("common.stand")}</th>
                    {admin && <th className={thClass} aria-label={tr("common.acties")} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((s) => (
                    <tr key={s.id}>
                      {admin && (
                        <td className={tdClass}>
                          <input type="checkbox" aria-label={tr("common.f.kiezen", { name: s.name })} checked={sel.includes(s.id)} onChange={() => toggle(s.id)} />
                        </td>
                      )}
                      <td className={tdClass}>
                        <Link href={`/nodes/detail?id=${s.node_id}`} className={linkClass}>
                          {s.hostname}
                        </Link>
                        {s.cluster && <span className="block text-xs text-slate-500">{s.cluster}</span>}
                      </td>
                      <td className={tdClass}>
                        {s.type === "lxc" ? "CT" : "VM"} {s.vmid}
                        <span className="block text-xs text-slate-500">{tr("p.updates.snapshots.op", { host: s.host })}</span>
                      </td>
                      <td className={`${tdClass} font-mono text-xs`}>{s.name}</td>
                      <td className={tdClass}>
                        {s.job_id ? (
                          <Link href={`/taken/detail?id=${s.job_id}`} className={linkClass}>
                            {formatWhen(s.taken_at)}
                          </Link>
                        ) : (
                          formatWhen(s.taken_at)
                        )}
                      </td>
                      <td className={tdClass}>
                        {s.rolled_back_at ? (
                          <Badge tone="amber">{tr("p.updates.snapshots.teruggedraaid", { formatWhen: formatWhen(s.rolled_back_at) })}</Badge>
                        ) : old.includes(s) ? (
                          <Badge tone="amber">{tr("p.updates.snapshots.oud")}</Badge>
                        ) : (
                          <Badge tone="slate">{tr("p.updates.snapshots.bewaard")}</Badge>
                        )}
                      </td>
                      {admin && (
                        <td className={tdClass}>
                          <div className="flex flex-wrap gap-2">
                            <Button variant="secondary" disabled={back.isPending} onClick={() => void rollback(s)}>
                              {tr("p.updates.snapshots.terugzetten")}</Button>
                            {ofJob(s).length > 1 && (
                              <Button variant="secondary" disabled={del.isPending} onClick={() => void remove(ofJob(s).map((x) => x.id))}>
                                {tr("p.updates.snapshots.alles_van_deze_taak_verwijderen", { count: ofJob(s).length })}</Button>
                            )}
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        )}
      </QueryState>
    </div>
  );
}
