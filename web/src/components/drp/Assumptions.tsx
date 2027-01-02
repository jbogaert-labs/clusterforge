"use client";

import { useState } from "react";
import { SpanInput } from "@/components/drp/SpanInput";
import { QueryState } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Badge, Button, Card } from "@/components/ui";
import { type DrpAssumption, spanText, useDrpAssumptions, useResetDrpAssumption, useSetDrpAssumption } from "@/lib/drp";
import { parseSpan, rtoUnits, type SpanUnit, splitSpan } from "@/lib/drpSpan";
import { tr } from "@/lib/tr";

// The assumptions of the plan. A recovery has work nobody can time
// beforehand: waiting for Proxmox HA, repairing a host, getting new
// hardware. The plan proposes how long each kind takes and every scenario
// counts with it; an administrator puts their own duration in its place.
// Changing one changes what the plan says, and nothing else.

// The id the legend of the recovery steps links to.
export const assumptionsId = "drp-aannames";

// Draft is what someone is typing for an assumption, before it is saved.
type Draft = { text: string; unit: SpanUnit };

function draftOf(a: DrpAssumption): Draft {
  const s = splitSpan(a.minutes, rtoUnits);
  return { text: String(s.value), unit: s.unit };
}

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

// Row is one kind of work. used says that the scenario on the page counts
// with it.
function Row({ a, max, admin, used }: { a: DrpAssumption; max: number; admin: boolean; used: boolean }) {
  const set = useSetDrpAssumption();
  const reset = useResetDrpAssumption();
  // null follows what the server has; a draft is what is being typed.
  const [draft, setDraft] = useState<Draft | null>(null);
  const busy = set.isPending || reset.isPending;
  const typed = draft ? parseSpan(draft.text, draft.unit, max) : a.minutes;
  // An assumption is at least a minute: without a duration the step would
  // read as unknown.
  const minutes = typed !== null && typed >= 1 ? typed : null;
  const error = set.error ?? reset.error;

  const edit = () => {
    set.reset();
    reset.reset();
    setDraft(draftOf(a));
  };
  const save = () => {
    if (!draft || minutes === null) return;
    set.mutate(
      { key: a.key, minutes },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.aan_bewaard", { duration: spanText(minutes, rtoUnits) }));
          setDraft(null);
        },
      },
    );
  };
  const back = () =>
    reset.mutate(
      { key: a.key },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.aan_teruggezet", { duration: spanText(a.default_minutes, rtoUnits) }));
          setDraft(null);
        },
      },
    );

  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2.5 text-sm">
      <div className="min-w-0 flex-1 basis-64">
        <span className="mr-2">{a.label}</span>
        {used && <Badge tone="blue">{tr("p.rampenplan.aan_in_scenario")}</Badge>}
        {draft && minutes === null && (
          <span className="mt-1 block text-xs text-red-700 dark:text-red-300">{tr("p.rampenplan.aan_ongeldig", { max: spanText(max, rtoUnits) })}</span>
        )}
        {error && <span className="mt-1 block text-xs text-red-700 dark:text-red-300">{errorText(error)}</span>}
      </div>
      <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2">
        {draft ? (
          <SpanInput
            label={tr("p.rampenplan.aan_duur_van", { work: a.label })}
            unitLabelText={tr("p.rampenplan.aan_eenheid_van", { work: a.label })}
            text={draft.text}
            unit={draft.unit}
            units={rtoUnits}
            invalid={minutes === null}
            onText={(v) => setDraft({ ...draft, text: v })}
            onUnit={(u) => setDraft({ ...draft, unit: u })}
          />
        ) : (
          <span className="whitespace-nowrap">
            <span className="font-medium tabular-nums">{spanText(a.minutes, rtoUnits)}</span>
            <span className="ml-1.5 text-xs text-slate-500">
              {a.changed ? tr("p.rampenplan.aan_voorstel_is", { duration: spanText(a.default_minutes, rtoUnits) }) : tr("p.rampenplan.voorstel")}
            </span>
          </span>
        )}
        {admin &&
          (draft ? (
            <div className="flex flex-wrap items-center gap-2">
              <Button disabled={busy || minutes === null} onClick={save}>
                {tr("p.rampenplan.bewaren")}
              </Button>
              <Button variant="secondary" disabled={busy} onClick={() => setDraft(null)}>
                {tr("p.rampenplan.annuleren")}
              </Button>
              {a.changed && (
                <button
                  type="button"
                  className="text-xs text-slate-600 underline hover:text-slate-900 disabled:opacity-60 dark:text-slate-400 dark:hover:text-slate-200"
                  disabled={busy}
                  onClick={back}
                >
                  {tr("p.rampenplan.terug_naar_voorstel")}
                </button>
              )}
            </div>
          ) : (
            <Button variant="secondary" aria-label={tr("p.rampenplan.aan_aanpassen_van", { work: a.label })} disabled={busy} onClick={edit}>
              {tr("p.rampenplan.aanpassen")}
            </Button>
          ))}
      </div>
    </li>
  );
}

// Assumptions lists every kind of work with its duration. used holds the
// keys the scenario on the page counts with.
export function Assumptions({ admin, used }: { admin: boolean; used: string[] }) {
  const q = useDrpAssumptions();
  return (
    <div id={assumptionsId} className="scroll-mt-20">
      <Card title={tr("p.rampenplan.aan_titel")}>
        <p className="mb-2 max-w-3xl text-sm text-slate-600 dark:text-slate-400">
          {tr("p.rampenplan.aan_uitleg")} {admin ? tr("p.rampenplan.aan_uitleg_beheerder") : tr("p.rampenplan.aan_alleen_beheerder")}
        </p>
        <QueryState q={q}>
          {q.data && (
            <ul className="divide-y divide-slate-100 dark:divide-slate-800">
              {q.data.assumptions.map((a) => (
                <Row key={a.key} a={a} max={q.data.max_minutes} admin={admin} used={used.includes(a.key)} />
              ))}
            </ul>
          )}
        </QueryState>
      </Card>
    </div>
  );
}
