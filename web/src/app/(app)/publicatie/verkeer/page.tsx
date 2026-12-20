"use client";

import { useMemo, useState } from "react";
import { TimeChart } from "@/components/charts/TimeChart";
import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { FeedLine, Stat, WindowPicker, n, when } from "@/components/publish/feeds";
import { Alert, Badge, Card, Input, PageHeader } from "@/components/ui";
import { usePublishTraffic, type TrafficView, type TrafficWindow } from "@/lib/publish";
import { tr, fmtLocale } from "@/lib/tr";

export default function PublishTrafficPage() {
  const [win, setWin] = useState<TrafficWindow>("24h");
  const q = usePublishTraffic(win);
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.verkeer.verkeer")}
        description={tr("p.publicatie.verkeer.wat_er_via_nginx_proxy")}
        actions={<WindowPicker value={win} onChange={setWin} />}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {v && <Traffic v={v} />}
    </div>
  );
}

function Traffic({ v }: { v: TrafficView }) {
  const t = v.totals;
  const errRate = t.requests > 0 ? (t.s5xx * 100) / t.requests : 0;
  const npmFeed = v.feeds.find((f) => f.source === "npm");
  const chart = useMemo(
    () => ({
      ts: v.series.map((p) => new Date(p.t).getTime() / 1000),
      series: [
        { label: tr("p.publicatie.verkeer.aanvragen"), values: v.series.map((p) => p.requests) },
        { label: "4xx", values: v.series.map((p) => p.s4xx) },
        { label: "5xx", values: v.series.map((p) => p.s5xx) },
      ],
    }),
    [v.series],
  );
  const conn = useMemo(
    () => ({
      ts: v.connections.map((p) => new Date(p.t).getTime() / 1000),
      series: [{ label: tr("p.publicatie.verkeer.open_verbindingen"), values: v.connections.map((p) => p.count) }],
    }),
    [v.connections],
  );
  return (
    <>
      <FeedLine feed={npmFeed} name={tr("p.publicatie.verkeer.logs_van_npm")} />
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <Stat label={tr("p.publicatie.verkeer.aanvragen")} value={n(t.requests)} />
        <Stat label={tr("p.publicatie.verkeer.bezoekers_ip_s")} value={n(t.visitors)} />
        <Stat
          label={tr("p.publicatie.verkeer.serverfouten_5xx")}
          value={n(t.s5xx)}
          tone={errRate >= 5 ? "red" : errRate >= 1 ? "amber" : undefined}
          hint={`${errRate.toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} %`}
        />
        <Stat label={tr("p.publicatie.verkeer.geweigerd_401_403")} value={n(t.denied)} />
        <Stat label={tr("p.publicatie.verkeer.verstuurd")} value={formatBytes(t.bytes)} />
        <Stat
          label={tr("p.publicatie.verkeer.open_verbindingen")}
          value={t.connections_at ? n(t.connections) : "–"}
          hint={t.connections_at ? tr("p.publicatie.verkeer.gemeten", { v: when.format(new Date(t.connections_at)) }) : undefined}
        />
      </div>

      <Card title={tr("p.publicatie.verkeer.npm_naast_crowdsec")}>
        <div className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
          <Stat label={tr("p.publicatie.verkeer.actieve_bans_in_crowdsec")} value={n(v.compare.active_bans)} />
          <Stat label={tr("p.publicatie.verkeer.geblokkeerde_ip_s_gezien_bij")} value={n(v.compare.banned_seen)} />
          <Stat
            label={tr("p.publicatie.verkeer.geblokkeerd_maar_komt_nog_binnen")}
            value={n(v.compare.banned_passing)}
            tone={v.compare.banned_passing > 0 ? "red" : "green"}
            hint={v.compare.banned_passing > 0 ? tr("p.publicatie.verkeer.staat_er_een_crowdsec_bouncer") : undefined}
          />
          <Stat
            label={tr("p.publicatie.verkeer.verdacht_zonder_ban")}
            value={n(v.compare.suspicious)}
            tone={v.compare.suspicious > 0 ? "amber" : "green"}
            hint={tr("p.publicatie.verkeer.veel_401_403_veel_4xx")}
          />
        </div>
      </Card>

      <Card title={tr("p.publicatie.verkeer.aanvragen")}>
        {chart.ts.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.publicatie.verkeer.nog_geen_verkeer_in_dit")}</p>
        ) : (
          <TimeChart timestamps={chart.ts} series={chart.series} unit="count" />
        )}
      </Card>
      {conn.ts.length > 0 && (
        <Card title={tr("p.publicatie.verkeer.open_verbindingen_van_npm")}>
          <TimeChart timestamps={conn.ts} series={conn.series} unit="count" height={140} />
        </Card>
      )}

      <Card title={tr("p.publicatie.verkeer.per_proxy_host", { count: v.hosts.length })}>
        {v.hosts.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.publicatie.verkeer.nog_geen_verkeer")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.host")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.aanvragen")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.bezoekers")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.n4xx")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.n5xx")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.geweigerd")}</th>
                  <th className={thClass}>{tr("p.publicatie.verkeer.verstuurd")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {v.hosts.map((h) => {
                  const rate = h.requests > 0 ? (h.s5xx * 100) / h.requests : 0;
                  return (
                    <tr key={h.host_id}>
                      <td className={`${tdClass} font-medium`}>{h.domain}</td>
                      <td className={tdClass}>{n(h.requests)}</td>
                      <td className={tdClass}>{n(h.visitors)}</td>
                      <td className={tdClass}>{n(h.s4xx)}</td>
                      <td className={tdClass}>
                        {n(h.s5xx)}
                        {rate >= 5 && (
                          <span className="ml-2">
                            <Badge tone="red">{rate.toLocaleString(fmtLocale(), { maximumFractionDigits: 0 })} %</Badge>
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>{n(h.denied)}</td>
                      <td className={tdClass}>{formatBytes(h.bytes)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <IPs v={v} />
    </>
  );
}

function IPs({ v }: { v: TrafficView }) {
  const [filter, setFilter] = useState("");
  const [only, setOnly] = useState<"attention" | "all">("attention");
  const rows = v.ips
    .filter((p) => only === "all" || p.suspicious || (p.ban && p.after_ban > 0))
    .filter((p) => !filter || `${p.ip} ${p.hosts.join(" ")} ${p.ban?.scenario ?? ""}`.toLowerCase().includes(filter.toLowerCase()));
  return (
    <Card title={tr("p.publicatie.verkeer.bezoekers_en_crowdsec")}>
      <div className="mb-3 flex flex-wrap items-center gap-3 text-sm">
        <Input placeholder={tr("p.publicatie.verkeer.zoeken_op_ip_of_host")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
        <label className="flex items-center gap-1">
          <input type="radio" name="ips" checked={only === "attention"} onChange={() => setOnly("attention")} />
          {tr("p.publicatie.verkeer.vraagt_aandacht")}</label>
        <label className="flex items-center gap-1">
          <input type="radio" name="ips" checked={only === "all"} onChange={() => setOnly("all")} />
          {tr("p.publicatie.verkeer.drukste", { count: v.ips.length })}</label>
      </div>
      {rows.length === 0 ? (
        <p className="text-sm text-slate-500">
          {only === "attention"
            ? tr("p.publicatie.verkeer.niets_dat_aandacht_vraagt_geen")
            : tr("p.publicatie.verkeer.niets_gevonden")}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>IP</th>
                <th className={thClass}>{tr("p.publicatie.verkeer.aanvragen")}</th>
                <th className={thClass}>{tr("p.publicatie.verkeer.geweigerd")}</th>
                <th className={thClass}>{tr("p.publicatie.verkeer.n4xx_5xx")}</th>
                <th className={thClass}>{tr("p.publicatie.verkeer.hosts")}</th>
                <th className={thClass}>{tr("p.publicatie.verkeer.crowdsec")}</th>
                <th className={thClass}>{tr("common.laatst")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {rows.map((p) => (
                <tr key={p.ip}>
                  <td className={`${tdClass} font-mono text-xs`}>
                    {p.ip}
                    {p.failed_logins > 0 && <div className="font-sans text-amber-700 dark:text-amber-300">{tr("p.publicatie.verkeer.mislukte_logins", { failed_logins: p.failed_logins })}</div>}
                  </td>
                  <td className={tdClass}>{n(p.requests)}</td>
                  <td className={tdClass}>{n(p.denied)}</td>
                  <td className={tdClass}>
                    {n(p.s4xx)} / {n(p.s5xx)}
                  </td>
                  <td className={`${tdClass} text-xs`}>{p.hosts.join(", ")}</td>
                  <td className={`${tdClass} text-xs`}>
                    {p.ban ? (
                      <>
                        <Badge tone={p.after_ban > 0 ? "red" : "green"}>
                          {p.after_ban > 0 ? tr("p.publicatie.verkeer.geblokkeerd_nog_binnen", { n: n(p.after_ban) }) : tr("p.publicatie.verkeer.geblokkeerd")}
                        </Badge>
                        <div className="mt-1 text-slate-500">
                          {tr("p.publicatie.verkeer.tot", { scenario: p.ban.scenario })}{" "}{when.format(new Date(p.ban.until))}
                          {p.ban.country ? ` · ${p.ban.country}` : ""}
                        </div>
                      </>
                    ) : p.suspicious ? (
                      <>
                        <Badge tone="amber">{tr("p.publicatie.verkeer.verdacht_geen_ban")}</Badge>
                        <div className="mt-1 text-slate-500">{p.why}</div>
                      </>
                    ) : (
                      <span className="text-slate-500 dark:text-slate-400">{tr("p.publicatie.verkeer.geen_ban")}</span>
                    )}
                  </td>
                  <td className={`${tdClass} text-xs whitespace-nowrap`}>{when.format(new Date(p.last))}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
