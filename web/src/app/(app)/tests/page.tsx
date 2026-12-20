"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { RunBadge, reportHref } from "@/components/failover/Failover";
import { QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { PageHeader, Select } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { runResults, type TestRun } from "@/lib/failover";
import { useTestRuns } from "@/lib/verify";
import { tr, fmtLocale } from "@/lib/tr";

type Kind = components["schemas"]["TestRunKind"];
type Result = components["schemas"]["TestRunResult"];

const kinds: Record<Kind, string> = {
  "failover.test": tr("p.tests.failovertest"),
  "disaster.run": tr("p.tests.rampoefening"),
  "backup.verify": tr("p.tests.back_upcontrole"),
  "dr.rehearsal": tr("p.tests.dr_repetitie"),
};

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });
const linkClass = "text-brand-600 hover:underline dark:text-brand-500";

export default function TestsPage() {
  return (
    <Suspense>
      <TestsInner />
    </Suspense>
  );
}

function TestsInner() {
  const params = useSearchParams();
  const [kind, setKind] = useState<Kind | "">(() => {
    const k = params.get("kind");
    return k && k in kinds ? (k as Kind) : "";
  });
  const [result, setResult] = useState<Result | "">("");
  const q = useTestRuns({ kind: kind || undefined, result: result || undefined, limit: 200 });

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.tests.tests")}
        description={tr("p.tests.elke_failovertest_rampoefening_dr_repeti")}
      />
      <div className="flex flex-wrap items-center gap-3">
        <Select aria-label={tr("common.soort")} className="w-48" value={kind} onChange={(e) => setKind(e.target.value as Kind | "")}>
          <option value="">{tr("p.tests.alle_soorten")}</option>
          {Object.entries(kinds).map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </Select>
        <Select aria-label={tr("common.uitkomst")} className="w-44" value={result} onChange={(e) => setResult(e.target.value as Result | "")}>
          <option value="">{tr("p.tests.elke_uitkomst")}</option>
          {Object.entries(runResults).map(([r, { label }]) => (
            <option key={r} value={r}>
              {label}
            </option>
          ))}
        </Select>
      </div>
      <QueryState q={q}>
        {q.data && (
          <>
            <RunTable runs={q.data} empty={kind || result ? tr("p.tests.geen_runs_met_deze_filters") : tr("p.tests.nog_geen_tests_gedraaid")} />
            {q.data.length === 200 && (
              <p className="text-sm text-slate-500">{tr("p.tests.alleen_de_nieuwste_200_runs")}</p>
            )}
          </>
        )}
      </QueryState>
    </div>
  );
}

function RunTable({ runs, empty }: { runs: TestRun[]; empty: string }) {
  return (
    <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.uitkomst")}</th>
            <th className={thClass}>{tr("p.tests.wat")}</th>
            <th className={thClass}>{tr("common.cluster")}</th>
            <th className={thClass}>{tr("common.gestart")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {runs.map((r) => (
            <tr key={r.id} className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
              <td className={`${tdClass} whitespace-nowrap`}>
                <RunBadge run={r} />
                {r.restored === false && <div className="mt-1 text-xs text-red-700 dark:text-red-300">{tr("p.tests.niet_hersteld")}</div>}
              </td>
              <td className={tdClass}>
                <div className="text-xs text-slate-500">{kinds[r.kind]}</div>
                <Link href={reportHref(r.id)} className={`font-medium ${linkClass}`}>
                  {what(r)}
                </Link>
                {r.summary && (
                  <div className="mt-0.5 max-w-xl text-xs break-words text-slate-600 dark:text-slate-400">{r.summary}</div>
                )}
              </td>
              <td className={tdClass}>
                <Clusters run={r} />
              </td>
              <td className={`${tdClass} whitespace-nowrap text-slate-600 tabular-nums dark:text-slate-400`}>
                {fmt.format(new Date(r.created_at))}
                {r.trigger === "schedule" && <div className="text-xs text-slate-500 dark:text-slate-400">{tr("p.tests.gepland")}</div>}
              </td>
            </tr>
          ))}
          {runs.length === 0 && (
            <tr>
              <td colSpan={4} className="px-3 py-6 text-center text-sm text-slate-500">
                {empty}
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}

// what is de naam van de test, of de node waarvan de back-up gecontroleerd werd.
function what(r: TestRun) {
  if (r.disaster) return r.disaster.name;
  if (r.rehearsal) return r.rehearsal.name;
  if (r.definition) return r.definition.name;
  return r.hostname || tr("p.tests.back_up");
}

// Clusters toont bij een rampoefening elk cluster dat ze mat.
function Clusters({ run }: { run: TestRun }) {
  const others = (run.disaster?.clusters ?? []).filter((c) => c.id !== run.cluster_id);
  return (
    <div className="space-y-0.5">
      {run.cluster_id ? (
        <Link href={`/clusters/detail?id=${run.cluster_id}`} className={linkClass}>
          {run.cluster_name}
        </Link>
      ) : (
        <span className="text-slate-500">{run.cluster_name || "–"}</span>
      )}
      {others.map((c) => (
        <div key={c.id} className="text-xs">
          <Link href={`/clusters/detail?id=${c.id}`} className={linkClass}>
            {c.name}
          </Link>
        </div>
      ))}
    </div>
  );
}
