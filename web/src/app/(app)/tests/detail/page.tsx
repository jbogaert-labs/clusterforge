"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { HistoryCard } from "@/components/audit/AuditList";
import { BackupReport } from "@/components/backups/Verify";
import { DisasterReportView } from "@/components/disaster/Disaster";
import { RehearsalReportView } from "@/components/disaster/Rehearsal";
import { Checks, expectation, RunBadge } from "@/components/failover/Failover";
import { QueryState } from "@/components/inventory/bits";
import { Steps } from "@/components/jobs/Steps";
import { Alert, Button, Card, PageHeader, cx } from "@/components/ui";
import {
  list,
  probeText,
  seconds,
  stillDown,
  useRestoreTestRun,
  useTestRun,
  type FailoverDefinition,
  type FailoverMeasurements,
  type TestRun,
  type TestRunEvent,
} from "@/lib/failover";
import { stillDown as disasterStillDown } from "@/lib/disaster";
import { useIsAdmin } from "@/lib/inventory";
import { jobActive, useCancelJob, useJob } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function TestRunPage() {
  return (
    <Suspense>
      <TestRunInner />
    </Suspense>
  );
}

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "medium" });
const dlClass = "grid gap-x-4 gap-y-2.5 text-sm sm:grid-cols-[9rem_1fr]";
const dtClass = "text-slate-500";
const linkClass = "text-brand-600 hover:underline dark:text-brand-500";

function TestRunInner() {
  const id = useSearchParams().get("id") ?? "";
  const run = useTestRun(id);
  const isAdmin = useIsAdmin();
  const job = useJob(run.data?.job_id ?? "");
  const cancel = useCancelJob();
  const restore = useRestoreTestRun();
  if (id === "") return <Alert>{tr("p.tests.detail.geen_testrun_opgegeven")}</Alert>;
  const isBackup = run.data?.kind === "backup.verify";
  const disaster = run.data?.disaster ?? null;
  const rehearsal = run.data?.rehearsal ?? null;
  const skipped = run.data?.result === "skipped";
  const vm = run.data?.definition?.scenario === "vm_hard_stop";
  const restartAll = run.data?.definition?.scenario === "restart_all";

  return (
    <QueryState q={run}>
      {run.data && (
        <div className="space-y-6">
          <div className="text-sm">
            {isBackup ? (
              <Link href="/back-ups" className="text-slate-500 hover:underline">
                {tr("p.tests.detail.back_ups")}</Link>
            ) : run.data.cluster_id ? (
              <Link href={`/clusters/detail?id=${run.data.cluster_id}`} className="text-slate-500 hover:underline">
                ← {run.data.cluster_name}
              </Link>
            ) : (
              <span className="text-slate-500">{run.data.cluster_name}</span>
            )}
          </div>
          <PageHeader
            title={
              isBackup
                ? tr("p.tests.detail.back_upcontrole", { hostname: run.data.hostname || run.data.cluster_name })
                : disaster
                  ? tr("p.tests.detail.rampoefening", { name: disaster.name })
                  : rehearsal
                    ? tr("p.tests.detail.dr_repetitie", { name: rehearsal.name || rehearsal.cluster_name })
                    : tr("p.tests.detail.failovertest", { name: run.data.definition?.name ?? "" })
            }
            description={
              <span className="inline-flex flex-wrap items-center gap-2">
                <RunBadge run={run.data} />
                {job.data?.cancel_requested && jobActive(job.data.status) && (
                  <span>{isBackup || rehearsal ? tr("p.tests.detail.wordt_afgebroken_en_opgeruimd") : tr("p.tests.detail.wordt_afgebroken_en_hersteld")}</span>
                )}
                <span>{fmt.format(new Date(run.data.created_at))}</span>
                {run.data.trigger === "schedule" && <span className="text-slate-500 dark:text-slate-400">{tr("p.tests.detail.gepland_in_het_testvenster")}</span>}
                {run.data.requested_by && <span className="text-slate-500 dark:text-slate-400">{tr("p.tests.detail.door", { requested_by: run.data.requested_by })}</span>}
              </span>
            }
            actions={
              isAdmin && (
                <>
                  {job.data && jobActive(job.data.status) && !job.data.cancel_requested && (
                    <Button
                      variant="danger"
                      disabled={cancel.isPending}
                      onClick={async () => {
                        const question = isBackup
                          ? tr("p.tests.detail.controle_afbreken_clusterforge_zet_de")
                          : rehearsal
                            ? tr("p.tests.detail.dr_repetitie_afbreken_clusterforge_zet")
                          : disaster
                            ? disaster.kind === "host_down"
                              ? tr("p.tests.detail.rampoefening_afbreken_clusterforge_start")
                              : disaster.kind === "vip_loss"
                                ? tr("p.tests.detail.rampoefening_afbreken_clusterforge_start_2")
                                : tr("p.tests.detail.rampoefening_afbreken_clusterforge_zet_m", { unit: disaster.unit || tr("common.de_dienst") })
                            : vm
                            ? tr("p.tests.detail.test_afbreken_clusterforge_start_de")
                            : restartAll
                            ? tr("p.tests.detail.test_afbreken_de_herstart_is")
                            : tr("p.tests.detail.test_afbreken_clusterforge_zet_meteen", { unit: run.data?.definition?.unit || tr("common.de_dienst") });
                        if (await askConfirm(question)) cancel.mutate(job.data!.id);
                      }}
                    >
                      {tr("p.tests.detail.afbreken")}</Button>
                  )}
                  {!isBackup && run.data.restored === false && !restore.data && (
                    <Button variant="danger" disabled={restore.isPending} onClick={() => restore.mutate(run.data!.id)}>
                      {tr("p.tests.detail.opnieuw_herstellen")}</Button>
                  )}
                </>
              )
            }
          />
          {!isBackup && run.data.restored === false && (
            <Alert>
              {tr("p.tests.detail.niet_volledig_hersteld")}{" "}
              {disaster ? disasterStillDown(disaster) : stillDown(run.data.definition, run.data.hostname)}.
            </Alert>
          )}
          {restore.error && <Alert>{restore.error.message}</Alert>}
          {restore.data && (
            <Alert kind="info">
              {tr("p.tests.detail.herstel_gestart")}{" "}
              <Link href={`/taken/detail?id=${restore.data.id}`} className="underline">
                {tr("p.tests.detail.taak_volgen")}</Link>
            </Alert>
          )}
          {skipped ? (
            <>
              <Alert kind="info">
                {run.data.summary}
                <span className="block">{tr("p.tests.detail.er_is_niets_veranderd_er")}</span>
              </Alert>
              {run.data.checks.length > 0 && <Precheck checks={run.data.checks} />}
            </>
          ) : isBackup ? (
            <BackupReport run={run.data} isAdmin={isAdmin} />
          ) : rehearsal ? (
            <RehearsalReportView run={run.data} d={rehearsal} />
          ) : disaster ? (
            <>
              <DisasterReportView run={run.data} d={disaster} />
              {run.data.checks.length > 0 && <Precheck checks={run.data.checks} />}
            </>
          ) : (
            run.data.definition &&
            run.data.measurements && (
              <>
                <Summary run={run.data} d={run.data.definition} m={run.data.measurements} />
                <Timeline run={run.data} m={run.data.measurements} />
                {run.data.checks.length > 0 && <Precheck checks={run.data.checks} />}
              </>
            )
          )}
          {job.data && (
            <div className="space-y-4">
              <h2 className="flex flex-wrap items-baseline justify-between gap-2 text-base font-semibold">
                <span>{tr("p.tests.detail.stappen")}</span>
                <Link href={`/taken/detail?id=${job.data.id}`} className={`text-sm font-normal ${linkClass}`}>
                  {tr("p.tests.detail.taak_openen")}</Link>
              </h2>
              <Steps job={job.data} />
            </div>
          )}
          {run.data.job_id && <HistoryCard filter={{ job: run.data.job_id }} isAdmin={isAdmin} />}
        </div>
      )}
    </QueryState>
  );
}

function Summary({ run, d, m }: { run: TestRun; d: FailoverDefinition; m: FailoverMeasurements }) {
  return (
    <Card>
      <dl className={dlClass}>
        <dt className={dtClass}>{tr("p.tests.detail.test")}</dt>
        <dd>
          {d.description} <span className="font-mono text-xs">{d.vip}</span>
          {run.hostname && <span className="text-slate-500"> {" "}{tr("p.tests.detail.eigenaar_was", { hostname: run.hostname })}</span>}
          <div className="text-xs text-slate-500">{tr("p.tests.detail.probe")}{" "}{probeText(d.probe)}</div>
        </dd>
        <dt className={dtClass}>{tr("p.tests.detail.verwacht")}</dt>
        <dd>{expectation(d)}</dd>
        <dt className={dtClass}>{tr("p.tests.detail.resultaat")}</dt>
        <dd className={cx(run.result === "fail" || run.result === "error" ? "text-red-700 dark:text-red-300" : "")}>
          {run.summary || (run.job_status === "queued" ? tr("p.tests.detail.de_test_wacht_op_zijn") : tr("p.tests.detail.de_test_loopt"))}
        </dd>
        {m.downtime_ms !== null && m.downtime_ms !== undefined && (
          <>
            <dt className={dtClass}>{tr("p.tests.detail.onbereikbaar")}</dt>
            <dd className="tabular-nums">{seconds(m.downtime_ms)}</dd>
          </>
        )}
        {m.restart && <Restart r={m.restart} />}
        {m.writes && <Writes w={m.writes} restart={!!m.restart} />}
        {m.takeover_node && (
          <>
            <dt className={dtClass}>{tr("p.tests.detail.overgenomen_door")}</dt>
            <dd>
              {m.takeover_node_id ? (
                <Link href={`/nodes/detail?id=${m.takeover_node_id}`} className={linkClass}>
                  {m.takeover_node}
                </Link>
              ) : (
                m.takeover_node
              )}
              {m.takeover_ms !== null && <span className="text-slate-500"> {" "}{tr("p.tests.detail.bevestigd_na", { seconds: seconds(m.takeover_ms) })}</span>}
            </dd>
          </>
        )}
        {m.returned_to && (
          <>
            <dt className={dtClass}>{tr("p.tests.detail.daarna_op")}</dt>
            <dd>
              {m.returned_to}
              {m.failback_ms !== null && m.failback_ms > 0 && (
                <span className="text-slate-500"> {" "}{tr("p.tests.detail.onderbreking_bij_de_terugkeer", { seconds: seconds(m.failback_ms) })}</span>
              )}
            </dd>
          </>
        )}
        {run.finished_at && (
          <>
            <dt className={dtClass}>{tr("common.klaar")}</dt>
            <dd>{fmt.format(new Date(run.finished_at))}</dd>
          </>
        )}
      </dl>
    </Card>
  );
}

// Restart is wat alles herstarten zag: wanneer de nodes terug waren, wanneer
// de database weer gezond was, en wat ClusterForge daarvoor deed.
function Restart({ r }: { r: NonNullable<FailoverMeasurements["restart"]> }) {
  const recovered =
    r.began !== ""
      ? tr("p.tests.detail.clusterforge_begon_opnieuw_op_de", { title: r.title, began: r.began }) +
        (r.started.length > 0 ? tr("p.tests.detail.en_startte_mariadb_daarna_op", { list: list(r.started) }) : "")
      : r.started.length > 0
        ? tr("p.tests.detail.clusterforge_startte_mariadb_opnieuw_op", { list: list(r.started) })
        : r.engine === "postgresql"
          ? tr("p.tests.detail.niet_nodig_patroni_koos_zelf")
          : tr("p.tests.detail.niet_nodig_galera_kwam_vanzelf");
  return (
    <>
      <dt className={dtClass}>{tr("p.tests.detail.nodes_terug")}</dt>
      <dd>
        <span className="tabular-nums">{r.back_ms !== null ? `na ${seconds(r.back_ms)}` : tr("p.tests.detail.niet_allemaal_binnen_de_meting")}</span>
        <div className="text-xs text-slate-500 tabular-nums">
          {r.nodes
            .map(
              (n) =>
                `${n.hostname}${n.arbiter ? tr("common.f.scheidsrechter_suffix") : ""} ${
                  n.error ? n.error : n.back_ms !== null ? `na ${seconds(n.back_ms)}` : tr("p.tests.detail.niet_terug")
                }`,
            )
            .join(" · ")}
        </div>
      </dd>
      <dt className={dtClass}>{tr("p.tests.detail.database_gezond")}</dt>
      <dd className={cx("tabular-nums", r.healthy_ms === null && "text-red-700 dark:text-red-300")}>
        {r.healthy_ms !== null ? `na ${seconds(r.healthy_ms)}` : tr("p.tests.detail.niet_binnen_de_meting")}
        {r.healthy_ms === null && r.reason && <span className="block text-xs">{r.reason}</span>}
      </dd>
      <dt className={dtClass}>{tr("p.tests.detail.opnieuw_begonnen")}</dt>
      <dd className={cx(r.recover_error && "text-red-700 dark:text-red-300")}>
        {r.recover_error ? tr("p.tests.detail.lukte_niet", { recover_error: r.recover_error }) : recovered}
      </dd>
    </>
  );
}

// Writes is de schrijftest: hoe lang schrijven via het VIP van de database
// niet lukte, en of er een bevestigde rij verloren ging. Bij alles
// herstarten schrijft hij tot de herstart en kijkt hij daarna na.
function Writes({ w, restart }: { w: NonNullable<FailoverMeasurements["writes"]>; restart: boolean }) {
  const lost = w.lost ?? null;
  return (
    <>
      {restart ? (
        <>
          <dt className={dtClass}>{tr("p.tests.detail.schrijven")}</dt>
          <dd>
            {tr("p.tests.detail.tot_de_herstart")}<div className="text-xs text-slate-500">
              {tr("p.tests.detail.schreef_elke_halve_seconde_een", { node: w.node, title: w.title })}{" "}
              <span className="font-mono">
                {w.vip}:{w.port}
              </span>{" "}
              {tr("p.tests.detail.en_keek_na_de_herstart")}</div>
          </dd>
        </>
      ) : (
        <>
          <dt className={dtClass}>{tr("p.tests.detail.schrijven")}</dt>
          <dd>
            <span className="tabular-nums">
              {w.downtime_ms === null
                ? tr("p.tests.detail.niet_gemeten")
                : !w.recovered
                  ? tr("p.tests.detail.lukte_niet_meer_tot_het")
                  : w.downtime_ms === 0
                    ? tr("p.tests.detail.lukte_steeds")
                    : tr("p.tests.detail.lukte_niet_2", { seconds: seconds(w.downtime_ms) })}
            </span>
            {w.failback_ms !== null && w.failback_ms > 0 && (
              <span className="text-slate-500"> {" "}{tr("p.tests.detail.bij_de_terugkeer_niet", { seconds: seconds(w.failback_ms) })}</span>
            )}
            <div className="text-xs text-slate-500">
              {tr("p.tests.detail.schreef_elke_halve_seconde_een", { node: w.node, title: w.title })}{" "}
              <span className="font-mono">
                {w.vip}:{w.port}
              </span>
              {tr("p.tests.detail.van_de_pogingen_sinds_de", { failed: w.failed, attempts: w.attempts })}</div>
          </dd>
        </>
      )}
      <dt className={dtClass}>{tr("p.tests.detail.rijen")}</dt>
      <dd className={cx("tabular-nums", lost !== null && lost > 0 && "text-red-700 dark:text-red-300")}>
        {lost === null ? (
          <>
            {tr("p.tests.detail.bevestigd_niet_nagekeken", { confirmed: w.confirmed })}<span className="block text-xs text-slate-500">{w.check_error}</span>
          </>
        ) : lost > 0 ? (
          <>
            {tr("p.tests.detail.van_de_bevestigde_rijen_verloren", { lost, confirmed: w.confirmed })}{w.lost_seqs.length > 0 && <span className="block text-xs">{tr("p.tests.detail.volgnummers", { lost_seqs: w.lost_seqs.join(", ") })}</span>}
          </>
        ) : (
          tr("p.tests.detail.alle_bevestigde_rijen_zijn_er", { confirmed: w.confirmed })
        )}
        {w.extra > 0 && (
          <span className="block text-xs text-slate-500">
            {w.extra === 1 ? tr("p.tests.detail.n1_rij_kwam_aan") : tr("p.tests.detail.rijen_kwamen_aan", { extra: w.extra })} {" "}{tr("p.tests.detail.zonder_dat_de_bevestiging_terugkwam")}</span>
        )}
      </dd>
    </>
  );
}

// Precheck is dichtgeklapt als alles in orde was.
function Precheck({ checks }: { checks: TestRun["checks"] }) {
  const failed = checks.filter((c) => !c.ok).length;
  return (
    <Card>
      <details open={failed > 0}>
        <summary className="cursor-pointer text-base font-semibold">
          {tr("p.tests.detail.voorcontrole")}{" "}
          <span className="text-sm font-normal text-slate-500">
            {failed === 0 ? tr("p.tests.detail.alle_controles_in_orde", { count: checks.length }) : tr("p.tests.detail.van_controles_mislukt", { failed, count: checks.length })}
          </span>
        </summary>
        <div className="mt-4">
          <Checks checks={checks} />
        </div>
      </details>
    </Card>
  );
}

const markers: Record<TestRunEvent["kind"], { color: string; label: string } | null> = {
  fault: { color: "bg-red-600", label: tr("p.tests.detail.storing") },
  takeover: { color: "bg-brand-600", label: tr("p.tests.detail.overname") },
  clear: { color: "bg-slate-500", label: tr("p.tests.detail.herstel") },
  ready: { color: "bg-slate-400", label: tr("p.tests.detail.node_klaar") },
  return: { color: "bg-violet-600", label: tr("p.tests.detail.terugkeer") },
  db_ready: { color: "bg-teal-600", label: tr("p.tests.detail.database_gezond") },
  node_back: { color: "bg-amber-500", label: tr("p.tests.detail.node_terug") },
  db_recover: { color: "bg-indigo-600", label: tr("p.tests.detail.opnieuw_begonnen") },
  down: null,
  up: null,
  step: null,
  write_down: null,
  write_up: null,
};

// Timeline toont de probe als horizontale balk, groen of rood, met
// markeringen voor de storing, de overname, het herstel en de terugkeer.
// Liep er een schrijftest, dan staat die eronder als tweede balk.
function Timeline({ run, m }: { run: TestRun; m: FailoverMeasurements }) {
  const events = run.timeline;
  // Bij alles herstarten heeft de schrijftest geen balk.
  const writes = m.writes?.segments ?? [];
  const writeBar = !!m.writes && !m.restart;
  if (m.probe.length === 0 && events.length === 0) return null;
  const end = Math.max(m.end_ms, ...m.probe.map((s) => s.to_ms), ...writes.map((s) => s.to_ms), ...events.map((e) => e.t_ms), 1);
  const pct = (ms: number) => `${Math.min(100, Math.max(0, (ms / end) * 100))}%`;
  const expectAt = m.expect_ms > 0 && m.expect_ms < end ? m.expect_ms : null;
  const bar = (segs: FailoverMeasurements["probe"], label: string, ok: string, bad: string) => (
    <div className="relative h-6 overflow-hidden rounded bg-slate-100 dark:bg-slate-800" aria-label={label}>
      {segs.map((s, i) => (
        <div
          key={i}
          className={cx("absolute inset-y-0", s.ok ? "bg-emerald-500" : "bg-red-500")}
          style={{ left: pct(s.from_ms), width: `calc(${pct(s.to_ms - s.from_ms)} + 1px)` }}
          title={tr("p.tests.detail.van_tot", { ok: s.ok ? ok : bad, seconds: seconds(s.from_ms), seconds2: seconds(s.to_ms) })}
        />
      ))}
    </div>
  );
  return (
    <Card title={tr("common.tijdlijn")}>
      <div className="space-y-4">
        <div className="relative space-y-1.5 pt-5">
          {bar(m.probe, tr("p.tests.detail.probe_tijdens_de_test"), tr("p.tests.detail.bereikbaar"), tr("p.tests.detail.onbereikbaar"))}
          {writeBar && bar(writes, tr("p.tests.detail.schrijven_via", { vip: m.writes!.vip }), tr("p.tests.detail.schrijven_lukt"), tr("p.tests.detail.schrijven_lukt_niet"))}
          {expectAt !== null && (
            <div className="absolute top-3 bottom-0 border-l-2 border-dashed border-amber-500" style={{ left: pct(expectAt) }}>
              <span
                className={cx(
                  "absolute -top-3 text-[10px] whitespace-nowrap text-amber-700 dark:text-amber-300",
                  expectAt / end > 0.8 ? "right-1" : "left-1",
                )}
              >
                {tr("p.tests.detail.verwacht_2", { seconds: seconds(expectAt) })}</span>
            </div>
          )}
          {events.map((e, i) => {
            const mk = markers[e.kind];
            if (!mk) return null;
            return (
              <div
                key={i}
                className={cx("absolute top-4 bottom-0 w-0.5", mk.color)}
                style={{ left: pct(e.t_ms) }}
                title={`${seconds(e.t_ms)}: ${e.text}`}
              />
            );
          })}
        </div>
        <div className="flex justify-between text-xs text-slate-500 tabular-nums">
          <span>0 s</span>
          <span>{seconds(end)}</span>
        </div>
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-600 dark:text-slate-400">
          <Legend color="bg-emerald-500" label={tr("p.tests.detail.vip_bereikbaar")} />
          <Legend color="bg-red-500" label={tr("p.tests.detail.vip_onbereikbaar")} />
          {writeBar && <span>{tr("p.tests.detail.onderste_balk_schrijven_via", { vip: m.writes!.vip })}</span>}
          {Object.values(markers)
            .filter((x) => x && events.some((e) => markers[e.kind] === x))
            .map((x) => (
              <Legend key={x!.label} color={x!.color} label={x!.label} thin />
            ))}
        </div>
        <ol className="space-y-1 text-sm">
          {events.map((e, i) => (
            <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-2">
              <span className="text-right whitespace-nowrap text-slate-500 tabular-nums">+{seconds(e.t_ms)}</span>
              <span>{e.text}</span>
            </li>
          ))}
        </ol>
      </div>
    </Card>
  );
}

function Legend({ color, label, thin = false }: { color: string; label: string; thin?: boolean }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span aria-hidden className={cx("inline-block h-3", thin ? "w-0.5" : "w-3 rounded-sm", color)} />
      {label}
    </span>
  );
}
