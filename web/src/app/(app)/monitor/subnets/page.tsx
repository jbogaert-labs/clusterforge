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
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  monApi,
  tagsToText,
  textToTags,
  useMonMutation,
  useMonProxies,
  useMonSubnetDevices,
  useMonSubnets,
  type MonSubnetRule,
  type MonSubnetRun,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Monitoring: discovery per subnet. A rule scans an IPv4 network through a
// monitoring proxy (ping, TCP ports, SNMP) on an interval, keeps what
// answers and can add new addresses as hosts.

const commonPorts = "22,80,443,161,3389,5985,8006,9100";

function when(t: string | null | undefined): string {
  return t ? new Date(t).toLocaleString(fmtLocale()) : "—";
}

type SubnetSnmp = NonNullable<MonSubnetRule["snmp"]>;

const authProtos = ["MD5", "SHA1", "SHA224", "SHA256", "SHA384", "SHA512"];
const privProtos = ["DES", "AES128", "AES192", "AES256", "AES192C", "AES256C"];

// snmpBody sends only the fields of the chosen version.
function snmpBody(sn: SubnetSnmp): SubnetSnmp {
  if (sn.version !== "3") {
    return { version: sn.version ?? "2c", community: sn.community || "public" };
  }
  const level = sn.seclevel ?? "authPriv";
  return {
    version: "3",
    secname: sn.secname,
    seclevel: level,
    ...(level !== "noAuthNoPriv"
      ? { authproto: sn.authproto, authpass: sn.authpass }
      : {}),
    ...(level === "authPriv"
      ? { privproto: sn.privproto, privpass: sn.privpass }
      : {}),
  };
}

export default function MonitorSubnetsPage() {
  const admin = useIsAdmin();
  const q = useMonSubnets();
  const [edit, setEdit] = useState<MonSubnetRule | "new" | null>(null);
  const [open, setOpen] = useState<MonSubnetRule | null>(null);
  const [running, setRunning] = useState<string | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteSubnet(id));
  const run = useMonMutation((id: string) => monApi.runSubnet(id));
  const runNow = (r: MonSubnetRule) => {
    setRunning(r.id);
    run.mutate(r.id, {
      onSuccess: (x) => {
        const res = x as MonSubnetRun;
        if (res.error) {
          toast(res.error, "error");
          return;
        }
        toast(
          tr("p.monitor.subnet_ran", {
            found: res.found,
            new: res.new,
            gone: res.gone,
            added: res.added,
          }),
          "success",
        );
      },
      onError: (e) => toast(e.message, "error"),
      onSettled: () => setRunning(null),
    });
  };
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.subnets_title")}
        description={tr("p.monitor.subnets_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.subnet_add")}
            </Button>
          )
        }
      />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.subnets_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.name")}</th>
                    <th className={thClass}>{tr("p.monitor.subnet_cidr")}</th>
                    <th className={thClass}>{tr("p.monitor.subnet_checks")}</th>
                    <th className={thClass}>{tr("p.monitor.subnet_found")}</th>
                    <th className={thClass}>{tr("p.monitor.subnet_last")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((r) => (
                    <tr key={r.id} className={r.enabled ? "" : "opacity-60"}>
                      <td className={tdClass}>
                        <span className="font-medium">{r.name}</span>{" "}
                        {r.add_hosts && (
                          <Badge tone="blue">
                            {tr("p.monitor.subnet_auto_add")}
                          </Badge>
                        )}
                        {!r.enabled && (
                          <span className="ml-1">
                            <Badge>{tr("p.monitor.disabled")}</Badge>
                          </span>
                        )}
                      </td>
                      <td className={`${tdClass} font-mono text-xs`}>
                        {r.cidr}
                        <div className="font-sans text-slate-500">
                          {tr("p.monitor.subnet_every", {
                            n: r.interval_minutes,
                          })}
                        </div>
                      </td>
                      <td className={tdClass}>
                        ping
                        {r.ports.length > 0 && `, TCP ${r.ports.join(", ")}`}
                        {r.snmp && `, SNMP v${r.snmp.version ?? "2c"}`}
                      </td>
                      <td className={tdClass}>
                        {tr("p.monitor.subnet_found_n", {
                          up: r.up,
                          all: r.found,
                        })}
                      </td>
                      <td className={tdClass}>
                        {when(r.last_run_at)}
                        {r.last_proxy && (
                          <div className="text-xs text-slate-500">
                            {tr("p.monitor.subnet_via", {
                              proxy: r.last_proxy,
                              s: (r.last_took_ms / 1000).toFixed(1),
                            })}
                          </div>
                        )}
                        {r.last_error && (
                          <div className="text-xs text-red-600">
                            {r.last_error}
                          </div>
                        )}
                      </td>
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        <Button variant="ghost" onClick={() => setOpen(r)}>
                          {tr("p.monitor.subnet_devices")}
                        </Button>
                        {admin && (
                          <>
                            <Button
                              variant="ghost"
                              disabled={running !== null}
                              onClick={() => runNow(r)}
                            >
                              {running === r.id
                                ? tr("p.monitor.subnet_scanning")
                                : tr("p.monitor.subnet_scan")}
                            </Button>
                            <Button variant="ghost" onClick={() => setEdit(r)}>
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (
                                  !(await askConfirm(
                                    tr("p.monitor.subnet_delete_confirm", {
                                      name: r.name,
                                    }),
                                    { danger: true },
                                  ))
                                )
                                  return;
                                del.mutate(r.id, {
                                  onError: (e) => toast(e.message, "error"),
                                });
                              }}
                            >
                              {tr("common.verwijderen")}
                            </Button>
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
      <p className="text-sm text-slate-500">{tr("p.monitor.subnets_how")}</p>
      {edit && (
        <RuleForm
          rule={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
      {open && (
        <DevicesModal rule={open} admin={admin} onClose={() => setOpen(null)} />
      )}
    </div>
  );
}

function RuleForm({
  rule,
  onClose,
}: {
  rule: MonSubnetRule | null;
  onClose: () => void;
}) {
  const proxies = useMonProxies();
  const [name, setName] = useState(rule?.name ?? "");
  const [cidr, setCidr] = useState(rule?.cidr ?? "");
  const [exclude, setExclude] = useState((rule?.exclude ?? []).join(", "));
  const [proxy, setProxy] = useState(rule?.proxy ?? "");
  const [interval, setInterval] = useState(
    String(rule?.interval_minutes ?? 60),
  );
  const [ports, setPorts] = useState(rule ? rule.ports.join(",") : commonPorts);
  const [snmp, setSnmp] = useState(!!rule?.snmp);
  const [sn, setSn] = useState<SubnetSnmp>(
    rule?.snmp ?? { version: "2c", community: "" },
  );
  const setS = (p: Partial<SubnetSnmp>) => setSn((o) => ({ ...o, ...p }));
  const v3 = sn.version === "3";
  const level = sn.seclevel ?? "authPriv";
  const [addHosts, setAddHosts] = useState(rule?.add_hosts ?? false);
  const [tags, setTags] = useState(tagsToText(rule?.tags ?? []));
  const [disable, setDisable] = useState(String(rule?.disable_after_days ?? 0));
  const [enabled, setEnabled] = useState(rule?.enabled ?? true);
  const m = useMonMutation(() => {
    const body = {
      name,
      cidr,
      exclude: exclude
        .split(/[\s,]+/)
        .map((x) => x.trim())
        .filter(Boolean),
      proxy,
      interval_minutes: Number(interval) || 60,
      ports: ports
        .split(/[\s,]+/)
        .map((x) => Number(x))
        .filter((x) => Number.isInteger(x) && x > 0),
      snmp: snmp ? snmpBody(sn) : null,
      add_hosts: addHosts,
      tags: textToTags(tags),
      disable_after_days: Number(disable) || 0,
      enabled,
    };
    return rule
      ? monApi.updateSubnet(rule.id, body)
      : monApi.createSubnet(body);
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal
      title={
        rule
          ? tr("p.monitor.subnet_edit", { name: rule.name })
          : tr("p.monitor.subnet_add")
      }
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.name")} htmlFor="sn-name">
          <Input
            id="sn-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
            autoFocus
          />
        </Field>
        <Field
          label={tr("p.monitor.subnet_cidr")}
          htmlFor="sn-cidr"
          hint={tr("p.monitor.subnet_cidr_hint")}
        >
          <Input
            id="sn-cidr"
            placeholder="192.0.2.0/24"
            value={cidr}
            onChange={(e) => setCidr(e.target.value)}
            required
          />
        </Field>
        <Field
          label={tr("p.monitor.subnet_exclude")}
          htmlFor="sn-ex"
          hint={tr("p.monitor.subnet_exclude_hint")}
        >
          <Input
            id="sn-ex"
            placeholder="192.0.2.1, 192.0.2.240/28"
            value={exclude}
            onChange={(e) => setExclude(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.subnet_ports")}
          htmlFor="sn-ports"
          hint={tr("p.monitor.subnet_ports_hint")}
        >
          <Input
            id="sn-ports"
            value={ports}
            onChange={(e) => setPorts(e.target.value)}
          />
        </Field>
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            checked={snmp}
            onChange={(e) => setSnmp(e.target.checked)}
          />
          <span>
            {tr("p.monitor.subnet_snmp")}
            <span className="block text-xs text-slate-500">
              {tr("p.monitor.subnet_snmp_hint")}
            </span>
          </span>
        </label>
        {snmp && (
          <div className="space-y-3 pl-6">
            {!v3 && (
              <Alert kind="info">
                {tr("p.monitor.subnet_snmp_v2_warning")}
              </Alert>
            )}
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={tr("p.monitor.snmp_version")} htmlFor="sn-v">
                <Select
                  id="sn-v"
                  value={sn.version ?? "2c"}
                  onChange={(e) =>
                    setS({ version: e.target.value as SubnetSnmp["version"] })
                  }
                >
                  <option value="3">{tr("p.monitor.subnet_snmp_v3")}</option>
                  <option value="2c">2c</option>
                  <option value="1">1</option>
                </Select>
              </Field>
              {!v3 && (
                <Field label={tr("p.monitor.snmp_community")} htmlFor="sn-c">
                  <Input
                    id="sn-c"
                    type="password"
                    autoComplete="off"
                    placeholder="public"
                    value={sn.community ?? ""}
                    onChange={(e) => setS({ community: e.target.value })}
                  />
                </Field>
              )}
              {v3 && (
                <>
                  <Field label={tr("p.monitor.snmp_secname")} htmlFor="sn-su">
                    <Input
                      id="sn-su"
                      autoComplete="off"
                      value={sn.secname ?? ""}
                      onChange={(e) => setS({ secname: e.target.value })}
                      required
                    />
                  </Field>
                  <Field label={tr("p.monitor.snmp_seclevel")} htmlFor="sn-sl">
                    <Select
                      id="sn-sl"
                      value={level}
                      onChange={(e) =>
                        setS({
                          seclevel: e.target.value as SubnetSnmp["seclevel"],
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
                        htmlFor="sn-sa"
                      >
                        <Select
                          id="sn-sa"
                          value={sn.authproto ?? ""}
                          onChange={(e) => setS({ authproto: e.target.value })}
                          required
                        >
                          <option value="" />
                          {authProtos.map((x) => (
                            <option key={x} value={x}>
                              {x}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <Field
                        label={tr("p.monitor.snmp_authpass")}
                        htmlFor="sn-sap"
                      >
                        <Input
                          id="sn-sap"
                          type="password"
                          autoComplete="off"
                          value={sn.authpass ?? ""}
                          onChange={(e) => setS({ authpass: e.target.value })}
                          required
                        />
                      </Field>
                    </>
                  )}
                  {level === "authPriv" && (
                    <>
                      <Field
                        label={tr("p.monitor.snmp_privproto")}
                        htmlFor="sn-spp"
                      >
                        <Select
                          id="sn-spp"
                          value={sn.privproto ?? ""}
                          onChange={(e) => setS({ privproto: e.target.value })}
                          required
                        >
                          <option value="" />
                          {privProtos.map((x) => (
                            <option key={x} value={x}>
                              {x}
                            </option>
                          ))}
                        </Select>
                      </Field>
                      <Field
                        label={tr("p.monitor.snmp_privpass")}
                        htmlFor="sn-spw"
                      >
                        <Input
                          id="sn-spw"
                          type="password"
                          autoComplete="off"
                          value={sn.privpass ?? ""}
                          onChange={(e) => setS({ privpass: e.target.value })}
                          required
                        />
                      </Field>
                    </>
                  )}
                </>
              )}
            </div>
          </div>
        )}
        <div className="grid grid-cols-2 gap-3">
          <Field label={tr("p.monitor.subnet_interval")} htmlFor="sn-int">
            <Input
              id="sn-int"
              type="number"
              min={5}
              max={10080}
              value={interval}
              onChange={(e) => setInterval(e.target.value)}
            />
          </Field>
          <Field
            label={tr("p.monitor.proxy")}
            htmlFor="sn-proxy"
            hint={tr("p.monitor.subnet_proxy_hint")}
          >
            <Select
              id="sn-proxy"
              value={proxy}
              onChange={(e) => setProxy(e.target.value)}
            >
              <option value="">{tr("p.monitor.proxy_auto")}</option>
              {(proxies.data ?? []).map((p) => (
                <option key={p.name} value={p.name}>
                  {p.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            checked={addHosts}
            onChange={(e) => setAddHosts(e.target.checked)}
          />
          <span>
            {tr("p.monitor.subnet_add_hosts")}
            <span className="block text-xs text-slate-500">
              {tr("p.monitor.subnet_add_hosts_hint")}
            </span>
          </span>
        </label>
        {addHosts && (
          <div className="grid grid-cols-2 gap-3 pl-6">
            <Field
              label={tr("p.monitor.tags")}
              htmlFor="sn-tags"
              hint={tr("p.monitor.tags_hint")}
            >
              <Input
                id="sn-tags"
                value={tags}
                onChange={(e) => setTags(e.target.value)}
              />
            </Field>
            <Field
              label={tr("p.monitor.subnet_disable_after")}
              htmlFor="sn-dis"
              hint={tr("p.monitor.subnet_disable_after_hint")}
            >
              <Input
                id="sn-dis"
                type="number"
                min={0}
                max={365}
                value={disable}
                onChange={(e) => setDisable(e.target.value)}
              />
            </Field>
          </div>
        )}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          {tr("p.monitor.subnet_enabled")}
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

function DevicesModal({
  rule,
  admin,
  onClose,
}: {
  rule: MonSubnetRule;
  admin: boolean;
  onClose: () => void;
}) {
  const q = useMonSubnetDevices(rule.id);
  const add = useMonMutation((id: string) => monApi.addSubnetDevice(id));
  return (
    <Modal
      title={tr("p.monitor.subnet_devices_title", {
        name: rule.name,
        cidr: rule.cidr,
      })}
      onClose={onClose}
      wide
    >
      <QueryState q={q}>
        {q.data && q.data.length === 0 ? (
          <Empty>{tr("p.monitor.subnet_devices_none")}</Empty>
        ) : (
          <div className="max-h-[70vh] overflow-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.address")}</th>
                  <th className={thClass}>{tr("p.monitor.subnet_answers")}</th>
                  <th className={thClass}>SNMP</th>
                  <th className={thClass}>{tr("p.monitor.subnet_seen")}</th>
                  <th className={thClass}>{tr("p.monitor.host")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(q.data ?? []).map((d) => (
                  <tr key={d.id} className={d.up ? "" : "opacity-60"}>
                    <td className={tdClass}>
                      <span className="font-mono">{d.ip}</span>{" "}
                      {!d.up && (
                        <Badge tone="amber">
                          {tr("p.monitor.subnet_gone")}
                        </Badge>
                      )}
                      {d.dns && (
                        <div className="text-xs text-slate-500">{d.dns}</div>
                      )}
                    </td>
                    <td className={tdClass}>
                      {[d.icmp ? "ping" : "", ...d.ports.map((p) => `tcp/${p}`)]
                        .filter(Boolean)
                        .join(", ") || "—"}
                    </td>
                    <td className={tdClass}>
                      {d.snmp_name || d.snmp_descr ? (
                        <>
                          {d.snmp_name}
                          {d.snmp_descr && (
                            <div
                              className="max-w-xs truncate text-xs text-slate-500"
                              title={d.snmp_descr}
                            >
                              {d.snmp_descr}
                            </div>
                          )}
                        </>
                      ) : (
                        "—"
                      )}
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      {tr("p.monitor.subnet_first", { t: when(d.first_seen) })}
                      <div className="text-slate-500">
                        {tr("p.monitor.subnet_lastseen", {
                          t: when(d.last_seen),
                        })}
                      </div>
                    </td>
                    <td className={tdClass}>
                      {d.host_id ? (
                        d.host_name
                      ) : admin ? (
                        <Button
                          variant="ghost"
                          disabled={add.isPending}
                          onClick={() =>
                            add.mutate(d.id, {
                              onError: (e) => toast(e.message, "error"),
                            })
                          }
                        >
                          {tr("p.monitor.subnet_add_host")}
                        </Button>
                      ) : (
                        "—"
                      )}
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
