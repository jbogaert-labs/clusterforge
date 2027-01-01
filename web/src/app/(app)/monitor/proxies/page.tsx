"use client";

import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  formatBytes,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { OutsideWatchCard } from "@/components/monitor/OutsideWatchCard";
import { ProxyKeysCard } from "@/components/monitor/ProxyKeysCard";
import { SenderRefusedCard } from "@/components/monitor/SenderRefusedCard";
import { SSHHostKeysCard } from "@/components/monitor/SSHHostKeysCard";
import { toast } from "@/components/Toast";
import { Badge, Button, Card, PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  monApi,
  useMonHealth,
  useMonMutation,
  useMonProxies,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin: the proxies (cf-monproxy). One runs on every
// ClusterForge node; the server spreads the hosts over the proxies that
// are alive and moves them when one stops. The card on top is the
// self-monitoring (step 15): the last round and the dead man's switch.

export default function MonitorProxiesPage() {
  const q = useMonProxies();
  const admin = useIsAdmin();
  const del = useMonMutation((name: string) => monApi.deleteProxy(name));
  const health = useMonHealth();
  const eng = health.data?.engine;
  const stale = eng
    ? health.dataUpdatedAt - new Date(eng.last_round).getTime() > 2 * 60_000
    : false;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.proxies_title")}
        description={tr("p.monitor.proxies_desc")}
      />
      <Card>
        <h2 className="mb-2 font-semibold">{tr("p.monitor.self_title")}</h2>
        <QueryState q={health}>
          {health.data && (
            <dl className="grid gap-3 text-sm sm:grid-cols-3">
              <div>
                <dt className="text-slate-500">{tr("p.monitor.self_round")}</dt>
                <dd>
                  {eng ? (
                    <>
                      <Badge tone={stale ? "red" : "green"}>
                        {new Date(eng.last_round).toLocaleString()}
                      </Badge>{" "}
                      {tr("p.monitor.self_round_took", {
                        s: eng.round_seconds.toFixed(1),
                        server: eng.server,
                      })}
                    </>
                  ) : (
                    tr("p.monitor.self_no_round")
                  )}
                </dd>
              </div>
              <div className="sm:col-span-2">
                <dt className="text-slate-500">{tr("p.monitor.deadman")}</dt>
                <dd>
                  {health.data.deadman_minutes === 0 ? (
                    <Badge tone="amber">{tr("p.monitor.deadman_off")}</Badge>
                  ) : eng?.heartbeat_error ? (
                    <Badge tone="red">{eng.heartbeat_error}</Badge>
                  ) : eng?.heartbeat_at ? (
                    <>
                      <Badge tone="green">
                        {tr("p.monitor.deadman_ok", {
                          n: eng.heartbeat_channels,
                        })}
                      </Badge>{" "}
                      {tr("p.monitor.deadman_after", {
                        m: health.data.deadman_minutes,
                      })}
                    </>
                  ) : (
                    "—"
                  )}
                </dd>
              </div>
            </dl>
          )}
        </QueryState>
      </Card>
      {admin && <OutsideWatchCard />}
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
                    <th className={thClass}>
                      {tr("p.monitor.proxy_backlog_disk")}
                    </th>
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
                        {p.networks.length > 0 && (
                          <div
                            className="font-mono text-xs text-slate-500"
                            title={tr("p.monitor.proxy_networks_hint")}
                          >
                            {p.networks.join(", ")}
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
                      <td className={`${tdClass} text-xs`}>
                        <div>
                          {tr("p.monitor.proxy_nats_pending", {
                            n: p.stats.nats_pending ?? 0,
                          })}
                        </div>
                        {p.stats.metrics_disk && (
                          <div>
                            VictoriaMetrics:{" "}
                            {tr("p.monitor.proxy_disk", {
                              data: formatBytes(p.stats.metrics_disk.data),
                              free: formatBytes(p.stats.metrics_disk.free),
                            })}
                          </div>
                        )}
                        {p.stats.logs_disk && (
                          <div>
                            VictoriaLogs:{" "}
                            {tr("p.monitor.proxy_disk", {
                              data: formatBytes(p.stats.logs_disk.data),
                              free: formatBytes(p.stats.logs_disk.free),
                            })}
                          </div>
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
      <SenderRefusedCard proxies={q.data ?? []} />
      {admin && <ProxyKeysCard />}
      {admin && <SSHHostKeysCard />}
      <p className="text-sm text-slate-500">
        {tr("p.monitor.proxies_explain")}
      </p>
    </div>
  );
}
