"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useState, type ReactNode } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Button, Field, Input } from "@/components/ui";
import { planPublish, useStartPublish, type PublishAction } from "@/lib/publish";
import { tr } from "@/lib/tr";

// ActionModal toont eerst wat een actie zou doen (het plan van de server) en
// voert ze pas uit na een klik. Bij verwijderen moet de naam overgetikt
// worden. Daarna verwijst het naar de taak met alle stappen: kopie van NPM,
// de wijziging via de API, de vijf controles en zo nodig het terugdraaien.
export function ActionModal({
  title,
  action,
  onClose,
  children,
  blocked = false,
  safe,
}: {
  title: string;
  action: PublishAction;
  onClose: () => void;
  // children zijn velden boven het plan (bij publiceren); die passen action aan.
  children?: ReactNode;
  // blocked: de velden zijn veranderd en het plan is nog niet bijgewerkt.
  blocked?: boolean;
  // safe: a safer alternative offered next to the action (Accept next to
  // Restore), shown as the main button when the action removes lines.
  safe?: { label: string; onClick: () => void };
}) {
  const start = useStartPublish();
  // Na het starten verandert NPM; het plan blijft dan staan zoals het was.
  const plan = useQuery({
    queryKey: ["publish", "plan", action],
    queryFn: () => planPublish(action),
    retry: false,
    enabled: !start.data,
    staleTime: Infinity,
  });
  const [confirm, setConfirm] = useState("");
  // Een ander doel kan bewust een andere app zijn; standaard draait de
  // controle dan terug (testlijst 2, 1.1).
  const [otherApp, setOtherApp] = useState(false);
  const [removeOK, setRemoveOK] = useState(false);
  const canOther = ["update", "retarget", "retarget_many", "restore"].includes(action.action);
  const p = plan.data;
  const needConfirm = !!p?.confirm;
  const removed = p?.removed ?? [];
  const job = start.data?.job;

  return (
    <Modal title={title} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {children}
        {plan.isLoading && <p className="text-slate-500">{tr("c.publish.actionmodal.plan_ophalen")}</p>}
        {plan.isError && <Alert>{(plan.error as Error).message}</Alert>}
        {p && (
          <div className="space-y-3">
            <p className="font-medium">{p.title}</p>
            {(p.lines ?? []).length > 0 && (
              <ol className="list-decimal space-y-1 pl-5 text-slate-700 dark:text-slate-300">
                {(p.lines ?? []).map((l, i) => (
                  <li key={i}>{l}</li>
                ))}
              </ol>
            )}
            {(p.warnings ?? []).map((w, i) => (
              <Alert key={i} kind="info">
                {w}
              </Alert>
            ))}
            {removed.length > 0 && !job && (
              <div className="space-y-2 rounded-md border border-amber-300 bg-amber-50 p-3 dark:border-amber-900 dark:bg-amber-950/40">
                <p className="font-medium text-amber-900 dark:text-amber-200">
                  {tr("c.publish.actionmodal.deze_regels_verdwijnen", { count: removed.length })}
                </p>
                <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded bg-white p-2 font-mono text-xs dark:bg-slate-900">
                  {removed.join("\n")}
                </pre>
                {safe && <p className="text-xs text-amber-900 dark:text-amber-200">{tr("c.publish.actionmodal.aanvaarden_houdt_ze")}</p>}
                <label className="flex items-center gap-2 text-xs">
                  <input type="checkbox" checked={removeOK} onChange={(e) => setRemoveOK(e.target.checked)} />
                  {tr("c.publish.actionmodal.ik_weet_dat_ze_verdwijnen")}
                </label>
              </div>
            )}
            <p className="text-xs text-slate-500">
              {tr("c.publish.actionmodal.clusterforge_maakt_eerst_een_kopie")}</p>
            {canOther && !job && (
              <label className="flex items-center gap-2 text-xs">
                <input type="checkbox" checked={otherApp} onChange={(e) => setOtherApp(e.target.checked)} />
                {tr("c.publish.actionmodal.een_andere_app_is_de")}</label>
            )}
            {needConfirm && !job && (
              <Field label={tr("c.publish.actionmodal.tik_over_om_te_bevestigen", { confirm: p.confirm })} htmlFor="publish-confirm">
                <Input id="publish-confirm" value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />
              </Field>
            )}
          </div>
        )}
        {start.isError && <Alert>{(start.error as Error).message}</Alert>}
        {job ? (
          <Alert kind="success">
            {tr("c.publish.actionmodal.gestart")}{" "}
            <Link href={`/taken/detail?id=${job.id}`} className="underline">
              {tr("common.volg_de_taak")}</Link>
            .
          </Alert>
        ) : null}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {job ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!job && safe && removed.length > 0 && (
            <Button variant="primary" onClick={() => { safe.onClick(); onClose(); }}>
              {safe.label}
            </Button>
          )}
          {!job && (
            <Button
              variant={action.action === "delete" || removed.length > 0 ? "danger" : "primary"}
              disabled={!p || blocked || start.isPending || (needConfirm && confirm.trim() !== p?.confirm) || (removed.length > 0 && !removeOK)}
              onClick={() =>
                start.mutate({
                  ...action,
                  confirm: needConfirm ? confirm.trim() : undefined,
                  allow_other_app: otherApp || undefined,
                })
              }
            >
              {start.isPending ? tr("common.bezig_3") : tr("common.uitvoeren_2")}
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}
