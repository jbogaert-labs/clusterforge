"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  type ChangeFreeze,
  type ChangeFreezeOverview,
  moment,
  until,
  useChangeFreeze,
  useEndChangeFreeze,
  usePlanChangeFreeze,
} from "@/lib/changeFreeze";
import { tr } from "@/lib/tr";

// The change freeze (plugin wijzigingsstop): a period, such as a holiday, in
// which ClusterForge starts no planned change by itself. The page shows the
// freeze that is on with what it held back, plans a new one, and lists the
// planned and the past ones.

type Kind = ChangeFreezeOverview["kinds"][number];

const pad = (n: number) => String(n).padStart(2, "0");

// toInput turns a moment into the value of a datetime-local input.
function toInput(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

// goesOn says in words which kinds a freeze lets through.
function goesOn(f: ChangeFreeze, kinds: Kind[]): string {
  if (f.allow.length === 0) return tr("p.onderhoud.wijzigingsstop.niets_gaat_door");
  const labels = f.allow.map((a) => kinds.find((k) => k.what === a)?.label ?? a);
  return tr("p.onderhoud.wijzigingsstop.gaat_nog_door", { v: labels.join("; ") });
}

function HeldTable({ held }: { held: ChangeFreeze["held"] }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.wat")}</th>
            <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.voor")}</th>
            <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.eerst")}</th>
            <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.laatst")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {held.map((h) => (
            <tr key={`${h.what}:${h.target}`}>
              <td className={tdClass}>{h.label}</td>
              <td className={tdClass}>{h.target || "–"}</td>
              <td className={`${tdClass} whitespace-nowrap`}>{moment(h.first_at)}</td>
              <td className={`${tdClass} whitespace-nowrap`}>{moment(h.last_at)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function useEnd() {
  const end = useEndChangeFreeze();
  const ask = async (f: ChangeFreeze) => {
    const planned = f.state === "planned";
    const ok = await askConfirm(
      planned
        ? tr("p.onderhoud.wijzigingsstop.intrekken_vraag", { from: moment(f.starts_at), until: moment(f.ends_at) })
        : tr("p.onderhoud.wijzigingsstop.beeindigen_vraag", { until: moment(f.ends_at) }),
      {
        confirmLabel: planned ? tr("p.onderhoud.wijzigingsstop.intrekken") : tr("p.onderhoud.wijzigingsstop.nu_beeindigen"),
        what: planned ? tr("p.onderhoud.wijzigingsstop.intrekken_wat") : tr("p.onderhoud.wijzigingsstop.beeindigen_wat"),
        undo: planned ? tr("p.onderhoud.wijzigingsstop.intrekken_undo") : tr("p.onderhoud.wijzigingsstop.beeindigen_undo"),
      },
    );
    if (!ok) return;
    end.mutate(f.id, {
      onSuccess: () => toast(planned ? tr("p.onderhoud.wijzigingsstop.ingetrokken") : tr("p.onderhoud.wijzigingsstop.beeindigd")),
    });
  };
  return { end, ask };
}

function ActiveCard({ f, kinds, admin }: { f: ChangeFreeze; kinds: Kind[]; admin: boolean }) {
  const { end, ask } = useEnd();
  return (
    <Card>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
            <Badge tone="amber">{tr("p.onderhoud.wijzigingsstop.aan")}</Badge>
            {tr("p.onderhoud.wijzigingsstop.tot", { until: moment(until(f)) })}
          </h2>
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {f.created_by
              ? tr("p.onderhoud.wijzigingsstop.sinds_door", { from: moment(f.starts_at), by: f.created_by })
              : tr("p.onderhoud.wijzigingsstop.sinds", { from: moment(f.starts_at) })}
            {f.reason && <> · {tr("p.onderhoud.wijzigingsstop.reden_is", { reason: f.reason })}</>}
          </p>
          <p className="text-sm text-slate-600 dark:text-slate-400">{goesOn(f, kinds)}</p>
        </div>
        {admin && (
          <Button variant="secondary" disabled={end.isPending} onClick={() => void ask(f)}>
            {tr("p.onderhoud.wijzigingsstop.nu_beeindigen")}
          </Button>
        )}
      </div>
      {end.error && (
        <div className="mt-3">
          <Alert>{errorText(end.error)}</Alert>
        </div>
      )}
      <h3 className="mt-5 mb-2 text-sm font-semibold">{tr("p.onderhoud.wijzigingsstop.tegengehouden", { count: f.held.length })}</h3>
      {f.held.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.onderhoud.wijzigingsstop.nog_niets_tegengehouden")}</p>
      ) : (
        <>
          <HeldTable held={f.held} />
          <p className="mt-2 text-xs text-slate-500">{tr("p.onderhoud.wijzigingsstop.na_de_stop")}</p>
        </>
      )}
    </Card>
  );
}

function NewCard({ ov, active }: { ov: ChangeFreezeOverview; active: boolean }) {
  const plan = usePlanChangeFreeze();
  const [from, setFrom] = useState("");
  const [till, setTill] = useState("");
  const [reason, setReason] = useState("");
  // What waits: null is the default of the server (everything but the kinds
  // it lets through).
  const [waits, setWaits] = useState<Record<string, boolean> | null>(null);
  // While a freeze is on or planned, the form for another one stays folded.
  const [open, setOpen] = useState(false);
  const waiting = (k: Kind) => (waits ? !!waits[k.what] : !k.allowed);
  const later = from !== "" && new Date(from) > new Date();
  const allow = ov.kinds.filter((k) => !waiting(k)).map((k) => k.what);
  const nothingWaits = allow.length === ov.kinds.length;

  const weeks = (n: number) => {
    const base = from ? new Date(from) : new Date();
    setTill(toInput(new Date(base.getTime() + n * 7 * 24 * 3600 * 1000)));
  };
  const toggle = (k: Kind) => {
    const next: Record<string, boolean> = {};
    for (const x of ov.kinds) next[x.what] = waiting(x);
    next[k.what] = !next[k.what];
    setWaits(next);
  };
  const submit = async () => {
    const end = moment(new Date(till).toISOString());
    const ok = await askConfirm(
      later
        ? tr("p.onderhoud.wijzigingsstop.plannen_vraag", { from: moment(new Date(from).toISOString()), until: end })
        : tr("p.onderhoud.wijzigingsstop.starten_vraag", { until: end }),
      {
        confirmLabel: later ? tr("p.onderhoud.wijzigingsstop.plannen") : tr("p.onderhoud.wijzigingsstop.starten"),
        what: tr("p.onderhoud.wijzigingsstop.starten_wat"),
        undo: tr("p.onderhoud.wijzigingsstop.starten_undo"),
      },
    );
    if (!ok) return;
    plan.mutate(
      { starts_at: later ? new Date(from).toISOString() : undefined, ends_at: new Date(till).toISOString(), reason, allow },
      {
        onSuccess: () => {
          toast(later ? tr("p.onderhoud.wijzigingsstop.gepland") : tr("p.onderhoud.wijzigingsstop.gestart"));
          setFrom("");
          setTill("");
          setReason("");
          setWaits(null);
          setOpen(false);
        },
      },
    );
  };

  if (active && !open) {
    return (
      <div>
        <Button variant="secondary" onClick={() => setOpen(true)}>
          {tr("p.onderhoud.wijzigingsstop.nog_een_plannen")}
        </Button>
      </div>
    );
  }
  return (
    <Card title={active ? tr("p.onderhoud.wijzigingsstop.nog_een_plannen") : tr("p.onderhoud.wijzigingsstop.nieuwe")}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-start gap-4">
          <Field label={tr("p.onderhoud.wijzigingsstop.van")} htmlFor="cf-from" hint={tr("p.onderhoud.wijzigingsstop.van_hint")}>
            <Input id="cf-from" type="datetime-local" className="w-56" value={from} onChange={(e) => setFrom(e.target.value)} />
          </Field>
          <Field label={tr("p.onderhoud.wijzigingsstop.tot_en_met")} htmlFor="cf-till" hint={tr("p.onderhoud.wijzigingsstop.tot_hint", { days: ov.max_days })}>
            <Input id="cf-till" type="datetime-local" className="w-56" value={till} required onChange={(e) => setTill(e.target.value)} />
          </Field>
          <div>
            <p className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("p.onderhoud.wijzigingsstop.snel")}</p>
            <div className="flex flex-wrap gap-2">
              {[1, 2, 3, 4].map((n) => (
                <Button key={n} type="button" variant="secondary" onClick={() => weeks(n)}>
                  {n === 1 ? tr("p.onderhoud.wijzigingsstop.een_week") : tr("p.onderhoud.wijzigingsstop.n_weken", { n })}
                </Button>
              ))}
            </div>
          </div>
        </div>
        <Field label={tr("p.onderhoud.wijzigingsstop.reden")} htmlFor="cf-reason" hint={tr("p.onderhoud.wijzigingsstop.reden_hint")}>
          <Input id="cf-reason" className="max-w-xl" value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <fieldset>
          <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("p.onderhoud.wijzigingsstop.wat_wacht")}</legend>
          <p className="mb-2 text-xs text-slate-500">{tr("p.onderhoud.wijzigingsstop.wat_wacht_hint")}</p>
          {/* Two columns that read from top to bottom. */}
          <div
            className="grid gap-x-6 gap-y-1.5 sm:grid-flow-col sm:grid-cols-2"
            style={{ gridTemplateRows: `repeat(${Math.ceil(ov.kinds.length / 2)}, auto)` }}
          >
            {ov.kinds.map((k) => (
              <label key={k.what} className="flex items-start gap-2 text-sm">
                <input type="checkbox" className="mt-0.5" checked={waiting(k)} onChange={() => toggle(k)} />
                <span>{k.label}</span>
              </label>
            ))}
          </div>
        </fieldset>
        {nothingWaits && <Alert kind="info">{tr("p.onderhoud.wijzigingsstop.niets_wacht")}</Alert>}
        {plan.error && <Alert>{errorText(plan.error)}</Alert>}
        <Button disabled={plan.isPending || till === "" || nothingWaits} onClick={() => void submit()}>
          {later ? tr("p.onderhoud.wijzigingsstop.plannen") : tr("p.onderhoud.wijzigingsstop.starten")}
        </Button>
      </div>
    </Card>
  );
}

function PlannedCard({ list, kinds, admin }: { list: ChangeFreeze[]; kinds: Kind[]; admin: boolean }) {
  const { end, ask } = useEnd();
  return (
    <Card title={tr("p.onderhoud.wijzigingsstop.gepland_titel")}>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.van")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.tot_en_met")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.reden")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.door")}</th>
              <th className={thClass} />
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((f) => (
              <tr key={f.id}>
                <td className={`${tdClass} whitespace-nowrap`}>
                  {moment(f.starts_at)} {f.state === "active" && <Badge tone="amber">{tr("p.onderhoud.wijzigingsstop.aan")}</Badge>}
                </td>
                <td className={`${tdClass} whitespace-nowrap`}>{moment(f.ends_at)}</td>
                <td className={tdClass}>
                  {f.reason || "–"}
                  <span className="block text-xs text-slate-500">{goesOn(f, kinds)}</span>
                </td>
                <td className={tdClass}>{f.created_by || "–"}</td>
                <td className={`${tdClass} text-right`}>
                  {admin && (
                    <Button variant="secondary" disabled={end.isPending} onClick={() => void ask(f)}>
                      {f.state === "planned" ? tr("p.onderhoud.wijzigingsstop.intrekken") : tr("p.onderhoud.wijzigingsstop.nu_beeindigen")}
                    </Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {end.error && (
        <div className="mt-3">
          <Alert>{errorText(end.error)}</Alert>
        </div>
      )}
    </Card>
  );
}

// how says how a freeze that is over stopped.
function how(f: ChangeFreeze): string {
  if (f.state === "withdrawn") {
    return f.ended_by ? tr("p.onderhoud.wijzigingsstop.ingetrokken_door", { by: f.ended_by }) : tr("p.onderhoud.wijzigingsstop.ingetrokken_kort");
  }
  if (f.ended_at && new Date(f.ended_at) < new Date(f.ends_at)) {
    return f.ended_by ? tr("p.onderhoud.wijzigingsstop.beeindigd_door", { by: f.ended_by }) : tr("p.onderhoud.wijzigingsstop.beeindigd_kort");
  }
  return tr("p.onderhoud.wijzigingsstop.afgelopen");
}

function PastCard({ list }: { list: ChangeFreeze[] }) {
  return (
    <Card title={tr("p.onderhoud.wijzigingsstop.eerdere")}>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.periode")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.reden")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.einde")}</th>
              <th className={thClass}>{tr("p.onderhoud.wijzigingsstop.tegengehouden_kort")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((f) => (
              <tr key={f.id}>
                <td className={tdClass}>
                  <span className="whitespace-nowrap">{moment(f.starts_at)}</span> → <span className="whitespace-nowrap">{moment(until(f))}</span>
                  {f.created_by && <span className="block text-xs text-slate-500">{tr("p.onderhoud.wijzigingsstop.door_wie", { by: f.created_by })}</span>}
                </td>
                <td className={tdClass}>{f.reason || "–"}</td>
                <td className={tdClass}>{how(f)}</td>
                <td className={tdClass}>
                  {f.held.length === 0 ? (
                    <span className="text-slate-500">{tr("p.onderhoud.wijzigingsstop.niets")}</span>
                  ) : (
                    <details>
                      <summary className="cursor-pointer">
                        {f.held.length === 1 ? tr("p.onderhoud.wijzigingsstop.een_wijziging") : tr("p.onderhoud.wijzigingsstop.n_wijzigingen", { count: f.held.length })}
                      </summary>
                      <ul className="mt-1 space-y-0.5 text-xs text-slate-600 dark:text-slate-400">
                        {f.held.map((h) => (
                          <li key={`${h.what}:${h.target}`}>
                            {h.label}
                            {h.target && `: ${h.target}`}
                          </li>
                        ))}
                      </ul>
                    </details>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

export default function ChangeFreezePage() {
  const admin = useMe().data?.user.role === "admin";
  const q = useChangeFreeze();
  const ov = q.data;
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.onderhoud.wijzigingsstop.titel")} description={tr("p.onderhoud.wijzigingsstop.beschrijving")} />
      <QueryState q={q}>
        {ov && (
          <>
            {ov.active ? (
              <ActiveCard f={ov.active} kinds={ov.kinds} admin={admin} />
            ) : (
              <Card>
                <p className="text-sm">
                  <Badge tone="green">{tr("p.onderhoud.wijzigingsstop.uit")}</Badge> {tr("p.onderhoud.wijzigingsstop.geen")}
                </p>
              </Card>
            )}
            {ov.planned.length > 0 && <PlannedCard list={ov.planned} kinds={ov.kinds} admin={admin} />}
            {admin ? (
              <NewCard ov={ov} active={!!ov.active || ov.planned.length > 0} />
            ) : (
              <p className="text-sm text-slate-500">{tr("p.onderhoud.wijzigingsstop.alleen_beheerder")}</p>
            )}
            <Card title={tr("p.onderhoud.wijzigingsstop.loopt_door_titel")}>
              <ul className="list-disc space-y-1 pl-5 text-sm text-slate-700 dark:text-slate-300">
                <li>{tr("p.onderhoud.wijzigingsstop.door_bewaking")}</li>
                <li>{tr("p.onderhoud.wijzigingsstop.door_backups")}</li>
                <li>{tr("p.onderhoud.wijzigingsstop.door_zelfherstel")}</li>
                <li>{tr("p.onderhoud.wijzigingsstop.door_aanvallers")}</li>
                <li>{tr("p.onderhoud.wijzigingsstop.door_zelf")}</li>
              </ul>
            </Card>
            {ov.past.length > 0 && <PastCard list={ov.past} />}
          </>
        )}
      </QueryState>
    </div>
  );
}
