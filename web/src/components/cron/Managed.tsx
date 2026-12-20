"use client";

import Link from "next/link";
import { useState } from "react";
import { until } from "@/components/cron/Cron";
import { ago, Empty, EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card } from "@/components/ui";
import {
  runOnLabel,
  runResultInfo,
  useCronRun,
  useManagedCronJobs,
  type CronRunSummary,
  type ManagedCronJob,
} from "@/lib/cronjobs";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

export function RunBadge({ r }: { r: CronRunSummary }) {
  const info = runResultInfo[r.result];
  const exit = r.result === "failed" && r.exit_code !== null ? ` (${r.exit_code})` : "";
  return (
    <Badge tone={info.tone}>
      {info.label}
      {exit}
    </Badge>
  );
}

export function runDuration(r: CronRunSummary) {
  if (!r.ended_at) return null;
  const s = Math.max(0, Math.round((new Date(r.ended_at).getTime() - new Date(r.started_at).getTime()) / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} u ${Math.floor((s % 3600) / 60)} min`;
}

// where zegt waar een job draait.
export function where(j: ManagedCronJob) {
  if (j.run_on === "node") return tr("c.cron.managed.op", { node_hostname: j.node_hostname || tr("c.cron.managed.een_node") });
  return runOnLabel[j.run_on];
}

function NodeStates({ j }: { j: ManagedCronJob }) {
  return (
    <ul className="space-y-1">
      {j.nodes.map((n) => (
        <li key={n.node_id} className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-medium">{n.hostname}</span>
          {n.has_vip && j.run_on === "vip" && <Badge tone="blue">VIP</Badge>}
          {n.last_run ? (
            <>
              <RunBadge r={n.last_run} />
              <span className="text-xs text-slate-500" title={timeFmt.format(new Date(n.last_run.started_at))}>
                {ago(n.last_run.started_at)}
              </span>
            </>
          ) : (
            j.run_on !== "vip" || n.has_vip ? <span className="text-xs text-slate-500">{tr("c.cron.managed.nog_niet_gedraaid")}</span> : null
          )}
          {n.error !== "" ? (
            <span className="text-xs text-amber-700 dark:text-amber-300">{n.error}</span>
          ) : (
            !n.applied && <span className="text-xs text-amber-700 dark:text-amber-300">{tr("c.cron.managed.wordt_op_de_node_gezet")}</span>
          )}
        </li>
      ))}
    </ul>
  );
}

// ManagedCard is de lijst met beheerde jobs bovenaan Cronjobs.
export function ManagedCard({ cluster }: { cluster: string }) {
  const q = useManagedCronJobs();
  const isAdmin = useIsAdmin();
  const jobs = (q.data ?? []).filter((j) => cluster === "" || j.cluster_id === cluster);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.cron.managed.beheerde_cronjobs")}</span>
          {isAdmin && (
            <Link href="/cronjobs/bewerken" className="text-sm font-normal text-brand-700 hover:underline dark:text-sky-300">
              {tr("c.cron.managed.cronjob_toevoegen")}</Link>
          )}
        </span>
      }
    >
      <QueryState q={q}>
        {jobs.length === 0 ? (
          <Empty>
            {tr("c.cron.managed.nog_geen_beheerde_cronjobs_een")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.wanneer")}</th>
                  <th className={thClass}>{tr("common.waar")}</th>
                  <th className={thClass}>{tr("c.cron.managed.nodes_en_laatste_run")}</th>
                  <th className={thClass}>{tr("common.volgende")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {jobs.map((j) => (
                  <tr key={j.id}>
                    <td className={tdClass}>
                      <Link href={`/cronjobs/job?id=${j.id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                        {j.name}
                      </Link>
                      <div className="mt-1 flex flex-wrap items-center gap-1 text-xs text-slate-500">
                        {j.cluster_name}
                        <EnvBadge env={j.cluster_environment} />
                        {j.sync && (
                          <span title={tr("c.cron.managed.naar", { source: j.sync.source, to_cluster_name: j.sync.to_cluster_name || tr("common.de_andere_nodes") })}>
                            <Badge tone="blue">{j.sync.to_cluster_name ? tr("c.cron.managed.sync_naar", { to_cluster_name: j.sync.to_cluster_name }) : tr("c.cron.managed.sync")}</Badge>
                          </span>
                        )}
                        {!j.enabled && <Badge>{tr("common.uit_2")}</Badge>}
                        {j.running > 0 && <Badge tone="blue">{tr("c.cron.managed.loopt_nu")}</Badge>}
                        {j.failures_24h > 0 && <Badge tone="red">{tr("c.cron.managed.mislukt_in_24_u", { failures_24h: j.failures_24h })}</Badge>}
                        {j.missed_at && (
                          <span title={tr("c.cron.managed.de_run_van_is_niet", { timeFmt: timeFmt.format(new Date(j.missed_at)) })}>
                            <Badge tone="amber">{tr("c.cron.managed.run_gemist")}</Badge>
                          </span>
                        )}
                        {j.retries > 0 && <span>{tr("c.cron.managed.herhaalt", { retries: j.retries })}</span>}
                      </div>
                    </td>
                    <td className={tdClass}>
                      <div>{j.describe}</div>
                      <div className="font-mono text-xs text-slate-500">{j.schedule}</div>
                    </td>
                    <td className={tdClass}>{where(j)}</td>
                    <td className={tdClass}>
                      <NodeStates j={j} />
                    </td>
                    <td className={`${tdClass} whitespace-nowrap`}>
                      {j.next_run ? (
                        <span title={timeFmt.format(new Date(j.next_run))}>{until(j.next_run)}</span>
                      ) : (
                        <span className="text-slate-500 dark:text-slate-400">–</span>
                      )}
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

// RunOutput toont de uitvoer van één run.
export function RunOutput({ id }: { id: string }) {
  const q = useCronRun(id);
  const r = q.data;
  return (
    <QueryState q={q}>
      {r && (
        <div className="space-y-2">
          {r.output_hidden ? (
            <Alert>{tr("c.cron.managed.deze_job_draait_als_root")}</Alert>
          ) : r.output === "" ? (
            <p className="text-sm text-slate-500">{r.result === "running" ? tr("c.cron.managed.nog_geen_uitvoer") : tr("c.cron.managed.geen_uitvoer")}</p>
          ) : (
            <pre className="max-h-96 overflow-auto rounded-md bg-slate-950 p-3 font-mono text-xs whitespace-pre-wrap text-slate-100">
              {r.live && <span className="text-sky-300">{tr("c.cron.managed.loopt_nog_de_uitvoer_ververst")}</span>}
              {r.output_truncated && <span className="text-slate-500 dark:text-slate-400">{tr("c.cron.managed.alleen_de_laatste_64_kib")}</span>}
              {r.output}
            </pre>
          )}
        </div>
      )}
    </QueryState>
  );
}

// RunNow is de knop Nu uitvoeren, met de bevestiging op prod.
export function RunNow({ j, run }: { j: ManagedCronJob; run: { mutate: (v: { id: string; confirm?: string }) => void; isPending: boolean } }) {
  const prod = j.cluster_environment === "prod";
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const [asking, setAsking] = useState(false);
  if (prod && asking) {
    return (
      <div className="w-full space-y-2">
        <ProdConfirm slug={j.cluster_slug} value={confirm} onChange={setConfirm} />
        <div className="flex gap-2">
          <Button disabled={!prodConfirmed(j.cluster_slug, confirm, totp) || run.isPending} onClick={() => run.mutate({ id: j.id, confirm })}>
            {tr("c.cron.managed.nu_uitvoeren")}</Button>
          <Button variant="ghost" onClick={() => setAsking(false)}>
            {tr("common.annuleren")}</Button>
        </div>
      </div>
    );
  }
  return (
    <Button disabled={run.isPending} onClick={() => (prod ? setAsking(true) : run.mutate({ id: j.id }))}>
      {run.isPending ? tr("common.bezig_3") : tr("c.cron.managed.nu_uitvoeren")}
    </Button>
  );
}
