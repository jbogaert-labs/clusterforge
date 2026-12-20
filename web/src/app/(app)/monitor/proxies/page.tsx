"use client";

import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Badge, Button, Card, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { monApi, useMonMutation, useMonProxies } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin: the proxies (cf-monproxy). One runs on every
// ClusterForge node; the server spreads the hosts over the proxies that
// are alive and moves them when one stops.

export default function MonitorProxiesPage() {
  const q = useMonProxies();
  const admin = useIsAdmin();
  const del = useMonMutation((name: string) => monApi.deleteProxy(name));
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.proxies_title")}
        description={tr("p.monitor.proxies_desc")}
      />
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_proxies")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.proxy")}</th>
                    <th className={thClass}>{tr("p.monitor.status")}</th>
                    <th className={thClass}>{tr("p.monitor.hosts_title")}</th>
                    <th className={thClass}>{tr("p.monitor.proxy_checks")}</th>
                    <th className={thClass}>{tr("p.monitor.proxy_logs")}</th>
                    <th className={thClass}>{tr("p.monitor.version")}</th>
                    <th className={thClass}>{tr("p.monitor.last_seen")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((p) => (
                    <tr key={p.name}>
                      <td className={tdClass}>
                        <span className="font-medium">{p.name}</span>
                        {(p.address || p.hostname) && (
                          <div className="text-xs text-slate-500">
                            {p.address || p.hostname}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        {p.alive ? (
                          <Badge tone="green">
                            {tr("p.monitor.proxy_alive")}
                          </Badge>
                        ) : (
                          <Badge tone="red">{tr("p.monitor.proxy_dead")}</Badge>
                        )}
                      </td>
                      <td className={tdClass}>{p.hosts}</td>
                      <td className={tdClass}>
                        {p.stats.checks}
                        {p.stats.failures > 0 && (
                          <span className="text-xs text-slate-500">
                            {" "}
                            (
                            {tr("p.monitor.proxy_failures", {
                              n: p.stats.failures,
                            })}
                            )
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>
                        {p.logs_ok ? (
                          <Badge tone="green">{tr("p.monitor.logs_ok")}</Badge>
                        ) : (
                          <Badge tone="amber">
                            {tr("p.monitor.logs_missing")}
                          </Badge>
                        )}
                      </td>
                      <td className={tdClass}>{p.version || "—"}</td>
                      <td className={tdClass}>
                        {new Date(p.last_seen).toLocaleString()}
                      </td>
                      {admin && (
                        <td className={`${tdClass} text-right`}>
                          {!p.alive && (
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (
                                  !(await askConfirm(
                                    tr("p.monitor.confirm_forget_proxy", {
                                      name: p.name,
                                    }),
                                    { danger: true },
                                  ))
                                )
                                  return;
                                del.mutate(p.name, {
                                  onError: (err) => toast(err.message, "error"),
                                });
                              }}
                            >
                              {tr("p.monitor.forget")}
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
      <p className="text-sm text-slate-500">
        {tr("p.monitor.proxies_explain")}
      </p>
    </div>
  );
}
