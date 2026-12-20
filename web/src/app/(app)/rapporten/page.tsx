"use client";

import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { GradeBadge } from "@/components/risk/Risk";
import { Badge, Button, Card, PageHeader, Select } from "@/components/ui";
import { freshnessInfo } from "@/lib/backups";
import { formatWhen } from "@/lib/docs";
import { runResults } from "@/lib/failover";
import {
  goalText,
  measuredText,
  monthLabel,
  recentMonths,
  runKinds,
  tally,
  useRecoveryReport,
  type RecoveryReport,
  type RecoveryReportCluster,
} from "@/lib/reports";
import { severityInfo } from "@/lib/risk";
import { duration } from "@/lib/verify";
import { tr } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-sky-300 print:text-inherit print:no-underline";

export default function ReportsPage() {
  return (
    <Suspense>
      <ReportsInner />
    </Suspense>
  );
}

// De maand staat in de URL, zodat een link naar een rapport blijft werken.
function ReportsInner() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const month = params.get("maand") ?? "";
  const q = useRecoveryReport(month);
  const r = q.data;
  const shown = r?.month ?? month;
  const saved = r?.saved_months ?? [];

  return (
    <div className="space-y-6">
      <div className="print:hidden">
        <PageHeader
          title={tr("p.rapporten.rapporten")}
          description={tr("p.rapporten.herstelbaarheid_per_maand_back_ups")}
          actions={
            <>
              <Select
                aria-label={tr("p.rapporten.maand")}
                value={shown}
                onChange={(e) => router.replace(`${pathname}?maand=${e.target.value}`)}
                className="w-60"
              >
                {recentMonths(saved).map((m) => (
                  <option key={m} value={m}>
                    {monthLabel(m)}
                    {saved.includes(m) ? tr("p.rapporten.bewaard") : ""}
                  </option>
                ))}
              </Select>
              <Button variant="secondary" onClick={() => window.print()} disabled={!r}>
                {tr("common.afdrukken")}</Button>
            </>
          }
        />
      </div>
      <QueryState q={q}>{r && <Recovery r={r} />}</QueryState>
    </div>
  );
}

function statusLine(r: RecoveryReport) {
  if (r.saved) return tr("p.rapporten.bewaard_op_zo_stond_het", { formatWhen: formatWhen(r.generated_at) });
  if (r.running) return tr("p.rapporten.de_maand_loopt_nog_berekend", { formatWhen: formatWhen(r.generated_at) });
  return tr("p.rapporten.voor_deze_maand_is_geen", { formatWhen: formatWhen(r.generated_at) });
}

function Recovery({ r }: { r: RecoveryReport }) {
  return (
    <article className="space-y-6">
      <header>
        <h2 className="text-xl font-semibold tracking-tight">{tr("p.rapporten.herstelbaarheid", { monthLabel: monthLabel(r.month) })}</h2>
        <p className="mt-1 text-sm text-slate-600 dark:text-slate-400">{statusLine(r)}</p>
      </header>
      {r.clusters.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.rapporten.in_deze_maand_was_er")}</p>
      ) : (
        <>
          <Summary r={r} />
          {r.clusters.map((c) => (
            <ClusterReport key={c.id} c={c} month={r.month} />
          ))}
        </>
      )}
    </article>
  );
}

function Count({ total, passed }: { total: number; passed: number }) {
  if (total === 0) return <span className="text-slate-500 dark:text-slate-400">{tr("common.geen_2")}</span>;
  return (
    <Badge tone={passed === total ? "green" : "amber"}>
      {tr("p.rapporten.van", { passed, total })}</Badge>
  );
}

function Met({ met }: { met: boolean | null }) {
  if (met === null) return null;
  return <Badge tone={met ? "green" : "red"}>{met ? tr("p.rapporten.gehaald") : tr("p.rapporten.niet_gehaald")}</Badge>;
}

function Summary({ r }: { r: RecoveryReport }) {
  return (
    <Card title={tr("p.rapporten.samenvatting")}>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.cluster")}</th>
              <th className={thClass}>{tr("p.rapporten.back_ups_vers")}</th>
              <th className={thClass}>{tr("common.controles")}</th>
              <th className={thClass}>{tr("p.rapporten.failovertests")}</th>
              <th className={thClass}>{tr("p.rapporten.rampoefeningen")}</th>
              <th className={thClass}>{tr("p.rapporten.dr_repetities")}</th>
              <th className={thClass}>{tr("p.rapporten.rto_en_rpo")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {r.clusters.map((c) => {
              const fresh = c.backups.filter((b) => b.freshness === "ok").length;
              return (
                <tr key={c.id}>
                  <td className={tdClass}>
                    <div className="font-medium">{c.name}</div>
                    <div className="mt-1 flex flex-wrap gap-1">
                      <EnvBadge env={c.environment} />
                      <GradeBadge score={c.score} grade={c.grade} />
                    </div>
                  </td>
                  <td className={tdClass}>
                    {c.backups.length === 0 ? (
                      <span className="text-slate-500 dark:text-slate-400">{tr("common.geen_2")}</span>
                    ) : (
                      <Badge tone={fresh === c.backups.length ? "green" : "amber"}>
                        {tr("p.rapporten.van_2", { fresh, count: c.backups.length })}</Badge>
                    )}
                  </td>
                  <td className={tdClass}>
                    <Count {...tally(c.runs, "backup.verify")} />
                  </td>
                  <td className={tdClass}>
                    <Count {...tally(c.runs, "failover.test")} />
                  </td>
                  <td className={tdClass}>
                    <Count {...tally(c.runs, "disaster.run")} />
                  </td>
                  <td className={tdClass}>
                    <Count {...tally(c.runs, "dr.rehearsal")} />
                  </td>
                  <td className={`${tdClass} whitespace-nowrap`}>
                    {c.dr ? (
                      <div className="space-y-1">
                        <Measure label="RTO" value={c.dr.rto_seconds} goal={c.rto_target_minutes} met={c.dr.rto_met} />
                        <Measure label="RPO" value={c.dr.rpo_seconds} goal={c.rpo_target_hours * 60} met={c.dr.rpo_met} />
                      </div>
                    ) : (
                      <span className="text-slate-500 dark:text-slate-400">{tr("p.rapporten.niet_gemeten")}</span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.bij_de_tests_staat_hoeveel", { monthLabel: monthLabel(r.month) })}</p>
    </Card>
  );
}

function Measure({ label, value, goal, met }: { label: string; value: number | null; goal: number; met: boolean | null }) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-8 text-xs font-medium text-slate-500">{label}</span>
      {value === null ? <span className="text-slate-500 dark:text-slate-400">{tr("p.rapporten.niet_gemeten")}</span> : duration(value)}
      <span className="text-xs text-slate-500">{tr("p.rapporten.doel")}{" "}{goalText(goal)}</span>
      <Met met={met} />
    </div>
  );
}

function RecoveryLine({ c }: { c: RecoveryReportCluster }) {
  const goals =
    c.rto_target_minutes || c.rpo_target_hours
      ? tr("p.rapporten.de_doelen_zijn_een_rto", { goalText: goalText(c.rto_target_minutes), goalText2: goalText(c.rpo_target_hours * 60) })
      : tr("p.rapporten.dit_cluster_heeft_geen_doel");
  const dr = c.dr;
  if (!dr) {
    return (
      <p className="text-sm text-slate-700 dark:text-slate-300">
        {tr("p.rapporten.nog_geen_dr_repetitie_heeft", { goals })}</p>
    );
  }
  return (
    <div className="space-y-2 text-sm text-slate-700 dark:text-slate-300">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span>
          <span className="font-medium">RTO</span> {dr.rto_seconds !== null ? duration(dr.rto_seconds) : tr("p.rapporten.niet_gemeten")} {" "}{tr("p.rapporten.doel_2")}{" "}
          {goalText(c.rto_target_minutes)}) <Met met={dr.rto_met} />
        </span>
        <span>
          <span className="font-medium">RPO</span> {dr.rpo_seconds !== null ? duration(dr.rpo_seconds) : tr("p.rapporten.niet_gemeten")} {" "}{tr("p.rapporten.doel_2")}{" "}
          {goalText(c.rpo_target_hours * 60)}) <Met met={dr.rpo_met} />
        </span>
      </div>
      <p className="text-slate-600 dark:text-slate-400">
        {tr("p.rapporten.gemeten_in_de_sandbox_op", { formatWhen: formatWhen(dr.finished_at) })}{" "}
        <Link href={`/tests/detail?id=${dr.run_id}`} className={linkClass}>
          {dr.name || tr("p.rapporten.zonder_naam")}
        </Link>
        .
      </p>
    </div>
  );
}

function ClusterReport({ c, month }: { c: RecoveryReportCluster; month: string }) {
  return (
    <section className="space-y-4 print:break-before-page">
      <h3 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
        <Link href={`/clusters/detail?id=${c.id}`} className={linkClass}>
          {c.name}
        </Link>
        <EnvBadge env={c.environment} />
        <GradeBadge score={c.score} grade={c.grade} />
      </h3>
      <RecoveryLine c={c} />

      <Card title={tr("common.back_ups")}>
        {c.backups.length === 0 ? (
          <p className="text-sm text-slate-500">
            {tr("p.rapporten.geen_vm_van_dit_cluster")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.node")}</th>
                  <th className={thClass}>{tr("p.rapporten.nieuwste_back_up")}</th>
                  <th className={thClass}>{tr("common.stand")}</th>
                  <th className={thClass}>{tr("common.laatste_controle")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {c.backups.map((b) => {
                  const f = freshnessInfo[b.freshness];
                  const v = b.last_verification;
                  return (
                    <tr key={`${b.connection}-${b.vmid}`}>
                      <td className={tdClass}>
                        <div className="font-medium">{b.node || `VM ${b.vmid}`}</div>
                        <div className="text-xs text-slate-500">
                          VM {b.vmid} · {b.connection}
                        </div>
                      </td>
                      <td className={tdClass}>
                        {b.time ? (
                          <>
                            <div>{formatWhen(b.time)}</div>
                            <div className="text-xs text-slate-500">
                              {b.storage} · {b.count} {b.count === 1 ? "back-up" : "back-ups"}
                            </div>
                          </>
                        ) : (
                          <span className="text-slate-500 dark:text-slate-400">{tr("common.geen_2")}</span>
                        )}
                      </td>
                      <td className={tdClass}>
                        <Badge tone={f.tone}>{f.label}</Badge>
                      </td>
                      <td className={tdClass}>
                        {v ? (
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge tone={runResults[v.result as keyof typeof runResults]?.tone ?? "slate"}>
                              {runResults[v.result as keyof typeof runResults]?.label ?? v.result}
                            </Badge>
                            <span className="text-xs text-slate-500">
                              {v.finished_at ? formatWhen(v.finished_at) : ""}
                              {v.recovery_seconds !== null ? tr("common.f.hersteltijd_suffix", { v: duration(v.recovery_seconds) }) : ""}
                            </span>
                          </div>
                        ) : (
                          <span className="text-slate-500 dark:text-slate-400">{tr("common.nooit")}</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card title={tr("p.rapporten.tests_in", { monthLabel: monthLabel(month) })}>
        {c.runs.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.rapporten.in_deze_maand_liep_er")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.wanneer")}</th>
                  <th className={thClass}>{tr("p.rapporten.test")}</th>
                  <th className={thClass}>{tr("p.rapporten.uitslag")}</th>
                  <th className={thClass}>{tr("p.rapporten.gemeten")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {c.runs.map((run) => {
                  const res = runResults[run.result];
                  return (
                    <tr key={run.id}>
                      <td className={`${tdClass} whitespace-nowrap`}>{formatWhen(run.finished_at)}</td>
                      <td className={tdClass}>
                        <div className="text-xs text-slate-500">
                          {runKinds[run.kind]}
                          {run.trigger === "schedule" ? tr("p.rapporten.gepland") : ""}
                        </div>
                        <Link href={`/tests/detail?id=${run.id}`} className={linkClass}>
                          {run.name || runKinds[run.kind]}
                        </Link>
                      </td>
                      <td className={tdClass}>
                        <Badge tone={res.tone}>{res.label}</Badge>
                      </td>
                      <td className={`${tdClass} text-slate-600 dark:text-slate-400`}>{measuredText(run)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card title={tr("p.rapporten.open_risico_s")}>
        {c.risks.length === 0 ? (
          <p className="text-sm text-slate-500">
            {tr("p.rapporten.geen_open_risico_s_op")}</p>
        ) : (
          <ul className="space-y-2 text-sm">
            {c.risks.map((f, i) => {
              const sev = severityInfo[f.severity];
              return (
                <li key={`${f.check}-${i}`} className="flex items-start gap-2">
                  <Badge tone={sev.tone}>{sev.label}</Badge>
                  <span>{f.text}</span>
                </li>
              );
            })}
          </ul>
        )}
      </Card>
    </section>
  );
}
