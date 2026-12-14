"use client";

import { askConfirm } from "@/components/Confirm";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Answer, LiveAnswer, useStream } from "@/components/assistant/parts";
import { Modal } from "@/components/Modal";
import { Alert, Button } from "@/components/ui";
import { summarizeDocs, useAssistantSettings, useDeleteDocSummary } from "@/lib/assistant";
import type { DocSummaryMeta } from "@/lib/docs";
import { tr } from "@/lib/tr";

// DocSummaryButtons laat de assistent de samenvatting 'In het kort' van een
// cluster schrijven, of haalt ze weg. Ze staat bovenaan het hoofdstuk
// Architectuur en gaat mee naar GitHub. Alleen voor een beheerder.
export function DocSummaryButtons({ cluster, name, summary }: { cluster: string; name: string; summary: DocSummaryMeta | null }) {
  const settings = useAssistantSettings();
  const qc = useQueryClient();
  const stream = useStream();
  const remove = useDeleteDocSummary();
  const [open, setOpen] = useState(false);
  const canUse = settings.data?.can_use ?? false;
  if (!canUse && !summary) return null;

  const write = () => {
    setOpen(true);
    void stream
      .run((onEvent, signal) => summarizeDocs(cluster, onEvent, signal), tr("c.docs.docsummary.de_samenvatting_kon_niet_beginnen"))
      .then(
        (res) =>
          res && Promise.all([qc.invalidateQueries({ queryKey: ["docs"] }), qc.invalidateQueries({ queryKey: ["assistant"] })]),
      );
  };
  const saved = stream.live?.done && !stream.live.done.note && !stream.live.error;

  return (
    <>
      {canUse && (
        <Button variant="secondary" onClick={write} disabled={stream.busy}>
          {stream.busy ? tr("c.docs.docsummary.schrijft") : summary ? tr("c.docs.docsummary.in_het_kort_opnieuw") : tr("c.docs.docsummary.in_het_kort_laten_schrijven")}
        </Button>
      )}
      {summary && (
        <Button
          variant="ghost"
          disabled={remove.isPending || stream.busy}
          onClick={async () => {
            if (await askConfirm(tr("c.docs.docsummary.de_samenvatting_in_het_kort", { name }))) remove.mutate(cluster);
          }}
        >
          {tr("common.weghalen")}</Button>
      )}
      {open && (
        <Modal title={tr("c.docs.docsummary.in_het_kort", { name })} onClose={() => setOpen(false)} wide>
          <div className="space-y-3">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("c.docs.docsummary.de_assistent_leest_de_vijf")}</p>
            {stream.live && (
              <Answer>
                <LiveAnswer live={stream.live} catalog={settings.data?.models} />
              </Answer>
            )}
            {stream.error && <Alert>{stream.error}</Alert>}
            {saved && <Alert kind="success">{tr("c.docs.docsummary.bewaard_ze_staat_nu_bovenaan")}</Alert>}
            <div className="flex justify-end">
              <Button variant="secondary" onClick={() => setOpen(false)}>
                {tr("common.sluiten")}</Button>
            </div>
          </div>
        </Modal>
      )}
      {remove.isError && <span className="self-center text-xs text-red-600">{tr("c.docs.docsummary.weghalen_mislukt", { message: remove.error.message })}</span>}
    </>
  );
}
