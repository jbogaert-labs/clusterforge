"use client";

import Link from "next/link";
import { useState } from "react";
import { Alert, Badge, Button, Card, Input, Label, cx } from "@/components/ui";
import { deepProblem, DeepHelp, LastVerification, runningFor, VerifyDialog } from "@/components/backups/Verify";
import { RunBadge, reportHref } from "@/components/failover/Failover";
import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import {
  backupAge,
  backupTimeFmt,
  freshnessInfo,
  useBackupPolicy,
  useBackups,
  useNodeBackups,
  useUpdateBackupPolicy,
  type BackupFreshness,
  type BackupItem,
  type BackupPolicy,
  type BackupVolume,
} from "@/lib/backups";
import { longAgo } from "@/lib/failover";
import { useVerifyRuns } from "@/lib/verify";
import { tr } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const none = <span className="text-slate-500 dark:text-slate-400">–</span>;

export function FreshnessBadge({ freshness, title }: { freshness: BackupFreshness; title?: string }) {
  const f = freshnessInfo[freshness];
  return (
    <span title={title}>
      <Badge tone={f.tone}>{f.label}</Badge>
    </span>
  );
}

// BackupBadge is de kleine badge in de lijsten; zonder bewaakte VM niets.
export function BackupBadge({ freshness }: { freshness?: BackupFreshness }) {
  if (!freshness) return null;
  const f = freshnessInfo[freshness];
  return (
    <span title={tr("c.backups.backups.back_up", { label: f.label.toLowerCase() })}>
      <Badge tone={f.tone}>{freshness === "ok" ? tr("c.backups.backups.back_up_vers") : tr("c.backups.backups.back_up", { label: f.label.toLowerCase() })}</Badge>
    </span>
  );
}

// Verify toont de verificatie van Proxmox Backup Server.
export function Verify({ v }: { v: BackupVolume }) {
  if (v.verify === "ok") return <Badge tone="green">{tr("c.backups.backups.pbs_geverifieerd")}</Badge>;
  if (v.verify === "failed") return <Badge tone="red">{tr("c.backups.backups.pbs_verificatie_mislukt")}</Badge>;
  return null;
}

// Latest toont de nieuwste back-up: leeftijd, tijdstip, storage en grootte.
export function Latest({ v }: { v: BackupVolume | null }) {
  if (!v) return none;
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      <span title={backupTimeFmt.format(new Date(v.time))}>{tr("c.backups.backups.oud", { backupAge: backupAge(v.time) })}</span>
      <span className="text-xs text-slate-500">
        {v.storage} · {formatBytes(v.size)}
      </span>
      <Verify v={v} />
    </span>
  );
}

// NodeBackupsCard toont op de nodepagina de stand en de back-ups van de VM,
// de laatste controles en voor een admin de knop Back-up controleren.
export function NodeBackupsCard({ nodeId, isAdmin }: { nodeId: string; isAdmin: boolean }) {
  const q = useNodeBackups(nodeId);
  const runs = useVerifyRuns(nodeId);
  const [verifying, setVerifying] = useState(false);
  const it = q.data?.item;
  if (!q.data || !it) return null;
  const running = runningFor(runs.data, nodeId);
  const last = runs.data?.find((r) => r.result);
  const isVM = it.guest_type === "qemu";
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span className="flex items-center gap-2">
            {tr("c.backups.backups.back_ups")}{" "}<FreshnessBadge freshness={it.freshness} />
          </span>
          <span className="flex flex-wrap items-center gap-3">
            <Link href="/back-ups" className={`text-sm font-normal ${linkClass}`}>
              {tr("c.backups.backups.alle_back_ups")}</Link>
            {isAdmin && isVM && (
              <Button
                variant="secondary"
                disabled={q.data.backups.length === 0 || !!running}
                title={running ? tr("c.backups.backups.er_loopt_al_een_controle") : undefined}
                onClick={() => setVerifying(true)}
              >
                {tr("c.backups.backups.back_up_controleren")}</Button>
            )}
          </span>
        </span>
      }
    >
      {verifying && <VerifyDialog nodeId={nodeId} name={it.node?.name ?? `VM ${it.vmid}`} onClose={() => setVerifying(false)} />}
      {it.reason && <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">{it.reason}</p>}
      {q.data.backups.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("c.backups.backups.proxmox_heeft_geen_back_ups", { vmid: it.vmid })}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("c.backups.backups.gemaakt")}</th>
                <th className={thClass}>{tr("c.backups.backups.leeftijd")}</th>
                <th className={thClass}>{tr("c.backups.backups.storage")}</th>
                <th className={thClass}>{tr("c.backups.backups.grootte")}</th>
                <th className={thClass}>{tr("c.backups.backups.notities")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {q.data.backups.slice(0, 20).map((b) => (
                <tr key={b.volid}>
                  <td className={`${tdClass} whitespace-nowrap tabular-nums`}>{backupTimeFmt.format(new Date(b.time))}</td>
                  <td className={`${tdClass} whitespace-nowrap`}>{backupAge(b.time)}</td>
                  <td className={tdClass}>
                    <span className="inline-flex flex-wrap items-center gap-2">
                      {b.storage}
                      <Verify v={b} />
                      {b.protected && <Badge>{tr("c.backups.backups.beschermd")}</Badge>}
                    </span>
                  </td>
                  <td className={`${tdClass} whitespace-nowrap tabular-nums`}>{formatBytes(b.size)}</td>
                  <td className={`${tdClass} break-words text-slate-600 dark:text-slate-400`}>{b.notes || none}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {q.data.backups.length > 20 && (
            <p className="mt-2 text-xs text-slate-500">{tr("c.backups.backups.de_20_nieuwste_van_back", { count: q.data.backups.length })}</p>
          )}
        </div>
      )}
      <p className="mt-3 text-xs text-slate-500">
        {tr("c.backups.backups.een_back_up_mag_hoogstens", { max_age_hours: it.max_age_hours })}</p>
      <div className="mt-5">
        <h3 className="mb-2 text-sm font-medium">{tr("c.backups.backups.laatste_controles")}</h3>
        {!isVM ? (
          <p className="text-sm text-slate-500">
            {tr("c.backups.backups.een_container_krijgt_alleen_versheid")}</p>
        ) : (runs.data ?? []).length === 0 ? (
          <p className="text-sm text-slate-500">
            {tr("c.backups.backups.nog_niet_gecontroleerd_een_controle")}</p>
        ) : (
          <ul className="space-y-1.5 text-sm">
            {runs.data!.slice(0, 5).map((r) => (
              <li key={r.id} className="flex flex-wrap items-baseline gap-2">
                <RunBadge run={r} />
                <Link href={reportHref(r.id)} className={`tabular-nums ${linkClass}`}>
                  {backupTimeFmt.format(new Date(r.created_at))}
                </Link>
                <span className="text-slate-600 dark:text-slate-400">{r.summary || tr("c.backups.backups.loopt")}</span>
              </li>
            ))}
          </ul>
        )}
        {isVM && deepProblem(last) && (
          <div className="mt-3">
            <DeepHelp run={last} compact />
          </div>
        )}
      </div>
    </Card>
  );
}

// ClusterBackupsCard toont op de clusterpagina de stand per node en het
// back-upbeleid van het cluster.
export function ClusterBackupsCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const q = useBackups();
  const policy = useBackupPolicy(clusterId);
  const [editing, setEditing] = useState(false);
  const items = (q.data?.items ?? []).filter((it) => it.cluster?.id === clusterId);
  if (items.length === 0) return null;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.backups.backups.back_ups")}</span>
          <Link href="/back-ups" className={`text-sm font-normal ${linkClass}`}>
            {tr("c.backups.backups.alle_back_ups")}</Link>
        </span>
      }
    >
      <BackupTable items={items} showCluster={false} isAdmin={isAdmin} />
      {policy.data &&
        (editing ? (
          <PolicyForm clusterId={clusterId} maxAge={policy.data.max_age_hours} onDone={() => setEditing(false)} />
        ) : (
          <p className="mt-3 flex flex-wrap items-center gap-2 text-xs text-slate-500">
            <span>
              {tr("c.backups.backups.de_nieuwste_back_up_van", { max_age_hours: policy.data.max_age_hours })}{policy.data.default && tr("common.f.standaard_suffix")}.
            </span>
            {isAdmin && (
              <Button variant="ghost" className="px-2 py-1 text-xs" onClick={() => setEditing(true)}>
                {tr("c.backups.backups.wijzigen")}</Button>
            )}
          </p>
        ))}
      {policy.data && <VerifySchedule clusterId={clusterId} policy={policy.data} isAdmin={isAdmin} />}
    </Card>
  );
}

// VerifySchedule zegt wanneer het cluster het laatst gecontroleerd is en
// zet de geplande controle in het testvenster aan of uit.
function VerifySchedule({ clusterId, policy, isAdmin }: { clusterId: string; policy: BackupPolicy; isAdmin: boolean }) {
  const update = useUpdateBackupPolicy(clusterId);
  const old = longAgo(policy.last_verified_at);
  return (
    <div className="mt-3 space-y-1.5 rounded-md bg-slate-50 p-3 text-xs dark:bg-slate-800/50">
      <p className={cx(old ? "font-medium text-amber-700 dark:text-amber-400" : "text-slate-600 dark:text-slate-400")}>
        {policy.last_verified_at
          ? tr("c.backups.backups.niet_gecontroleerd_sinds", { backupTimeFmt: backupTimeFmt.format(new Date(policy.last_verified_at)) })
          : tr("c.backups.backups.nog_nooit_gecontroleerd_in_een")}
      </p>
      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={policy.verify_enabled}
          disabled={!isAdmin || update.isPending}
          onChange={(e) => update.mutate({ verify_enabled: e.target.checked })}
        />
        <span>
          {tr("c.backups.backups.gepland_controleren_in_het_testvenster")}<span className="block text-xs text-slate-500">
            {policy.verify_enabled && policy.next_run_at
              ? tr("c.backups.backups.volgende_controle_voor_de_node", { backupTimeFmt: backupTimeFmt.format(new Date(policy.next_run_at)) })
              : tr("c.backups.backups.venster_elke_keer_de_node", { window: policy.window })}
          </span>
        </span>
      </label>
      {update.error && <Alert>{update.error.message}</Alert>}
    </div>
  );
}

function PolicyForm({ clusterId, maxAge, onDone }: { clusterId: string; maxAge: number; onDone: () => void }) {
  const update = useUpdateBackupPolicy(clusterId);
  const [value, setValue] = useState(String(maxAge));
  const [error, setError] = useState("");
  return (
    <form
      className="mt-3 space-y-3 rounded-md bg-slate-50 p-3 dark:bg-slate-800/50"
      onSubmit={async (e) => {
        e.preventDefault();
        setError("");
        const n = Number(value);
        if (!Number.isInteger(n) || n < 1 || n > 720) {
          setError(tr("c.backups.backups.geef_een_aantal_uren_van"));
          return;
        }
        try {
          await update.mutateAsync({ max_age_hours: n });
          onDone();
        } catch (err) {
          setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
        }
      }}
    >
      <div className="max-w-xs">
        <Label htmlFor={`maxage-${clusterId}`}>{tr("c.backups.backups.maximale_leeftijd_in_uren")}</Label>
        <Input id={`maxage-${clusterId}`} type="number" min={1} max={720} value={value} onChange={(e) => setValue(e.target.value)} />
        <p className="mt-1 text-xs text-slate-500">{tr("c.backups.backups.n192_uur_8_dagen_past")}</p>
      </div>
      {error && <Alert>{error}</Alert>}
      <div className="flex gap-2">
        <Button type="submit" disabled={update.isPending}>
          {tr("common.opslaan")}</Button>
        <Button type="button" variant="ghost" onClick={onDone}>
          {tr("common.annuleren")}</Button>
      </div>
    </form>
  );
}

// BackupTable is één regel per bewaakte VM, met de laatste controle.
export function BackupTable({
  items,
  showCluster = true,
  isAdmin = false,
}: {
  items: BackupItem[];
  showCluster?: boolean;
  isAdmin?: boolean;
}) {
  const runs = useVerifyRuns();
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.node")}</th>
            {showCluster && <th className={thClass}>{tr("common.cluster")}</th>}
            <th className={thClass}>{tr("common.stand")}</th>
            <th className={thClass}>{tr("c.backups.backups.nieuwste_back_up")}</th>
            <th className={`${thClass} text-right`}>{tr("c.backups.backups.aantal")}</th>
            <th className={thClass}>{tr("c.backups.backups.laatste_controle")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((it) => (
            <tr key={`${it.connection_id}/${it.vmid}`}>
              <td className={tdClass}>
                {it.node ? (
                  <Link href={`/nodes/detail?id=${it.node.id}`} className={linkClass}>
                    {it.node.name}
                  </Link>
                ) : (
                  <span>{it.label || it.name || tr("c.backups.backups.naamloos")}</span>
                )}
                <div className="text-xs text-slate-500">
                  VM {it.vmid}
                  {it.watched && tr("c.backups.backups.ook_bewaakt")}
                </div>
              </td>
              {showCluster && (
                <td className={tdClass}>
                  {it.cluster ? (
                    <Link href={`/clusters/detail?id=${it.cluster.id}`} className="hover:underline">
                      {it.cluster.name}
                    </Link>
                  ) : (
                    none
                  )}
                </td>
              )}
              <td className={tdClass}>
                <FreshnessBadge freshness={it.freshness} title={it.reason || undefined} />
                {it.freshness !== "ok" && it.reason && (
                  <div className="mt-1 max-w-xs text-xs text-slate-500">{it.reason}</div>
                )}
              </td>
              <td className={tdClass}>
                <Latest v={it.latest} />
              </td>
              <td className={`${tdClass} text-right tabular-nums`}>{it.count}</td>
              <td className={tdClass}>
                <LastVerification it={it} running={runningFor(runs.data, it.node?.id)} isAdmin={isAdmin} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
