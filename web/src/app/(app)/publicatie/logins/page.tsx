"use client";

import { useMemo, useState } from "react";
import { TimeChart } from "@/components/charts/TimeChart";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { FeedLine, Stat, WindowPicker, n, when } from "@/components/publish/feeds";
import { Alert, Badge, Card, PageHeader } from "@/components/ui";
import { actionLabel, usePublishLogins, type LoginsView, type TrafficWindow } from "@/lib/publish";
import { tr } from "@/lib/tr";

export default function PublishLoginsPage() {
  const [win, setWin] = useState<TrafficWindow>("24h");
  const q = usePublishLogins(win);
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.logins.logins")}
        description={tr("p.publicatie.logins.aanmeldingen_en_mislukte_aanmeldingen_in")}
        actions={<WindowPicker value={win} onChange={setWin} />}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {v && <Logins v={v} />}
    </div>
  );
}

function Logins({ v }: { v: LoginsView }) {
  const t = v.totals;
  const chart = useMemo(
    () => ({
      ts: v.series.map((p) => new Date(p.t).getTime() / 1000),
      series: [
        { label: tr("p.publicatie.logins.aangemeld"), values: v.series.map((p) => p.logins) },
        { label: tr("p.publicatie.logins.mislukt"), values: v.series.map((p) => p.failed) },
      ],
    }),
    [v.series],
  );
  return (
    <>
      <FeedLine feed={v.feed} name={tr("p.publicatie.logins.events_van_authentik")} />
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <Stat label={tr("p.publicatie.logins.aangemeld")} value={n(t.logins)} />
        <Stat label={tr("p.publicatie.logins.mislukt")} value={n(t.failed)} tone={t.failed > 20 ? "amber" : undefined} />
        <Stat label={tr("p.publicatie.logins.gebruikers")} value={n(t.users)} />
        <Stat label={tr("p.publicatie.logins.ip_s_met_mislukte_logins")} value={n(t.failed_ips)} />
        <Stat label={tr("p.publicatie.logins.daarvan_zonder_ban")} value={n(t.failed_ips_not_banned)} tone={t.failed_ips_not_banned > 0 ? "amber" : "green"} />
        <Stat label={tr("p.publicatie.logins.apps_geopend")} value={n(t.app_authorizations)} />
      </div>
      <Card title={tr("p.publicatie.logins.aanmeldingen")}>
        {chart.ts.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.publicatie.logins.geen_aanmeldingen_in_dit_venster")}</p>
        ) : (
          <TimeChart timestamps={chart.ts} series={chart.series} unit="count" />
        )}
      </Card>
      <div className="grid gap-6">
        <Card title={tr("p.publicatie.logins.mislukte_logins_per_ip", { count: v.failed_ips.length })}>
          {v.failed_ips.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("p.publicatie.logins.geen_mislukte_logins")}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>IP</th>
                    <th className={thClass}>{tr("p.publicatie.logins.mislukt")}</th>
                    <th className={thClass}>{tr("p.publicatie.logins.gebruikersnamen")}</th>
                    <th className={thClass}>{tr("p.publicatie.logins.crowdsec")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {v.failed_ips.map((f) => (
                    <tr key={f.ip}>
                      <td className={`${tdClass} font-mono text-xs`}>
                        {f.ip}
                        {f.country && <span className="ml-1 font-sans text-slate-500">{f.country}</span>}
                        {f.requests > 0 && <div className="font-sans text-slate-500">{tr("p.publicatie.logins.aanvragen_bij_npm", { n: n(f.requests) })}</div>}
                      </td>
                      <td className={tdClass}>{n(f.failed)}</td>
                      <td className={`${tdClass} text-xs`}>{f.usernames.join(", ")}</td>
                      <td className={`${tdClass} text-xs`}>
                        {f.ban ? (
                          <>
                            <Badge tone="green">{tr("p.publicatie.logins.geblokkeerd")}</Badge>
                            <div className="mt-1 text-slate-500">{f.ban.scenario}</div>
                          </>
                        ) : (
                          <Badge tone={f.failed >= 10 ? "red" : "amber"}>{tr("p.publicatie.logins.geen_ban")}</Badge>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
        <Card title={tr("p.publicatie.logins.per_gebruiker", { count: v.users.length })}>
          {v.users.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("p.publicatie.logins.geen_aanmeldingen")}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gebruiker")}</th>
                    <th className={thClass}>{tr("p.publicatie.logins.aangemeld")}</th>
                    <th className={thClass}>{tr("p.publicatie.logins.mislukt")}</th>
                    <th className={thClass}>{tr("common.laatst")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {v.users.map((u) => (
                    <tr key={u.username}>
                      <td className={`${tdClass} font-medium`}>{u.username}</td>
                      <td className={tdClass}>{n(u.logins)}</td>
                      <td className={tdClass}>{u.failed > 0 ? <span className="text-amber-700 dark:text-amber-300">{n(u.failed)}</span> : 0}</td>
                      <td className={`${tdClass} text-xs`}>
                        {u.last && when.format(new Date(u.last))}
                        {u.last_ip && <div className="font-mono text-slate-500">{u.last_ip}</div>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      </div>
      {v.apps.length > 0 && (
        <Card title={tr("p.publicatie.logins.apps_geopend_via_authentik")}>
          <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
            {v.apps.map((a) => (
              <li key={a.app} className="flex justify-between py-1.5">
                <span>{a.app}</span>
                <span className="text-slate-500">
                  {tr("p.publicatie.logins.keer_gebruikers", { n: n(a.count), n2: n(a.users) })}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <Card title={tr("p.publicatie.logins.laatste_gebeurtenissen")}>
        {v.recent.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.publicatie.logins.niets_in_dit_venster")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.wanneer")}</th>
                  <th className={thClass}>{tr("common.wat")}</th>
                  <th className={thClass}>{tr("common.gebruiker")}</th>
                  <th className={thClass}>IP</th>
                  <th className={thClass}>{tr("p.publicatie.logins.detail")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {v.recent.map((e, i) => (
                  <tr key={i}>
                    <td className={`${tdClass} text-xs whitespace-nowrap`}>{when.format(new Date(e.created))}</td>
                    <td className={tdClass}>
                      <Badge tone={e.action === "login_failed" ? "amber" : e.action === "login" ? "green" : "slate"}>
                        {actionLabel[e.action] ?? e.action}
                      </Badge>
                    </td>
                    <td className={tdClass}>{e.username}</td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {e.ip}
                      {e.banned && <span className="ml-1 font-sans text-green-700 dark:text-green-400">{tr("p.publicatie.logins.geblokkeerd")}</span>}
                    </td>
                    <td className={`${tdClass} text-xs text-slate-500`}>
                      {[e.app, e.reason, [e.city, e.country].filter(Boolean).join(", ")].filter(Boolean).join(" · ")}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </>
  );
}
