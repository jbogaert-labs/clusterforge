"use client";

import Link from "next/link";
import { useEffect, useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { DrillCard } from "@/components/monitor/DrillCard";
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
} from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonAction,
  type MonActionInput,
  type MonActionStep,
  type MonAlertTest,
  type MonTag,
  monApi,
  useMonActions,
  useMonAlertDeliveries,
  useMonHosts,
  useMonMutation,
} from "@/lib/monitor";
import { useNotify } from "@/lib/notify";
import { fmtLocale, tr } from "@/lib/tr";

// Alert actions of the monitoring plugin: which problems go to which
// notification channels, with escalation steps, reminders and messages on
// acknowledgement and recovery. Follows internal/monitor/actions.go.

type Channel = {
  id: string;
  name: string;
  kind: string;
  last?: { at: string; ok: boolean; error?: string; test?: boolean; fails?: number };
};

function useChannels(): Channel[] {
  const q = useNotify();
  return (q.data?.channels ?? []).map((c) => ({
    id: c.id,
    name: c.name,
    kind: c.kind,
    last: c.last,
  }));
}

// ChannelsCard shows the notification channels the alarms can use and
// whether their last delivery arrived, so a broken channel is seen here
// and not only when an alarm goes missing.
function ChannelsCard({ chans }: { chans: Channel[] }) {
  if (chans.length === 0) {
    return (
      <Alert>
        {tr("p.monitor.alert_no_channels")}{" "}
        <Link href="/instellingen#meldingen" className="underline">
          {tr("p.monitor.alert_settings")}
        </Link>
      </Alert>
    );
  }
  const failing = chans.filter((c) => c.last && !c.last.ok);
  return (
    <Card>
      <div className="mb-2 flex items-center justify-between gap-2">
        <h2 className="font-semibold">{tr("p.monitor.alert_channels")}</h2>
        <Link href="/instellingen#meldingen" className="text-sm text-blue-600 hover:underline dark:text-blue-400">
          {tr("p.monitor.alert_settings")}
        </Link>
      </div>
      {failing.length > 0 && (
        <div className="mb-2">
          <Alert>{tr("p.monitor.alert_failing", { names: failing.map((c) => c.name).join(", ") })}</Alert>
        </div>
      )}
      <ul className="grid gap-1 text-sm sm:grid-cols-2">
        {chans.map((c) => (
          <li key={c.id} className="flex items-center gap-2">
            <Badge tone={!c.last ? "slate" : c.last.ok ? "green" : "red"}>
              {!c.last ? tr("p.monitor.alert_never") : c.last.ok ? tr("p.monitor.alert_ok") : tr("p.monitor.alert_failed")}
            </Badge>
            <span className="font-medium">{c.name}</span>
            <span className="text-xs text-slate-500">
              {c.kind}
              {c.last && ` · ${new Date(c.last.at).toLocaleString(fmtLocale())}`}
              {c.last && !c.last.ok && (c.last.fails ?? 0) > 1 && ` · ${tr("p.monitor.alert_fails", { n: c.last.fails ?? 0 })}`}
            </span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

// AlertTestModal sends a test alarm through an action and follows it until
// every channel answered.
function AlertTestModal({ action, onClose }: { action: MonAction; onClose: () => void }) {
  const send = useMonMutation((id: string) => monApi.sendAlertTest(id));
  const [test, setTest] = useState<MonAlertTest | null>(null);
  const [started, setStarted] = useState(0);
  const [now, setNow] = useState(0);
  const waiting = !!test && now - started < 120_000;
  const q = useMonAlertDeliveries(test?.ref ?? null, waiting);
  const outcome = q.data?.outcomes.at(-1);
  const done = !!outcome && outcome.outcome !== "sent" ? true : !!outcome && (q.data?.deliveries.length ?? 0) >= outcome.channels;
  useEffect(() => {
    if (!test || done) return;
    const t = setInterval(() => setNow(Date.now()), 3000);
    return () => clearInterval(t);
  }, [test, done]);
  const start = () =>
    send.mutate(action.id, {
      onSuccess: (r) => {
        const at = Date.now();
        setTest(r as MonAlertTest);
        setStarted(at);
        setNow(at);
      },
    });
  return (
    <Modal title={tr("p.monitor.alert_test_title", { name: action.name })} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-300">{tr("p.monitor.alert_test_intro")}</p>
        {send.error && <Alert>{send.error.message}</Alert>}
        {test && (
          <div className="space-y-2">
            {!outcome ? (
              <p>{waiting ? tr("p.monitor.alert_test_waiting") : tr("p.monitor.alert_test_nothing")}</p>
            ) : (
              <p>{tr(`p.monitor.alert_outcome_${outcome.outcome}`)}</p>
            )}
            <ul className="space-y-1">
              {(q.data?.deliveries ?? []).map((d, i) => (
                <li key={i} className="flex items-center gap-2">
                  <Badge tone={d.ok ? "green" : "red"}>{d.ok ? tr("p.monitor.alert_ok") : tr("p.monitor.alert_failed")}</Badge>
                  {d.channel} <span className="text-xs text-slate-500">{d.kind}</span>
                </li>
              ))}
            </ul>
            {done && (q.data?.deliveries ?? []).some((d) => !d.ok) && <Alert>{tr("p.monitor.alert_test_check")}</Alert>}
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button onClick={start} disabled={send.isPending || (waiting && !done)}>
            {test ? tr("p.monitor.alert_test_again") : tr("p.monitor.alert_test_send")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function channelNames(ids: string[], chans: Channel[]): string {
  if (ids.length === 0) return tr("p.monitor.action_all_channels");
  return ids
    .map((id) => chans.find((c) => c.id === id)?.name ?? `? (${id})`)
    .join(", ");
}

export default function MonitorActionsPage() {
  const admin = useIsAdmin();
  const q = useMonActions();
  const chans = useChannels();
  const [edit, setEdit] = useState<MonAction | "new" | null>(null);
  const [testing, setTesting] = useState<MonAction | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteAction(id));
  const toggle = useMonMutation((a: MonAction) =>
    monApi.updateAction(a.id, { ...toInput(a), enabled: !a.enabled }),
  );
  const onErr = (err: Error) => toast(err.message, "error");
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.action_title")}
        description={tr("p.monitor.action_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.action_add")}
            </Button>
          )
        }
      />
      <Alert kind="info">{tr("p.monitor.action_how")}</Alert>
      <ChannelsCard chans={chans} />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.action_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.action_name")}</th>
                    <th className={thClass}>
                      {tr("p.monitor.action_conditions")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.action_steps")}</th>
                    <th className={thClass}>{tr("p.monitor.action_open")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((a) => (
                    <tr key={a.id}>
                      <td className={tdClass}>
                        <div className="font-medium">{a.name}</div>
                        {!a.enabled && (
                          <Badge tone="slate">{tr("p.monitor.action_off")}</Badge>
                        )}
                      </td>
                      <td className={tdClass}>
                        <Conditions a={a} />
                      </td>
                      <td className={tdClass}>
                        <ol className="space-y-0.5 text-sm">
                          {a.steps.map((st, i) => (
                            <li key={i}>
                              {st.after_minutes === 0
                                ? tr("p.monitor.action_at_once")
                                : tr("p.monitor.action_after", {
                                    n: st.after_minutes,
                                  })}
                              : {channelNames(st.channels, chans)}
                              {(st.repeat_minutes ?? 0) > 0 && (
                                <span className="text-xs text-slate-500 dark:text-slate-400">
                                  {" "}
                                  {tr("p.monitor.action_repeat_every", {
                                    n: st.repeat_minutes ?? 0,
                                  })}
                                </span>
                              )}
                            </li>
                          ))}
                        </ol>
                        <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                          {[
                            a.on_recovery && tr("p.monitor.action_on_recovery"),
                            a.on_ack && tr("p.monitor.action_on_ack"),
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </div>
                      </td>
                      <td className={tdClass}>{a.open_matches}</td>
                      {admin && (
                        <td className={`${tdClass} whitespace-nowrap text-right`}>
                          <Button
                            variant="ghost"
                            onClick={() => toggle.mutate(a, { onError: onErr })}
                          >
                            {a.enabled
                              ? tr("p.monitor.action_disable")
                              : tr("p.monitor.action_enable")}
                          </Button>
                          <Button variant="ghost" onClick={() => setTesting(a)}>
                            {tr("p.monitor.alert_test_button")}
                          </Button>
                          <Button variant="ghost" onClick={() => setEdit(a)}>
                            {tr("common.bewerken")}
                          </Button>
                          <Button
                            variant="ghost"
                            onClick={async () => {
                              if (
                                !(await askConfirm(
                                  tr("p.monitor.action_confirm_delete", {
                                    name: a.name,
                                  }),
                                  { danger: true },
                                ))
                              )
                                return;
                              del.mutate(a.id, { onError: onErr });
                            }}
                          >
                            {tr("common.verwijderen")}
                          </Button>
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
      {admin && <DrillCard />}
      {testing && <AlertTestModal action={testing} onClose={() => setTesting(null)} />}
      {edit && (
        <ActionModal
          action={edit === "new" ? null : edit}
          chans={chans}
          onClose={() => setEdit(null)}
        />
      )}
    </div>
  );
}

function Conditions({ a }: { a: MonAction }) {
  const clusters = useClusters();
  const hosts = useMonHosts();
  const c = a.conditions;
  const parts: string[] = [
    tr("p.monitor.action_from_severity", {
      sev: tr(`p.monitor.sev_${c.min_severity ?? 0}`),
    }),
  ];
  if (c.clusters?.length)
    parts.push(
      c.clusters
        .map((id) => clusters.data?.find((x) => x.id === id)?.name ?? id)
        .join(", "),
    );
  if (c.hosts?.length)
    parts.push(
      c.hosts
        .map((id) => hosts.data?.find((x) => x.id === id)?.name ?? id)
        .join(", "),
    );
  if (c.tags?.length) parts.push(tagsText(c.tags));
  if (c.name_match) parts.push(`/${c.name_match}/`);
  return <span className="text-sm">{parts.join(" · ")}</span>;
}

function tagsText(tags: MonTag[]): string {
  return tags.map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag)).join(", ");
}

function parseTags(s: string): MonTag[] {
  return s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean)
    .map((x) => {
      const i = x.indexOf("=");
      return i < 0
        ? { tag: x, value: "" }
        : { tag: x.slice(0, i).trim(), value: x.slice(i + 1).trim() };
    });
}

function toInput(a: MonAction): MonActionInput {
  return {
    name: a.name,
    enabled: a.enabled,
    position: a.position,
    conditions: a.conditions,
    steps: a.steps,
    on_recovery: a.on_recovery,
    on_ack: a.on_ack,
  };
}

function ActionModal({
  action,
  chans,
  onClose,
}: {
  action: MonAction | null;
  chans: Channel[];
  onClose: () => void;
}) {
  const clusters = useClusters();
  const hosts = useMonHosts();
  const [name, setName] = useState(action?.name ?? "");
  const [sev, setSev] = useState(action?.conditions.min_severity ?? 2);
  const [clusterIds, setClusterIds] = useState<string[]>(
    action?.conditions.clusters ?? [],
  );
  const [hostIds, setHostIds] = useState<string[]>(
    action?.conditions.hosts ?? [],
  );
  const [tags, setTags] = useState(tagsText(action?.conditions.tags ?? []));
  const [match, setMatch] = useState(action?.conditions.name_match ?? "");
  const [steps, setSteps] = useState<MonActionStep[]>(
    action?.steps ?? [{ after_minutes: 0, repeat_minutes: 0, channels: [] }],
  );
  const [recovery, setRecovery] = useState(action?.on_recovery ?? true);
  const [ack, setAck] = useState(action?.on_ack ?? false);
  const m = useMonMutation((b: MonActionInput) =>
    action ? monApi.updateAction(action.id, b) : monApi.createAction(b),
  );
  const setStep = (i: number, p: Partial<MonActionStep>) =>
    setSteps(steps.map((s, j) => (j === i ? { ...s, ...p } : s)));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(
      {
        name,
        enabled: action?.enabled ?? true,
        position: action?.position ?? 0,
        conditions: {
          min_severity: sev,
          clusters: clusterIds,
          hosts: hostIds,
          tags: parseTags(tags),
          name_match: match,
        },
        steps,
        on_recovery: recovery,
        on_ack: ack,
      },
      { onSuccess: onClose },
    );
  };
  const multi = (e: React.ChangeEvent<HTMLSelectElement>) =>
    Array.from(e.target.selectedOptions).map((o) => o.value);
  return (
    <Modal
      title={action ? tr("p.monitor.action_edit") : tr("p.monitor.action_add")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.action_name")} htmlFor="ac-name">
          <Input
            id="ac-name"
            value={name}
            required
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label={tr("p.monitor.action_min_severity")} htmlFor="ac-sev">
          <Select
            id="ac-sev"
            value={sev}
            onChange={(e) => setSev(Number(e.target.value))}
          >
            {[0, 1, 2, 3, 4, 5].map((n) => (
              <option key={n} value={n}>
                {tr(`p.monitor.sev_${n}`)}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.action_clusters")}
          htmlFor="ac-clusters"
          hint={tr("p.monitor.action_any_hint")}
        >
          <Select
            id="ac-clusters"
            multiple
            value={clusterIds}
            onChange={(e) => setClusterIds(multi(e))}
          >
            {(clusters.data ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.action_hosts")}
          htmlFor="ac-hosts"
          hint={tr("p.monitor.action_any_hint")}
        >
          <Select
            id="ac-hosts"
            multiple
            value={hostIds}
            onChange={(e) => setHostIds(multi(e))}
          >
            {(hosts.data ?? []).map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.action_tags")}
          htmlFor="ac-tags"
          hint={tr("p.monitor.action_tags_hint")}
        >
          <Input
            id="ac-tags"
            value={tags}
            placeholder="env=prod, role"
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.action_match")}
          htmlFor="ac-match"
          hint={tr("p.monitor.action_match_hint")}
        >
          <Input
            id="ac-match"
            value={match}
            className="w-full font-mono"
            onChange={(e) => setMatch(e.target.value)}
          />
        </Field>
        <div className="space-y-3">
          <h3 className="text-sm font-semibold">
            {tr("p.monitor.action_steps")}
          </h3>
          {steps.map((st, i) => (
            <div
              key={i}
              className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-700"
            >
              <div className="flex flex-wrap items-end gap-3">
                <Field
                  label={tr("p.monitor.action_step_after")}
                  htmlFor={`ac-after-${i}`}
                >
                  <Input
                    id={`ac-after-${i}`}
                    type="number"
                    min={0}
                    className="w-28"
                    value={st.after_minutes}
                    onChange={(e) =>
                      setStep(i, { after_minutes: Number(e.target.value) })
                    }
                  />
                </Field>
                <Field
                  label={tr("p.monitor.action_step_repeat")}
                  htmlFor={`ac-repeat-${i}`}
                >
                  <Input
                    id={`ac-repeat-${i}`}
                    type="number"
                    min={0}
                    className="w-28"
                    value={st.repeat_minutes ?? 0}
                    onChange={(e) =>
                      setStep(i, { repeat_minutes: Number(e.target.value) })
                    }
                  />
                </Field>
                {steps.length > 1 && (
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() => setSteps(steps.filter((_, j) => j !== i))}
                  >
                    {tr("common.verwijderen")}
                  </Button>
                )}
              </div>
              <div className="flex flex-wrap gap-3 text-sm">
                {chans.length === 0 && (
                  <span className="text-slate-500 dark:text-slate-400">
                    {tr("p.monitor.action_no_channels")}
                  </span>
                )}
                {chans.map((c) => (
                  <label key={c.id} className="flex items-center gap-1">
                    <input
                      type="checkbox"
                      checked={st.channels.includes(c.id)}
                      onChange={(e) =>
                        setStep(i, {
                          channels: e.target.checked
                            ? [...st.channels, c.id]
                            : st.channels.filter((x) => x !== c.id),
                        })
                      }
                    />
                    {c.name}{" "}
                    <span className="text-xs text-slate-500">({c.kind})</span>
                  </label>
                ))}
              </div>
              {st.channels.length === 0 && (
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  {tr("p.monitor.action_all_channels_hint")}
                </p>
              )}
            </div>
          ))}
          <Button
            type="button"
            variant="secondary"
            onClick={() =>
              setSteps([
                ...steps,
                {
                  after_minutes:
                    (steps[steps.length - 1]?.after_minutes ?? 0) + 15,
                  repeat_minutes: 0,
                  channels: [],
                },
              ])
            }
          >
            {tr("p.monitor.action_add_step")}
          </Button>
        </div>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={recovery}
            onChange={(e) => setRecovery(e.target.checked)}
          />
          {tr("p.monitor.action_recovery_label")}
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={ack}
            onChange={(e) => setAck(e.target.checked)}
          />
          {tr("p.monitor.action_ack_label")}
        </label>
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
