"use client";

import { useState, type FormEvent } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import { LogTable } from "@/components/monitor/LogTable";
import { toast } from "@/components/Toast";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  Textarea,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  monApi,
  useMonMutation,
  useMonMyAccess,
  useMonProblemLogs,
  useMonProblemRemedy,
  useMonProblems,
  useMonRemedies,
  type MonProblem,
} from "@/lib/monitor";
import { usePluginOn } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// Monitoring plugin: the problems. A trigger that fires opens one; it
// resolves by itself when the trigger is OK again (or its recovery
// expression is true). Acknowledging adds a message; a trigger that allows
// it can also be closed by hand. A problem that follows from an outage
// elsewhere (plugin oorzaakgevolg) hangs below the problem of that outage.

const timeFmt = new Intl.DateTimeFormat(undefined, { timeStyle: "short" });

function age(from: string, to: string | null | undefined, now: number): string {
  const ms = (to ? new Date(to).getTime() : now) - new Date(from).getTime();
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
  const canAck = useMonMyAccess().data?.can_ack ?? admin;
  const [ack, setAck] = useState<MonProblem | null>(null);
  const [mute, setMute] = useState<MonProblem | null>(null);
  const [logs, setLogs] = useState<MonProblem | null>(null);
  const logsOn = usePluginOn("monitoring-logs");
  const remedies = useMonRemedies();
  const [remedy, setRemedy] = useState<MonProblem | null>(null);
  const remedyNames = new Set((remedies.data ?? []).map((r) => r.trigger_name));
  const [grouped, setGrouped] = useState(false);
  const [unfolded, setUnfolded] = useState<Set<string>>(new Set());
  const { top, kids } = nest(q.data ?? []);
  const rows = (
    grouped
      ? groupRows(top)
      : top.map((p) => ({ p, count: 1, hosts: [p.host_name] }))
  ).flatMap((r) => {
    const below = r.count === 1 ? (kids.get(r.p.id) ?? []) : [];
    return [
      { ...r, below, child: false },
      ...(unfolded.has(r.p.id) ? below : []).map((k) => ({
        p: k,
        count: 1,
        hosts: [k.host_name],
        below: [] as MonProblem[],
        child: true,
      })),
    ];
  });
  const fold = (id: string) =>
    setUnfolded((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.problems_title")}
        description={tr("p.monitor.problems_desc")}
        actions={
          <div className="flex flex-wrap gap-4">
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={grouped}
                onChange={(e) => setGrouped(e.target.checked)}
              />
              {tr("p.monitor.group_by_cause")}
            </label>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={history}
                onChange={(e) => setHistory(e.target.checked)}
              />
              {tr("p.monitor.show_resolved")}
            </label>
          </div>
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
                    {(admin || logsOn) && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {rows.map(({ p, count, hosts, below, child }) => (
                    <tr
                      key={p.id}
                      className={p.resolved_at ? "opacity-60" : ""}
                    >
                      <td className={tdClass}>
                        <SeverityBadge severity={p.severity} />
                      </td>
                      <td
                        className={
                          child
                            ? "border-l-4 border-slate-300 py-2 pr-3 pl-6 align-top dark:border-slate-600"
                            : tdClass
                        }
                      >
                        <span className="font-medium">
                          {count > 1
                            ? tr("p.monitor.on_hosts", {
                                name: stripHost(p.name, p.host_name),
                                n: count,
                              })
                            : p.name}
                        </span>{" "}
                        {!p.resolved_at &&
                          q.dataUpdatedAt - new Date(p.opened_at).getTime() >
                            7 * 86400000 && (
                            <Badge tone="amber">
                              {tr("p.monitor.long_open")}
                            </Badge>
                          )}
                        {p.source === "core" && (
                          <span title={tr("p.monitor.from_core_hint")}>
                            <Badge>{tr("p.monitor.from_core")}</Badge>
                          </span>
                        )}
                        {p.source === "cause" && (
                          <span title={tr("p.monitor.from_cause_hint")}>
                            <Badge tone="amber">
                              {tr("p.monitor.from_cause")}
                            </Badge>
                          </span>
                        )}
                        {p.source === "drill" && (
                          <span title={tr("p.monitor.from_drill_hint")}>
                            <Badge tone="blue">
                              {tr("p.monitor.from_drill")}
                            </Badge>
                          </span>
                        )}
                        {p.suppressed && (
                          <div className="text-xs text-slate-500">
                            {tr("p.monitor.no_alert", { why: p.suppressed })}
                          </div>
                        )}
                        {p.tags.length > 0 && (
                          <div className="mt-1 flex flex-wrap gap-1">
                            {p.tags.map((tg) => (
                              <span
                                key={`${tg.tag}=${tg.value}`}
                                className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[11px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                              >
                                {tg.value ? `${tg.tag}:${tg.value}` : tg.tag}
                              </span>
                            ))}
                          </div>
                        )}
                        {p.comments.map((c, i) => (
                          <div key={i} className="text-xs text-slate-500">
                            {c.user}:{" "}
                            {c.message ||
                              (c.closed
                                ? tr("p.monitor.closed_by_hand")
                                : tr("p.monitor.acknowledged"))}
                          </div>
                        ))}
                        {below.length > 0 && (
                          <button
                            type="button"
                            onClick={() => fold(p.id)}
                            aria-expanded={unfolded.has(p.id)}
                            className="mt-1 block rounded px-1 text-xs text-brand-700 hover:bg-brand-50 dark:text-sky-300 dark:hover:bg-slate-700"
                          >
                            {unfolded.has(p.id) ? "▾" : "▸"}{" "}
                            {below.length === 1
                              ? tr("p.monitor.consequences_one")
                              : tr("p.monitor.consequences", {
                                  n: below.length,
                                })}
                          </button>
                        )}
                      </td>
                      <td className={tdClass}>
                        {!p.host_id && p.cluster_id ? (
                          <Badge tone="blue">
                            {tr("p.monitor.whole_cluster")}
                          </Badge>
                        ) : count > 1 ? (
                          hosts.join(", ")
                        ) : (
                          p.host_name || (p.source ? "ClusterForge" : "—")
                        )}
                        {p.cluster_name && (
                          <div className="text-xs text-slate-500">
                            {p.cluster_name}
                          </div>
                        )}
                      </td>
                      <td
                        className={tdClass}
                        title={new Date(p.opened_at).toLocaleString()}
                      >
                        {age(p.opened_at, p.resolved_at, q.dataUpdatedAt)}
                      </td>
                      <td className={`${tdClass} font-mono`}>
                        {p.last_value || "—"}
                      </td>
                      <td className={tdClass}>
                        {p.resolved_at ? (
                          <Badge tone="green">{tr("p.monitor.resolved")}</Badge>
                        ) : p.acknowledged_at ? (
                          <Badge tone="blue">
                            {tr("p.monitor.acknowledged")}
                          </Badge>
                        ) : (
                          <Badge tone="red">{tr("p.monitor.open")}</Badge>
                        )}
                        {!p.resolved_at &&
                          !p.acknowledged_at &&
                          p.snoozed_until &&
                          new Date(p.snoozed_until).getTime() >
                            q.dataUpdatedAt && (
                            <div
                              className="mt-1 text-xs text-slate-500"
                              title={tr("p.monitor.snoozed_hint")}
                            >
                              {tr("p.monitor.snoozed_until", {
                                time: timeFmt.format(new Date(p.snoozed_until)),
                              })}
                            </div>
                          )}
                      </td>
                      {(canAck || logsOn) && (
                        <td className={`${tdClass} text-right`}>
                          {logsOn && count === 1 && (
                            <Button variant="ghost" onClick={() => setLogs(p)}>
                              {tr("p.monitor.logs_tab")}
                            </Button>
                          )}
                          {admin && !p.resolved_at && count === 1 && (
                            <>
                              {p.host_id && remedyNames.has(p.name) && (
                                <Button
                                  variant="ghost"
                                  onClick={() => setRemedy(p)}
                                >
                                  {tr("p.monitor.remedy_run")}
                                </Button>
                              )}
                              <Button variant="ghost" onClick={() => setAck(p)}>
                                {tr("p.monitor.ack")}
                              </Button>
                              {!p.source && (
                                <Button
                                  variant="ghost"
                                  onClick={() => setMute(p)}
                                >
                                  {tr("p.monitor.mute")}
                                </Button>
                              )}
                            </>
                          )}
                          {!admin &&
                            canAck &&
                            !p.resolved_at &&
                            count === 1 && (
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
      {mute && <MuteForm problem={mute} onClose={() => setMute(null)} />}
      {logs && <ProblemLogs problem={logs} onClose={() => setLogs(null)} />}
      {remedy && (
        <RemedyStart problem={remedy} onClose={() => setRemedy(null)} />
      )}
    </div>
  );
}

function AckForm({
  problem,
  onClose,
}: {
  problem: MonProblem;
  onClose: () => void;
}) {
  const [message, setMessage] = useState("");
  const [close, setClose] = useState(false);
  const m = useMonMutation(() => monApi.ackProblem(problem.id, message, close));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal
      title={tr("p.monitor.ack_title", { name: problem.name })}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.message")} htmlFor="ack-msg">
          <Textarea
            id="ack-msg"
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            rows={3}
            maxLength={2000}
            autoFocus
          />
        </Field>
        {problem.manual_close && (
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={close}
              onChange={(e) => setClose(e.target.checked)}
            />
            {problem.source === "core"
              ? tr("p.monitor.close_problem_core")
              : tr("p.monitor.close_problem")}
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

// nest hangs every problem that follows from an outage below the problem
// of that outage. A problem whose outage is not in the list stays where it
// is, and so does one that is still open while the outage is over: an open
// problem never hides below a resolved one.
function nest(list: MonProblem[]): {
  top: MonProblem[];
  kids: Map<string, MonProblem[]>;
} {
  const byId = new Map(list.map((p) => [p.id, p]));
  const kids = new Map<string, MonProblem[]>();
  const top: MonProblem[] = [];
  for (const p of list) {
    const cause = p.cause_id ? byId.get(p.cause_id) : undefined;
    if (cause && (!cause.resolved_at || p.resolved_at)) {
      kids.set(cause.id, [...(kids.get(cause.id) ?? []), p]);
    } else {
      top.push(p);
    }
  }
  return { top, kids };
}

// groupRows puts the open problems of the same trigger together, most
// hosts first ("ClamAV database old on 58 hosts").
function groupRows(
  list: MonProblem[],
): { p: MonProblem; count: number; hosts: string[] }[] {
  const by = new Map<string, MonProblem[]>();
  for (const p of list) {
    const k = p.resolved_at ? p.id : (p.trigger_id ?? p.id);
    by.set(k, [...(by.get(k) ?? []), p]);
  }
  return [...by.values()]
    .map((ps) => ({
      p: ps[0],
      count: ps.length,
      hosts: ps.map((x) => x.host_name).sort(),
    }))
    .sort((a, b) => b.p.severity - a.p.severity || b.count - a.count);
}

function stripHost(name: string, host: string): string {
  const n = host
    ? name
        .split(host)
        .join("")
        .replace(/^[\s:-]+|[\s:-]+$/g, "")
    : name;
  return n || name;
}

const presets = [1, 8, 24, 24 * 7];

function MuteForm({
  problem,
  onClose,
}: {
  problem: MonProblem;
  onClose: () => void;
}) {
  const [what, setWhat] = useState<"trigger_host" | "trigger" | "host">(
    "trigger_host",
  );
  const [hours, setHours] = useState(8);
  const [reason, setReason] = useState("");
  const m = useMonMutation(() =>
    monApi.createMute({
      trigger_id: what !== "host" ? problem.trigger_id : null,
      host_id: what !== "trigger" ? problem.host_id : null,
      until: new Date(Date.now() + hours * 3600000).toISOString(),
      reason,
    }),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal
      title={tr("p.monitor.mute_title", { name: problem.name })}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.mute_what")} htmlFor="mute-what">
          <Select
            id="mute-what"
            value={what}
            onChange={(e) => setWhat(e.target.value as typeof what)}
          >
            {problem.trigger_id && (
              <option value="trigger_host">
                {tr("p.monitor.mute_trigger_host", { host: problem.host_name })}
              </option>
            )}
            {problem.trigger_id && (
              <option value="trigger">
                {tr("p.monitor.mute_trigger_all")}
              </option>
            )}
            {problem.host_id && (
              <option value="host">
                {tr("p.monitor.mute_host", { host: problem.host_name })}
              </option>
            )}
          </Select>
        </Field>
        <Field label={tr("p.monitor.mute_for")} htmlFor="mute-for">
          <Select
            id="mute-for"
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            {presets.map((h) => (
              <option key={h} value={h}>
                {h < 24
                  ? tr("p.monitor.hours", { n: h })
                  : tr("p.monitor.last_days", { n: h / 24 })}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.reason")} htmlFor="mute-reason">
          <Input
            id="mute-reason"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            maxLength={500}
          />
        </Field>
        <p className="text-sm text-slate-500">{tr("p.monitor.mute_explain")}</p>
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("p.monitor.mute")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// ProblemLogs shows the stored logs around the moment the problem opened
// (plugin monitoring-logs).
function ProblemLogs({
  problem,
  onClose,
}: {
  problem: MonProblem;
  onClose: () => void;
}) {
  const q = useMonProblemLogs(problem.id);
  return (
    <Modal
      title={tr("p.monitor.logs_around", { name: problem.name })}
      onClose={onClose}
      wide
    >
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">
        {tr("p.monitor.logs_around_desc")}
      </p>
      <QueryState q={q}>
        {q.data && (
          <>
            {q.data.errors.length > 0 && (
              <Alert>{q.data.errors.join("; ")}</Alert>
            )}
            <div className="max-h-[60vh] overflow-y-auto">
              <LogTable lines={q.data.lines} />
            </div>
          </>
        )}
      </QueryState>
    </Modal>
  );
}

// RemedyStart runs the remedy of the problem's trigger after a click
// (step 14): a task with a snapshot of the guest first, unless left out.
function RemedyStart({
  problem,
  onClose,
}: {
  problem: MonProblem;
  onClose: () => void;
}) {
  const q = useMonProblemRemedy(problem.id);
  const [noSnap, setNoSnap] = useState(false);
  const m = useMonMutation(() => monApi.startRemedy(problem.id, noSnap));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, {
      onSuccess: () => {
        toast(tr("p.monitor.remedy_started"), "success");
        onClose();
      },
    });
  };
  return (
    <Modal
      title={tr("p.monitor.remedy_run_title", { name: problem.name })}
      onClose={onClose}
    >
      <QueryState q={q}>
        {q.data && (
          <form className="space-y-4" onSubmit={submit}>
            <p className="text-sm">
              {tr("p.monitor.remedy_run_desc", {
                command: q.data.command_name,
                host: problem.host_name,
              })}
            </p>
            {q.data.snapshot && (
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={noSnap}
                  onChange={(e) => setNoSnap(e.target.checked)}
                />
                {tr("p.monitor.remedy_without_snapshot")}
              </label>
            )}
            {m.error && <Alert>{m.error.message}</Alert>}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={onClose}>
                {tr("common.annuleren")}
              </Button>
              <Button type="submit" disabled={m.isPending}>
                {tr("p.monitor.remedy_run")}
              </Button>
            </div>
          </form>
        )}
      </QueryState>
    </Modal>
  );
}
