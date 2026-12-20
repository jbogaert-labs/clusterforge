"use client";

import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { modeLabel, monApi, tagsToText, textToTags, useMonHosts, useMonMutation, type MonHost } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin: the hosts. Every ClusterForge node is a host by
// itself; devices without an agent (switch, UPS, website) are added here.
// The mode says who alerts during the switch from Zabbix.

const modes = ["zabbix", "both", "cf"] as const;

export default function MonitorHostsPage() {
  const q = useMonHosts();
  const admin = useIsAdmin();
  const [edit, setEdit] = useState<MonHost | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteHost(id));
  const setMode = useMonMutation((b: { h: MonHost; mode: string }) =>
    monApi.updateHost(b.h.id, { mode: b.mode as MonHost["mode"], macros: b.h.macros, tags: b.h.tags, enabled: b.h.enabled, name: b.h.name, address: b.h.address }),
  );

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.hosts_title")}
        description={tr("p.monitor.hosts_desc")}
        actions={admin && <Button onClick={() => setEdit("new")}>{tr("p.monitor.add_device")}</Button>}
      />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_hosts")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.host")}</th>
                    <th className={thClass}>{tr("p.monitor.cluster")}</th>
                    <th className={thClass}>{tr("p.monitor.templates_title")}</th>
                    <th className={thClass}>{tr("p.monitor.mode")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((h) => (
                    <tr key={h.id} className={h.enabled ? "" : "opacity-60"}>
                      <td className={tdClass}>
                        <span className="font-medium">{h.name}</span>{" "}
                        {h.kind === "device" && <Badge tone="blue">{tr("p.monitor.device")}</Badge>}
                        {!h.enabled && (
                          <span className="ml-1">
                            <Badge>{tr("p.monitor.disabled")}</Badge>
                          </span>
                        )}
                        {h.address && <div className="text-xs text-slate-500">{h.address}</div>}
                      </td>
                      <td className={tdClass}>{h.cluster_name || "—"}</td>
                      <td className={tdClass}>
                        {h.templates.length === 0 ? <span className="text-slate-500">{tr("p.monitor.none")}</span> : h.templates.join(", ")}
                      </td>
                      <td className={tdClass}>
                        {admin ? (
                          <Select
                            aria-label={tr("p.monitor.mode")}
                            value={h.mode}
                            disabled={setMode.isPending}
                            onChange={(e) => setMode.mutate({ h, mode: e.target.value }, { onError: (err) => toast(err.message, "error") })}
                          >
                            {modes.map((m) => (
                              <option key={m} value={m}>
                                {modeLabel(m)}
                              </option>
                            ))}
                          </Select>
                        ) : (
                          modeLabel(h.mode)
                        )}
                      </td>
                      {admin && (
                        <td className={`${tdClass} whitespace-nowrap text-right`}>
                          <Button variant="ghost" onClick={() => setEdit(h)}>
                            {tr("common.bewerken")}
                          </Button>
                          {h.kind === "device" && (
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (!(await askConfirm(tr("p.monitor.confirm_delete", { what: h.name }), { danger: true }))) return;
                                del.mutate(h.id, { onError: (err) => toast(err.message, "error") });
                              }}
                            >
                              {tr("common.verwijderen")}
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
      <p className="text-sm text-slate-500">{tr("p.monitor.mode_explain")}</p>
      {edit && <HostForm host={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
    </div>
  );
}

function HostForm({ host, onClose }: { host: MonHost | null; onClose: () => void }) {
  const device = !host || host.kind === "device";
  const [name, setName] = useState(host?.name ?? "");
  const [address, setAddress] = useState(host?.address ?? "");
  const [mode, setMode] = useState(host?.mode ?? "zabbix");
  const [tags, setTags] = useState(tagsToText(host?.tags ?? []));
  const [enabled, setEnabled] = useState(host?.enabled ?? true);
  const m = useMonMutation(() => {
    const b = { name, address, mode, tags: textToTags(tags), macros: host?.macros ?? [], enabled };
    return host ? monApi.updateHost(host.id, b) : monApi.createHost(b);
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal title={host ? tr("p.monitor.edit_host", { name: host.name }) : tr("p.monitor.add_device")} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        {device && (
          <>
            <Field label={tr("p.monitor.name")} htmlFor="h-name">
              <Input id="h-name" value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
            </Field>
            <Field label={tr("p.monitor.address")} htmlFor="h-addr" hint={tr("p.monitor.address_hint")}>
              <Input id="h-addr" value={address} onChange={(e) => setAddress(e.target.value)} required />
            </Field>
          </>
        )}
        <Field label={tr("p.monitor.mode")} htmlFor="h-mode">
          <Select id="h-mode" value={mode} onChange={(e) => setMode(e.target.value as MonHost["mode"])}>
            {modes.map((x) => (
              <option key={x} value={x}>
                {modeLabel(x)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.tags")} htmlFor="h-tags" hint={tr("p.monitor.tags_hint")}>
          <Input id="h-tags" value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          {tr("p.monitor.enabled")}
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
