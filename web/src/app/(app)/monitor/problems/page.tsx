"use client";

import { useState, type FormEvent } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import { Alert, Badge, Button, Card, Field, PageHeader, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { monApi, useMonMutation, useMonProblems, type MonProblem } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin: the problems. A trigger that fires opens one; it
// resolves by itself when the trigger is OK again (or its recovery
// expression is true). Acknowledging adds a message; a trigger that allows
// it can also be closed by hand.

function age(from: string, to?: string | null): string {
  const ms = (to ? new Date(to).getTime() : Date.now()) - new Date(from).getTime();
  const m = Math.max(0, Math.round(ms / 60000));
  if (m < 60) return tr("p.monitor.age_min", { n: m });
  const h = Math.floor(m / 60);
  if (h < 48) return tr("p.monitor.age_hour", { h, m: m % 60 });
  return tr("p.monitor.age_day", { n: Math.floor(h / 24) });
}

export default function MonitorProblemsPage() {
  const [history, setHistory] = useState(false);
  const q = useMonProblems(history);
  const admin = useIsAdmin();
  const [ack, setAck] = useState<MonProblem | null>(null);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.problems_title")}
        description={tr("p.monitor.problems_desc")}
        actions={
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={history} onChange={(e) => setHistory(e.target.checked)} />
            {tr("p.monitor.show_resolved")}
          </label>
        }
      />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_problems")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.severity")}</th>
                    <th className={thClass}>{tr("p.monitor.problem")}</th>
                    <th className={thClass}>{tr("p.monitor.host")}</th>
                    <th className={thClass}>{tr("p.monitor.duration")}</th>
                    <th className={thClass}>{tr("p.monitor.last_value")}</th>
                    <th className={thClass}>{tr("p.monitor.status")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((p) => (
                    <tr key={p.id} className={p.resolved_at ? "opacity-60" : ""}>
                      <td className={tdClass}>
                        <SeverityBadge severity={p.severity} />
                      </td>
                      <td className={tdClass}>
                        <span className="font-medium">{p.name}</span>
                        {p.suppressed && <div className="text-xs text-slate-500">{tr("p.monitor.no_alert", { why: p.suppressed })}</div>}
                        {p.comments.map((c, i) => (
                          <div key={i} className="text-xs text-slate-500">
                            {c.user}: {c.message || (c.closed ? tr("p.monitor.closed_by_hand") : tr("p.monitor.acknowledged"))}
                          </div>
                        ))}
                      </td>
                      <td className={tdClass}>
                        {p.host_name || "—"}
                        {p.cluster_name && <div className="text-xs text-slate-500">{p.cluster_name}</div>}
                      </td>
                      <td className={tdClass} title={new Date(p.opened_at).toLocaleString()}>
                        {age(p.opened_at, p.resolved_at)}
                      </td>
                      <td className={`${tdClass} font-mono`}>{p.last_value || "—"}</td>
                      <td className={tdClass}>
                        {p.resolved_at ? (
                          <Badge tone="green">{tr("p.monitor.resolved")}</Badge>
                        ) : p.acknowledged_at ? (
                          <Badge tone="blue">{tr("p.monitor.acknowledged")}</Badge>
                        ) : (
                          <Badge tone="red">{tr("p.monitor.open")}</Badge>
                        )}
                      </td>
                      {admin && (
                        <td className={`${tdClass} text-right`}>
                          {!p.resolved_at && (
                            <Button variant="ghost" onClick={() => setAck(p)}>
                              {tr("p.monitor.ack")}
                            </Button>
                          )}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {ack && <AckForm problem={ack} onClose={() => setAck(null)} />}
    </div>
  );
}

function AckForm({ problem, onClose }: { problem: MonProblem; onClose: () => void }) {
  const [message, setMessage] = useState("");
  const [close, setClose] = useState(false);
  const m = useMonMutation(() => monApi.ackProblem(problem.id, message, close));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal title={tr("p.monitor.ack_title", { name: problem.name })} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.message")} htmlFor="ack-msg">
          <Textarea id="ack-msg" value={message} onChange={(e) => setMessage(e.target.value)} rows={3} maxLength={2000} autoFocus />
        </Field>
        {problem.manual_close && (
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={close} onChange={(e) => setClose(e.target.checked)} />
            {tr("p.monitor.close_problem")}
          </label>
        )}
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("p.monitor.ack")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
