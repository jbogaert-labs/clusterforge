"use client";

import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { ChangeDialog } from "@/components/opnsense/bits";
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
  type MonFirewallFilter,
  type MonLogCount,
  useMonFirewallLogs,
} from "@/lib/monitor";
import { readNode, useOpnClusters } from "@/lib/opnsense";
import { usePluginOn } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// Firewall logs (step 10 of the monitoring plan): the pf filter log that
// OPNsense sends over syslog to the monitoring proxies. The page searches
// it, shows what stands out and sets up the syslog destination on
// OPNsense through the usual safe change flow.

const empty: MonFirewallFilter = {
  window: "1h",
  action: "block",
  src: "",
  dst: "",
  port: "",
  interface: "",
  host: "",
};

export default function MonitorFirewallPage() {
  const [draft, setDraft] = useState<MonFirewallFilter>(empty);
  const [filter, setFilter] = useState<MonFirewallFilter>(empty);
  const q = useMonFirewallLogs(filter, true);
  const set = (k: keyof MonFirewallFilter, v: string) =>
    setDraft((d) => ({ ...d, [k]: v }));
  // A click on a value in a top list filters on it.
  const pick = (k: keyof MonFirewallFilter, v: string) => {
    const next = { ...filter, [k]: v };
    setDraft(next);
    setFilter(next);
  };
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.fw_title")}
        description={tr("p.monitor.fw_desc")}
      />
      <SyslogSetup receivers={v?.receivers ?? []} />
      <Card>
        <form
          className="grid gap-4 sm:grid-cols-4"
          onSubmit={(e) => {
            e.preventDefault();
            setFilter(draft);
          }}
        >
          <Field label={tr("p.monitor.fw_window")} htmlFor="fw-window">
            <Select
              id="fw-window"
              value={draft.window}
              onChange={(e) => set("window", e.target.value)}
            >
              {["15m", "1h", "6h", "24h", "7d", "30d"].map((w) => (
                <option key={w} value={w}>
                  {w}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.fw_action")} htmlFor="fw-action">
            <Select
              id="fw-action"
              value={draft.action}
              onChange={(e) => set("action", e.target.value)}
            >
              <option value="">{tr("p.monitor.fw_all")}</option>
              <option value="block">block</option>
              <option value="reject">reject</option>
              <option value="pass">pass</option>
            </Select>
          </Field>
          <Field label={tr("p.monitor.fw_src")} htmlFor="fw-src">
            <Input
              id="fw-src"
              className="font-mono"
              placeholder="203.0.113.7 / 10.0.0.0/8"
              value={draft.src}
              onChange={(e) => set("src", e.target.value)}
            />
          </Field>
          <Field label={tr("p.monitor.fw_dst")} htmlFor="fw-dst">
            <Input
              id="fw-dst"
              className="font-mono"
              value={draft.dst}
              onChange={(e) => set("dst", e.target.value)}
            />
          </Field>
          <Field label={tr("p.monitor.fw_port")} htmlFor="fw-port">
            <Input
              id="fw-port"
              className="font-mono"
              inputMode="numeric"
              value={draft.port}
              onChange={(e) => set("port", e.target.value)}
            />
          </Field>
          <Field label={tr("p.monitor.fw_interface")} htmlFor="fw-if">
            <Input
              id="fw-if"
              className="font-mono"
              placeholder="vtnet1"
              value={draft.interface}
              onChange={(e) => set("interface", e.target.value)}
            />
          </Field>
          <Field label={tr("p.monitor.fw_host")} htmlFor="fw-host">
            <Input
              id="fw-host"
              className="font-mono"
              value={draft.host}
              onChange={(e) => set("host", e.target.value)}
            />
          </Field>
          <div className="flex items-end gap-2">
            <Button type="submit">{tr("p.monitor.fw_search")}</Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setDraft(empty);
                setFilter(empty);
              }}
            >
              {tr("p.monitor.fw_reset")}
            </Button>
          </div>
        </form>
      </Card>
      <QueryState q={q}>
        {v && (
          <>
            {v.no_store && (
              <Alert kind="info">{tr("p.monitor.logs_no_store")}</Alert>
            )}
            {v.errors.length > 0 && (
              <Alert>
                {tr("p.monitor.fw_proxy_errors")} {v.errors.join("; ")}
              </Alert>
            )}
            <div className="flex flex-wrap gap-2">
              {Object.entries(v.totals).map(([a, n]) => (
                <Badge
                  key={a}
                  tone={a === "pass" ? "green" : a === "block" ? "red" : "amber"}
                >
                  {a}: {n.toLocaleString()}
                </Badge>
              ))}
              {v.approx && (
                <span className="text-xs text-slate-500">
                  {tr("p.monitor.fw_approx")}
                </span>
              )}
            </div>
            <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
              <TopList
                title={tr("p.monitor.fw_top_src")}
                rows={v.sources}
                onPick={(x) => pick("src", x)}
              />
              <TopList
                title={tr("p.monitor.fw_top_dst")}
                rows={v.dests}
                onPick={(x) => pick("dst", x)}
              />
              <TopList
                title={tr("p.monitor.fw_top_port")}
                rows={v.ports}
                onPick={(x) => pick("port", x)}
              />
              <TopList
                title={tr("p.monitor.fw_top_host")}
                rows={v.hosts}
                onPick={(x) => pick("host", x)}
              />
            </div>
            <Card title={tr("p.monitor.fw_lines")}>
              {v.lines.length === 0 ? (
                <Empty>{tr("p.monitor.fw_no_lines")}</Empty>
              ) : (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.monitor.fw_time")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_action")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_interface")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_src")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_dst")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_proto")}</th>
                        <th className={thClass}>{tr("p.monitor.fw_host")}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {v.lines.map((l, i) => (
                        <tr key={`${l._time}-${i}`}>
                          <td className={`${tdClass} whitespace-nowrap`}>
                            {l._time ? new Date(l._time).toLocaleString() : "—"}
                          </td>
                          <td className={tdClass}>
                            <Badge
                              tone={
                                l.action === "pass"
                                  ? "green"
                                  : l.action === "block"
                                    ? "red"
                                    : "amber"
                              }
                            >
                              {l.action ?? "?"}
                            </Badge>
                            {l.direction && (
                              <span className="ml-1 text-xs text-slate-500">
                                {l.direction}
                              </span>
                            )}
                          </td>
                          <td className={`${tdClass} font-mono text-xs`}>
                            {l.interface}
                          </td>
                          <td className={`${tdClass} font-mono text-xs`}>
                            {l.src}
                            {l.src_port ? `:${l.src_port}` : ""}
                          </td>
                          <td className={`${tdClass} font-mono text-xs`}>
                            {l.dst}
                            {l.dst_port ? `:${l.dst_port}` : ""}
                          </td>
                          <td className={tdClass}>{l.proto}</td>
                          <td className={`${tdClass} text-xs`}>{l.host}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Card>
          </>
        )}
      </QueryState>
    </div>
  );
}

function TopList({
  title,
  rows,
  onPick,
}: {
  title: string;
  rows: MonLogCount[];
  onPick: (v: string) => void;
}) {
  return (
    <Card title={title}>
      {rows.length === 0 ? (
        <Empty>{tr("p.monitor.fw_none")}</Empty>
      ) : (
        <ul className="space-y-1 text-sm">
          {rows.map((r) => (
            <li key={r.value} className="flex justify-between gap-2">
              <button
                type="button"
                className="truncate font-mono text-xs text-brand-700 hover:underline dark:text-brand-300"
                title={tr("p.monitor.fw_pick")}
                onClick={() => onPick(r.value)}
              >
                {r.value}
              </button>
              <span className="tabular-nums text-slate-500">
                {r.count.toLocaleString()}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

// SyslogSetup shows where the proxies take syslog and adds the destination
// on an OPNsense firewall (admin, plugin opnsense).
function SyslogSetup({
  receivers,
}: {
  receivers: { proxy: string; address: string; port: number; received: number; dropped: number }[];
}) {
  const admin = useIsAdmin();
  const opnOn = usePluginOn("opnsense");
  const clusters = useOpnClusters();
  const [fw, setFw] = useState("");
  const [target, setTarget] = useState("");
  const [all, setAll] = useState(false);
  const [open, setOpen] = useState(false);
  const list = (opnOn ? (clusters.data?.items ?? []) : [])
    .map((c) => ({ c, n: readNode(c) }))
    .filter((x) => x.n);
  const chosen = list.find((x) => x.c.key === fw) ?? list[0];
  const port = receivers[0]?.port ?? 5514;
  const host = target.trim() || receivers[0]?.address || "";
  return (
    <Card title={tr("p.monitor.fw_setup_title")}>
      <div className="space-y-3 text-sm">
        {receivers.length === 0 ? (
          <Alert kind="info">{tr("p.monitor.fw_no_receivers")}</Alert>
        ) : (
          <ul className="space-y-1">
            {receivers.map((r) => (
              <li key={r.proxy}>
                <span className="font-medium">{r.proxy}</span>{" "}
                <span className="font-mono text-xs">
                  {r.address || "?"}:{r.port}
                </span>{" "}
                <span className="text-xs text-slate-500">
                  {tr("p.monitor.fw_received", { n: r.received, d: r.dropped })}
                </span>
              </li>
            ))}
          </ul>
        )}
        <p className="text-slate-600 dark:text-slate-300">
          {tr("p.monitor.fw_setup_hint")}
        </p>
        {admin && list.length > 0 && (
          <div className="grid gap-4 sm:grid-cols-4">
            <Field label={tr("p.monitor.fw_firewall")} htmlFor="fw-opn">
              <Select
                id="fw-opn"
                value={chosen?.c.key ?? ""}
                onChange={(e) => setFw(e.target.value)}
              >
                {list.map(({ c }) => (
                  <option key={c.key} value={c.key}>
                    {c.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field
              label={tr("p.monitor.fw_target")}
              htmlFor="fw-target"
              hint={tr("p.monitor.fw_target_hint")}
            >
              <Input
                id="fw-target"
                className="font-mono"
                value={target}
                placeholder={receivers[0]?.address ?? ""}
                onChange={(e) => setTarget(e.target.value)}
              />
            </Field>
            <Field label={tr("p.monitor.fw_what")} htmlFor="fw-all">
              <Select
                id="fw-all"
                value={all ? "all" : "filterlog"}
                onChange={(e) => setAll(e.target.value === "all")}
              >
                <option value="filterlog">{tr("p.monitor.fw_only_filter")}</option>
                <option value="all">{tr("p.monitor.fw_all_logs")}</option>
              </Select>
            </Field>
            <div className="flex items-end">
              <Button
                type="button"
                disabled={!host || !chosen}
                onClick={() => setOpen(true)}
              >
                {tr("p.monitor.fw_send")}
              </Button>
            </div>
          </div>
        )}
      </div>
      {open && chosen?.n && (
        <ChangeDialog
          nodeId={chosen.n.node_id}
          calls={[
            {
              path: "syslog/settings/addDestination",
              body: {
                destination: {
                  enabled: "1",
                  transport: "udp4",
                  program: all ? "" : "filterlog",
                  hostname: host,
                  port: String(port),
                  rfc5424: "1",
                  description: "ClusterForge firewall-logs",
                },
              },
            },
          ]}
          before={
            <p className="mt-2 text-slate-600 dark:text-slate-300">
              {tr("p.monitor.fw_change_before", {
                host,
                port,
                what: all ? tr("p.monitor.fw_all_logs") : tr("p.monitor.fw_only_filter"),
              })}
            </p>
          }
          onClose={() => setOpen(false)}
          onDone={() => {
            setOpen(false);
            toast(tr("p.monitor.fw_change_done"));
          }}
        />
      )}
    </Card>
  );
}
