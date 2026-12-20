"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ExecuteDialog } from "@/components/ai/ActionCard";
import { JobProgress, KillSwitch } from "@/components/ai/parts";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, PageHeader } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  jobLive,
  severities,
  severityTone,
  useAiCve,
  useAiSettings,
  useProposeCveFix,
  useStartAiCve,
  type AiAction,
  type AiCveNote,
} from "@/lib/ai";
import { useT } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";

// AI-advies (plugin ai-diagnose, Jonas 13/12): elke nacht weegt de lokale
// AI de open kwetsbaarheden (apt, images, app-mappen, pentest, netwerkscan):
// uitbuitbaar in deze opstelling, prioriteit en een fix. Oplossen maakt een
// gewone update die pas na Ja start: rolling per cluster, snapshot vooraf.
// KEV en kritiek staan bovenaan.
const exploitTone = { ja: "red", onbekend: "amber", nee: "green" } as const;

export default function AiCvePage() {
  const t = useT();
  const admin = useIsAdmin();
  const q = useAiCve(admin);
  const settings = useAiSettings(admin);
  const start = useStartAiCve();
  const [prio, setPrio] = useState("");
  const [hideNone, setHideNone] = useState(true);
  const live = jobLive(q.data?.job);
  const items = useMemo(
    () => (q.data?.items ?? []).filter((n) => (!prio || n.priority === prio) && (!hideNone || n.fix_kind !== "niets" || n.kev)),
    [q.data, prio, hideNone],
  );
  const per = (p: string) => (q.data?.items ?? []).filter((n) => n.priority === p).length;
  const st = settings.data;

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("aicve.title")}
        description={t("aicve.description")}
        actions={
          admin && (
            <Button onClick={() => start.mutate()} disabled={start.isPending || live || !!st?.kill_switch}>
              {live ? t("aicve.running") : t("aicve.start")}
            </Button>
          )
        }
      />
      {!admin ? (
        <Alert kind="info">{t("aidiag.adminOnly")}</Alert>
      ) : (
        <>
          {st?.kill_switch && <KillSwitch st={st} />}
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {st?.cve_nightly ? t("aicve.nightly", { hour: String(st.cve_hour).padStart(2, "0") }) : t("aicve.nightlyOff")}{" "}
            <Link href="/ai/instellingen" className="underline">
              {t("aicve.settings")}
            </Link>
          </p>
          <QueryState q={q}>
            {start.isError && <Alert>{start.error.message}</Alert>}
            {q.data?.job && (live || q.data.job.status !== "done") && <JobProgress job={q.data.job} canCancel />}
            {(q.data?.stale ?? 0) > 0 && !live && <Alert kind="info">{t("aicve.stale", { n: q.data?.stale ?? 0 })}</Alert>}
            <div className="flex flex-wrap items-center gap-2">
              {severities.map((s) => (
                <button key={s} type="button" onClick={() => setPrio(prio === s ? "" : s)} aria-pressed={prio === s}>
                  <Badge tone={per(s) > 0 ? severityTone[s] : "slate"}>
                    {t(`aidiag.sev.${s}`)}: {per(s)}
                  </Badge>
                </button>
              ))}
              <label htmlFor="cve-hide-none" className="ml-auto flex items-center gap-2 text-sm">
                <input id="cve-hide-none" type="checkbox" checked={hideNone} onChange={(e) => setHideNone(e.target.checked)} />
                {t("aicve.hideNone")}
              </label>
            </div>
            {items.length === 0 ? (
              !live && <Empty>{t("aicve.empty")}</Empty>
            ) : (
              <div className="space-y-3">
                {items.map((n) => (
                  <NoteCard key={n.finding_id} n={n} />
                ))}
              </div>
            )}
          </QueryState>
        </>
      )}
    </div>
  );
}

function NoteCard({ n }: { n: AiCveNote }) {
  const t = useT();
  const propose = useProposeCveFix();
  const [action, setAction] = useState<AiAction | null>(null);
  const [err, setErr] = useState("");
  const hostOnly = ["proxmox", "pbs", "opnsense", "truenas"].includes(n.host_kind);
  const fix = () => {
    setErr("");
    propose.mutate(n.finding_id, {
      onSuccess: (a) => setAction(a),
      onError: (e) => setErr(e instanceof ApiError ? e.message : t("aicve.failed")),
    });
  };
  return (
    <section className="rounded-lg border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        {n.kev && <Badge tone="red">KEV</Badge>}
        <Badge tone={severityTone[n.priority]}>{t(`aidiag.sev.${n.priority}`)}</Badge>
        <Badge tone={exploitTone[n.exploitable]}>{t(`aicve.exploit.${n.exploitable}`)}</Badge>
        <h3 className="font-semibold">{n.title}</h3>
        <span className="text-xs text-slate-500 dark:text-slate-400">
          {n.hostname}
          {n.cluster ? ` · ${n.cluster}` : ""}
          {` · ${t(`aicve.kind.${n.kind}`)}`}
        </span>
        {n.stale && <Badge tone="amber">{t("aicve.changed")}</Badge>}
      </div>
      {n.summary && <p className="mt-1 text-xs text-slate-500">{n.summary}</p>}
      <dl className="mt-2 grid gap-x-4 gap-y-1 sm:grid-cols-[6rem_minmax(0,1fr)]">
        {n.reason && (
          <>
            <dt className="text-slate-500">{t("aicve.why")}</dt>
            <dd>{n.reason}</dd>
          </>
        )}
        {n.fix && (
          <>
            <dt className="text-slate-500">{t("aidiag.fix")}</dt>
            <dd>
              <Badge>{t(`aicve.fixKind.${n.fix_kind}`)}</Badge> {n.fix}
            </dd>
          </>
        )}
      </dl>
      {n.command && <pre className="mt-2 overflow-x-auto rounded bg-slate-50 p-2 font-mono text-[11px] whitespace-pre dark:bg-slate-800">{n.command}</pre>}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        {n.fixable ? (
          <Button className="px-2.5 py-1 text-xs" onClick={fix} disabled={propose.isPending}>
            {n.action_id ? t("aicve.waiting") : t("aicve.fixButton")}
          </Button>
        ) : (
          <span className="text-xs text-slate-500">{hostOnly ? t("aicve.hostOnly") : t("aicve.manual")}</span>
        )}
        <span className="text-xs text-slate-500 dark:text-slate-400">
          {n.model} · {new Date(n.analyzed_at).toLocaleString()}
        </span>
      </div>
      {err && (
        <div className="mt-2">
          <Alert>{err}</Alert>
        </div>
      )}
      {action && <ExecuteDialog a={action} onClose={() => setAction(null)} />}
    </section>
  );
}
