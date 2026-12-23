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
import { SenderTLSModal } from "@/components/monitor/SenderTLSModal";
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
import { copyText } from "@/lib/clipboard";
import { useIsAdmin } from "@/lib/inventory";
import { useNavUsage } from "@/lib/navUsage";
import {
  macrosToText,
  modeLabel,
  monAgentCommand,
  monApi,
  tagsToText,
  textToMacros,
  textToTags,
  useMonAgentKey,
  useMonHosts,
  useMonMutation,
  useMonProxies,
  useMonValues,
  type MonCheckResult,
  type MonDevice,
  type MonDeviceInput,
  type MonHost,
  type MonNewAgentKey,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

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
  const [agent, setAgent] = useState<{
    host: MonHost;
    fresh?: MonNewAgentKey;
  } | null>(null);
  const [sender, setSender] = useState<MonHost | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteHost(id));
  // Hosts no template applies to: ClusterForge checks nothing on them.
  const bare = (q.data ?? []).filter(
    (h) => h.enabled && h.templates.length === 0,
  );
  const linkDefaults = useMonMutation(async () => {
    const made = await monApi.linkDefaults();
    toast(
      made.length > 0
        ? tr("p.monitor.link_defaults_done", { n: made.length })
        : tr("p.monitor.link_defaults_none"),
      "success",
    );
  });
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
      {bare.length > 0 && (
        <Alert kind="info">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span>
              {bare.length === 1
                ? tr("p.monitor.untemplated_one", { name: bare[0].name })
                : tr("p.monitor.untemplated_many", {
                    n: bare.length,
                    names:
                      bare
                        .slice(0, 5)
                        .map((h) => h.name)
                        .join(", ") + (bare.length > 5 ? ", …" : ""),
                  })}{" "}
              {tr("p.monitor.untemplated_how")}
            </span>
            {admin && (
              <Button
                variant="secondary"
                disabled={linkDefaults.isPending}
                onClick={() =>
                  linkDefaults.mutate(undefined, {
                    onError: (err) => toast(err.message, "error"),
                  })
                }
              >
                {tr("p.monitor.link_defaults")}
              </Button>
            )}
          </div>
        </Alert>
      )}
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
                            <Button
                              variant="ghost"
                              onClick={() => setSender(h)}
                            >
                              {tr("p.monitor.sender_tls")}
                            </Button>
                            {h.kind === "device" && (
                              <Button
                                variant="ghost"
                                onClick={() => setAgent({ host: h })}
                              >
                                {tr("p.monitor.win_agent")}
                              </Button>
                            )}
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
      {edit === "new" && (
        <DeviceForm
          onClose={() => setEdit(null)}
          onAgentKey={(host, fresh) => {
            setEdit(null);
            setAgent({ host, fresh });
          }}
        />
      )}
      {agent && (
        <AgentKeyModal
          host={agent.host}
          fresh={agent.fresh}
          onClose={() => setAgent(null)}
        />
      )}
      {edit && edit !== "new" && (
        <HostForm host={edit} onClose={() => setEdit(null)} />
      )}
      {check && <CheckForm host={check} onClose={() => setCheck(null)} />}
      {values && <ValuesModal host={values} onClose={() => setValues(null)} />}
      {sender && (
        <SenderTLSModal host={sender} onClose={() => setSender(null)} />
      )}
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
  const [mode, setMode] = useState(
    host?.mode ?? (zabbixInUse ? "zabbix" : "cf"),
  );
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

type SnmpInput = NonNullable<MonDeviceInput["snmp"]>;

// DeviceForm adds a device without an agent in one step: name and address,
// and which checks to run (ping, a website, SNMP). The server links the
// shipped templates and sets the macros; thresholds are changed afterwards
// on the host.
function DeviceForm({
  onClose,
  onAgentKey,
}: {
  onClose: () => void;
  onAgentKey: (host: MonHost, key: MonNewAgentKey) => void;
}) {
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [ping, setPing] = useState(true);
  const [web, setWeb] = useState(false);
  const [url, setUrl] = useState("");
  const [statusOk, setStatusOk] = useState("");
  const [snmp, setSnmp] = useState(false);
  const [windows, setWindows] = useState(false);
  const [sn, setSn] = useState<SnmpInput>({ version: "2c", community: "" });
  const [tags, setTags] = useState("");
  const [proxy, setProxy] = useState("");
  const proxies = useMonProxies();
  const set = (p: Partial<SnmpInput>) => setSn((o) => ({ ...o, ...p }));
  const m = useMonMutation(() =>
    monApi.addDevice({
      name,
      address,
      proxy,
      tags: textToTags(tags),
      ping,
      web: web ? { url, status_ok: statusOk } : null,
      snmp: snmp ? sn : null,
      windows,
    }),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, {
      onSuccess: (r) => {
        const d = r as MonDevice;
        toast(
          tr("p.monitor.device_added", {
            name: d.host.name,
            templates: d.templates.join(", "),
          }),
          "success",
        );
        if (d.agent_key) {
          onAgentKey(d.host, d.agent_key);
          return;
        }
        onClose();
      },
    });
  };
  const v3 = sn.version === "3";
  const level = sn.seclevel ?? "authPriv";
  // Only a website: name and address may come from the URL.
  const webOnly = web && !ping && !snmp && !windows;
  // A Windows machine sends its values itself: the address is optional.
  const noAddress = webOnly || (windows && !ping && !snmp && !web);
  return (
    <Modal title={tr("p.monitor.add_device")} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.monitor.device_intro")}
        </p>
        <Field label={tr("p.monitor.name")} htmlFor="d-name">
          <Input
            id="d-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required={!webOnly}
            autoFocus
          />
        </Field>
        <Field
          label={tr("p.monitor.address")}
          htmlFor="d-addr"
          hint={
            webOnly
              ? tr("p.monitor.device_address_from_url")
              : tr("p.monitor.address_hint")
          }
        >
          <Input
            id="d-addr"
            value={address}
            onChange={(e) => setAddress(e.target.value)}
            required={!noAddress}
          />
        </Field>
        <fieldset className="space-y-3 rounded-md border border-slate-200 p-3 dark:border-slate-700">
          <legend className="px-1 text-sm font-medium">
            {tr("p.monitor.device_checks")}
          </legend>
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1"
              checked={ping}
              onChange={(e) => setPing(e.target.checked)}
            />
            <span>
              {tr("p.monitor.device_ping")}
              <span className="block text-xs text-slate-500">
                {tr("p.monitor.device_ping_hint")}
              </span>
            </span>
          </label>
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1"
              checked={web}
              onChange={(e) => setWeb(e.target.checked)}
            />
            <span>
              {tr("p.monitor.device_web")}
              <span className="block text-xs text-slate-500">
                {tr("p.monitor.device_web_hint")}
              </span>
            </span>
          </label>
          {web && (
            <div className="space-y-3 pl-6">
              <Field label={tr("p.monitor.device_url")} htmlFor="d-url">
                <Input
                  id="d-url"
                  type="url"
                  placeholder="https://example.com/"
                  value={url}
                  onChange={(e) => setUrl(e.target.value)}
                  required
                />
              </Field>
              <Field
                label={tr("p.monitor.device_status_ok")}
                htmlFor="d-status"
                hint={tr("p.monitor.device_status_ok_hint")}
              >
                <Input
                  id="d-status"
                  placeholder="200-399"
                  value={statusOk}
                  onChange={(e) => setStatusOk(e.target.value)}
                />
              </Field>
            </div>
          )}
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1"
              checked={snmp}
              onChange={(e) => setSnmp(e.target.checked)}
            />
            <span>
              {tr("p.monitor.device_snmp")}
              <span className="block text-xs text-slate-500">
                {tr("p.monitor.device_snmp_hint")}
              </span>
            </span>
          </label>
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1"
              checked={windows}
              onChange={(e) => setWindows(e.target.checked)}
            />
            <span>
              {tr("p.monitor.device_windows")}
              <span className="block text-xs text-slate-500">
                {tr("p.monitor.device_windows_hint")}
              </span>
            </span>
          </label>
          {snmp && (
            <div className="grid gap-3 pl-6 sm:grid-cols-2">
              <Field label={tr("p.monitor.snmp_version")} htmlFor="d-sv">
                <Select
                  id="d-sv"
                  value={sn.version ?? "2c"}
                  onChange={(e) =>
                    set({ version: e.target.value as SnmpInput["version"] })
                  }
                >
                  <option value="1">1</option>
                  <option value="2c">2c</option>
                  <option value="3">3</option>
                </Select>
              </Field>
              <Field label={tr("p.monitor.snmp_port")} htmlFor="d-sp">
                <Input
                  id="d-sp"
                  type="number"
                  min={1}
                  max={65535}
                  placeholder="161"
                  value={sn.port ?? ""}
                  onChange={(e) =>
                    set({
                      port: e.target.value ? Number(e.target.value) : undefined,
                    })
                  }
                />
              </Field>
              {!v3 && (
                <Field
                  label={tr("p.monitor.snmp_community")}
                  htmlFor="d-sc"
                  hint={tr("p.monitor.snmp_community_hint")}
                >
                  <Input
                    id="d-sc"
                    type="password"
                    autoComplete="off"
                    placeholder="public"
                    value={sn.community ?? ""}
                    onChange={(e) => set({ community: e.target.value })}
                  />
                </Field>
              )}
              {v3 && (
                <>
                  <Field label={tr("p.monitor.snmp_secname")} htmlFor="d-su">
                    <Input
                      id="d-su"
                      autoComplete="off"
                      value={sn.secname ?? ""}
                      onChange={(e) => set({ secname: e.target.value })}
                      required
                    />
                  </Field>
                  <Field label={tr("p.monitor.snmp_seclevel")} htmlFor="d-sl">
                    <Select
                      id="d-sl"
                      value={level}
                      onChange={(e) =>
                        set({
                          seclevel: e.target.value as SnmpInput["seclevel"],
                        })
                      }
                    >
                      <option value="noAuthNoPriv">noAuthNoPriv</option>
                      <option value="authNoPriv">authNoPriv</option>
                      <option value="authPriv">authPriv</option>
                    </Select>
                  </Field>
                  {level !== "noAuthNoPriv" && (
                    <>
                      <Field
                        label={tr("p.monitor.snmp_authproto")}
                        htmlFor="d-sa"
                      >
                        <Select
                          id="d-sa"
                          value={sn.authproto ?? ""}
                          onChange={(e) =>
                            set({
                              authproto: e.target
                                .value as SnmpInput["authproto"],
                            })
                          }
                          required
                        >
                          <option value="" />
                          {[
                            "MD5",
                            "SHA1",
                            "SHA224",
                            "SHA256",
                            "SHA384",
                            "SHA512",
                          ].map((x) => (
                            <option key={x} value={x}>
                              {x}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <Field
                        label={tr("p.monitor.snmp_authpass")}
                        htmlFor="d-sap"
                      >
                        <Input
                          id="d-sap"
                          type="password"
                          autoComplete="off"
                          value={sn.authpass ?? ""}
                          onChange={(e) => set({ authpass: e.target.value })}
                          required
                        />
                      </Field>
                    </>
                  )}
                  {level === "authPriv" && (
                    <>
                      <Field
                        label={tr("p.monitor.snmp_privproto")}
                        htmlFor="d-spp"
                      >
                        <Select
                          id="d-spp"
                          value={sn.privproto ?? ""}
                          onChange={(e) =>
                            set({
                              privproto: e.target
                                .value as SnmpInput["privproto"],
                            })
                          }
                          required
                        >
                          <option value="" />
                          {[
                            "DES",
                            "AES128",
                            "AES192",
                            "AES256",
                            "AES192C",
                            "AES256C",
                          ].map((x) => (
                            <option key={x} value={x}>
                              {x}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <Field
                        label={tr("p.monitor.snmp_privpass")}
                        htmlFor="d-spw"
                      >
                        <Input
                          id="d-spw"
                          type="password"
                          autoComplete="off"
                          value={sn.privpass ?? ""}
                          onChange={(e) => set({ privpass: e.target.value })}
                          required
                        />
                      </Field>
                    </>
                  )}
                </>
              )}
            </div>
          )}
        </fieldset>
        <Field
          label={tr("p.monitor.proxy")}
          htmlFor="d-proxy"
          hint={tr("p.monitor.proxy_hint")}
        >
          <Select
            id="d-proxy"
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
          htmlFor="d-tags"
          hint={tr("p.monitor.tags_hint")}
        >
          <Input
            id="d-tags"
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button
            type="submit"
            disabled={m.isPending || (!ping && !web && !snmp && !windows)}
          >
            {tr("p.monitor.add_device")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// AgentKeyModal shows the monitoring agent of a host without the
// ClusterForge agent (Windows): when it last reported, and the command that
// installs it with a new key. A key is shown only right after it is made.
function AgentKeyModal({
  host,
  fresh,
  onClose,
}: {
  host: MonHost;
  fresh?: MonNewAgentKey;
  onClose: () => void;
}) {
  const q = useMonAgentKey(host.id);
  const [made, setMade] = useState<MonNewAgentKey | undefined>(fresh);
  const create = useMonMutation(() => monApi.createAgentKey(host.id));
  const revoke = useMonMutation(() => monApi.deleteAgentKey(host.id));
  const k = q.data?.key ?? null;
  const cmd = made ? monAgentCommand() : "";
  return (
    <Modal
      title={tr("p.monitor.win_agent_title", { name: host.name })}
      onClose={onClose}
      wide
    >
      <div className="space-y-4">
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.monitor.win_agent_intro")}
        </p>
        {made && (
          <div className="space-y-2">
            <p className="text-sm font-medium">
              {tr("p.monitor.win_agent_install")}
            </p>
            <pre className="whitespace-pre-wrap break-all rounded-md bg-slate-100 p-3 text-xs dark:bg-slate-800">
              {cmd}
            </pre>
            <Button type="button" onClick={() => void copyText(cmd)}>
              {tr("p.monitor.win_agent_copy")}
            </Button>
            <p className="text-sm font-medium">
              {tr("p.monitor.win_agent_paste_key")}
            </p>
            <pre className="whitespace-pre-wrap break-all rounded-md bg-slate-100 p-3 text-xs dark:bg-slate-800">
              {made.key}
            </pre>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                onClick={() => void copyText(made.key)}
              >
                {tr("p.monitor.win_agent_copy_key")}
              </Button>
              <span className="text-xs text-slate-500">
                {tr("p.monitor.win_agent_once")}
              </span>
            </div>
          </div>
        )}
        <QueryState q={q}>
          {k ? (
            <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
              <dt className="text-slate-500">
                {tr("p.monitor.win_agent_key")}
              </dt>
              <dd className="font-mono">{k.hint}</dd>
              <dt className="text-slate-500">
                {tr("p.monitor.win_agent_seen")}
              </dt>
              <dd>
                {k.last_seen ? (
                  <>
                    {new Date(k.last_seen).toLocaleString(fmtLocale())}
                    {k.last_address && ` · ${k.last_address}`}
                  </>
                ) : (
                  <Badge tone="amber">{tr("p.monitor.win_agent_never")}</Badge>
                )}
              </dd>
              {k.hostname && (
                <>
                  <dt className="text-slate-500">
                    {tr("p.monitor.win_agent_machine")}
                  </dt>
                  <dd>
                    {k.hostname}
                    {k.os && ` · ${k.os}`}
                  </dd>
                </>
              )}
              {k.agent_version && (
                <>
                  <dt className="text-slate-500">
                    {tr("p.monitor.win_agent_version")}
                  </dt>
                  <dd>{k.agent_version}</dd>
                </>
              )}
            </dl>
          ) : (
            <p className="text-sm text-slate-500">
              {tr("p.monitor.win_agent_none")}
            </p>
          )}
        </QueryState>
        {(create.error || revoke.error) && (
          <Alert>{(create.error ?? revoke.error)?.message}</Alert>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          {k && (
            <Button
              type="button"
              variant="secondary"
              disabled={revoke.isPending}
              onClick={async () => {
                if (
                  !(await askConfirm(tr("p.monitor.win_agent_revoke_confirm"), {
                    danger: true,
                  }))
                )
                  return;
                revoke.mutate(undefined, {
                  onSuccess: () => setMade(undefined),
                });
              }}
            >
              {tr("p.monitor.win_agent_revoke")}
            </Button>
          )}
          <Button
            type="button"
            variant="secondary"
            disabled={create.isPending}
            onClick={async () => {
              if (
                k &&
                !(await askConfirm(tr("p.monitor.win_agent_new_confirm"), {
                  danger: true,
                }))
              )
                return;
              create.mutate(undefined, {
                onSuccess: (r) => setMade(r as MonNewAgentKey),
              });
            }}
          >
            {k ? tr("p.monitor.win_agent_new") : tr("p.monitor.win_agent_make")}
          </Button>
          <Button type="button" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
        </div>
      </div>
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
                      {v.not_applicable && (
                        <div className="font-sans text-xs text-slate-500">
                          {tr("p.monitor.not_applicable", {
                            why: v.not_applicable,
                          })}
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
