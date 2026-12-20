"use client";

import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { ItemGraph } from "@/components/monitor/ItemGraph";
import { Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useMonHosts, useMonValues } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Latest data (step 7 of the monitoring plan): the last value of every
// item of one host, with a filter on the key. A numeric value opens its
// graph (step 13).

export default function MonitorLatestPage() {
  const hosts = useMonHosts();
  const [host, setHost] = useState("");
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
                          {v.value || "—"}
                          {v.error && (
                            <div className="text-xs text-red-600 dark:text-red-400">
                              {v.error}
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
