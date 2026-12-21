"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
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
  type MonNetDevice,
  type MonNetDeviceInput,
  monApi,
  useMonMutation,
  useMonNetwork,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Network discovery (step 11 of the monitoring plan): every device the
// OPNsense firewalls see, per network. Unknown devices are on top; marking
// them known closes the trigger "unknown device".

export default function MonitorNetworkPage() {
  const q = useMonNetwork();
  const admin = useIsAdmin();
  const [show, setShow] = useState<"all" | "unknown" | "online">("all");
  const [text, setText] = useState("");
  const [net, setNet] = useState("");
  const scan = useMonMutation(() => monApi.scanNetwork());
  const accept = useMonMutation((fw: string) => monApi.acceptNetwork(fw));
  const save = useMonMutation((a: { id: string; b: MonNetDeviceInput }) =>
    monApi.updateNetDevice(a.id, a.b),
  );
  const del = useMonMutation((id: string) => monApi.deleteNetDevice(id));
  const v = q.data;
  const nets = [
    ...new Set((v?.devices ?? []).map((d) => d.cidr).filter(Boolean)),
  ].sort();
  const needle = text.trim().toLowerCase();
  const rows = (v?.devices ?? []).filter(
    (d) =>
      (show === "all" ||
        (show === "unknown" && !d.known) ||
        (show === "online" && d.online)) &&
      (!net || d.cidr === net) &&
      (!needle ||
        [d.mac, d.ip, d.vendor, d.hostname, d.name, d.interface, d.node_name]
          .join(" ")
          .toLowerCase()
          .includes(needle)),
  );
  const unknown = (v?.devices ?? []).filter((d) => !d.known).length;
  const onErr = (err: Error) => toast(err.message, "error");
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.net_title")}
        description={tr("p.monitor.net_desc")}
        actions={
          admin && (
            <div className="flex gap-2">
              {unknown > 0 && (
                <Button
                  variant="secondary"
                  disabled={accept.isPending}
                  onClick={async () => {
                    if (
                      !(await askConfirm(
                        tr("p.monitor.net_confirm_accept", { n: unknown }),
                      ))
                    )
                      return;
                    accept.mutate("", {
                      onSuccess: () => toast(tr("p.monitor.net_accepted")),
                      onError: onErr,
                    });
                  }}
                >
                  {tr("p.monitor.net_accept_all")}
                </Button>
              )}
              <Button
                disabled={scan.isPending}
                onClick={() =>
                  scan.mutate(undefined, {
                    onSuccess: (r) => {
                      const res = r as {
                        devices: number;
                        new: number;
                        errors: string[];
                      };
                      toast(
                        tr("p.monitor.net_scanned", {
                          n: res.devices,
                          new: res.new,
                        }),
                        res.errors.length ? "error" : "success",
                      );
                    },
                    onError: onErr,
                  })
                }
              >
                {scan.isPending
                  ? tr("p.monitor.net_scanning")
                  : tr("p.monitor.net_scan_now")}
              </Button>
            </div>
          )
        }
      />
      <QueryState q={q}>
        {v && (
          <>
            {v.scans.length === 0 && (
              <Alert kind="info">{tr("p.monitor.net_no_scan")}</Alert>
            )}
            {v.settings.sweep.length > 0 && (
              <Card>
                <h2 className="mb-2 font-semibold">
                  {tr("p.monitor.net_sweeps_title")}
                </h2>
                {v.sweeps.length === 0 ? (
                  <p className="text-sm text-slate-500">
                    {tr("p.monitor.net_sweeps_none")}
                  </p>
                ) : (
                  <ul className="space-y-1 text-sm">
                    {v.sweeps.map((sw) => (
                      <li key={sw.cidr}>
                        <span className="font-mono">{sw.cidr}</span>{" "}
                        {sw.error ? (
                          <Badge tone="red">{sw.error}</Badge>
                        ) : (
                          <Badge tone={sw.alive > 0 ? "green" : "amber"}>
                            {tr("p.monitor.net_sweep_alive", { n: sw.alive })}
                          </Badge>
                        )}{" "}
                        <span
                          className="text-xs text-slate-500"
                          title={sw.addresses.join(", ")}
                        >
                          {tr("p.monitor.net_sweep_when", {
                            at: new Date(sw.at).toLocaleString(),
                            proxy: sw.proxy || "—",
                          })}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </Card>
            )}
            {v.scans.map((s) => (
              <div key={s.firewall} className="space-y-2">
                {s.error && (
                  <Alert>
                    {s.firewall}: {s.error}
                  </Alert>
                )}
                {s.conflicts.length > 0 && (
                  <Alert>
                    {tr("p.monitor.net_conflicts", { fw: s.firewall })}{" "}
                    {s.conflicts
                      .map((c) => `${c.ip} (${c.macs.join(", ")})`)
                      .join("; ")}
                  </Alert>
                )}
              </div>
            ))}
            <Card>
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label={tr("p.monitor.net_show")} htmlFor="nd-show">
                  <Select
                    id="nd-show"
                    value={show}
                    onChange={(e) => setShow(e.target.value as typeof show)}
                  >
                    <option value="all">{tr("p.monitor.net_show_all")}</option>
                    <option value="unknown">
                      {tr("p.monitor.net_show_unknown", { n: unknown })}
                    </option>
                    <option value="online">
                      {tr("p.monitor.net_show_online")}
                    </option>
                  </Select>
                </Field>
                <Field label={tr("p.monitor.net_network")} htmlFor="nd-net">
                  <Select
                    id="nd-net"
                    value={net}
                    onChange={(e) => setNet(e.target.value)}
                  >
                    <option value="">{tr("p.monitor.net_all_networks")}</option>
                    {nets.map((n) => (
                      <option key={n} value={n}>
                        {n}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label={tr("p.monitor.net_search")} htmlFor="nd-text">
                  <Input
                    id="nd-text"
                    value={text}
                    placeholder="aa:bb / 192.0.2 / Ubiquiti"
                    onChange={(e) => setText(e.target.value)}
                  />
                </Field>
              </div>
            </Card>
            <Card>
              {rows.length === 0 ? (
                <Empty>{tr("p.monitor.net_none")}</Empty>
              ) : (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.monitor.net_device")}</th>
                        <th className={thClass}>{tr("p.monitor.net_address")}</th>
                        <th className={thClass}>{tr("p.monitor.net_network")}</th>
                        <th className={thClass}>{tr("p.monitor.net_seen")}</th>
                        <th className={thClass}>{tr("p.monitor.status")}</th>
                        {admin && <th className={thClass} />}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {rows.map((d) => (
                        <DeviceRow
                          key={d.id}
                          d={d}
                          admin={admin}
                          onSave={(b) =>
                            save.mutate({ id: d.id, b }, { onError: onErr })
                          }
                          onDelete={async () => {
                            if (
                              !(await askConfirm(
                                tr("p.monitor.net_confirm_forget", {
                                  mac: d.mac,
                                }),
                                { danger: true },
                              ))
                            )
                              return;
                            del.mutate(d.id, { onError: onErr });
                          }}
                        />
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Card>
            <SweepCard
              admin={admin}
              sweep={v.settings.sweep}
              nets={v.scans.flatMap((s) => s.nets)}
            />
          </>
        )}
      </QueryState>
    </div>
  );
}

function DeviceRow({
  d,
  admin,
  onSave,
  onDelete,
}: {
  d: MonNetDevice;
  admin: boolean;
  onSave: (b: MonNetDeviceInput) => void;
  onDelete: () => void;
}) {
  const [name, setName] = useState(d.name);
  return (
    <tr>
      <td className={tdClass}>
        {admin ? (
          <Input
            aria-label={tr("p.monitor.net_name")}
            className="h-8 w-44 text-sm"
            value={name}
            placeholder={d.hostname || d.vendor || tr("p.monitor.net_name")}
            onChange={(e) => setName(e.target.value)}
            onBlur={() => name !== d.name && onSave({ name })}
          />
        ) : (
          <span className="font-medium">{d.name || d.hostname || "—"}</span>
        )}
        <div className="mt-1 text-xs text-slate-500">
          {[d.hostname, d.vendor].filter(Boolean).join(" · ")}
          {d.node_name && (
            <span className="ml-1">
              <Badge tone="blue">{d.node_name}</Badge>
            </span>
          )}
        </div>
      </td>
      <td className={`${tdClass} font-mono text-xs`}>
        <div>{d.ip || "—"}</div>
        <div className="text-slate-500">{d.mac}</div>
      </td>
      <td className={`${tdClass} text-xs`}>
        <div className="font-mono">{d.cidr || d.interface}</div>
        <div className="text-slate-500">
          {d.vlan != null ? `VLAN ${d.vlan} · ` : ""}
          {d.interface} · {d.firewall}
        </div>
      </td>
      <td className={`${tdClass} text-xs`}>
        <div>
          {tr("p.monitor.net_first")} {new Date(d.first_seen).toLocaleString()}
        </div>
        <div className="text-slate-500">
          {tr("p.monitor.net_last")} {new Date(d.last_seen).toLocaleString()}
        </div>
      </td>
      <td className={tdClass}>
        <div className="flex flex-wrap gap-1">
          {d.known ? (
            <Badge tone="green">{tr("p.monitor.net_known")}</Badge>
          ) : d.moved ? (
            <Badge tone="red">{tr("p.monitor.net_moved")}</Badge>
          ) : (
            <Badge tone="amber">{tr("p.monitor.net_unknown")}</Badge>
          )}
          {d.online ? (
            <Badge tone="slate">{tr("p.monitor.net_online")}</Badge>
          ) : null}
        </div>
      </td>
      {admin && (
        <td className={`${tdClass} whitespace-nowrap text-right`}>
          <Button
            variant="ghost"
            onClick={() => onSave({ known: !d.known })}
          >
            {d.known ? tr("p.monitor.net_mark_unknown") : tr("p.monitor.net_mark_known")}
          </Button>
          <Button variant="ghost" onClick={onDelete}>
            {tr("p.monitor.forget")}
          </Button>
        </td>
      )}
    </tr>
  );
}

// SweepCard chooses the networks a proxy pings before each scan.
function SweepCard({
  admin,
  sweep,
  nets,
}: {
  admin: boolean;
  sweep: string[];
  nets: { interface: string; descr?: string; vlan?: number; cidr: string }[];
}) {
  const [chosen, setChosen] = useState<string[] | null>(null);
  const cur = chosen ?? sweep;
  const save = useMonMutation((s: string[]) => monApi.saveNetSettings(s));
  const v4 = nets.filter((n) => n.cidr.includes(".") && Number(n.cidr.split("/")[1]) >= 22);
  return (
    <Card title={tr("p.monitor.net_sweep_title")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">
        {tr("p.monitor.net_sweep_desc")}
      </p>
      {v4.length === 0 ? (
        <Empty>{tr("p.monitor.net_sweep_none")}</Empty>
      ) : (
        <ul className="grid gap-1 text-sm sm:grid-cols-2">
          {v4.map((n) => (
            <li key={n.cidr}>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  disabled={!admin}
                  checked={cur.includes(n.cidr)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked
                        ? [...cur, n.cidr]
                        : cur.filter((c) => c !== n.cidr),
                    )
                  }
                />
                <span className="font-mono">{n.cidr}</span>
                <span className="text-xs text-slate-500">
                  {n.descr || n.interface}
                  {n.vlan != null ? ` · VLAN ${n.vlan}` : ""}
                </span>
              </label>
            </li>
          ))}
        </ul>
      )}
      {admin && chosen && (
        <div className="mt-3">
          <Button
            disabled={save.isPending}
            onClick={() =>
              save.mutate(chosen, {
                onSuccess: () => {
                  setChosen(null);
                  toast(tr("p.monitor.saved"));
                },
                onError: (err) => toast(err.message, "error"),
              })
            }
          >
            {tr("common.opslaan")}
          </Button>
        </div>
      )}
    </Card>
  );
}
