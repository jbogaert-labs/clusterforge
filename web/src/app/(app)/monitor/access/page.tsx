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
import { toast } from "@/components/Toast";
import {
  Badge,
  Button,
  Card,
  Field,
  PageHeader,
  Textarea,
} from "@/components/ui";
import { useClusters } from "@/lib/inventory";
import {
  type MonUserAccess,
  monApi,
  useMonAccess,
  useMonMutation,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Access per host group: limit a read-only user to the hosts with certain
// tags or of certain clusters, and let it acknowledge their problems.
// Follows internal/monitor/access.go.

const tagText = (a: MonUserAccess) =>
  a.host_tags.map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag)).join("\n");

export default function MonitorAccessPage() {
  const q = useMonAccess();
  const clusters = useClusters();
  const [edit, setEdit] = useState<MonUserAccess | null>(null);
  const clusterName = (id: string) =>
    clusters.data?.find((c) => c.id === id)?.name ?? id.slice(0, 8);
  const list = q.data ?? [];
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.acc_title")}
        description={tr("p.monitor.acc_desc")}
      />
      <Card>
        <QueryState q={q}>
          {list.length === 0 ? (
            <Empty>{tr("p.monitor.acc_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.acc_user")}</th>
                    <th className={thClass}>{tr("p.monitor.acc_sees")}</th>
                    <th className={thClass}>{tr("p.monitor.acc_ack")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((a) => (
                    <tr key={a.user_id}>
                      <td className={tdClass}>
                        <span className="font-medium">{a.username}</span>{" "}
                        <Badge tone={a.role === "admin" ? "blue" : "slate"}>
                          {a.role === "admin"
                            ? tr("p.monitor.acc_admin")
                            : tr("p.monitor.acc_viewer")}
                        </Badge>
                      </td>
                      <td className={tdClass}>
                        {a.restricted ? (
                          <div className="text-sm">
                            {[
                              ...a.host_tags.map((t) =>
                                t.value ? `${t.tag}=${t.value}` : t.tag,
                              ),
                              ...a.cluster_ids.map(clusterName),
                            ].join(", ")}
                          </div>
                        ) : (
                          <span className="text-sm text-slate-500">
                            {tr("p.monitor.acc_all")}
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>
                        {a.role === "admin" || a.can_ack ? (
                          <Badge tone="green">{tr("p.monitor.acc_yes")}</Badge>
                        ) : (
                          <Badge tone="slate">{tr("p.monitor.acc_no")}</Badge>
                        )}
                      </td>
                      <td className={`${tdClass} text-right`}>
                        {a.role !== "admin" && (
                          <Button
                            variant="secondary"
                            onClick={() => setEdit(a)}
                          >
                            {tr("p.monitor.acc_edit")}
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {edit && <AccessModal access={edit} onClose={() => setEdit(null)} />}
    </div>
  );
}

function AccessModal({
  access,
  onClose,
}: {
  access: MonUserAccess;
  onClose: () => void;
}) {
  const clusters = useClusters();
  const [tags, setTags] = useState(tagText(access));
  const [ids, setIds] = useState<string[]>(access.cluster_ids);
  const [canAck, setCanAck] = useState(access.can_ack);
  const save = useMonMutation(() =>
    monApi.putAccess(access.user_id, {
      host_tags: tags
        .split(/[\n,]/)
        .map((l) => l.trim())
        .filter(Boolean)
        .map((l) => {
          const i = l.indexOf("=");
          return i < 0
            ? { tag: l, value: "" }
            : { tag: l.slice(0, i).trim(), value: l.slice(i + 1).trim() };
        }),
      cluster_ids: ids,
      can_ack: canAck,
    }),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(undefined, {
      onSuccess: () => {
        toast(tr("p.monitor.acc_saved"), "success");
        onClose();
      },
      onError: (err: Error) => toast(err.message, "error"),
    });
  };
  const toggle = (id: string) =>
    setIds((cur) =>
      cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id],
    );
  return (
    <Modal
      title={tr("p.monitor.acc_modal", { name: access.username })}
      onClose={onClose}
    >
      <form onSubmit={submit} className="space-y-4">
        <Field
          label={tr("p.monitor.acc_tags")}
          htmlFor="acc-tags"
          hint={tr("p.monitor.acc_tags_hint")}
        >
          <Textarea
            id="acc-tags"
            rows={3}
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <fieldset className="space-y-1">
          <legend className="text-sm font-medium">
            {tr("p.monitor.acc_clusters")}
          </legend>
          {(clusters.data ?? []).map((c) => (
            <label key={c.id} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={ids.includes(c.id)}
                onChange={() => toggle(c.id)}
              />
              {c.name}
            </label>
          ))}
        </fieldset>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={canAck}
            onChange={(e) => setCanAck(e.target.checked)}
          />
          {tr("p.monitor.acc_can_ack")}
        </label>
        <p className="text-xs text-slate-500">
          {tr("p.monitor.acc_empty_hint")}
        </p>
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
