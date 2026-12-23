"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { SyncPlan, SyncResults } from "@/components/cron/Sync";
import { RunBadge, runDuration, RunNow, RunOutput, where } from "@/components/cron/Managed";
import { ago, EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import {
  jobInputOf,
  runReasonLabel,
  useDeleteCronJob,
  useManagedCronJob,
  useRunCronJob,
  useSaveCronJob,
  useStopCronRun,
  type ManagedCronJob,
} from "@/lib/cronjobs";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale, hours } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

export default function CronJobPage() {
  return (
    <Suspense>
      <CronJobInner />
    </Suspense>
  );
}

function CronJobInner() {
  const id = useSearchParams().get("id") ?? "";
  const router = useRouter();
  const q = useManagedCronJob(id);
  const isAdmin = useIsAdmin();
  const totp = useProdTotp();
  const run = useRunCronJob();
  const save = useSaveCronJob();
  const del = useDeleteCronJob();
  const [open, setOpen] = useState<string | null>(null);
  const [confirm, setConfirm] = useState("");
  const [deleting, setDeleting] = useState(false);
  const j = q.data?.job;
  const prod = j?.cluster_environment === "prod";
  const confirmed = !prod || (j ? prodConfirmed(j.cluster_slug, confirm, totp) : false);

  return (
    <QueryState q={q}>
      {j && (
        <div className="space-y-6">
          <PageHeader
            title={j.name}
            description={
              <span className="flex flex-wrap items-center gap-2">
                {tr("p.cronjobs.job.beheerde_cronjob_in")}{" "}
                <Link href={`/clusters/detail?id=${j.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                  {j.cluster_name}
                </Link>
                <EnvBadge env={j.cluster_environment} />
                {!j.enabled && <Badge>{tr("common.uit_2")}</Badge>}
              </span>
            }
            actions={
              isAdmin && (
                <div className="flex flex-wrap gap-2">
                  <RunNow j={j} run={run} />
                  <Link
                    href={`/cronjobs/bewerken?id=${j.id}`}
                    className="inline-flex items-center rounded-md border border-slate-300 px-3.5 py-2 text-sm font-medium dark:border-slate-700"
                  >
                    {tr("common.bewerken")}</Link>
                </div>
              )
            }
          />
          {run.isError && <Alert>{run.error.message}</Alert>}
          {run.isSuccess && <p className="text-sm text-slate-600 dark:text-slate-400">{tr("p.cronjobs.job.gestart_op", { data: run.data.join(", ") })}</p>}
          {j.missed_at && (
            <Alert>
              {tr("p.cronjobs.job.de_run_van")}{" "}{timeFmt.format(new Date(j.missed_at))} {" "}{tr("p.cronjobs.job.is_niet_gestart_staat_de")}</Alert>
          )}

          <Card title={tr("p.cronjobs.job.de_job")}>
            <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[auto_1fr]">
              <dt className="text-slate-500">{tr("common.wanneer")}</dt>
              <dd>
                {j.describe} <span className="font-mono text-xs text-slate-500">({j.schedule})</span>
                {j.next_run && (
                  <span className="text-slate-500">{tr("p.cronjobs.job.volgende_run")}{" "}{timeFmt.format(new Date(j.next_run))}</span>
                )}
              </dd>
              <dt className="text-slate-500">{tr("common.waar")}</dt>
              <dd>{where(j)}</dd>
              {j.sync ? (
                <>
                  <dt className="text-slate-500">{tr("p.cronjobs.job.sync")}</dt>
                  <dd>
                    <span className="font-mono text-xs">{j.sync.source}</span> {" "}{tr("p.cronjobs.job.naar")}{" "}
                    {j.sync.to_cluster_name ? tr("p.cronjobs.job.alle_nodes_van", { to_cluster_name: j.sync.to_cluster_name }) : tr("p.cronjobs.job.de_andere_nodes_van_het")}{tr("p.cronjobs.job.in")}{" "}
                    <span className="font-mono text-xs">{j.sync.target}</span>
                  </dd>
                  <dt className="text-slate-500">{tr("p.cronjobs.job.opties")}</dt>
                  <dd>
                    {[
                      j.sync.delete ? tr("p.cronjobs.job.weghalen_op_het_doel_wat") : tr("p.cronjobs.job.niets_weghalen_op_het_doel"),
                      j.sync.exclude.length > 0 ? tr("p.cronjobs.job.niet_mee", { v: j.sync.exclude.join(", ") }) : "",
                      j.sync.bwlimit_mb > 0 ? tr("p.cronjobs.job.hoogstens_mbs", { v: j.sync.bwlimit_mb }) : "",
                    ]
                      .filter((x) => x !== "")
                      .join("; ")}
                  </dd>
                  {j.sync.before ? (
                    <>
                      <dt className="text-slate-500">{tr("p.cronjobs.job.eerst_op_de_bron")}</dt>
                      <dd className="font-mono text-xs break-all">{j.sync.before}</dd>
                    </>
                  ) : null}
                </>
              ) : (
                <>
                  <dt className="text-slate-500">{tr("common.gebruiker")}</dt>
                  <dd>{j.user}</dd>
                </>
              )}
              <dt className="text-slate-500">{tr("p.cronjobs.job.tijdslimiet")}</dt>
              <dd>{j.timeout_seconds >= 3600 ? `${hours(j.timeout_seconds / 3600)}` : `${Math.round(j.timeout_seconds / 60)} min`}</dd>
              <dt className="text-slate-500">{tr("p.cronjobs.job.als_hij_mislukt")}</dt>
              <dd>
                {j.retries > 0 ? tr("p.cronjobs.job.keer_opnieuw_proberen_met_een", { retries: j.retries }) : tr("p.cronjobs.job.niet_opnieuw_proberen")}
                {j.alert ? tr("p.cronjobs.job.daarna_een_incident_tot_hij") : tr("p.cronjobs.job.geen_incident")}
              </dd>
              {!j.sync && (
                <>
                  <dt className="text-slate-500">{tr("common.commando")}</dt>
                  <dd>
                    <pre className="overflow-x-auto rounded-md bg-slate-100 p-2 font-mono text-xs whitespace-pre-wrap dark:bg-slate-800">{j.command}</pre>
                  </dd>
                </>
              )}
              <dt className="text-slate-500">{tr("p.cronjobs.job.op_de_nodes")}</dt>
              <dd>
                <ul className="space-y-1">
                  {j.nodes.map((n) => (
                    <li key={n.node_id} className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{n.hostname}</span>
                      {n.has_vip && j.run_on === "vip" && <Badge tone="blue">VIP</Badge>}
                      {n.error ? (
                        <span className="text-amber-700 dark:text-amber-300">{n.error}</span>
                      ) : n.applied ? (
                        <span className="text-slate-500">{tr("p.cronjobs.job.timer_cf_cron_staat_erop", { v: j.id.slice(0, 8) })}</span>
                      ) : (
                        <span className="text-amber-700 dark:text-amber-300">{tr("p.cronjobs.job.wordt_op_de_node_gezet")}</span>
                      )}
                    </li>
                  ))}
                </ul>
              </dd>
            </dl>
            {isAdmin && (
              <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-4 dark:border-slate-800">
                {prod && <ProdConfirm slug={j.cluster_slug} value={confirm} onChange={setConfirm} />}
                <Button
                  variant="secondary"
                  disabled={!confirmed || save.isPending}
                  onClick={() =>
                    save.mutate({ id: j.id, clusterId: j.cluster_id, body: { ...jobInputOf(j), enabled: !j.enabled, confirm: prod ? confirm : undefined } })
                  }
                >
                  {j.enabled ? tr("p.cronjobs.job.uitzetten") : tr("p.cronjobs.job.aanzetten")}
                </Button>
                {deleting ? (
                  <>
                    <span className="text-sm">{tr("p.cronjobs.job.de_timer_gaat_weg_van")}</span>
                    <Button
                      variant="danger"
                      disabled={!confirmed || del.isPending}
                      onClick={() => del.mutate({ id: j.id, confirm: prod ? confirm : undefined }, { onSuccess: () => router.push("/cronjobs") })}
                    >
                      {tr("p.cronjobs.job.echt_weghalen")}</Button>
                    <Button variant="ghost" onClick={() => setDeleting(false)}>
                      {tr("common.annuleren")}</Button>
                  </>
                ) : (
                  <Button variant="secondary-danger" onClick={() => setDeleting(true)}>
                    {tr("common.weghalen")}</Button>
                )}
                {save.isError && <Alert>{save.error.message}</Alert>}
                {del.isError && <Alert>{del.error.message}</Alert>}
              </div>
            )}
          </Card>

          {j.sync && isAdmin && <SyncPlan j={j} />}

          <Card title={tr("p.cronjobs.job.runs")}>
            {(q.data?.runs ?? []).length === 0 ? (
              <p className="text-sm text-slate-500">{tr("p.cronjobs.job.nog_geen_runs")}</p>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead className="border-b border-slate-200 dark:border-slate-800">
                    <tr>
                      <th className={thClass}>{tr("common.gestart")}</th>
                      <th className={thClass}>{tr("common.node")}</th>
                      <th className={thClass}>{tr("common.uitkomst")}</th>
                      <th className={thClass}>{tr("common.duur")}</th>
                      <th className={thClass}>{tr("p.cronjobs.job.hoe")}</th>
                      <th className={thClass} />
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {(q.data?.runs ?? []).map((r) => (
                      <RunRow
                        key={r.id}
                        j={j}
                        canStop={isAdmin}
                        open={open === r.id}
                        onToggle={() => setOpen(open === r.id ? null : r.id)}
                        r={r}
                      />
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </div>
      )}
    </QueryState>
  );
}

function RunRow({
  j,
  r,
  canStop,
  open,
  onToggle,
}: {
  j: ManagedCronJob;
  r: Parameters<typeof RunBadge>[0]["r"];
  canStop: boolean;
  open: boolean;
  onToggle: () => void;
}) {
  return (
    <>
      <tr>
        <td className={tdClass} title={timeFmt.format(new Date(r.started_at))}>
          {ago(r.started_at)}
        </td>
        <td className={tdClass}>{r.hostname}</td>
        <td className={tdClass}>
          <RunBadge r={r} />
          {r.sync.length > 0 && <SyncResults results={r.sync} />}
        </td>
        <td className={tdClass}>{runDuration(r) ?? "–"}</td>
        <td className={tdClass}>{runReasonLabel[r.reason]}</td>
        <td className={`${tdClass} whitespace-nowrap`}>
          <button type="button" className="text-sm text-brand-700 hover:underline dark:text-sky-300" onClick={onToggle}>
            {open ? tr("p.cronjobs.job.verbergen") : r.result === "running" ? tr("p.cronjobs.job.volgen") : tr("p.cronjobs.job.uitvoer")}
          </button>
          {canStop && r.result === "running" && <StopRun j={j} id={r.id} />}
        </td>
      </tr>
      {open && (
        <tr>
          <td colSpan={6} className={tdClass}>
            <RunOutput id={r.id} />
          </td>
        </tr>
      )}
    </>
  );
}

// StopRun stopt een lopende run, met de bevestiging op prod.
function StopRun({ j, id }: { j: ManagedCronJob; id: string }) {
  const stop = useStopCronRun();
  const totp = useProdTotp();
  const prod = j.cluster_environment === "prod";
  const [asking, setAsking] = useState(false);
  const [confirm, setConfirm] = useState("");
  if (stop.isSuccess) return <span className="ml-3 text-sm text-slate-500">{tr("p.cronjobs.job.wordt_gestopt")}</span>;
  if (asking) {
    return (
      <div className="mt-2 space-y-2 whitespace-normal">
        {prod && <ProdConfirm slug={j.cluster_slug} value={confirm} onChange={setConfirm} />}
        <div className="flex gap-2">
          <Button
            variant="danger"
            disabled={stop.isPending || (prod && !prodConfirmed(j.cluster_slug, confirm, totp))}
            onClick={() => stop.mutate({ id, confirm: prod ? confirm : undefined })}
          >
            {tr("p.cronjobs.job.echt_stoppen")}</Button>
          <Button variant="ghost" onClick={() => setAsking(false)}>
            {tr("common.annuleren")}</Button>
        </div>
        {stop.isError && <Alert>{stop.error.message}</Alert>}
      </div>
    );
  }
  return (
    <button type="button" className="ml-3 text-sm text-red-700 hover:underline dark:text-red-300" onClick={() => setAsking(true)}>
      {tr("p.cronjobs.job.stoppen")}</button>
  );
}
