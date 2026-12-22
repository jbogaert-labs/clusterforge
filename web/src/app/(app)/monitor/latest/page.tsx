"use client";

import { Suspense, useState } from "react";
import { useSearchParams } from "next/navigation";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { ItemGraph } from "@/components/monitor/ItemGraph";
import { toast } from "@/components/Toast";
import {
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
  useMonHostDiscovery,
  useMonHosts,
  useMonMutation,
  useMonValues,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Latest data (step 7 of the monitoring plan): the last value of every
// item of one host, with a filter on the key. A numeric value opens its
// graph (step 13).

export default function MonitorLatestPage() {
  return (
    <Suspense>
      <Latest />
    </Suspense>
  );
}

function Latest() {
  const hosts = useMonHosts();
  // ?host= opens one host, e.g. from a dashboard.
  const params = useSearchParams();
  const [host, setHost] = useState(params.get("host") ?? "");
  const [filter, setFilter] = useState("");
  const [graph, setGraph] = useState<string | null>(null);
  const hostName = (hosts.data ?? []).find((h) => h.id === host)?.name ?? "";
  const q = useMonValues(host || null);
  const rows = (q.data ?? []).filter((v) =>
    v.key.toLowerCase().includes(filter.trim().toLowerCase()),
  );
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.latest_page_title")}
        description={tr("p.monitor.latest_page_desc")}
      />
      <Card>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("p.monitor.host")} htmlFor="ld-host">
            <Select
              id="ld-host"
              value={host}
              onChange={(e) => setHost(e.target.value)}
            >
              <option value="">{tr("p.monitor.choose_host")}</option>
              {(hosts.data ?? []).map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.latest_filter")} htmlFor="ld-filter">
            <Input
              id="ld-filter"
              className="font-mono"
              value={filter}
              placeholder="vfs.fs"
              onChange={(e) => setFilter(e.target.value)}
            />
          </Field>
        </div>
      </Card>
      {host && (
        <Card>
          <QueryState q={q}>
            {rows.length === 0 ? (
              <Empty>{tr("p.monitor.no_values")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <p className="mb-3 text-sm text-slate-500">
                  {tr("p.monitor.latest_counts", {
                    items: rows.length,
                    errors: rows.filter((v) => v.error).length,
                    na: rows.filter((v) => v.not_applicable).length,
                  })}
                </p>
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.monitor.key")}</th>
                      <th className={thClass}>{tr("p.monitor.check_value")}</th>
                      <th className={thClass}>{tr("p.monitor.read_at")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {rows.map((v) => (
                      <tr key={v.key}>
                        <td className={`${tdClass} font-mono text-xs`}>
                          {v.value !== "" &&
                          Number.isFinite(Number(v.value)) ? (
                            <button
                              type="button"
                              className="text-left text-blue-700 hover:underline dark:text-blue-400"
                              title={tr("p.monitor.graph_open")}
                              onClick={() => setGraph(v.key)}
                            >
                              {v.key}
                            </button>
                          ) : (
                            v.key
                          )}
                        </td>
                        <td className={`${tdClass} font-mono`}>
                          {v.mapped
                            ? `${v.mapped} (${v.value})`
                            : v.value || "—"}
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
                          {new Date(v.checked_at).toLocaleString()}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </QueryState>
        </Card>
      )}
      {host && <HostDiscovery host={host} />}
      {graph && host && (
        <ItemGraph
          host={host}
          hostName={hostName}
          itemKey={graph}
          onClose={() => setGraph(null)}
        />
      )}
    </div>
  );
}

// HostDiscovery shows the last run of each discovery rule on the host.
function HostDiscovery({ host }: { host: string }) {
  const q = useMonHostDiscovery(host);
  const admin = useIsAdmin();
  const run = useMonMutation((h: string) => monApi.runHostDiscovery(h));
  if ((q.data ?? []).length === 0) return null;
  return (
    <Card
      title={
        <div className="flex items-center justify-between">
          <span>{tr("p.monitor.lld_title")}</span>
          {admin && (
            <Button
              variant="secondary"
              disabled={run.isPending}
              onClick={() =>
                run.mutate(host, {
                  onSuccess: () => toast(tr("p.monitor.lld_run_queued")),
                  onError: (e) => toast(e.message, "error"),
                })
              }
            >
              {tr("p.monitor.lld_run_now")}
            </Button>
          )}
        </div>
      }
    >
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("p.monitor.name")}</th>
            <th className={thClass}>{tr("p.monitor.lld_found")}</th>
            <th className={thClass}>{tr("p.monitor.read_at")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {(q.data ?? []).map((d) => (
            <tr key={d.rule_id}>
              <td className={tdClass}>
                {d.rule_name}
                <div className="font-mono text-xs text-slate-500">{d.key}</div>
              </td>
              <td className={tdClass}>
                {tr("p.monitor.lld_state", {
                  n: d.entities,
                  items: d.items,
                  triggers: d.triggers,
                })}
                {d.lost > 0 && (
                  <span className="ml-2">
                    <Badge tone="amber">
                      {tr("p.monitor.lld_lost", { n: d.lost })}
                    </Badge>
                  </span>
                )}
                {d.error && (
                  <div className="text-xs text-red-600 dark:text-red-400">
                    {d.error}
                  </div>
                )}
              </td>
              <td className={tdClass}>{new Date(d.ran_at).toLocaleString()}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}
