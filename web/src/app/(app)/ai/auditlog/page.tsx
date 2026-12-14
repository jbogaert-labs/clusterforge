"use client";

import Link from "next/link";
import { AiStatusLine } from "@/components/ai/parts";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, PageHeader } from "@/components/ui";
import { auditKindLabel, sourceLabel, useAiAudit, type AiAuditEntry } from "@/lib/ai";
import { auditTimeFmt } from "@/lib/audit";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// Het auditlog van de AI: elke lezing, elke vraag aan het model, elk
// voorstel en elke uitvoering of weigering, van de assistent, de scan, de
// AI-API en de knoppen in de webinterface.
export default function AiAuditPage() {
  const admin = useIsAdmin();
  const q = useAiAudit(admin);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.ai.auditlog.auditlog_van_de_ai")}
        description={tr("p.ai.auditlog.wat_de_ai_las_wat")}
      />
      <AiStatusLine />
      {!admin ? (
        <Alert kind="info">{tr("p.ai.auditlog.het_auditlog_is_voor_beheerders")}</Alert>
      ) : (
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.ai.auditlog.nog_niets_gebeurd")}</Empty>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
              <table className="w-full text-sm">
                <thead className="border-b border-slate-200 text-left text-xs text-slate-500 dark:border-slate-800">
                  <tr>
                    <th className="px-3 py-2 font-medium">{tr("common.wanneer")}</th>
                    <th className="px-3 py-2 font-medium">{tr("p.ai.auditlog.wie")}</th>
                    <th className="px-3 py-2 font-medium">{tr("common.wat")}</th>
                    <th className="px-3 py-2 font-medium">{tr("p.ai.auditlog.tool")}</th>
                    <th className="px-3 py-2 font-medium">{tr("common.resultaat")}</th>
                    <th className="px-3 py-2 text-right font-medium">{tr("common.duur")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {q.data?.map((e) => (
                    <Row key={e.id} e={e} />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      )}
    </div>
  );
}

function Row({ e }: { e: AiAuditEntry }) {
  const who = e.token_name ? `token ${e.token_name}` : e.username || "ClusterForge";
  const args = e.args && typeof e.args === "object" && Object.keys(e.args as object).length > 0 ? JSON.stringify(e.args, null, 2) : "";
  return (
    <tr className="align-top">
      <td className="px-3 py-2 whitespace-nowrap text-slate-600 dark:text-slate-400">{auditTimeFmt.format(new Date(e.at))}</td>
      <td className="px-3 py-2">
        <span className="block">{who}</span>
        <span className="text-xs text-slate-500">
          {sourceLabel[e.source] ?? e.source}
          {e.ip ? ` · ${e.ip}` : ""}
        </span>
      </td>
      <td className="px-3 py-2">
        <Badge tone={e.kind === "execute" ? "blue" : e.kind === "reject" ? "slate" : e.kind === "propose" ? "amber" : "slate"}>
          {auditKindLabel[e.kind] ?? e.kind}
        </Badge>
      </td>
      <td className="px-3 py-2">
        <span className="font-mono text-xs">{e.tool}</span>
        {args && (
          <details className="mt-1">
            <summary className="cursor-pointer text-xs text-slate-500">{tr("p.ai.auditlog.invoer")}</summary>
            <pre className="mt-1 max-w-md overflow-x-auto rounded bg-slate-50 p-2 font-mono text-[11px] dark:bg-slate-800">{args}</pre>
          </details>
        )}
      </td>
      <td className="px-3 py-2">
        {e.ok ? <Badge tone="green">{tr("p.ai.auditlog.ok")}</Badge> : <Badge tone="red">{tr("common.mislukt")}</Badge>}
        {e.status > 0 && <span className="ml-1 text-xs text-slate-500">HTTP {e.status}</span>}
        {e.error && <span className="mt-0.5 block text-xs text-red-700 dark:text-red-300">{e.error}</span>}
        {e.kind === "execute" && e.job_id && (
          <Link href={`/taken/detail?id=${e.job_id}`} className="mt-0.5 block text-xs underline">
            {tr("p.ai.auditlog.taak_bekijken")}</Link>
        )}
      </td>
      <td className="px-3 py-2 text-right whitespace-nowrap text-slate-500">{e.duration_ms >= 1000 ? `${(e.duration_ms / 1000).toFixed(1)} s` : `${e.duration_ms} ms`}</td>
    </tr>
  );
}
