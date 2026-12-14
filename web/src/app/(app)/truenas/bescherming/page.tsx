"use client";

import { Suspense } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { TrueNASGate, tnTime, useTrueNASRunner } from "@/components/truenas-bits";
import { Badge, Button, Card, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { scheduleText, tnDate, useTrueNASGet, type TNOtherTask, type TNSnapshotTask, type TNTaskState, type TrueNASServer } from "@/lib/truenas";
import { tr } from "@/lib/tr";

export default function TrueNASProtectionPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.truenas.bescherming.bescherming")} description={tr("p.truenas.bescherming.de_snapshot_taken_cloud_sync")} />
      <Suspense>
        <TrueNASGate>{(s) => <ProtectionView key={s.node_id} srv={s} />}</TrueNASGate>
      </Suspense>
    </div>
  );
}

type Runner = ReturnType<typeof useTrueNASRunner>;

function stateOf(t: { state?: TNTaskState; job?: TNOtherTask["job"] }) {
  const st = t.state?.state ?? t.job?.state;
  const at = tnDate(t.state?.datetime ?? t.job?.time_finished ?? t.job?.time_started);
  const err = t.state?.error ?? t.job?.error;
  return { st, at, err };
}

function StateCell({ t }: { t: { state?: TNTaskState; job?: TNOtherTask["job"] } }) {
  const { st, at, err } = stateOf(t);
  if (!st) return <span className="text-slate-500">{tr("p.truenas.bescherming.nog_niet_gelopen")}</span>;
  const tone = st === "FINISHED" || st === "SUCCESS" ? "green" : st === "RUNNING" ? "blue" : st === "PENDING" ? "slate" : "red";
  return (
    <div>
      <Badge tone={tone}>{st}</Badge> {at && <span className="text-xs text-slate-500">{tnTime.format(at)}</span>}
      {err && <div className="text-xs break-words text-red-700 dark:text-red-400">{err.split("\n")[0]}</div>}
    </div>
  );
}

function Actions({ ns, t, admin, runner }: { ns: string; t: { id: number; enabled: boolean }; admin: boolean; runner: Runner }) {
  if (!admin) return null;
  const runMethod = ns === "cloudsync" ? "cloudsync.sync" : `${ns}.run`;
  return (
    <div className="flex gap-1">
      <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method: runMethod, args: [t.id] })}>
        {tr("common.nu_uitvoeren")}
      </Button>
      <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method: `${ns}.update`, args: [t.id, { enabled: !t.enabled }] })}>
        {t.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
      </Button>
    </div>
  );
}

function ProtectionView({ srv }: { srv: TrueNASServer }) {
  const id = srv.node_id;
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const runner = useTrueNASRunner(id);
  const snaps = useTrueNASGet<TNSnapshotTask[]>(id, "pool.snapshottask.query");
  const cloud = useTrueNASGet<TNOtherTask[]>(id, "cloudsync.query");
  const rsync = useTrueNASGet<TNOtherTask[]>(id, "rsynctask.query");
  const repl = useTrueNASGet<TNOtherTask[]>(id, "replication.query");
  return (
    <div className="space-y-6">
      {runner.banner}
      <Card title={tr("p.truenas.bescherming.snapshot_taken")}>
        <QueryState q={snaps}>
          {(snaps.data ?? []).length === 0 ? (
            <Empty>{tr("p.truenas.bescherming.geen_snapshot_taken_zonder_kun")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.truenas.bescherming.dataset")}</th>
                    <th className={thClass}>{tr("common.schema")}</th>
                    <th className={thClass}>{tr("common.bewaren_2")}</th>
                    <th className={thClass}>{tr("common.laatste")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody>
                  {(snaps.data ?? []).map((t) => (
                    <tr key={t.id} className={t.enabled ? "" : "opacity-60"}>
                      <td className={tdClass}>
                        {t.dataset}
                        {t.recursive && <span className="text-xs text-slate-500"> {tr("p.truenas.bescherming.recursief")}</span>}
                        {!t.enabled && <Badge>{tr("common.uit")}</Badge>}
                      </td>
                      <td className={tdClass}>
                        <span className="font-mono text-xs">{scheduleText(t.schedule)}</span>
                      </td>
                      <td className={tdClass}>
                        {t.lifetime_value} {t.lifetime_unit?.toLowerCase()}
                      </td>
                      <td className={tdClass}>
                        <StateCell t={t} />
                      </td>
                      <td className={tdClass}>
                        <Actions ns="pool.snapshottask" t={t} admin={admin} runner={runner} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      <OtherCard title={tr("p.truenas.bescherming.cloud_sync")} ns="cloudsync" q={cloud} admin={admin} runner={runner} />
      <OtherCard title={tr("p.truenas.bescherming.rsync")} ns="rsynctask" q={rsync} admin={admin} runner={runner} />
      <OtherCard title={tr("p.truenas.bescherming.replicatie")} ns="replication" q={repl} admin={admin} runner={runner} />
    </div>
  );
}

function OtherCard({
  title,
  ns,
  q,
  admin,
  runner,
}: {
  title: string;
  ns: string;
  q: ReturnType<typeof useTrueNASGet<TNOtherTask[]>>;
  admin: boolean;
  runner: Runner;
}) {
  const list = q.data ?? [];
  return (
    <Card title={title}>
      <QueryState q={q}>
        {list.length === 0 ? (
          <Empty>{tr("p.truenas.bescherming.geen_taken")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.taak_2")}</th>
                  <th className={thClass}>{tr("common.schema")}</th>
                  <th className={thClass}>{tr("common.laatste")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody>
                {list.map((t) => (
                  <tr key={t.id} className={t.enabled ? "" : "opacity-60"}>
                    <td className={tdClass}>
                      {t.description || t.name || t.path || `#${t.id}`}
                      {t.direction && <span className="text-xs text-slate-500"> · {t.direction.toLowerCase()}</span>}
                      {t.remotehost && <span className="text-xs text-slate-500"> · {t.remotehost}</span>}
                      {!t.enabled && <Badge>{tr("common.uit")}</Badge>}
                    </td>
                    <td className={tdClass}>
                      <span className="font-mono text-xs">{scheduleText(t.schedule)}</span>
                    </td>
                    <td className={tdClass}>
                      <StateCell t={t} />
                    </td>
                    <td className={tdClass}>
                      <Actions ns={ns} t={t} admin={admin} runner={runner} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}
