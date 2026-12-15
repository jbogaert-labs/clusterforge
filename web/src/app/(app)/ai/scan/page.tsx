"use client";

import Link from "next/link";
import { useState } from "react";
import { ActionCard } from "@/components/ai/ActionCard";
import { AiStatusLine, JobProgress } from "@/components/ai/parts";
import { Markdown } from "@/components/Markdown";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, cx, PageHeader } from "@/components/ui";
import { jobLive, severityOrder, severityTone, useAiScans, useStartAiScan, type AiAction, type AiFinding, type AiScan } from "@/lib/ai";
import { auditTimeFmt } from "@/lib/audit";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// De AI-scan (plugin ai, Jonas 7/12): het lokale model leest de hele
// toestand van ClusterForge (clusters, agents, alarmen, logs, versies),
// weegt de impact en stelt fixes voor. Een fix gebeurt pas als een
// beheerder ze bevestigt.
export default function AiScanPage() {
  const admin = useIsAdmin();
  const scans = useAiScans(admin);
  const start = useStartAiScan();
  const [pick, setPick] = useState("");
  const live = jobLive(scans.data?.job);
  const items = scans.data?.items ?? [];
  const scan = items.find((s) => s.id === pick) ?? items[0];

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.ai.scan.ai_scan")}
        description={tr("p.ai.scan.het_lokale_model_leest_alles")}
        actions={
          admin && (
            <Button onClick={() => start.mutate()} disabled={start.isPending || live}>
              {live ? tr("p.ai.scan.scan_loopt") : tr("p.ai.scan.scan_starten")}
            </Button>
          )
        }
      />
      <AiStatusLine />
      {!admin ? (
        <Alert kind="info">{tr("p.ai.scan.de_ai_scan_is_voor")}</Alert>
      ) : (
        <QueryState q={scans}>
          {start.isError && <Alert>{start.error.message}</Alert>}
          {scans.data?.job && (live || scans.data.job.status !== "done") && <JobProgress job={scans.data.job} canCancel />}
          {items.length === 0 ? (
            !live && <Empty>{tr("p.ai.scan.nog_geen_scan_een_scan")}</Empty>
          ) : (
            <div className="grid gap-6 lg:grid-cols-[14rem_minmax(0,1fr)]">
              <aside className="space-y-1">
                <h2 className="mb-2 text-sm font-semibold">{tr("p.ai.scan.scans")}</h2>
                {items.map((s) => (
                  <button
                    key={s.id}
                    type="button"
                    onClick={() => setPick(s.id)}
                    className={cx(
                      "block w-full rounded-md px-3 py-2 text-left text-sm",
                      s.id === scan?.id ? "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-white" : "hover:bg-slate-100 dark:hover:bg-slate-800",
                    )}
                  >
                    <span className="font-medium">{auditTimeFmt.format(new Date(s.created_at))}</span>
                    <span className="mt-0.5 block text-xs text-slate-500">
                      {s.findings.length} {s.findings.length === 1 ? tr("common.bevinding") : tr("p.ai.scan.bevindingen")}
                      {s.actions.some((a) => a.status === "pending") ? tr("p.ai.scan.voorstellen_open", { count: s.actions.filter((a) => a.status === "pending").length }) : ""}
                    </span>
                  </button>
                ))}
              </aside>
              {scan && <ScanView scan={scan} />}
            </div>
          )}
        </QueryState>
      )}
    </div>
  );
}

function ScanView({ scan }: { scan: AiScan }) {
  const byId = new Map(scan.actions.map((a) => [a.id, a]));
  const used = new Set(scan.findings.flatMap((f) => f.actions));
  const loose = scan.actions.filter((a) => !used.has(a.id));
  const findings = [...scan.findings].sort((a, b) => severityOrder[a.severity] - severityOrder[b.severity]);
  return (
    <div className="min-w-0 space-y-4">
      <Card title={tr("common.samenvatting")}>
        <Markdown text={scan.summary || tr("p.ai.scan.geen_samenvatting")} />
        <p className="mt-3 text-xs text-slate-500">
          {tr("p.ai.scan.k_tekens_van_de_toestand", { model: scan.model, Math: Math.round(scan.input_chars / 1000) })}
          {scan.dropped.length > 0 ? tr("p.ai.scan.niet_gelezen_te_groot_voor", { v: scan.dropped.join(", ") }) : ""}
        </p>
      </Card>
      {findings.length === 0 && <Empty>{tr("p.ai.scan.de_ai_vond_niets_dat")}</Empty>}
      {findings.map((f, i) => (
        <FindingCard key={i} f={f} actions={f.actions.map((id) => byId.get(id)).filter((a): a is AiAction => !!a)} />
      ))}
      {loose.length > 0 && (
        <Card title={tr("p.ai.scan.andere_voorstellen")}>
          <div className="space-y-2">
            {loose.map((a) => (
              <ActionCard key={a.id} a={a} compact />
            ))}
          </div>
        </Card>
      )}
    </div>
  );
}

function FindingCard({ f, actions }: { f: AiFinding; actions: AiAction[] }) {
  return (
    <section className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={severityTone[f.severity]}>{f.severity}</Badge>
        <h3 className="font-semibold">{f.title}</h3>
        {f.link && (
          <Link href={f.link} className="text-xs text-brand-700 underline dark:text-sky-300">
            {tr("common.bekijken")}
          </Link>
        )}
      </div>
      <dl className="mt-2 grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[6rem_minmax(0,1fr)]">
        {f.impact && (
          <>
            <dt className="text-slate-500">{tr("p.ai.scan.impact")}</dt>
            <dd>{f.impact}</dd>
          </>
        )}
        {f.cause && (
          <>
            <dt className="text-slate-500">{tr("p.ai.scan.oorzaak")}</dt>
            <dd>{f.cause}</dd>
          </>
        )}
        {f.fix && (
          <>
            <dt className="text-slate-500">{tr("p.ai.scan.fix")}</dt>
            <dd>
              <Markdown text={f.fix} />
            </dd>
          </>
        )}
      </dl>
      {f.notes.map((n) => (
        <p key={n} className="mt-1 text-xs text-slate-500">
          {n}
        </p>
      ))}
      {actions.length > 0 && (
        <div className="mt-3 space-y-2">
          {actions.map((a) => (
            <ActionCard key={a.id} a={a} compact />
          ))}
        </div>
      )}
    </section>
  );
}
