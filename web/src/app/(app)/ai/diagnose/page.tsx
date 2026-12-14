"use client";

import Link from "next/link";
import { useState } from "react";
import { ActionCard } from "@/components/ai/ActionCard";
import { AiStatusLine, JobProgress, KillSwitch } from "@/components/ai/parts";
import { Markdown } from "@/components/Markdown";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, cx, PageHeader } from "@/components/ui";
import { jobLive, severities, severityOrder, severityTone, useAiDiagnoses, useAiSettings, useStartAiDiagnose, type AiAction, type AiFinding, type AiScan } from "@/lib/ai";
import { useT } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";

// De AI-diagnose (plugin ai-diagnose, Jonas 13/12): de AI leest de hele
// toestand (alleen lezen) en geeft bevindingen in vijf niveaus, elk met
// oorzaak, impact en een fix met het exacte commando of de diff. Een fix
// gebeurt pas na Ja, als gewone taak met snapshot vooraf en vangrails:
// nooit meerdere clusterleden tegelijk, nooit firewall of SSH, kill-switch.
export default function AiDiagnosePage() {
  const t = useT();
  const admin = useIsAdmin();
  const q = useAiDiagnoses(admin);
  const settings = useAiSettings(admin);
  const start = useStartAiDiagnose();
  const [pick, setPick] = useState("");
  const live = jobLive(q.data?.job);
  const items = q.data?.items ?? [];
  const cur = items.find((s) => s.id === pick) ?? items[0];
  const killed = settings.data?.kill_switch ?? false;

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("aidiag.title")}
        description={t("aidiag.description")}
        actions={
          admin && (
            <Button onClick={() => start.mutate()} disabled={start.isPending || live || killed}>
              {live ? t("aidiag.running") : t("aidiag.start")}
            </Button>
          )
        }
      />
      {!admin ? (
        <Alert kind="info">{t("aidiag.adminOnly")}</Alert>
      ) : (
        <>
          {settings.data && <KillSwitch st={settings.data} />}
          <AiStatusLine />
          <Alert kind="info">{t("aidiag.rules")}</Alert>
          <QueryState q={q}>
            {start.isError && <Alert>{start.error.message}</Alert>}
            {q.data?.job && (live || q.data.job.status !== "done") && <JobProgress job={q.data.job} canCancel />}
            {items.length === 0 ? (
              !live && <Empty>{t("aidiag.empty")}</Empty>
            ) : (
              <div className="grid gap-6 lg:grid-cols-[14rem_minmax(0,1fr)]">
                <aside className="space-y-1">
                  <h2 className="mb-2 text-sm font-semibold">{t("aidiag.list")}</h2>
                  {items.map((s) => (
                    <button
                      key={s.id}
                      type="button"
                      onClick={() => setPick(s.id)}
                      className={cx(
                        "block w-full rounded-md px-3 py-2 text-left text-sm",
                        s.id === cur?.id ? "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-white" : "hover:bg-slate-100 dark:hover:bg-slate-800",
                      )}
                    >
                      <span className="font-medium">{new Date(s.created_at).toLocaleString()}</span>
                      <span className="mt-0.5 block text-xs text-slate-500">
                        {t("aidiag.count", { n: s.findings.length })}
                        {s.actions.some((a) => a.status === "pending") ? ` · ${t("aidiag.open", { n: s.actions.filter((a) => a.status === "pending").length })}` : ""}
                      </span>
                    </button>
                  ))}
                </aside>
                {cur && <DiagnoseView d={cur} />}
              </div>
            )}
          </QueryState>
        </>
      )}
    </div>
  );
}

function DiagnoseView({ d }: { d: AiScan }) {
  const t = useT();
  const byId = new Map(d.actions.map((a) => [a.id, a]));
  const used = new Set(d.findings.flatMap((f) => f.actions));
  const loose = d.actions.filter((a) => !used.has(a.id));
  const findings = [...d.findings].sort((a, b) => (severityOrder[a.severity] ?? 9) - (severityOrder[b.severity] ?? 9));
  const per = (s: string) => d.findings.filter((f) => f.severity === s).length;
  return (
    <div className="min-w-0 space-y-4">
      <Card title={t("aidiag.summary")}>
        <div className="mb-3 flex flex-wrap gap-2">
          {severities.map((s) => (
            <Badge key={s} tone={per(s) > 0 ? severityTone[s] : "slate"}>
              {t(`aidiag.sev.${s}`)}: {per(s)}
            </Badge>
          ))}
        </div>
        <Markdown text={d.summary || t("aidiag.noSummary")} />
        <p className="mt-3 text-xs text-slate-500">
          {t("aidiag.meta", { model: d.model, k: Math.round(d.input_chars / 1000) })}
          {d.dropped.length > 0 ? ` · ${t("aidiag.dropped", { list: d.dropped.join(", ") })}` : ""}
        </p>
      </Card>
      {findings.length === 0 && <Empty>{t("aidiag.nothing")}</Empty>}
      {findings.map((f, i) => (
        <Finding key={i} f={f} actions={f.actions.map((id) => byId.get(id)).filter((a): a is AiAction => !!a)} />
      ))}
      {loose.length > 0 && (
        <Card title={t("aidiag.other")}>
          <div className="space-y-2">
            {loose.map((a) => (
              <ActionCard key={a.id} a={a} compact yesNo />
            ))}
          </div>
        </Card>
      )}
    </div>
  );
}

function Finding({ f, actions }: { f: AiFinding; actions: AiAction[] }) {
  const t = useT();
  return (
    <section className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={severityTone[f.severity] ?? "slate"}>{t(`aidiag.sev.${f.severity}`)}</Badge>
        <h3 className="font-semibold">{f.title}</h3>
        {f.link && (
          <Link href={f.link} className="text-xs text-brand-700 underline dark:text-sky-300">
            {t("aidiag.view")}
          </Link>
        )}
      </div>
      <dl className="mt-2 grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[6rem_minmax(0,1fr)]">
        {f.cause && (
          <>
            <dt className="text-slate-500">{t("aidiag.cause")}</dt>
            <dd>{f.cause}</dd>
          </>
        )}
        {f.impact && (
          <>
            <dt className="text-slate-500">{t("aidiag.impact")}</dt>
            <dd>{f.impact}</dd>
          </>
        )}
        {f.fix && (
          <>
            <dt className="text-slate-500">{t("aidiag.fix")}</dt>
            <dd>
              <Markdown text={f.fix} />
            </dd>
          </>
        )}
      </dl>
      {f.command && (
        <div className="mt-2">
          <p className="text-xs text-slate-500">{t("aidiag.command")}</p>
          <pre className="mt-1 overflow-x-auto rounded bg-slate-50 p-2 font-mono text-[11px] whitespace-pre dark:bg-slate-800">{f.command}</pre>
        </div>
      )}
      {f.notes.map((n) => (
        <p key={n} className="mt-1 text-xs text-slate-500">
          {n}
        </p>
      ))}
      {actions.length > 0 ? (
        <div className="mt-3 space-y-2">
          {actions.map((a) => (
            <ActionCard key={a.id} a={a} compact yesNo />
          ))}
        </div>
      ) : (
        f.severity !== "info" && <p className="mt-2 text-xs text-slate-500">{t("aidiag.manual")}</p>
      )}
    </section>
  );
}
