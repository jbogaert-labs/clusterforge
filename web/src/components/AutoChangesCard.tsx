"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Badge, Card } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Testlijst 3, N5: wat ClusterForge de laatste 24 uur vanzelf veranderde,
// met waar je het terugdraait. Zo blijft een automatische wijziging op de
// proxy van alle sites niet onopgemerkt.

type AutoChange = {
  job_id: string;
  kind: string;
  title: string;
  status: string;
  at: string;
  node_id?: string;
  hostname?: string;
  cluster?: string;
  undo: string;
  undo_href: string;
};

// Testronde 30/11, punt 2: een automatische actie die drie keer op rij
// mislukt of tien keer in een dag loopt, staat stil tot je ze weer aanzet.
type AutoStop = {
  kind: string;
  label: string;
  target_id: string;
  target_name: string;
  reason: string;
  job_id?: string;
  stopped_at: string;
};

export function AutoChangesCard() {
  const q = useQuery({
    queryKey: ["auto-changes"],
    queryFn: () => call<{ items: AutoChange[] }>("GET", "/auto-changes"),
    refetchInterval: 60_000,
  });
  const b = useQuery({
    queryKey: ["auto-brakes"],
    queryFn: () => call<{ items: AutoStop[] }>("GET", "/auto-brakes"),
    refetchInterval: 60_000,
  });
  const items = q.data?.items ?? [];
  const stops = b.data?.items ?? [];
  if (items.length === 0 && stops.length === 0) return null;
  return (
    <Card title={tr("c.autochangescard.wat_clusterforge_vanzelf_veranderde_laat", { count: items.length })}>
      <div id="vanzelf" />
      {stops.length > 0 && (
        <div className="mb-3 rounded border border-amber-300 bg-amber-50 p-2 text-sm dark:border-amber-700 dark:bg-amber-950/40">
          <p className="font-medium">{tr("c.autochangescard.gestopt_na_herhaalde_pogingen", { count: stops.length })}</p>
          <ul className="mt-1 space-y-1">
            {stops.map((st) => (
              <StopRow key={st.kind + st.target_id} st={st} />
            ))}
          </ul>
        </div>
      )}
      <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {items.slice(0, 30).map((c) => (
          <li key={c.job_id} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
            <span>
              <span className="mr-2 text-xs text-slate-500">
                {new Date(c.at).toLocaleString(fmtLocale(), { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" })}
              </span>
              <Link href={`/taken/detail?id=${c.job_id}`} className="underline">
                {c.title}
              </Link>
              {c.cluster && <span className="ml-2 text-xs text-slate-500">{c.cluster}</span>}
              {c.status === "failed" && (
                <span className="ml-2">
                  <Badge tone="red">{tr("common.mislukt")}</Badge>
                </span>
              )}
            </span>
            {c.undo && (
              <Link href={c.undo_href} className="text-xs text-slate-500 underline" title={c.undo}>
                {tr("c.autochangescard.terugdraaien", { undo: c.undo })}
              </Link>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

function StopRow({ st }: { st: AutoStop }) {
  const isAdmin = useIsAdmin();
  const qc = useQueryClient();
  const [err, setErr] = useState<string | null>(null);
  const resume = useMutation({
    mutationFn: () => call("POST", "/auto-brakes/resume", { kind: st.kind, target_id: st.target_id }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["auto-brakes"] });
      void qc.invalidateQueries({ queryKey: ["attention"] });
    },
    onError: (e) => setErr(String(e)),
  });
  const onResume = async () => {
    const ok = await askConfirm(tr("c.autochangescard.op_weer_automatisch_laten_lopen", { label: st.label, target_name: st.target_name }), {
      title: tr("c.autochangescard.weer_automatisch"),
      confirmLabel: tr("common.weer_aanzetten"),
      what: tr("c.autochangescard.clusterforge_past_het_plan_weer"),
      undo: tr("c.autochangescard.het_stopt_vanzelf_weer_na"),
    });
    if (ok) resume.mutate();
  };
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span className="font-medium">{tr("c.autochangescard.op", { label: st.label, target_name: st.target_name })}</span>
      <span className="text-xs opacity-80">{st.reason}</span>
      <span className="ml-auto flex gap-2 text-xs">
        {st.job_id && (
          <Link href={`/taken/detail?id=${st.job_id}`} className="underline">
            {tr("common.laatste_taak")}
          </Link>
        )}
        {isAdmin && (
          <button type="button" className="underline" disabled={resume.isPending} onClick={onResume}>
            {tr("c.autochangescard.weer_automatisch")}
          </button>
        )}
      </span>
      {err && <span className="w-full text-xs text-red-700 dark:text-red-400">{err}</span>}
    </li>
  );
}
