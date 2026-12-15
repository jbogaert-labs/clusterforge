"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { Modal } from "@/components/Modal";
import { ago, Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { CodeBlock, KubeError, Learn, Term } from "@/components/kube/Kube";
import { Alert, Badge, Button, Card, Field, Input } from "@/components/ui";
import { auditTimeFmt } from "@/lib/audit";
import { useCluster, useIsAdmin } from "@/lib/inventory";
import {
  useKubeRestorePlan,
  useKubeSnapshotClusters,
  useKubeSnapshots,
  useRestoreKubeSnapshot,
  useSaveKubeSnapshot,
  type KubeSnapshot,
  type KubeSnapshotCluster,
  type KubeSnapshotSaved,
  type KubeSnapshots,
} from "@/lib/kube";
import { tr } from "@/lib/tr";

const kindLabel: Record<KubeSnapshot["kind"], string> = {
  scheduled: tr("c.kube.snapshots.gepland"),
  clusterforge: "ClusterForge",
  on_demand: tr("c.kube.snapshots.met_de_hand"),
};

const freshBadge: Record<KubeSnapshots["freshness"], { tone: "green" | "amber" | "red" | "slate"; label: string }> = {
  ok: { tone: "green", label: tr("c.kube.snapshots.vers") },
  stale: { tone: "amber", label: tr("c.kube.snapshots.ouder_dan_een_dag") },
  none: { tone: "red", label: tr("c.kube.snapshots.geen_snapshot") },
  unknown: { tone: "slate", label: tr("common.onbekend") },
};

const dir = "/var/lib/rancher/k3s/server/db/snapshots";

// SnapshotsTab toont de etcd-snapshots van een cluster per server, met
// Snapshot nu en terugzetten in lab en test. Op prod staat het runbook.
export function SnapshotsTab({ id }: { id: string }) {
  const isAdmin = useIsAdmin();
  const cluster = useCluster(id);
  const list = useKubeSnapshots(id);
  const save = useSaveKubeSnapshot(id);
  const [saved, setSaved] = useState<KubeSnapshotSaved | null>(null);
  const [restore, setRestore] = useState<KubeSnapshot | null>(null);
  const [job, setJob] = useState<string | null>(null);
  const prod = cluster.data?.environment === "prod";
  const v = list.data;
  const init = v?.servers.find((s) => s.init);
  return (
    <div className="space-y-6">
      <Learn
        title={tr("c.kube.snapshots.wat_is_een_etcd_snapshot")}
        commands={["sudo k3s etcd-snapshot ls", "sudo k3s etcd-snapshot save --name met-de-hand", `ls -lh ${dir}`]}
      >
        <p>
          <Term help={tr("c.kube.snapshots.de_database_van_kubernetes_elk")}>{tr("c.kube.snapshots.etcd")}</Term> {" "}{tr("c.kube.snapshots.is_de_database_van_kubernetes")}{" "}<code className="break-all">{dir}</code>.
        </p>
        <p>
          {tr("c.kube.snapshots.terugzetten_zet_het_hele_cluster")}</p>
      </Learn>
      <Card
        title={
          <span className="flex flex-wrap items-center justify-between gap-2">
            <span className="flex items-center gap-2">
              {tr("c.kube.snapshots.etcd_snapshots")}{v && <Badge tone={freshBadge[v.freshness].tone}>{freshBadge[v.freshness].label}</Badge>}
            </span>
            {isAdmin && (
              <Button
                type="button"
                className="text-sm font-normal"
                disabled={save.isPending}
                onClick={() => {
                  setSaved(null);
                  save.mutate(undefined, { onSuccess: setSaved });
                }}
              >
                {save.isPending ? tr("c.kube.snapshots.snapshot_maken") : tr("c.kube.snapshots.snapshot_nu")}
              </Button>
            )}
          </span>
        }
      >
        <div className="space-y-3">
          {list.error ? <KubeError error={list.error} /> : null}
          {save.error ? <KubeError error={save.error} /> : null}
          {saved && <SavedAlert saved={saved} onClose={() => setSaved(null)} />}
          {job && (
            <Alert kind="success">
              {tr("c.kube.snapshots.het_terugzetten_loopt")}{" "}
              <Link href={`/taken/detail?id=${job}`} className="font-medium underline">
                {tr("common.taak_volgen")}</Link>
            </Alert>
          )}
          {v?.error && (
            <Alert>
              {tr("c.kube.snapshots.de_lijst_is_nu_niet", { error: v.error })}{v.read_at ? tr("c.kube.snapshots.dit_is_de_lijst_van", { v: ago(v.read_at) }) : ""}
            </Alert>
          )}
          {v?.freshness === "stale" && (
            <Alert>
              {tr("c.kube.snapshots.de_nieuwste_snapshot_is_ouder")}{" "}
              <code>sudo journalctl -u k3s | grep -i snapshot</code> {" "}{tr("c.kube.snapshots.op_een_server_waarom_het")}</Alert>
          )}
          {v && v.items.length === 0 ? (
            <Empty>
              {tr("c.kube.snapshots.nog_geen_snapshots_k3s_maakt")}{isAdmin ? tr("c.kube.snapshots.met_snapshot_nu_heb_je") : ""}.
            </Empty>
          ) : (
            v && <SnapshotTable v={v} admin={isAdmin && !prod} onRestore={setRestore} />
          )}
          {v && init && (
            <p className="text-xs text-slate-500">
              {tr("c.kube.snapshots.terugzetten_kan_alleen_met_een", { hostname: init.hostname })}</p>
          )}
          {v && !init && v.items.length > 0 && isAdmin && !prod && (
            <p className="text-xs text-slate-500">
              {tr("c.kube.snapshots.terugzetten_kan_nu_niet_geen")}</p>
          )}
        </div>
      </Card>
      {v && <Runbook v={v} prod={prod} />}
      {restore && cluster.data && (
        <RestoreDialog
          id={id}
          slug={cluster.data.slug}
          snapshot={restore}
          onClose={() => setRestore(null)}
          onStarted={(jobId) => {
            setRestore(null);
            setJob(jobId);
          }}
        />
      )}
    </div>
  );
}

function SavedAlert({ saved, onClose }: { saved: KubeSnapshotSaved; onClose: () => void }) {
  const s = saved.snapshot;
  return (
    <Alert kind="success">
      <span className="flex flex-wrap items-start justify-between gap-2">
        <span>
          {s ? (
            <>
              {tr("c.kube.snapshots.snapshot")}{" "}<code>{s.file}</code> {" "}{tr("c.kube.snapshots.gemaakt_op", { hostname: saved.hostname, v: s.size_bytes !== null ? `, ${formatBytes(s.size_bytes)}` : "" })}</>
          ) : (
            <>
              {tr("c.kube.snapshots.snapshot_gemaakt_op_k3s_meldt", { hostname: saved.hostname })}{saved.output.length > 0 && <span className="block font-mono text-xs">{saved.output.at(-1)}</span>}
            </>
          )}
        </span>
        <button type="button" className="text-xs underline" onClick={onClose}>
          {tr("common.sluiten")}</button>
      </span>
    </Alert>
  );
}

function SnapshotTable({ v, admin, onRestore }: { v: KubeSnapshots; admin: boolean; onRestore: (s: KubeSnapshot) => void }) {
  const init = v.servers.find((s) => s.init)?.node;
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("common.gemaakt")}</th>
            <th className={thClass}>{tr("common.server")}</th>
            <th className={thClass}>{tr("common.soort")}</th>
            <th className={thClass}>{tr("common.grootte")}</th>
            <th className={thClass}>{tr("common.status")}</th>
            {admin && <th className={thClass} />}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {v.items.map((s) => (
            <tr key={s.name}>
              <td className={tdClass}>
                <div className="whitespace-nowrap">{s.taken_at ? auditTimeFmt.format(new Date(s.taken_at)) : tr("common.onbekend_2")}</div>
                <div className="font-mono text-xs break-all text-slate-500">{s.file}</div>
              </td>
              <td className={tdClass}>
                <div className="whitespace-nowrap">{s.hostname ?? s.node}</div>
                {s.node === init && <div className="text-xs text-slate-500">{tr("c.kube.snapshots.begon_het_cluster")}</div>}
              </td>
              <td className={tdClass}>
                {kindLabel[s.kind]}
                {s.s3 && <span className="block text-xs text-slate-500">{tr("c.kube.snapshots.in_s3")}</span>}
              </td>
              <td className={`${tdClass} whitespace-nowrap`}>{s.size_bytes !== null ? formatBytes(s.size_bytes) : "?"}</td>
              <td className={tdClass}>
                {s.ready ? <Badge tone="green">{tr("common.klaar")}</Badge> : <Badge tone="red">{tr("common.mislukt_2")}</Badge>}
                {s.error && <div className="text-xs text-red-700 dark:text-red-300">{s.error}</div>}
              </td>
              {admin && (
                <td className={`${tdClass} text-right`}>
                  {s.restorable ? (
                    <Button type="button" variant="secondary" className="px-2 py-1 text-xs" onClick={() => onRestore(s)}>
                      {tr("common.terugzetten")}</Button>
                  ) : (
                    // Op een andere server zegt de regel onder de tabel waarom
                    // niet; hier alleen wat bij deze snapshot hoort.
                    s.ready && s.node === init && <span className="text-xs text-slate-500">{s.restore_note}</span>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Runbook is terugzetten met de hand, zoals k3s het beschrijft: op prod de
// enige weg, en in lab en test om te zien wat ClusterForge doet.
function Runbook({ v, prod }: { v: KubeSnapshots; prod: boolean }) {
  const init = v.servers.find((s) => s.init);
  const others = v.servers.filter((s) => !s.init);
  const first = init?.hostname ?? tr("c.kube.snapshots.de_eerste_server_met_cluster");
  const file = v.items.find((s) => s.ready && !s.s3 && (!init || s.node === init.node))?.file ?? "<bestand>";
  const steps: { title: string; where: string; cmds: string[] }[] = [
    { title: tr("c.kube.snapshots.maak_eerst_een_snapshot_van"), where: first, cmds: ["sudo k3s etcd-snapshot save --name voor-terugzetten"] },
    {
      title: tr("c.kube.snapshots.stop_k3s_op_elke_server"),
      where: v.servers.map((s) => s.hostname).join(", ") || tr("c.kube.snapshots.elke_server"),
      cmds: ["sudo systemctl stop k3s"],
    },
    {
      title: tr("c.kube.snapshots.zet_de_snapshot_terug"),
      where: first,
      cmds: [`ls -lh ${dir}`, `sudo k3s server --cluster-reset \\\n  --cluster-reset-restore-path=${dir}/${file}`],
    },
    { title: tr("c.kube.snapshots.start_k3s"), where: first, cmds: ["sudo systemctl start k3s", "sudo kubectl get nodes"] },
  ];
  if (others.length > 0 || !init) {
    steps.push({
      title: tr("c.kube.snapshots.zet_de_database_opzij_en"),
      where: others.map((s) => s.hostname).join(", ") || tr("c.kube.snapshots.de_andere_servers"),
      cmds: [
        "sudo mv /var/lib/rancher/k3s/server/db /var/lib/rancher/k3s/server/db-voor-terugzetten",
        "sudo mkdir -m 700 /var/lib/rancher/k3s/server/db",
        "sudo mv /var/lib/rancher/k3s/server/db-voor-terugzetten/snapshots /var/lib/rancher/k3s/server/db/",
        "sudo systemctl start k3s",
      ],
    });
  }
  return (
    <Card title={prod ? tr("c.kube.snapshots.terugzetten_op_prod") : tr("c.kube.snapshots.met_de_hand_terugzetten")}>
      <div className="space-y-4 text-sm text-slate-700 dark:text-slate-300">
        <p>
          {prod
            ? tr("c.kube.snapshots.op_prod_zet_clusterforge_geen")
            : tr("c.kube.snapshots.dit_doet_terugzetten_ook_stap")}
        </p>
        <ol className="list-decimal space-y-3 pl-5">
          {steps.map((s) => (
            <li key={s.title} className="space-y-1">
              <p>
                {s.title} <span className="text-slate-500">{tr("c.kube.snapshots.op", { where: s.where })}</span>
              </p>
              <CodeBlock text={s.cmds.join("\n")} />
            </li>
          ))}
        </ol>
        <p>
          {tr("c.kube.snapshots.de_workers_melden_zich_vanzelf")}{" "}<code>sudo kubectl get nodes</code> {" "}{tr("c.kube.snapshots.of_elke_node_ready_is", { first })}{" "}
          <code className="break-all">/var/lib/rancher/k3s/server/db/etcd-old-…</code>.
        </p>
      </div>
    </Card>
  );
}

function RestoreDialog({
  id,
  slug,
  snapshot,
  onClose,
  onStarted,
}: {
  id: string;
  slug: string;
  snapshot: KubeSnapshot;
  onClose: () => void;
  onStarted: (jobId: string) => void;
}) {
  const plan = useKubeRestorePlan(id, snapshot.name);
  const restore = useRestoreKubeSnapshot(id);
  const [typed, setTyped] = useState("");
  const p = plan.data;
  const when = snapshot.taken_at ? auditTimeFmt.format(new Date(snapshot.taken_at)) : tr("c.kube.snapshots.het_moment_van_de_snapshot");
  const ready = p !== undefined && typed === slug && !restore.isPending;
  const send = (e: FormEvent) => {
    e.preventDefault();
    if (ready) restore.mutate({ name: snapshot.name, confirm: typed }, { onSuccess: (j) => onStarted(j.id) });
  };
  return (
    <Modal title={tr("c.kube.snapshots.snapshot_terugzetten")} onClose={onClose} wide>
      <form className="space-y-4 text-sm" onSubmit={send}>
        {plan.isLoading && <p className="text-slate-500">{tr("c.kube.snapshots.elke_server_controleren")}</p>}
        {plan.error ? <KubeError error={plan.error} /> : null}
        {p && (
          <>
            <p>
              {tr("c.kube.snapshots.het_cluster_gaat_terug_naar")}{" "}<span className="font-medium">{when}</span> (<code>{snapshot.file}</code>{tr("c.kube.snapshots.in_deze_volgorde")}</p>
            <ol className="list-decimal space-y-1 pl-5">
              <li>{tr("c.kube.snapshots.een_snapshot_van_nu_op", { init: p.init })}</li>
              <li>{tr("c.kube.snapshots.k3s_stoppen_op_vanaf_hier", { v: [...p.others, p.init].join(", ") })}</li>
              <li>{tr("c.kube.snapshots.de_snapshot_terugzetten_op", { init: p.init })}</li>
              <li>{tr("c.kube.snapshots.k3s_starten_op_en_wachten", { init: p.init })}</li>
              {p.others.length > 0 && <li>{tr("common.op_2")}{" "}{p.others.join(tr("common.en"))} {" "}{tr("c.kube.snapshots.de_database_opzij_zetten_en")}</li>}
              <li>
                {tr("c.kube.snapshots.wachten_tot_elke_node_ready")}{p.workers > 0 ? `; ${p.workers === 1 ? tr("c.kube.snapshots.de_worker_meldt") : tr("c.kube.snapshots.de_workers_melden", { workers: p.workers })} ${tr("c.kube.snapshots.zich_vanzelf")}` : ""}.
              </li>
            </ol>
            <Alert>
              {tr("c.kube.snapshots.alles_wat_na_in_kubernetes", { when })}</Alert>
            <Field label={tr("c.kube.snapshots.tik_om_te_bevestigen", { slug })} htmlFor="kube-restore-confirm">
              <Input
                id="kube-restore-confirm"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                value={typed}
                onChange={(e) => setTyped(e.target.value.trim())}
              />
            </Field>
          </>
        )}
        {restore.error ? <KubeError error={restore.error} /> : null}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" variant="danger" disabled={!ready}>
            {restore.isPending ? tr("common.bezig_3") : tr("common.terugzetten")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// SnapshotsCard staat bij Back-ups: per Kubernetes-cluster hoe oud de
// nieuwste etcd-snapshot is, per server.
export function SnapshotsCard() {
  const q = useKubeSnapshotClusters();
  const items = q.data ?? [];
  if (items.length === 0) return null;
  return (
    <Card title={tr("c.kube.snapshots.kubernetes_etcd_snapshots")}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">
          {tr("c.kube.snapshots.k3s_maakt_elke_twaalf_uur")}</p>
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.cluster")}</th>
                <th className={thClass}>{tr("c.kube.snapshots.nieuwste")}</th>
                <th className={thClass}>{tr("c.kube.snapshots.per_server")}</th>
                <th className={thClass}>{tr("common.status")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {items.map((c) => (
                <SnapshotClusterRow key={c.cluster_id} c={c} />
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </Card>
  );
}

function SnapshotClusterRow({ c }: { c: KubeSnapshotCluster }) {
  return (
    <tr>
      <td className={tdClass}>
        <Link
          href={`/kubernetes/cluster?id=${c.cluster_id}&tab=snapshots`}
          className="font-medium text-brand-700 hover:underline dark:text-sky-300"
        >
          {c.name}
        </Link>
        <div className="text-xs text-slate-500">{c.environment}</div>
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>{c.newest_at ? ago(c.newest_at) : tr("common.geen_2")}</td>
      <td className={tdClass}>
        {c.servers.length === 0 ? (
          <span className="text-slate-500">{c.error || tr("c.kube.snapshots.nog_niet_gelezen")}</span>
        ) : (
          <ul className="space-y-0.5">
            {c.servers.map((s) => (
              <li key={s.node} className="whitespace-nowrap">
                {s.hostname ?? s.node}: {s.newest_at ? ago(s.newest_at) : tr("c.kube.snapshots.geen_bruikbare")}{" "}
                <span className="text-xs text-slate-500">({s.count})</span>
              </li>
            ))}
          </ul>
        )}
      </td>
      <td className={tdClass}>
        <Badge tone={freshBadge[c.freshness].tone}>{freshBadge[c.freshness].label}</Badge>
      </td>
    </tr>
  );
}
