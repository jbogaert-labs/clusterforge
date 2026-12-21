"use client";

import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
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
import { useNavUsage } from "@/lib/navUsage";
import {
  macrosToText,
  modeLabel,
  monApi,
  tagsToText,
  textToMacros,
  textToTags,
  useMonHosts,
  useMonMutation,
  useMonProxies,
  useMonValues,
  type MonCheckResult,
  type MonHost,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin: the hosts. Every ClusterForge node is a host by
// itself; devices without an agent (switch, UPS, website) are added here.
// The mode says who alerts during the switch from Zabbix.

const modes = ["zabbix", "both", "cf"] as const;

export default function MonitorHostsPage() {
  const q = useMonHosts();
  const admin = useIsAdmin();
  const [edit, setEdit] = useState<MonHost | "new" | null>(null);
  const [check, setCheck] = useState<MonHost | null>(null);
  const [values, setValues] = useState<MonHost | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteHost(id));
  const setMode = useMonMutation((b: { h: MonHost; mode: string }) =>
    monApi.updateHost(b.h.id, {
      mode: b.mode as MonHost["mode"],
      macros: b.h.macros,
      tags: b.h.tags,
      enabled: b.h.enabled,
      name: b.h.name,
      address: b.h.address,
    }),
  );

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.hosts_title")}
        description={tr("p.monitor.hosts_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.add_device")}
            </Button>
          )
        }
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
                    <th className={thClass}>
                      {tr("p.monitor.templates_title")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.mode")}</th>
                    <th className={thClass}>{tr("p.monitor.proxy")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((h) => (
                    <tr key={h.id} className={h.enabled ? "" : "opacity-60"}>
                      <td className={tdClass}>
                        <span className="font-medium">{h.name}</span>{" "}
                        {h.kind === "device" && (
                          <Badge tone="blue">{tr("p.monitor.device")}</Badge>
                        )}
                        {!h.enabled && (
                          <span className="ml-1">
                            <Badge>{tr("p.monitor.disabled")}</Badge>
                          </span>
                        )}
                        {h.address && (
                          <div className="text-xs text-slate-500">
                            {h.address}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>{h.cluster_name || "—"}</td>
                      <td className={tdClass}>
                        {h.templates.length === 0 ? (
                          <span className="text-slate-500">
                            {tr("p.monitor.none")}
                          </span>
                        ) : (
                          h.templates.join(", ")
                        )}
                      </td>
                      <td className={tdClass}>
                        {admin ? (
                          <Select
                            aria-label={tr("p.monitor.mode")}
                            value={h.mode}
                            disabled={setMode.isPending}
                            onChange={(e) =>
                              setMode.mutate(
                                { h, mode: e.target.value },
                                {
                                  onError: (err) => toast(err.message, "error"),
                                },
                              )
                            }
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
                      <td className={tdClass}>
                        {h.proxy ? (
                          <>
                            {h.proxy}{" "}
                            {h.proxy_fixed && (
                              <Badge>{tr("p.monitor.proxy_fixed")}</Badge>
                            )}
                            {!h.proxy_fixed && h.proxy_network && (
                              <div
                                className="text-xs text-slate-500"
                                title={tr("p.monitor.proxy_network_hint")}
                              >
                                {tr("p.monitor.proxy_same_network", {
                                  net: h.proxy_network,
                                })}
                              </div>
                            )}
                          </>
                        ) : (
                          <span className="text-slate-500">
                            {h.mode === "zabbix"
                              ? tr("p.monitor.proxy_none_zabbix")
                              : tr("p.monitor.proxy_none")}
                          </span>
                        )}
                      </td>
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        <Button variant="ghost" onClick={() => setValues(h)}>
                          {tr("p.monitor.latest")}
                        </Button>
                        {admin && (
                          <>
                            <Button variant="ghost" onClick={() => setCheck(h)}>
                              {tr("p.monitor.check")}
                            </Button>
                            <Button variant="ghost" onClick={() => setEdit(h)}>
                              {tr("common.bewerken")}
                            </Button>
                            {h.kind === "device" && (
                              <Button
                                variant="ghost"
                                onClick={async () => {
                                  if (
                                    !(await askConfirm(
                                      tr("p.monitor.confirm_delete", {
                                        what: h.name,
                                      }),
                                      { danger: true },
                                    ))
                                  )
                                    return;
                                  del.mutate(h.id, {
                                    onError: (err) =>
                                      toast(err.message, "error"),
                                  });
                                }}
                              >
                                {tr("common.verwijderen")}
                              </Button>
                            )}
                          </>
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
      <p className="text-sm text-slate-500">{tr("p.monitor.mode_explain")}</p>
      {edit && (
        <HostForm
          host={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
      {check && <CheckForm host={check} onClose={() => setCheck(null)} />}
      {values && <ValuesModal host={values} onClose={() => setValues(null)} />}
    </div>
  );
}

function HostForm({
  host,
  onClose,
}: {
  host: MonHost | null;
  onClose: () => void;
}) {
  const device = !host || host.kind === "device";
  const [name, setName] = useState(host?.name ?? "");
  const [address, setAddress] = useState(host?.address ?? "");
  // A new host starts next to Zabbix only where Zabbix still does the
  // monitoring; otherwise ClusterForge monitors it on its own (same rule as
  // the server, Service.DefaultMode).
  const zabbixInUse = !!useNavUsage().data?.zabbix;
  const [mode, setMode] = useState(host?.mode ?? (zabbixInUse ? "zabbix" : "cf"));
  const [tags, setTags] = useState(tagsToText(host?.tags ?? []));
  const [macros, setMacros] = useState(macrosToText(host?.macros ?? []));
  const [enabled, setEnabled] = useState(host?.enabled ?? true);
  const [proxy, setProxy] = useState(host?.proxy_fixed ? host.proxy : "");
  const proxies = useMonProxies();
  const m = useMonMutation(() => {
    const b = {
      name,
      address,
      mode,
      tags: textToTags(tags),
      macros: textToMacros(macros),
      enabled,
      proxy,
    };
    return host ? monApi.updateHost(host.id, b) : monApi.createHost(b);
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal
      title={
        host
          ? tr("p.monitor.edit_host", { name: host.name })
          : tr("p.monitor.add_device")
      }
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        {device && (
          <>
            <Field label={tr("p.monitor.name")} htmlFor="h-name">
              <Input
                id="h-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
                autoFocus
              />
            </Field>
            <Field
              label={tr("p.monitor.address")}
              htmlFor="h-addr"
              hint={tr("p.monitor.address_hint")}
            >
              <Input
                id="h-addr"
                value={address}
                onChange={(e) => setAddress(e.target.value)}
                required
              />
            </Field>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {tr("p.monitor.snmp_hint")}
            </p>
          </>
        )}
        <Field label={tr("p.monitor.mode")} htmlFor="h-mode">
          <Select
            id="h-mode"
            value={mode}
            onChange={(e) => setMode(e.target.value as MonHost["mode"])}
          >
            {modes.map((x) => (
              <option key={x} value={x}>
                {modeLabel(x)}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.proxy")}
          htmlFor="h-proxy"
          hint={tr("p.monitor.proxy_hint")}
        >
          <Select
            id="h-proxy"
            value={proxy}
            onChange={(e) => setProxy(e.target.value)}
          >
            <option value="">{tr("p.monitor.proxy_auto")}</option>
            {(proxies.data ?? []).map((p) => (
              <option key={p.name} value={p.name}>
                {p.name}
                {p.alive ? "" : ` (${tr("p.monitor.proxy_dead")})`}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.tags")}
          htmlFor="h-tags"
          hint={tr("p.monitor.tags_hint")}
        >
          <Input
            id="h-tags"
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.macros")}
          htmlFor="h-macros"
          hint={tr("p.monitor.macros_hint")}
        >
          <Textarea
            id="h-macros"
            rows={3}
            value={macros}
            onChange={(e) => setMacros(e.target.value)}
          />
        </Field>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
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

// CheckForm reads one item key for a host now, through its proxy: to try a
// key before putting it in a template.
function CheckForm({ host, onClose }: { host: MonHost; onClose: () => void }) {
  const [key, setKey] = useState("icmpping");
  const [res, setRes] = useState<MonCheckResult | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    setRes(null);
    try {
      setRes(await monApi.checkHost(host.id, key));
    } catch (x) {
      setErr(x instanceof Error ? x.message : String(x));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={tr("p.monitor.check_title", { name: host.name })}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field
          label={tr("p.monitor.key")}
          htmlFor="c-key"
          hint={tr("p.monitor.check_hint")}
        >
          <Input
            id="c-key"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            required
            autoFocus
            className="font-mono"
          />
        </Field>
        {err && <Alert>{err}</Alert>}
        {res && (
          <div className="rounded border border-slate-200 p-3 text-sm dark:border-slate-700">
            {res.error ? (
              <div className="text-red-600 dark:text-red-400">{res.error}</div>
            ) : (
              <div>
                {tr("p.monitor.check_value")}:{" "}
                <span className="font-mono font-medium">{res.value}</span>
              </div>
            )}
            <div className="mt-1 text-xs text-slate-500">
              {tr("p.monitor.check_via", {
                proxy: res.proxy,
                ms: res.took_ms.toFixed(1),
              })}
            </div>
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button type="submit" disabled={busy}>
            {tr("p.monitor.check")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// ValuesModal shows the last value of every item of a host.
function ValuesModal({
  host,
  onClose,
}: {
  host: MonHost;
  onClose: () => void;
}) {
  const q = useMonValues(host.id);
  return (
    <Modal
      title={tr("p.monitor.latest_title", { name: host.name })}
      onClose={onClose}
    >
      <QueryState q={q}>
        {q.data && q.data.length === 0 ? (
          <Empty>{tr("p.monitor.no_values")}</Empty>
        ) : (
          <div className="max-h-[60vh] overflow-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.key")}</th>
                  <th className={thClass}>{tr("p.monitor.check_value")}</th>
                  <th className={thClass}>{tr("p.monitor.read_at")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(q.data ?? []).map((v) => (
                  <tr key={v.key}>
                    <td className={`${tdClass} font-mono text-xs`}>{v.key}</td>
                    <td className={`${tdClass} font-mono`}>
                      {v.value || "—"}
                      {v.error && (
                        <div className="text-xs text-red-600 dark:text-red-400">
                          {v.error}
                        </div>
                      )}
                    </td>
                    <td className={tdClass}>
                      {new Date(v.clock).toLocaleString()}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Modal>
  );
}
