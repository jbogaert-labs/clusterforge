"use client";

import Link from "next/link";
import { useState } from "react";
import { ActionCard } from "@/components/ai/ActionCard";
import { AiStatusLine } from "@/components/ai/parts";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, PageHeader, Select } from "@/components/ui";
import { actionStatusLabel, useAiActions } from "@/lib/ai";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

const statuses = ["pending", "", "done", "failed", "rejected", "expired", "running"];

// Alle voorstellen van de AI: van de assistent, de scan en de AI-API. Een
// voorstel doet niets tot een beheerder het uitvoert; het verloopt vanzelf.
export default function AiActionsPage() {
  const admin = useIsAdmin();
  const [status, setStatus] = useState("pending");
  const q = useAiActions(status, admin);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.ai.acties.voorstellen_van_de_ai")}
        description={tr("p.ai.acties.wat_de_ai_assistent_de")}
      />
      <AiStatusLine />
      {!admin ? (
        <Alert kind="info">{tr("p.ai.acties.voorstellen_bekijken_en_uitvoeren_is")}</Alert>
      ) : (
        <>
          <div className="flex items-center gap-2 text-sm">
            <label htmlFor="ai-actions-status" className="text-slate-600 dark:text-slate-400">
              {tr("common.tonen")}</label>
            <Select id="ai-actions-status" value={status} onChange={(e) => setStatus(e.target.value)} className="w-auto">
              {statuses.map((s) => (
                <option key={s} value={s}>
                  {s === "" ? tr("p.ai.acties.alle") : actionStatusLabel[s]}
                </option>
              ))}
            </Select>
          </div>
          <QueryState q={q}>
            {q.data && q.data.items.length === 0 && (
              <Empty>{status === "pending" ? tr("p.ai.acties.geen_voorstellen_die_op_je") : tr("p.ai.acties.geen_voorstellen")}</Empty>
            )}
            <div className="space-y-3">
              {q.data?.items.map((a) => (
                <div key={a.id}>
                  <ActionCard a={a} />
                  {(a.conversation_id || a.scan_id) && (
                    <p className="mt-1 px-1 text-xs text-slate-500">
                      {a.conversation_id ? (
                        <Link href={`/ai?gesprek=${a.conversation_id}`} className="underline">
                          {tr("p.ai.acties.naar_het_gesprek")}</Link>
                      ) : (
                        <Link href="/ai/scan" className="underline">
                          {tr("p.ai.acties.naar_de_scan")}</Link>
                      )}
                    </p>
                  )}
                </div>
              ))}
            </div>
          </QueryState>
        </>
      )}
    </div>
  );
}
