"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { HistoryCard } from "@/components/audit/AuditList";
import { jobDuration, JobStatusBadge } from "@/components/jobs/JobList";
import { FailedDeploy } from "@/components/jobs/FailedDeploy";
import { ResumeUpdate } from "@/components/jobs/ResumeUpdate";
import { ApplyUnhealthy, applyUnhealthy } from "@/components/jobs/ApplyUnhealthy";
import { Steps } from "@/components/jobs/Steps";
import { QueryState } from "@/components/inventory/bits";
import { Alert, Button, Card, PageHeader } from "@/components/ui";
import { useIsAdmin, useNode } from "@/lib/inventory";
import { useRetryJob } from "@/lib/deploy";
import { jobActive, useCancelJob, useJob, useSkipJobGates } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function JobDetailPage() {
  return (
    <Suspense>
      <JobDetailInner />
    </Suspense>
  );
}

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "medium" });
const dlClass = "grid grid-cols-[9rem_1fr] gap-x-4 gap-y-2.5 text-sm";
const dtClass = "text-slate-500";

function JobDetailInner() {
  const id = useSearchParams().get("id") ?? "";
  const job = useJob(id);
  const isAdmin = useIsAdmin();
  const cancel = useCancelJob();
  const retry = useRetryJob();
  const skipGates = useSkipJobGates();
  if (id === "") return <Alert>{tr("p.taken.detail.geen_taak_opgegeven")}</Alert>;

  return (
    <QueryState q={job}>
      {job.data && (
        <div className="space-y-6">
          <div className="text-sm">
            <Link href="/taken" className="text-slate-500 hover:underline">
              {tr("p.taken.detail.taken")}</Link>
          </div>
          <PageHeader
            title={job.data.title}
            description={
              <span className="inline-flex items-center gap-2">
                <JobStatusBadge status={job.data.status} />
                {job.data.cancel_requested && jobActive(job.data.status) && <span>{tr("p.taken.detail.wordt_geannuleerd")}</span>}
              </span>
            }
            actions={
              isAdmin &&
              (jobActive(job.data.status)
                ? !job.data.cancel_requested && (
                    <Button
                      variant="secondary"
                      disabled={cancel.isPending}
                      onClick={async () => {
                        // Testlijst 3, N24: de knoppen zeggen wat ze doen; "Annuleren" in
                        // het venster liet de taak vroeger gewoon doorlopen.
                        if (
                          await askConfirm(tr("p.taken.detail.deze_taak_stoppen_een_lopende"), {
                            title: tr("p.taken.detail.taak_stoppen"),
                            confirmLabel: tr("p.taken.detail.taak_echt_stoppen"),
                            cancelLabel: tr("p.taken.detail.laten_lopen"),
                            danger: true,
                            undo: tr("p.taken.detail.nee_maar_opnieuw_proberen_gaat"),
                          })
                        )
                          cancel.mutate(job.data!.id);
                      }}
                    >
                      {tr("p.taken.detail.taak_stoppen")}</Button>
                  )
                : job.data.retryable && (
                    <Button disabled={retry.isPending} onClick={() => retry.mutate(job.data!.id)}>
                      {tr("p.taken.detail.opnieuw_proberen")}</Button>
                  ))
            }
          />
          {job.data.status === "failed" && job.data.error && <Alert>{job.data.error}</Alert>}
          {isAdmin && job.data.can_skip_gates && (
            <Card>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="text-sm text-slate-600 dark:text-slate-400">
                  {tr("p.taken.detail.wacht_deze_taak_op_de")}{jobActive(job.data.status) ? "" : tr("p.taken.detail.en_gaat_de_taak_verder")}{tr("p.taken.detail.dit_komt_in_het_logboek")}</p>
                <Button
                  variant="secondary"
                  disabled={skipGates.isPending}
                  onClick={async () => {
                    if (
                      await askConfirm(
                        tr("p.taken.detail.de_load_gate_wacht_tot"),
                        {
                          title: tr("p.taken.detail.toch_doorgaan"),
                          confirmLabel: tr("p.taken.detail.toch_doorgaan"),
                          cancelLabel: tr("p.taken.detail.laten_wachten"),
                          undo: tr("p.taken.detail.nee_in_het_logboek_blijft"),
                        },
                      )
                    )
                      skipGates.mutate(job.data!.id);
                  }}
                >
                  {tr("p.taken.detail.toch_doorgaan")}</Button>
              </div>
            </Card>
          )}
          {job.data.gates_skipped_at && (
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.taken.detail.toch_doorgaan_gekozen_op")}{" "}{fmt.format(new Date(job.data.gates_skipped_at))}{tr("p.taken.detail.de_load_gate_laat_deze")}</p>
          )}
          {skipGates.error && <Alert>{skipGates.error.message}</Alert>}
          {applyUnhealthy(job.data) && <ApplyUnhealthy job={job.data} />}
          {job.data.retryable && (
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.taken.detail.opnieuw_proberen_gaat_verder_bij")}</p>
          )}
          {retry.error && <Alert>{retry.error.message}</Alert>}
          {isAdmin && job.data.kind === "cluster.deploy" && (job.data.status === "failed" || job.data.status === "canceled") && (
            <FailedDeploy job={job.data} />
          )}
          {isAdmin && job.data.kind === "updates.run" && job.data.cluster_id && (job.data.status === "failed" || job.data.status === "canceled") && (
            <ResumeUpdate job={job.data} />
          )}
          <Card>
            <dl className={dlClass}>
              <dt className={dtClass}>{tr("p.taken.detail.gevraagd_door")}</dt>
              <dd>{job.data.requested_by ?? tr("p.taken.detail.systeem")}</dd>
              <dt className={dtClass}>{tr("p.taken.detail.aangemaakt")}</dt>
              <dd>{fmt.format(new Date(job.data.created_at))}</dd>
              <dt className={dtClass}>{tr("common.gestart")}</dt>
              <dd>{job.data.started_at ? fmt.format(new Date(job.data.started_at)) : tr("common.nog_niet")}</dd>
              <dt className={dtClass}>{tr("common.klaar")}</dt>
              <dd>{job.data.finished_at ? fmt.format(new Date(job.data.finished_at)) : tr("common.nog_niet")}</dd>
              <dt className={dtClass}>{tr("common.duur")}</dt>
              <dd className="tabular-nums">{jobDuration(job.data)}</dd>
              {job.data.node_id && <NodeLink id={job.data.node_id} />}
              {job.data.attempts > 1 && (
                <>
                  <dt className={dtClass}>{tr("p.taken.detail.pogingen")}</dt>
                  <dd>{tr("p.taken.detail.hervat_na_een_herstart_van", { attempts: job.data.attempts })}</dd>
                </>
              )}
            </dl>
          </Card>
          <Steps job={job.data} />
          <HistoryCard filter={{ job: job.data.id }} isAdmin={isAdmin} />
        </div>
      )}
    </QueryState>
  );
}

function NodeLink({ id }: { id: string }) {
  const node = useNode(id);
  return (
    <>
      <dt className={dtClass}>{tr("common.node")}</dt>
      <dd>
        <Link href={`/nodes/detail?id=${id}`} className="text-brand-600 hover:underline dark:text-brand-500">
          {node.data?.hostname ?? "…"}
        </Link>
      </dd>
    </>
  );
}
