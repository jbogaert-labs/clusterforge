"use client";

import Link from "next/link";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Field, Input } from "@/components/ui";
import { ago } from "@/components/inventory/bits";
import { ApiError } from "@/lib/api/client";
import { actionStatusLabel, riskTone, sourceLabel, useExecuteAiAction, useRejectAiAction, type AiAction } from "@/lib/ai";
import { useT, tr } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";
import { fmtLocale } from "@/lib/tr";

// ActionCard is één voorstel van de AI: wat het doet, waarom, met welk
// risico. Een beheerder voert het uit of weigert het; pas dan gebeurt er
// iets, via dezelfde knop van de API als in de webinterface.
// yesNo: de knoppen heten Ja en Nee (de AI-diagnose).
export function ActionCard({ a, compact = false, yesNo = false }: { a: AiAction; compact?: boolean; yesNo?: boolean }) {
  const t = useT();
  const admin = useIsAdmin();
  const [open, setOpen] = useState(false);
  const reject = useRejectAiAction();
  const pending = a.status === "pending";
  const tone = a.status === "done" ? "green" : a.status === "failed" ? "red" : a.status === "pending" ? "blue" : "slate";
  const result = a.result as { message?: string } | null;
  const backup = a.backup as { snapshot?: string; own?: string; skipped?: string } | null | undefined;
  return (
    <div className="rounded-md border border-slate-200 px-3 py-2.5 text-sm dark:border-slate-700">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{a.title}</span>
        <Badge tone={riskTone[a.risk as keyof typeof riskTone] ?? "slate"}>{tr("c.ai.actioncard.risico", { risk: a.risk })}</Badge>
        <Badge tone={tone}>{actionStatusLabel[a.status] ?? a.status}</Badge>
        {a.disruptive && <Badge tone="amber">{t("aidiag.action.disruptive")}</Badge>}
        {a.lockout && <Badge tone="red">{t("aidiag.action.lockout")}</Badge>}
        {!compact && <span className="text-xs text-slate-500">{sourceLabel[a.source] ?? a.source}{a.token_name ? ` (${a.token_name})` : ""}</span>}
      </div>
      {a.reason && <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">{tr("c.ai.actioncard.waarom", { reason: a.reason })}</p>}
      <p className="mt-1 font-mono text-[11px] break-all text-slate-500">
        {tr("c.ai.actioncard.api_v1", { method: a.method, path: a.path })}</p>
      {a.status === "pending" && (
        <p className="mt-1 text-xs text-slate-500">
          {tr("c.ai.actioncard.voorgesteld_vervalt_op", { ago: ago(a.created_at) })}{" "}{new Date(a.expires_at).toLocaleString(fmtLocale())} {" "}{tr("c.ai.actioncard.als_niemand_het_uitvoert")}</p>
      )}
      {(a.status === "done" || a.status === "failed") && (
        <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
          {a.status === "done" ? tr("c.ai.actioncard.uitgevoerd") : tr("common.mislukt_2")}
          {a.decided_by ? ` door ${a.decided_by}` : ""}
          {a.decided_at ? `, ${ago(a.decided_at)}` : ""}
          {a.result_status ? ` (HTTP ${a.result_status})` : ""}
          {a.status === "failed" && result?.message ? `: ${result.message}` : ""}
          {a.job_id && (
            <>
              {" · "}
              <Link href={`/taken/detail?id=${a.job_id}`} className="underline">
                {tr("c.ai.actioncard.taak_bekijken")}</Link>
            </>
          )}
        </p>
      )}
      {backup && (backup.snapshot || backup.own || backup.skipped) && (
        <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
          {backup.snapshot ? t("aidiag.action.snapshot", { name: backup.snapshot }) : (backup.own ?? backup.skipped)}
        </p>
      )}
      {a.status === "rejected" && <p className="mt-1 text-xs text-slate-500">{tr("c.ai.actioncard.geweigerd")}{a.decided_by ? ` door ${a.decided_by}` : ""}{result?.message ? `: ${result.message}` : ""}</p>}
      {pending && admin && (
        <div className="mt-2 flex flex-wrap gap-2">
          <Button onClick={() => setOpen(true)} className="px-2.5 py-1 text-xs">
            {yesNo ? t("aidiag.yes") : tr("common.uitvoeren")}
          </Button>
          <Button
            variant="secondary"
            className="px-2.5 py-1 text-xs"
            disabled={reject.isPending}
            onClick={() => reject.mutate({ id: a.id }, { onSuccess: () => toast(tr("c.ai.actioncard.voorstel_geweigerd")) })}
          >
            {yesNo ? t("aidiag.no") : tr("c.ai.actioncard.weigeren")}
          </Button>
        </div>
      )}
      {reject.isError && <Alert>{reject.error.message}</Alert>}
      {open && <ExecuteDialog a={a} onClose={() => setOpen(false)} />}
    </div>
  );
}

// ExecuteDialog vraagt de bevestiging. Een actie met hoog risico vraagt je
// wachtwoord of code; vraagt de knop zelf nog iets (de slug van een
// prodcluster), dan zegt de server dat en verschijnt dat veld.
export function ExecuteDialog({ a, onClose }: { a: AiAction; onClose: () => void }) {
  const t = useT();
  const exec = useExecuteAiAction();
  const [askBackup, setAskBackup] = useState(false);
  const [noBackup, setNoBackup] = useState(false);
  const high = a.risk === "hoog";
  const [secret, setSecret] = useState("");
  const [slug, setSlug] = useState("");
  const [needSecret, setNeedSecret] = useState(high);
  const [needSlug, setNeedSlug] = useState(false);
  const [hint, setHint] = useState(high ? tr("c.ai.actioncard.een_actie_met_hoog_risico") : "");
  const [err, setErr] = useState("");
  const body = a.body && Object.keys(a.body).length > 0 ? JSON.stringify(a.body, null, 2) : "";

  const submit = () => {
    setErr("");
    exec.mutate(
      {
        id: a.id,
        body: {
          ...(secret ? (/^\d{6,8}$/.test(secret) ? { totp_code: secret } : { password: secret }) : {}),
          ...(slug ? { confirm: slug } : {}),
          ...(noBackup ? { no_backup: true } : {}),
        },
      },
      {
        onSuccess: (res) => {
          const snap = res.backup ? " " + t("aidiag.action.snapshot", { name: res.backup }) : "";
          toast((res.status < 300 ? tr("c.ai.actioncard.uitgevoerd_2") : tr("c.ai.actioncard.uitgevoerd_maar_de_knop_gaf", { status: res.status })) + snap, res.status < 300 ? "success" : "error");
          onClose();
        },
        onError: (e) => {
          if (!(e instanceof ApiError)) {
            setErr(tr("common.er_ging_iets_mis"));
            return;
          }
          switch (e.code) {
            case "needs_confirmation":
              if (/slug/i.test(e.message)) setNeedSlug(true);
              else setNeedSecret(true);
              setHint(e.message);
              break;
            case "totp_required":
            case "invalid_totp":
            case "invalid_credentials":
              setNeedSecret(true);
              setSecret("");
              setHint(e.message);
              break;
            case "no_backup":
            case "backup_failed":
              setAskBackup(true);
              setErr(e.message);
              break;
            default:
              setErr(e.message);
          }
        },
      },
    );
  };

  return (
    <Modal title={tr("c.ai.actioncard.actie_van_de_ai_uitvoeren")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <div>
          <p className="font-medium">{a.title}</p>
          {a.reason && <p className="mt-1 text-slate-600 dark:text-slate-400">{tr("c.ai.actioncard.waarom", { reason: a.reason })}</p>}
          <p className="mt-2 text-xs text-slate-500">
            {tr("c.ai.actioncard.clusterforge_doet_dit_met_jouw")}</p>
          <pre className="mt-1 overflow-x-auto rounded bg-slate-50 p-2 font-mono text-[11px] dark:bg-slate-800">
            {a.method} /api/v1{a.path}
            {body ? "\n" + body : ""}
          </pre>
        </div>
        {needSlug && (
          <Field label={tr("c.ai.actioncard.typ_ter_bevestiging")} htmlFor="ai-exec-slug" hint={tr("c.ai.actioncard.de_slug_van_het_cluster")}>
            <Input id="ai-exec-slug" value={slug} onChange={(e) => setSlug(e.target.value)} autoComplete="off" />
          </Field>
        )}
        {needSecret && (
          <Field label={tr("c.ai.actioncard.wachtwoord_of_code")} htmlFor="ai-exec-secret">
            <Input id="ai-exec-secret" type="password" autoComplete="one-time-code" value={secret} onChange={(e) => setSecret(e.target.value)} autoFocus />
          </Field>
        )}
        {(a.disruptive || a.lockout) && <Alert kind="info">{t("aidiag.action.guards")}</Alert>}
        {askBackup && (
          <label htmlFor="ai-exec-nobackup" className="flex items-start gap-2">
            <input id="ai-exec-nobackup" type="checkbox" className="mt-0.5" checked={noBackup} onChange={(e) => setNoBackup(e.target.checked)} />
            <span>{t("aidiag.action.noBackup")}</span>
          </label>
        )}
        {hint && <Alert kind="info">{hint}</Alert>}
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            variant={high ? "danger" : "primary"}
            onClick={submit}
            disabled={exec.isPending || (needSecret && secret === "") || (needSlug && slug === "")}
          >
            {exec.isPending ? tr("common.bezig_3") : tr("common.uitvoeren_2")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
