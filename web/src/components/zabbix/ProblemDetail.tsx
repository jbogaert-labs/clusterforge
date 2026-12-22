"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { severityLabel, type ZabbixProblem } from "@/lib/zabbixMonitoring";
import { tr, fmtLocale, hours } from "@/lib/tr";

// Probleemdetail (backlog 5): wat er met een Zabbix-probleem al gebeurde
// (bevestigd, berichten, ernst, gesloten, door wie en wanneer) en wat
// ClusterForge vlak ervoor op dezelfde nodes veranderde.

type HistoryItem = { at: string; user: string; actions: string[]; message?: string };
type Change = {
  id: number;
  ts: string;
  action: string;
  summary: string;
  actor: { type: string; name?: string | null };
  node?: { id: string; name: string } | null;
};
type Detail = {
  problem: ZabbixProblem;
  open: boolean;
  resolved_at: string | null;
  history: HistoryItem[];
  changes: Change[];
  changes_from: string;
  changes_to: string;
};

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
const btn =
  "shrink-0 rounded-md border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800";

function minutes(a: string, b: string) {
  const m = Math.round((new Date(b).getTime() - new Date(a).getTime()) / 60000);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${hours(h)} ${m % 60} min` : `${hours(h)}`;
}

export function ProblemDetailButton({ p }: { p: Pick<ZabbixProblem, "eventid" | "name"> }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className={btn} onClick={() => setOpen(true)}>
        {tr("common.details")}</button>
      {open && <ProblemDetail eventid={p.eventid} name={p.name} onClose={() => setOpen(false)} />}
    </>
  );
}

export function ProblemDetail({ eventid, name, onClose }: { eventid: string; name: string; onClose: () => void }) {
  const q = useQuery({
    queryKey: ["zabbix-problem", eventid],
    queryFn: () => call<Detail>("GET", `/zabbix-problem?eventid=${eventid}`),
  });
  const d = q.data;
  return (
    <Modal title={name} onClose={onClose}>
      {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {q.error && <Alert>{q.error instanceof Error ? q.error.message : tr("c.zabbix.problemdetail.het_probleem_kon_niet_geladen")}</Alert>}
      {d && (
        <div className="space-y-5 text-sm">
          <p className="flex flex-wrap items-center gap-2">
            <Badge tone={d.problem.severity >= 4 ? "red" : d.problem.severity >= 2 ? "amber" : "slate"}>{severityLabel[d.problem.severity]}</Badge>
            <span>{tr("c.zabbix.problemdetail.begonnen")}{" "}{fmt.format(new Date(d.problem.since))}</span>
            {d.resolved_at ? (
              <Badge tone="green">
                {tr("c.zabbix.problemdetail.opgelost")}{" "}{fmt.format(new Date(d.resolved_at))}{tr("c.zabbix.problemdetail.na", { minutes: minutes(d.problem.since, d.resolved_at) })}</Badge>
            ) : (
              <Badge tone="amber">{tr("c.zabbix.problemdetail.open")}</Badge>
            )}
          </p>

          <section>
            <h3 className="font-semibold">{tr("c.zabbix.problemdetail.wat_er_al_gebeurde")}</h3>
            {d.history.length === 0 ? (
              <p className="mt-1 text-slate-500">{tr("c.zabbix.problemdetail.niemand_heeft_dit_probleem_al")}</p>
            ) : (
              <ol className="mt-2 space-y-2 border-l border-slate-200 pl-3 dark:border-slate-700">
                {d.history.map((h, i) => (
                  <li key={i}>
                    <span className="text-xs text-slate-500">{fmt.format(new Date(h.at))}</span> <span className="font-medium">{h.user}</span>
                    {h.actions.length > 0 && <span>: {h.actions.join(", ")}</span>}
                    {h.message && <p className="mt-0.5 rounded bg-slate-50 px-2 py-1 dark:bg-slate-800">{h.message}</p>}
                  </li>
                ))}
              </ol>
            )}
          </section>

          {d.open && <Escalate eventid={eventid} name={name} />}

          <section>
            <h3 className="font-semibold">{tr("c.zabbix.problemdetail.wat_clusterforge_vlak_ervoor_veranderde")}</h3>
            <p className="text-xs text-slate-500">
              {tr("c.zabbix.problemdetail.op_de_nodes_van_dit")}{" "}{fmt.format(new Date(d.changes_from))} {" "}{tr("common.tot_2")}{" "}{fmt.format(new Date(d.changes_to))}.
            </p>
            {d.problem.hosts.every((h) => !h.node) ? (
              <p className="mt-1 text-slate-500">{tr("c.zabbix.problemdetail.deze_host_is_niet_aan")}</p>
            ) : d.changes.length === 0 ? (
              <p className="mt-1 text-slate-500">{tr("c.zabbix.problemdetail.in_die_tijd_veranderde_clusterforge")}</p>
            ) : (
              <ul className="mt-2 space-y-1">
                {d.changes.map((c) => (
                  <li key={c.id}>
                    <span className="text-xs text-slate-500">{fmt.format(new Date(c.ts))}</span> {c.summary}
                    {c.actor.name && <span className="text-xs text-slate-500"> · {c.actor.name}</span>}
                  </li>
                ))}
              </ul>
            )}
            {d.problem.hosts.some((h) => h.node) && (
              <Link href={`/logboek?node=${d.problem.hosts.find((h) => h.node)!.node!.node_id}`} className="mt-2 inline-block text-xs text-brand-700 underline dark:text-sky-300">
                {tr("c.zabbix.problemdetail.volledig_logboek_van_de_node")}</Link>
            )}
          </section>
        </div>
      )}
    </Modal>
  );
}

// Escalate geeft een open probleem door (backlog 8): een bericht bij het
// probleem in Zabbix en een melding op alle kanalen, na bevestiging.
function Escalate({ eventid, name }: { eventid: string; name: string }) {
  const admin = useIsAdmin();
  const qc = useQueryClient();
  const [note, setNote] = useState("");
  const esc = useMutation({
    mutationFn: () => call<void>("POST", "/zabbix-problem/escalate", { eventid, note }),
    onSuccess: () => {
      toast(tr("c.zabbix.problemdetail.geescaleerd_de_melding_gaat_naar"));
      setNote("");
      void qc.invalidateQueries({ queryKey: ["zabbix-problem", eventid] });
    },
  });
  if (!admin) return null;
  const go = async () => {
    const ok = await askConfirm(tr("c.zabbix.escaleren_vraag", { name }), {
      confirmLabel: tr("c.zabbix.problemdetail.escaleren"),
      what: tr("c.zabbix.problemdetail.clusterforge_zet_een_bericht_bij"),
    });
    if (ok) esc.mutate();
  };
  return (
    <section className="rounded-md border border-amber-200 bg-amber-50/60 p-3 dark:border-amber-900 dark:bg-amber-950/30">
      <h3 className="font-semibold">{tr("c.zabbix.problemdetail.escaleren")}</h3>
      <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">{tr("c.zabbix.problemdetail.vraag_hulp_iedereen_die_de")}</p>
      <Textarea
        className="mt-2"
        rows={2}
        maxLength={500}
        placeholder={tr("c.zabbix.problemdetail.toelichting_optioneel_zoals_wat_je")}
        value={note}
        onChange={(e) => setNote(e.target.value)}
        aria-label={tr("c.zabbix.problemdetail.toelichting")}
      />
      {esc.error && <Alert>{esc.error instanceof Error ? esc.error.message : tr("c.zabbix.problemdetail.escaleren_mislukte")}</Alert>}
      <div className="mt-2 flex justify-end">
        <Button variant="secondary" disabled={esc.isPending} onClick={() => void go()}>
          {tr("c.zabbix.problemdetail.escaleren_2")}</Button>
      </div>
    </section>
  );
}
