"use client";

import { useMutation } from "@tanstack/react-query";
import { Fragment, useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { SeverityBadge } from "@/components/monitor/bits";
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
  type MonCompareHost,
  type MonCompareReport,
  type MonHostSelection,
  type MonSwitchInput,
  type MonSwitchReport,
  monApi,
  useMonMutation,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Switchover from Zabbix: compare per host what Zabbix and ClusterForge
// see, then move hosts (one by one, a cluster or a host group) to another
// mode, with a way back. Follows internal/monitor/compare.go.

const reasonText = (code: string) => tr(`p.monitor.sw_reason_${code}`);
const modeText = (m: string) => (m ? tr(`p.monitor.mode_${m}`) : "—");

export default function MonitorSwitchoverPage() {
  const admin = useIsAdmin();
  const clusters = useClusters();
  const [cluster, setCluster] = useState("");
  const [tag, setTag] = useState("hostgroup=");
  const [picked, setPicked] = useState<string[]>([]);
  const [open, setOpen] = useState<string | null>(null);
  const [report, setReport] = useState<MonCompareReport | null>(null);
  const selection = (): MonHostSelection => ({
    cluster_id: cluster || null,
    tag: tag.endsWith("=") ? "" : tag.trim(),
  });
  const compare = useMutation({
    mutationFn: (s: MonHostSelection) => monApi.compareWithZabbix(s),
    onSuccess: (r) => {
      setReport(r);
      setPicked([]);
    },
    onError: (err: Error) => toast(err.message, "error"),
  });
  const sw = useMonMutation((b: MonSwitchInput) => monApi.switchHosts(b));

  const run = async (base: MonSwitchInput) => {
    const target: MonSwitchInput = picked.length
      ? { ...base, host_ids: picked }
      : { ...base, ...selection() };
    let dry: MonSwitchReport;
    try {
      dry = await monApi.switchHosts({ ...target, dry_run: true });
    } catch (err) {
      toast((err as Error).message, "error");
      return;
    }
    if (dry.changed === 0) {
      toast(tr("p.monitor.sw_nothing"), "info");
      return;
    }
    const names = dry.hosts
      .filter((h) => !h.skipped)
      .map((h) => `${h.name}: ${modeText(h.from)} → ${modeText(h.to)}`);
    const ok = await askConfirm(
      <div className="space-y-2">
        <p>{tr("p.monitor.sw_confirm", { n: dry.changed })}</p>
        <ul className="max-h-60 list-disc overflow-y-auto pl-5 text-sm">
          {names.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      </div>,
      { confirmLabel: tr("p.monitor.sw_apply") },
    );
    if (!ok) return;
    sw.mutate(target, {
      onSuccess: (r) => {
        toast(
          tr("p.monitor.sw_done", { n: (r as MonSwitchReport).changed }),
          "success",
        );
        compare.mutate(selection());
      },
      onError: (err: Error) => toast(err.message, "error"),
    });
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    compare.mutate(selection());
  };
  const toggle = (id: string) =>
    setPicked((p) => (p.includes(id) ? p.filter((x) => x !== id) : [...p, id]));

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.sw_title")}
        description={tr("p.monitor.sw_desc")}
      />
      <Card>
        <form className="grid gap-4 md:grid-cols-3" onSubmit={submit}>
          <Field label={tr("p.monitor.cluster")} htmlFor="sw-cluster">
            <Select
              id="sw-cluster"
              value={cluster}
              onChange={(e) => setCluster(e.target.value)}
            >
              <option value="">{tr("p.monitor.dash_all_clusters")}</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={tr("p.monitor.sw_tag")}
            htmlFor="sw-tag"
            hint={tr("p.monitor.sw_tag_hint")}
          >
            <Input
              id="sw-tag"
              value={tag}
              onChange={(e) => setTag(e.target.value)}
            />
          </Field>
          <div className="flex items-end">
            <Button type="submit" disabled={compare.isPending}>
              {compare.isPending
                ? tr("p.monitor.sw_comparing")
                : tr("p.monitor.sw_compare")}
            </Button>
          </div>
        </form>
      </Card>
      {report && (
        <Card>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.monitor.sw_summary", {
                version: report.zabbix_version,
                ready: report.ready,
                total: report.hosts.length,
              })}
            </p>
            {admin && (
              <div className="flex flex-wrap gap-2">
                <Button
                  disabled={sw.isPending}
                  onClick={() => void run({ mode: "cf", only_ready: true })}
                >
                  {tr("p.monitor.sw_to_cf")}
                </Button>
                <Button
                  variant="secondary"
                  disabled={sw.isPending}
                  onClick={() => void run({ mode: "both" })}
                >
                  {tr("p.monitor.sw_to_both")}
                </Button>
                <Button
                  variant="secondary"
                  disabled={sw.isPending}
                  onClick={() => void run({ undo: true })}
                >
                  {tr("p.monitor.sw_undo")}
                </Button>
              </div>
            )}
          </div>
          {admin && (
            <p className="mb-3 text-xs text-slate-500">
              {picked.length
                ? tr("p.monitor.sw_picked", { n: picked.length })
                : tr("p.monitor.sw_scope_all")}
            </p>
          )}
          {report.hosts.length === 0 ? (
            <Empty>{tr("p.monitor.no_hosts")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    {admin && <th className={thClass} />}
                    <th className={thClass}>{tr("p.monitor.host")}</th>
                    <th className={thClass}>{tr("p.monitor.mode")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_values")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_problems")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_ready")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {report.hosts.map((h) => (
                    <Fragment key={h.id}>
                      <HostRow
                        h={h}
                        admin={admin}
                        picked={picked.includes(h.id)}
                        onPick={() => toggle(h.id)}
                        open={open === h.id}
                        onOpen={() => setOpen(open === h.id ? null : h.id)}
                      />
                      {open === h.id && (
                        <tr>
                          <td colSpan={admin ? 6 : 5} className={tdClass}>
                            <ProblemList h={h} />
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
      <Alert kind="info">{tr("p.monitor.sw_note")}</Alert>
    </div>
  );
}

function HostRow({
  h,
  admin,
  picked,
  onPick,
  open,
  onOpen,
}: {
  h: MonCompareHost;
  admin: boolean;
  picked: boolean;
  onPick: () => void;
  open: boolean;
  onOpen: () => void;
}) {
  return (
    <tr>
      {admin && (
        <td className={tdClass}>
          <input
            type="checkbox"
            aria-label={h.name}
            checked={picked}
            onChange={onPick}
          />
        </td>
      )}
      <td className={tdClass}>
        <span className="font-medium">{h.name}</span>
        {!h.in_zabbix && (
          <span className="ml-1">
            <Badge>{tr("p.monitor.sw_not_in_zabbix")}</Badge>
          </span>
        )}
      </td>
      <td className={tdClass}>
        {modeText(h.mode)}
        {h.mode_before && (
          <div className="text-xs text-slate-500">
            {tr("p.monitor.sw_was", { mode: modeText(h.mode_before) })}
          </div>
        )}
      </td>
      <td className={tdClass}>
        {tr("p.monitor.sw_values_line", {
          zabbix: h.zabbix_items,
          cf: h.cf_items,
        })}
      </td>
      <td className={tdClass}>
        <button
          type="button"
          className="text-left underline-offset-2 hover:underline"
          aria-expanded={open}
          onClick={onOpen}
        >
          {tr("p.monitor.sw_problems_line", {
            both: h.problems.filter((p) => p.zabbix && p.cf).length,
            zabbix: h.only_zabbix,
            cf: h.only_cf,
          })}
        </button>
      </td>
      <td className={tdClass}>
        {h.ready ? (
          <Badge tone="green">{tr("p.monitor.sw_ready_yes")}</Badge>
        ) : (
          <div className="space-y-1">
            {h.reasons.map((r) => (
              <div key={r}>
                <Badge tone="amber">{reasonText(r)}</Badge>
              </div>
            ))}
          </div>
        )}
      </td>
    </tr>
  );
}

function ProblemList({ h }: { h: MonCompareHost }) {
  if (h.problems.length === 0) {
    return (
      <span className="text-slate-500">{tr("p.monitor.sw_no_problems")}</span>
    );
  }
  return (
    <ul className="space-y-1">
      {h.problems.map((p) => (
        <li
          key={`${p.name}-${p.zabbix}-${p.cf}`}
          className="flex items-center gap-2"
        >
          <SeverityBadge severity={p.severity} />
          <span>{p.name}</span>
          <Badge tone={p.zabbix && p.cf ? "green" : "amber"}>
            {p.zabbix && p.cf
              ? tr("p.monitor.sw_seen_both")
              : p.zabbix
                ? tr("p.monitor.sw_seen_zabbix")
                : tr("p.monitor.sw_seen_cf")}
          </Badge>
          {p.since && (
            <span className="text-xs text-slate-500">
              {new Date(p.since).toLocaleString(fmtLocale())}
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}
