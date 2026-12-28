"use client";

import { useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input } from "@/components/ui";
import { type MonWatch, type MonWatchNode, type MonWatchTest, monApi, useMonMutation, useMonWatch } from "@/lib/monitor";
import { useNotify } from "@/lib/notify";
import { fmtLocale, tr } from "@/lib/tr";

// Watch from outside ClusterForge: nodes that are not part of ClusterForge
// check whether it answers and send the alarm themselves when it does not.
// Follows internal/monitor/watch.go.

function reasonText(reason?: string): string {
  switch (reason) {
    case "unreachable":
    case "stalled":
    case "database":
    case "read_only":
    case "nats":
    case "write_failed":
      return tr(`p.monitor.watch_reason_${reason}`);
    default:
      return tr("p.monitor.watch_reason_http");
  }
}

function NodeState({ n }: { n: MonWatchNode }) {
  if (n.error) return <Badge tone="red">{n.error}</Badge>;
  if (!n.status || !n.current) return <Badge tone="amber">{tr("p.monitor.watch_pending")}</Badge>;
  if (!n.status.checked_at) return <Badge tone="slate">{tr("p.monitor.watch_first_check")}</Badge>;
  if (!n.status.ok) return <Badge tone="red">{reasonText(n.status.reason)}</Badge>;
  return <Badge tone="green">{tr("p.monitor.watch_ok")}</Badge>;
}

export function OutsideWatchCard() {
  const q = useMonWatch(true);
  const [edit, setEdit] = useState(false);
  const [test, setTest] = useState<MonWatchNode | null>(null);
  const w = q.data;
  return (
    <Card>
      <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{tr("p.monitor.watch_title")}</h2>
        {w && (
          <Button variant="secondary" onClick={() => setEdit(true)}>
            {tr("p.monitor.watch_choose")}
          </Button>
        )}
      </div>
      <p className="mb-3 text-sm text-slate-500">{tr("p.monitor.watch_desc")}</p>
      <QueryState q={q}>
        {w && (
          <div className="space-y-3">
            {w.nodes.length > 0 && w.error && <Alert>{w.error}</Alert>}
            {w.nodes.length === 0 ? (
              <Empty>{tr("p.monitor.watch_none")}</Empty>
            ) : (
              <>
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.monitor.watch_node")}</th>
                        <th className={thClass}>{tr("p.monitor.status")}</th>
                        <th className={thClass}>{tr("p.monitor.watch_last_check")}</th>
                        <th className={thClass} />
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {w.nodes.map((n) => (
                        <tr key={n.node_id}>
                          <td className={tdClass}>
                            <span className="font-medium">{n.hostname}</span>
                            <HostNote pveHost={n.pve_host} sameHost={n.same_host} />
                          </td>
                          <td className={tdClass}>
                            <NodeState n={n} />
                          </td>
                          <td className={tdClass}>
                            {n.status?.checked_at ? new Date(n.status.checked_at).toLocaleString(fmtLocale()) : "—"}
                          </td>
                          <td className={`${tdClass} text-right`}>
                            <Button variant="ghost" onClick={() => setTest(n)}>
                              {tr("p.monitor.watch_test")}
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p className="text-xs text-slate-500">
                  {tr("p.monitor.watch_after", { m: w.settings.after_minutes })}{" "}
                  {w.settings.repeat_minutes > 0
                    ? tr("p.monitor.watch_repeats", { m: w.settings.repeat_minutes })
                    : tr("p.monitor.watch_once")}
                  {w.skipped.length > 0 && ` ${tr("p.monitor.watch_skipped", { names: w.skipped.join(", ") })}`}
                </p>
              </>
            )}
          </div>
        )}
      </QueryState>
      {edit && w && <EditModal w={w} onClose={() => setEdit(false)} />}
      {test && <TestModal node={test} onClose={() => setTest(null)} />}
    </Card>
  );
}

function HostNote({ pveHost, sameHost }: { pveHost: string; sameHost: boolean }) {
  if (!pveHost) return null;
  return (
    <span className="ml-2 text-xs text-slate-500">
      {sameHost ? tr("p.monitor.watch_same_host", { host: pveHost }) : tr("p.monitor.watch_on_host", { host: pveHost })}
    </span>
  );
}

function EditModal({ w, onClose }: { w: MonWatch; onClose: () => void }) {
  const chans = (useNotify().data?.channels ?? []).filter((c) => c.kind !== "email");
  const [nodes, setNodes] = useState<string[]>(w.nodes.map((n) => n.node_id));
  const [channels, setChannels] = useState<string[]>(w.settings.channels);
  const [after, setAfter] = useState(String(w.settings.after_minutes));
  const [repeat, setRepeat] = useState(String(w.settings.repeat_minutes));
  const [find, setFind] = useState("");
  const save = useMonMutation(() =>
    monApi.saveWatch({ nodes, channels, after_minutes: Number(after), repeat_minutes: Number(repeat) }),
  );
  const flip = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);
  const shown = w.candidates.filter((c) => nodes.includes(c.node_id) || c.hostname.toLowerCase().includes(find.trim().toLowerCase()));
  return (
    <Modal title={tr("p.monitor.watch_title")} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: () => {
              toast(tr("p.monitor.watch_saved"));
              onClose();
            },
          });
        }}
      >
        <Field label={tr("p.monitor.watch_nodes")} htmlFor="ow-find" hint={tr("p.monitor.watch_nodes_hint")}>
          <Input id="ow-find" value={find} placeholder={tr("p.monitor.watch_search")} onChange={(e) => setFind(e.target.value)} />
        </Field>
        <ul className="max-h-60 space-y-1 overflow-y-auto rounded border border-slate-200 p-2 dark:border-slate-700">
          {shown.length === 0 && <li className="text-slate-500">{tr("p.monitor.watch_no_nodes")}</li>}
          {shown.map((c) => {
            const on = nodes.includes(c.node_id);
            return (
              <li key={c.node_id}>
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={on}
                    disabled={c.too_old && !on}
                    onChange={() => setNodes(flip(nodes, c.node_id))}
                  />
                  <span>{c.hostname}</span>
                  <HostNote pveHost={c.pve_host} sameHost={c.same_host} />
                  {c.too_old && <Badge tone="amber">{tr("p.monitor.watch_too_old")}</Badge>}
                </label>
              </li>
            );
          })}
        </ul>
        <fieldset>
          <legend className="mb-1 font-medium">{tr("p.monitor.watch_channels")}</legend>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={channels.length === 0} onChange={() => setChannels([])} />
            {tr("p.monitor.action_all_channels")}
          </label>
          {chans.map((c) => (
            <label key={c.id} className="flex items-center gap-2">
              <input type="checkbox" checked={channels.includes(c.id)} onChange={() => setChannels(flip(channels, c.id))} />
              {c.name} <span className="text-xs text-slate-500">{c.kind}</span>
            </label>
          ))}
          <p className="mt-1 text-xs text-slate-500">{tr("p.monitor.watch_channels_hint")}</p>
        </fieldset>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.monitor.watch_after_label")} htmlFor="ow-after">
            <Input id="ow-after" type="number" min={2} max={60} required value={after} onChange={(e) => setAfter(e.target.value)} />
          </Field>
          <Field label={tr("p.monitor.watch_repeat_label")} htmlFor="ow-repeat" hint={tr("p.monitor.watch_repeat_hint")}>
            <Input id="ow-repeat" type="number" min={0} max={1440} required value={repeat} onChange={(e) => setRepeat(e.target.value)} />
          </Field>
        </div>
        {save.error && <Alert>{save.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function TestModal({ node, onClose }: { node: MonWatchNode; onClose: () => void }) {
  const run = useMonMutation((id: string) => monApi.testWatch(id));
  const res = run.data as MonWatchTest | undefined;
  return (
    <Modal title={tr("p.monitor.watch_test_title", { node: node.hostname })} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-300">{tr("p.monitor.watch_test_intro")}</p>
        {run.error && <Alert>{run.error.message}</Alert>}
        {res && (
          <ul className="space-y-1">
            <li className="flex items-center gap-2">
              <Badge tone={res.status.ok ? "green" : "red"}>{res.status.ok ? tr("p.monitor.watch_ok") : reasonText(res.status.reason)}</Badge>
              {tr("p.monitor.watch_test_sees")}
            </li>
            {res.deliveries.map((d, i) => (
              <li key={i} className="flex items-center gap-2">
                <Badge tone={d.ok ? "green" : "red"}>{d.ok ? tr("p.monitor.alert_ok") : tr("p.monitor.alert_failed")}</Badge>
                {d.channel}
                {d.error && <span className="text-xs text-slate-500">{d.error}</span>}
              </li>
            ))}
          </ul>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button onClick={() => run.mutate(node.node_id)} disabled={run.isPending}>
            {res ? tr("p.monitor.alert_test_again") : tr("p.monitor.alert_test_send")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
